package model

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/urls"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

const (
	SessionIdleTimeout = 30 * time.Minute
	UsersPerPage       = 20
	dummyArgon2Hash    = "$argon2id$v=19$m=65536,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
)

var (
	ErrCredentials     = errors.New("E-Mail-Adresse oder Passwort ist falsch.")
	ErrInactive        = errors.New("Dein Konto ist deaktiviert.")
	ErrUnverified      = errors.New("Bestätige zuerst deine E-Mail-Adresse.")
	ErrToken           = errors.New("Der Link ist ungültig oder abgelaufen. Fordere einen neuen Link an.")
	ErrEmailExists     = errors.New("Für diese E-Mail-Adresse besteht bereits ein Konto.")
	ErrQualification   = errors.New("Wähle einen gültigen Studiengang und Abschluss aus.")
	ErrProgramVersion  = errors.New("Wähle eine gültige Prüfungsordnung für deinen Studiengang und Abschluss aus.")
	ErrCurrentPassword = errors.New("Dein aktuelles Passwort ist falsch.")
	ErrEmailUnchanged  = errors.New("Gib eine andere E-Mail-Adresse als deine aktuelle ein.")
	ErrProfileNotFound = errors.New("public profile not found")
)

type DomainPolicy struct{ Registration, Accounts []string }
type Program struct{ ID, Name string }
type Invitation struct{ Name, Email string }
type Preferences struct{ Name, Email, PendingEmail string }
type PublicProfile struct {
	ID             int64
	PublicID, Name string
}

type Mailer interface {
	SendVerificationEmail(to, name, link string) error
	SendPasswordResetEmail(to, name, link string) error
	SendAccountChangedEmail(to, name, kind string) error
}

type Users struct {
	db      *sql.DB
	queries *database.Queries
	baseURL string
	domains DomainPolicy
}

func NewUsers(db *sql.DB, baseURL string, domains DomainPolicy) *Users {
	domains.Registration = slices.Clone(domains.Registration)
	domains.Accounts = slices.Clone(domains.Accounts)
	return &Users{domains: domains, db: db, queries: database.New(db), baseURL: strings.TrimRight(baseURL, "/")}
}

func (s *Users) Domains() DomainPolicy {
	return DomainPolicy{Registration: slices.Clone(s.domains.Registration), Accounts: slices.Clone(s.domains.Accounts)}
}

type Session struct {
	ID, CSRF, Role       string
	UserID               int64
	Authenticated        bool
	Expires, IdleExpires time.Time
	Remembered           bool
}

func (s Session) CanAdmin() bool  { return s.Authenticated && s.Role == "admin" }
func (s Session) CanReview() bool { return s.Authenticated && isEditorial(s.Role) }
func (s Session) Deadline() time.Time {
	if !s.IdleExpires.IsZero() && s.IdleExpires.Before(s.Expires) {
		return s.IdleExpires
	}
	return s.Expires
}

func token() (string, error) {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

func digest(value string) string { return sha256Hex([]byte(value)) }

func (s *Users) CreateSession(ctx context.Context, userID int64) (*Session, error) {
	return s.CreateLoginSession(ctx, userID, false)
}

func (s *Users) CreateLoginSession(ctx context.Context, userID int64, remember bool) (*Session, error) {
	value, err := token()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	expires := now.Add(8 * time.Hour)
	params := database.CreateSessionParams{ID: digest(value)}
	if userID != 0 {
		role, err := s.queries.GetAccountLoginRole(ctx, userID)
		if err != nil {
			return nil, err
		}
		params.UserID, params.LoginRole = &userID, role
		if remember && role == "user" {
			params.Remembered = 1
			expires = now.Add(14 * 24 * time.Hour)
		} else {
			idle := FormatUTC(now.Add(SessionIdleTimeout))
			params.IdleExpiresAt = &idle
		}
	}
	params.ExpiresAt = FormatUTC(expires)
	if err := s.queries.CreateSession(ctx, params); err != nil {
		return nil, err
	}
	result, err := s.Session(ctx, value)
	if err == nil && result != nil && result.Authenticated {
		audit.Log(ctx, "session.created", "success", result.UserID)
	}
	return result, err
}

func (s *Users) Session(ctx context.Context, value string) (*Session, error) {
	if len(value) != 64 {
		return nil, nil
	}
	row, err := s.queries.GetSession(ctx, digest(value))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now := time.Now()
	expires, parseErr := time.Parse(time.RFC3339, row.ExpiresAt)
	var idleExpiry time.Time
	if row.IdleExpiresAt != nil {
		idleExpiry, _ = time.Parse(time.RFC3339, *row.IdleExpiresAt)
	}
	var userID int64
	if row.UserID != nil {
		userID = *row.UserID
	}
	authenticated := row.UserID != nil
	idleExpired := row.IdleExpiresAt != nil && (idleExpiry.IsZero() || !now.Before(idleExpiry))
	roleChanged := authenticated && ((row.Role == "admin" && row.LoginRole != "admin") || (row.Role == "editor" && !isEditorial(row.LoginRole)))
	if parseErr != nil || !now.Before(expires) || idleExpired || roleChanged || authenticated && (row.Active != 1 || row.Verified != 1 || row.Role == "") {
		if err := s.DeleteSession(ctx, value); err != nil {
			return nil, err
		}
		switch {
		case !now.Before(expires):
			audit.Log(ctx, "session.expired", "expired", userID)
		case idleExpired:
			audit.Log(ctx, "session.expired", "inactive", userID)
		case parseErr != nil:
			audit.Audit(ctx, audit.EventSessionRevoked, audit.OutcomeSuccess, userID, audit.Reason("invalid_expiry"))
		default:
			audit.Audit(ctx, audit.EventSessionRevoked, audit.OutcomeSuccess, userID, audit.Reason("account_access_revoked"))
		}
		return nil, nil
	}
	return &Session{
		ID: value, CSRF: digest("csrf:" + value), UserID: userID, Role: row.Role,
		Authenticated: authenticated, Expires: expires, IdleExpires: idleExpiry, Remembered: row.Remembered == 1,
	}, nil
}

func (s *Users) DeleteSession(ctx context.Context, value string) error {
	return s.queries.DeleteSession(ctx, digest(value))
}

func (s *Users) TouchSession(ctx context.Context, session *Session) error {
	if !session.Authenticated || session.IdleExpires.IsZero() {
		return nil
	}
	now := time.Now().UTC()
	idle := now.Add(SessionIdleTimeout)
	if session.Expires.Before(idle) {
		idle = session.Expires
	}
	idleAt := FormatUTC(idle)
	if err := requireOneRow(s.queries.TouchSession(ctx, database.TouchSessionParams{
		IdleExpiresAt: &idleAt, ID: digest(session.ID), Now: FormatUTC(now),
	})); err != nil {
		return err
	}
	session.IdleExpires = idle
	return nil
}

func (s *Users) Login(ctx context.Context, email, password string) (int64, error) {
	if s.EmailError(email) != "" {
		audit.Audit(ctx, audit.EventAccountLogin, audit.OutcomeFailure, 0, audit.Reason("invalid_email"))
		return 0, ErrCredentials
	}
	user, err := s.queries.GetUserByEmail(ctx, normalizeEmail(email))
	if errors.Is(err, sql.ErrNoRows) {
		VerifyPassword(dummyArgon2Hash, password)
		accountEvent(ctx, audit.EventAccountLogin, audit.OutcomeFailure, 0, email, audit.Reason("account_not_found"))
		return 0, ErrCredentials
	}
	if err != nil {
		return 0, err
	}
	if !VerifyPassword(user.Password, password) {
		accountEvent(ctx, audit.EventAccountLogin, audit.OutcomeFailure, user.ID, email, audit.Reason("incorrect_password"))
		return 0, ErrCredentials
	}
	if user.Active != 1 {
		accountEvent(ctx, audit.EventAccountLogin, audit.OutcomeDenied, user.ID, email, audit.Reason("inactive"))
		return 0, ErrInactive
	}
	if user.Verified != 1 {
		accountEvent(ctx, audit.EventAccountLogin, audit.OutcomeDenied, user.ID, email, audit.Reason("unverified"))
		return 0, ErrUnverified
	}
	accountEvent(ctx, audit.EventAccountLogin, audit.OutcomeSuccess, user.ID, email)
	return user.ID, nil
}

func (s *Users) Directory(ctx context.Context) (*Directory, error) {
	rows, err := s.queries.ListAccountDirectory(ctx)
	if err != nil {
		return nil, err
	}
	records := make([]User, len(rows))
	for i, row := range rows {
		id, err := s.PublicID(ctx, row.ID)
		if err != nil {
			return nil, err
		}
		records[i] = User{
			ID: row.ID, PublicID: id, Name: row.Name, Email: row.Email, Role: row.Role,
			Program: row.Program, Degree: row.Degree, Active: row.Active == 1, Verified: row.Verified == 1, InvitationPending: row.InvitationPending == 1,
		}
	}
	return NewDirectory(records), nil
}

func (s *Users) Programs(ctx context.Context) ([]Program, error) {
	rows, err := s.queries.ListAccountStudyPrograms(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]Program, len(rows))
	for i, row := range rows {
		result[i] = Program{ID: row.PublicID, Name: row.Name}
	}
	return result, nil
}

func (s *Users) ProgramVersions(ctx context.Context) ([]string, error) {
	return s.queries.ListAccountProgramVersions(ctx)
}

func (s *Users) RegistrationQualification(ctx context.Context, programID, degree string) (*int64, error) {
	if programID == "" && degree == "" {
		return nil, nil
	}
	if !publicid.Valid(programID) || degree != "bachelor" && degree != "master" {
		return nil, ErrQualification
	}
	id, err := s.queries.GetAccountQualification(ctx, database.GetAccountQualificationParams{PublicID: programID, Degree: degree})
	return &id, mapNoRows(err, ErrQualification)
}

func (s *Users) checkProgramVersion(ctx context.Context, program *int64, version string) error {
	if version == "" {
		return nil
	}
	if program == nil {
		return ErrProgramVersion
	}
	exists, err := s.queries.HasAccountProgramVersion(ctx, database.HasAccountProgramVersionParams{ProgramID: *program, Name: version})
	if err != nil {
		return err
	}
	if !exists {
		return ErrProgramVersion
	}
	return nil
}

func (s *Users) RegistrationVersion(ctx context.Context, programID, degree, version string) error {
	if version == "" {
		return nil
	}
	program, err := s.RegistrationQualification(ctx, programID, degree)
	if err != nil {
		return err
	}
	return s.checkProgramVersion(ctx, program, version)
}

func (s *Users) Register(ctx context.Context, name, email, password, programID, degree, version string) error {
	if a, b, c := s.RegistrationErrors(name, email, password); a != "" || b != "" || c != "" {
		return errors.New("Prüfe die Angaben im Formular.")
	}
	program, err := s.RegistrationQualification(ctx, programID, degree)
	if err != nil {
		return err
	}
	if err := s.checkProgramVersion(ctx, program, version); err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	normEmail, trimmedName := normalizeEmail(email), strings.TrimSpace(name)
	userID, err := withTxVal(ctx, s.db, func(tx *sql.Tx, q *database.Queries) (int64, error) {
		taken, err := q.AccountEmailInUse(ctx, strings.TrimSpace(email))
		if err != nil {
			return 0, err
		}
		if taken {
			return 0, ErrEmailExists
		}
		user, err := CreateUserTx(ctx, tx, database.CreateUserParams{
			Email: normEmail, Name: trimmedName, Password: hash, Role: "user", Active: 1, ProgramID: program,
		})
		if err != nil {
			return 0, err
		}
		if version != "" {
			programs, _ := json.Marshal([]string{programID})
			degrees, _ := json.Marshal([]string{degree})
			versions, _ := json.Marshal([]string{version})
			if err := q.InsertExamPrefs(ctx, database.InsertExamPrefsParams{
				UserID: user.ID, Programs: string(programs), Degrees: string(degrees), Versions: string(versions),
			}); err != nil {
				return 0, err
			}
		}
		return user.ID, s.queueToken(ctx, tx, user.ID, normEmail, trimmedName, "verify")
	})
	if errors.Is(err, ErrEmailExists) {
		accountEvent(ctx, audit.EventAccountRegister, audit.OutcomeFailure, 0, email, audit.Reason("email_exists"))
		return ErrEmailExists
	}
	if err != nil {
		return err
	}
	accountEvent(ctx, audit.EventAccountRegister, audit.OutcomePending, userID, email, audit.Reason("verification_queued"))
	return nil
}

func (s *Users) queueToken(ctx context.Context, tx *sql.Tx, userID int64, email, name, kind string) error {
	path := urls.ResetPasswordPath
	if kind == "verify" {
		path = urls.ConfirmEmailPath
	}
	return s.queueLink(ctx, tx, userID, email, name, kind, path)
}

func (s *Users) queueLink(ctx context.Context, tx *sql.Tx, userID int64, email, name, kind, path string) error {
	value, err := token()
	if err != nil {
		return err
	}
	duration := time.Hour
	if kind == "verify" {
		duration = 24 * time.Hour
	}
	q := s.queries.WithTx(tx)
	if err := q.UpsertToken(ctx, database.UpsertTokenParams{
		ID: digest(value), UserID: userID, Kind: kind, ExpiresAt: FormatUTC(time.Now().Add(duration)),
	}); err != nil {
		return err
	}
	if err := q.DeleteUserAccountLinkMailByKind(ctx, database.DeleteUserAccountLinkMailByKindParams{UserID: userID, Kind: kind}); err != nil {
		return err
	}
	return q.InsertAccountLinkMail(ctx, database.InsertAccountLinkMailParams{
		UserID: userID, Kind: kind, Recipient: email, Name: name, Link: s.baseURL + path + "?token=" + url.QueryEscape(value),
	})
}

func (s *Users) RequestReset(ctx context.Context, email string) error {
	if s.EmailError(email) != "" {
		audit.Audit(ctx, audit.EventAccountPasswordReset, audit.OutcomeFailure, 0, audit.Reason("invalid_email"))
		return ErrCredentials
	}
	user, err := s.queries.GetUserByEmail(ctx, strings.TrimSpace(email))
	if errors.Is(err, sql.ErrNoRows) {
		accountEvent(ctx, audit.EventAccountPasswordReset, audit.OutcomeFailure, 0, email, audit.Reason("account_not_found"))
		return nil
	}
	if err != nil {
		return err
	}
	if err := withTx(ctx, s.db, func(tx *sql.Tx, _ *database.Queries) error {
		return s.queueToken(ctx, tx, user.ID, strings.ToLower(user.Email), user.Name, "reset")
	}); err != nil {
		return err
	}
	accountEvent(ctx, audit.EventAccountPasswordReset, audit.OutcomePending, user.ID, email, audit.Reason("mail_queued"))
	return nil
}

func hashValidPassword(password string) (string, error) {
	if msg := PasswordError(password); msg != "" {
		return "", errors.New(msg)
	}
	return HashPassword(password)
}

func revokeAndNotify(ctx context.Context, q *database.Queries, userID int64, kind, previousEmail string) error {
	if err := q.DeleteUserTokens(ctx, userID); err != nil {
		return err
	}
	if err := q.DeleteUserAccountLinkMail(ctx, userID); err != nil {
		return err
	}
	return q.InsertAccountChangeMail(ctx, database.InsertAccountChangeMailParams{
		Kind: kind, UserID: userID, PreviousEmail: previousEmail,
	})
}

func (s *Users) ConsumeToken(ctx context.Context, value, kind, password string) error {
	if len(value) != 64 || kind != "verify" && kind != "reset" {
		audit.Audit(ctx, audit.EventAccountVerification, audit.OutcomeFailure, 0, audit.Reason("invalid_link"))
		return ErrToken
	}
	if kind == "verify" {
		if _, err := s.Invitation(ctx, value); err == nil {
			return ErrToken
		} else if !errors.Is(err, ErrToken) {
			return err
		}
	}
	var hash string
	if kind == "reset" {
		valid, err := s.queries.HasResetToken(ctx, database.HasResetTokenParams{ID: digest(value), Now: FormatUTC(time.Now())})
		if err != nil {
			return err
		}
		if !valid {
			audit.Audit(ctx, audit.EventAccountPasswordReset, audit.OutcomeFailure, 0, audit.Reason("invalid_or_expired_link"))
			return ErrToken
		}
		if hash, err = hashValidPassword(password); err != nil {
			return err
		}
	}
	var userID int64
	var replacement string
	var tokenExpired bool
	err := withTx(ctx, s.db, func(_ *sql.Tx, q *database.Queries) error {
		tokenID := digest(value)
		if err := q.LockToken(ctx, tokenID); err != nil {
			return err
		}
		var previous string
		if kind == "verify" {
			change, err := q.GetEmailChange(ctx, tokenID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			replacement, previous = change.Email, change.PreviousEmail
			pending, err := q.HasEmailChange(ctx, tokenID)
			if err != nil {
				return err
			}
			if pending && (replacement == "" || s.EmailError(replacement) != "") {
				return ErrToken
			}
		}
		var err error
		userID, err = q.ConsumeToken(ctx, database.ConsumeTokenParams{ID: tokenID, Kind: kind, Now: FormatUTC(time.Now())})
		if errors.Is(err, sql.ErrNoRows) {
			tokenExpired = true
			return ErrToken
		}
		if err != nil {
			return err
		}
		switch {
		case replacement != "":
			taken, err := q.OtherAccountEmailInUse(ctx, database.OtherAccountEmailInUseParams{Email: replacement, UserID: userID})
			if err != nil {
				return err
			}
			if taken {
				return ErrEmailExists
			}
			if err := q.ApplyAccountEmailChange(ctx, database.ApplyAccountEmailChangeParams{Email: replacement, UserID: userID, PreviousEmail: previous}); err != nil {
				return err
			}
			if err := revokeAndNotify(ctx, q, userID, "email_changed", previous); err != nil {
				return err
			}
		case kind == "verify":
			if _, err := q.VerifyUser(ctx, userID); err != nil {
				return err
			}
		default:
			if _, err := q.UpdateUserPassword(ctx, database.UpdateUserPasswordParams{ID: userID, Password: hash}); err != nil {
				return err
			}
			if err := q.DeleteUserSessions(ctx, &userID); err != nil {
				return err
			}
			if err := revokeAndNotify(ctx, q, userID, "password_changed", ""); err != nil {
				return err
			}
		}
		return q.DeleteUserAccountLinkMailByKind(ctx, database.DeleteUserAccountLinkMailByKindParams{UserID: userID, Kind: kind})
	})
	if tokenExpired {
		event := audit.EventAccountVerification
		if kind == "reset" {
			event = audit.EventAccountPasswordReset
		}
		audit.Audit(ctx, event, audit.OutcomeFailure, 0, audit.Reason("invalid_or_expired_link"))
	}
	if err != nil {
		return err
	}
	switch {
	case replacement != "":
		audit.Audit(ctx, audit.EventAccountUpdated, audit.OutcomeSuccess, userID, slog.String("field", "email"))
	case kind == "verify":
		audit.Audit(ctx, audit.EventAccountVerification, audit.OutcomeSuccess, userID)
	default:
		audit.Audit(ctx, audit.EventAccountPasswordReset, audit.OutcomeSuccess, userID)
		audit.Audit(ctx, audit.EventSessionRevoked, audit.OutcomeSuccess, userID, audit.Reason("password_reset"))
	}
	return nil
}

func (s *Users) DeliverMail(ctx context.Context, mailer Mailer) error {
	if err := s.PurgeExpired(ctx); err != nil {
		return err
	}
	pending, err := s.queries.ListPendingAccountMail(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, m := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch m.Kind {
		case "password_changed", "email_changed":
			err = mailer.SendAccountChangedEmail(m.Recipient, m.Name, m.Kind)
		case "verify":
			err = mailer.SendVerificationEmail(m.Recipient, m.Name, m.Link)
		default:
			err = mailer.SendPasswordResetEmail(m.Recipient, m.Name, m.Link)
		}
		if err != nil {
			audit.Log(ctx, "account.mail", "smtp_failed", m.UserID, slog.Int64("mail_id", m.ID), slog.String("kind", m.Kind))
			failures = append(failures, fmt.Errorf("deliver queued mail: %w", err))
			continue
		}
		if err := s.queries.DeleteAccountMail(ctx, m.ID); err != nil {
			return err
		}
		audit.Log(ctx, "account.mail", "smtp_accepted", m.UserID, slog.Int64("mail_id", m.ID), slog.String("kind", m.Kind))
	}
	return errors.Join(failures...)
}

func (s *Users) PurgeExpired(ctx context.Context) error {
	expired := map[int64]int64{}
	var tokenCount, mailCount int64
	if err := withTx(ctx, s.db, func(_ *sql.Tx, q *database.Queries) error {
		now := FormatUTC(time.Now())
		sessions, err := q.PurgeExpiredSessions(ctx, now)
		if err != nil {
			return err
		}
		for _, uid := range sessions {
			if uid == nil {
				expired[0]++
			} else {
				expired[*uid]++
			}
		}
		tokens, err := q.PurgeExpiredTokens(ctx, now)
		if err != nil {
			return err
		}
		tokenCount, _ = tokens.RowsAffected()
		mail, err := q.PurgeRevokedAccountLinkMail(ctx)
		if err != nil {
			return err
		}
		mailCount, _ = mail.RowsAffected()
		return nil
	}); err != nil {
		return err
	}
	for userID, count := range expired {
		audit.Log(ctx, "session.expired", "purged", userID, slog.Int64("count", count))
	}
	if tokenCount > 0 {
		audit.Log(ctx, "account.tokens_expired", "purged", 0, slog.Int64("count", tokenCount))
	}
	if mailCount > 0 {
		audit.Log(ctx, "account.mail", "expired_or_revoked", 0, slog.Int64("count", mailCount))
	}
	return nil
}

func (s *Users) RegistrationErrors(name, email, password string) (string, string, string) {
	return NameError(name), validateEmail(email, s.domains.Registration), PasswordError(password)
}

func NameError(name string) string {
	switch n := utf8.RuneCountInString(strings.TrimSpace(name)); {
	case n == 0:
		return "Bitte gib einen Namen an."
	case n < 2 || n > 64:
		return "Der Name muss zwischen 2 und 64 Zeichen lang sein."
	default:
		return ""
	}
}

func PasswordError(password string) string {
	switch n := utf8.RuneCountInString(password); {
	case n == 0:
		return "Bitte lege ein Passwort fest."
	case n < 8:
		return "Das Passwort muss mindestens 8 Zeichen lang sein."
	default:
		return ""
	}
}

func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=2$%s$%s", b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

func VerifyPassword(hash, password string) bool {
	if strings.HasPrefix(hash, "$2") {
		return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" || parts[3] != "m=65536,t=3,p=2" {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	key, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(salt) != 16 || len(key) != 32 {
		return false
	}
	return subtle.ConstantTimeCompare(argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32), key) == 1
}

func (s *Users) Invite(ctx context.Context, tx *sql.Tx, name, email string) (database.User, error) {
	return s.InviteAccess(ctx, tx, name, email, "editor")
}

func (s *Users) InviteAccess(ctx context.Context, tx *sql.Tx, name, email, role string) (database.User, error) {
	email = normalizeEmail(email)
	if !isEditorial(role) || s.EmailError(email) != "" {
		return database.User{}, ErrCredentials
	}
	q := database.New(tx)
	user, err := q.GetUserByEmail(ctx, email)
	if errors.Is(err, sql.ErrNoRows) {
		existing, lookupErr := q.AccountEmailInUse(ctx, email)
		if lookupErr != nil {
			return database.User{}, lookupErr
		}
		if existing {
			return database.User{}, ErrEmailExists
		}
		user, err = CreateUserTx(ctx, tx, database.CreateUserParams{Email: email, Name: strings.TrimSpace(name), Password: "!", Role: role, Active: 1})
	} else if err == nil && (user.Role == "user" || role == "admin" && user.Role == "editor") {
		user, err = q.SetUserRole(ctx, database.SetUserRoleParams{ID: user.ID, Role: role})
		if err == nil {
			err = q.DeleteUserSessions(ctx, &user.ID)
		}
	}
	if err != nil {
		return database.User{}, err
	}
	if _, err := ensureIntID(ctx, tx, "users", user.ID); err != nil {
		return database.User{}, err
	}
	if user.Verified != 1 {
		if err := q.SetAccountInvitationPending(ctx, database.SetAccountInvitationPendingParams{UserID: user.ID, Pending: 1}); err != nil {
			return database.User{}, err
		}
		if err := s.queueLink(ctx, tx, user.ID, email, name, "verify", urls.AcceptInvitationPath); err != nil {
			return database.User{}, err
		}
	}
	return user, nil
}

func (s *Users) Invitation(ctx context.Context, value string) (Invitation, error) {
	if len(value) != 64 {
		return Invitation{}, ErrToken
	}
	row, err := s.queries.GetAccountInvitation(ctx, database.GetAccountInvitationParams{ID: digest(value), Now: FormatUTC(time.Now())})
	return Invitation{Name: row.Name, Email: strings.ToLower(row.Email)}, mapNoRows(err, ErrToken)
}

func (s *Users) AcceptInvitation(ctx context.Context, value, password string) error {
	if _, err := s.Invitation(ctx, value); err != nil {
		return err
	}
	hash, err := hashValidPassword(password)
	if err != nil {
		return err
	}
	userID, err := withTxVal(ctx, s.db, func(_ *sql.Tx, q *database.Queries) (int64, error) {
		id, err := q.ConsumeAccountInvitation(ctx, database.ConsumeAccountInvitationParams{ID: digest(value), Now: FormatUTC(time.Now())})
		if err != nil {
			return 0, mapNoRows(err, ErrToken)
		}
		if _, err := q.UpdateUserPassword(ctx, database.UpdateUserPasswordParams{ID: id, Password: hash}); err != nil {
			return 0, err
		}
		if _, err := q.VerifyUser(ctx, id); err != nil {
			return 0, err
		}
		if err := q.SetAccountInvitationPending(ctx, database.SetAccountInvitationPendingParams{UserID: id, Pending: 0}); err != nil {
			return 0, err
		}
		if err := q.DeleteUserSessions(ctx, &id); err != nil {
			return 0, err
		}
		return id, q.DeleteUserAccountLinkMailByKind(ctx, database.DeleteUserAccountLinkMailByKindParams{UserID: id, Kind: "verify"})
	})
	if err != nil {
		return err
	}
	audit.Audit(ctx, audit.EventAccountInvitationAccepted, audit.OutcomeSuccess, userID)
	audit.Audit(ctx, audit.EventSessionRevoked, audit.OutcomeSuccess, userID, audit.Reason("invitation_accepted"))
	return nil
}

func (s *Users) ResendConfirmation(ctx context.Context, userID int64) (bool, error) {
	var email string
	sent, err := withTxVal(ctx, s.db, func(tx *sql.Tx, q *database.Queries) (bool, error) {
		user, err := q.GetUser(ctx, userID)
		if err != nil || user.Verified == 1 {
			return false, err
		}
		email = user.Email
		path := urls.ConfirmEmailPath
		if user.InvitationPending == 1 {
			path = urls.AcceptInvitationPath
		}
		return true, s.queueLink(ctx, tx, user.ID, user.Email, user.Name, "verify", path)
	})
	if err == nil && sent {
		accountEvent(ctx, audit.EventAccountVerification, audit.OutcomePending, userID, email, audit.Reason("mail_queued"))
	}
	return sent, err
}

func (s *Users) Preferences(ctx context.Context, userID int64) (Preferences, error) {
	p, err := s.queries.GetAccountPreferences(ctx, database.GetAccountPreferencesParams{UserID: userID, Now: FormatUTC(time.Now())})
	return Preferences{Name: p.Name, Email: p.Email, PendingEmail: p.PendingEmail}, err
}

func (s *Users) ChangeName(ctx context.Context, userID int64, name string) error {
	name = strings.TrimSpace(name)
	if msg := NameError(name); msg != "" {
		return errors.New(msg)
	}
	if err := requireOneRow(s.queries.UpdateAccountName(ctx, database.UpdateAccountNameParams{UserID: userID, Name: name})); err != nil {
		return err
	}
	audit.Audit(ctx, audit.EventAccountUpdated, audit.OutcomeSuccess, userID, slog.String("field", "name"))
	return nil
}

func (s *Users) preferenceCredential(ctx context.Context, userID int64, password string) (string, error) {
	hash, err := s.queries.GetAccountPreferenceCredential(ctx, userID)
	if err != nil {
		return "", err
	}
	if !VerifyPassword(hash, password) {
		audit.Audit(ctx, audit.EventAccountUpdated, audit.OutcomeFailure, userID, audit.Reason("incorrect_password"))
		return "", ErrCurrentPassword
	}
	return hash, nil
}

func (s *Users) RequestEmailChange(ctx context.Context, userID int64, email, password string) error {
	email = normalizeEmail(email)
	if msg := s.EmailError(email); msg != "" {
		return errors.New(msg)
	}
	hash, err := s.preferenceCredential(ctx, userID, password)
	if err != nil {
		return err
	}
	if err := withTx(ctx, s.db, func(tx *sql.Tx, q *database.Queries) error {
		identity, err := q.GetAccountIdentityWithCredential(ctx, database.GetAccountIdentityWithCredentialParams{UserID: userID, Password: hash})
		if err != nil {
			return mapNoRows(err, ErrCurrentPassword)
		}
		if strings.EqualFold(identity.Email, email) {
			return ErrEmailUnchanged
		}
		taken, err := q.AccountEmailInUse(ctx, email)
		if err != nil {
			return err
		}
		if taken {
			return ErrEmailExists
		}
		if err := q.DeleteEmailChange(ctx, userID); err != nil {
			return err
		}
		if err := s.queueToken(ctx, tx, userID, email, identity.Name, "verify"); err != nil {
			return err
		}
		return q.InsertEmailChange(ctx, database.InsertEmailChangeParams{Email: email, PreviousEmail: identity.Email, UserID: userID})
	}); err != nil {
		return err
	}
	audit.Audit(ctx, audit.EventAccountUpdated, audit.OutcomePending, userID, slog.String("field", "email"), audit.Reason("mail_queued"))
	return nil
}

func (s *Users) ChangePassword(ctx context.Context, userID int64, sessionID, current, password string) error {
	hash, err := hashValidPassword(password)
	if err != nil {
		return err
	}
	previous, err := s.preferenceCredential(ctx, userID, current)
	if err != nil {
		return err
	}
	if err := withTx(ctx, s.db, func(_ *sql.Tx, q *database.Queries) error {
		if err := requireOneRow(q.UpdateAccountPasswordWithCredential(ctx, database.UpdateAccountPasswordWithCredentialParams{
			Password: hash, UserID: userID, PreviousPassword: previous,
		})); err != nil {
			return mapNoRows(err, ErrCurrentPassword)
		}
		if err := q.DeleteOtherUserSessions(ctx, database.DeleteOtherUserSessionsParams{UserID: &userID, SessionID: digest(sessionID)}); err != nil {
			return err
		}
		return revokeAndNotify(ctx, q, userID, "password_changed", "")
	}); err != nil {
		return err
	}
	audit.Audit(ctx, audit.EventAccountUpdated, audit.OutcomeSuccess, userID, slog.String("field", "password"))
	audit.Audit(ctx, audit.EventSessionRevoked, audit.OutcomeSuccess, userID, audit.Reason("password_changed"))
	return nil
}

type User struct {
	ID                                           int64
	Name, Email, Role, PublicID, Program, Degree string
	Active, Verified, InvitationPending          bool
}

type Directory struct{ users []User }

func NewDirectory(records []User) *Directory {
	records = slices.Clone(records)
	for i := range records {
		records[i].Email = strings.ToLower(records[i].Email)
	}
	return &Directory{users: records}
}

func (d *Directory) Get(id string) (User, bool) {
	if !publicid.Valid(id) {
		return User{}, false
	}
	if i := slices.IndexFunc(d.users, func(u User) bool { return u.PublicID == id }); i >= 0 {
		return d.users[i], true
	}
	return User{}, false
}

type UserPage struct {
	Users                []User
	Number, Pages, Total int
}

type DirectoryFilter struct {
	Query, Status string
	Roles         []string
}

func (d *Directory) Filter(filter DirectoryFilter, number int) (UserPage, bool) {
	query := normalizeEmail(filter.Query)
	var records []User
	for _, u := range d.users {
		if query != "" && !strings.Contains(strings.ToLower(u.Name+" "+u.Email), query) {
			continue
		}
		if len(filter.Roles) > 0 && !slices.Contains(filter.Roles, u.Role) {
			continue
		}
		switch filter.Status {
		case "verified":
			if !u.Verified {
				continue
			}
		case "unverified":
			if u.Verified {
				continue
			}
		case "active":
			if !u.Active {
				continue
			}
		case "inactive":
			if u.Active {
				continue
			}
		}
		records = append(records, u)
	}
	slice, pages, ok := paginateSlice(records, number, UsersPerPage)
	return UserPage{Users: slice, Number: number, Pages: pages, Total: len(records)}, ok
}

func (s *Users) PublicProfile(ctx context.Context, value string) (PublicProfile, error) {
	id, err := s.ResolvePublicID(ctx, value)
	if err != nil {
		return PublicProfile{}, mapNoRows(err, ErrProfileNotFound)
	}
	row, err := s.queries.GetAccountPublicProfile(ctx, id)
	return PublicProfile{ID: row.ID, PublicID: value, Name: row.Name}, mapNoRows(err, ErrProfileNotFound)
}

func (s *Users) PublicID(ctx context.Context, internal int64) (string, error) {
	return ensureIntID(ctx, s.db, "users", internal)
}

func (s *Users) ResolvePublicID(ctx context.Context, value string) (int64, error) {
	id, err := resolveIntID(ctx, s.db, "users", value)
	if errors.Is(err, ErrNotFound) {
		return 0, sql.ErrNoRows
	}
	return id, err
}

func (s *Users) EmailError(email string) string { return validateEmail(email, s.domains.Accounts) }

func validateEmail(email string, domains []string) string {
	if email == "" {
		return "Gib deine E-Mail-Adresse ein."
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Name != "" || (addr.Address != email && addr.String() != "<"+email+">") {
		return "Gib eine vollständige E-Mail-Adresse ein."
	}
	domain := email[strings.LastIndex(email, "@")+1:]
	if slices.ContainsFunc(domains, func(d string) bool { return strings.EqualFold(domain, d) }) {
		return ""
	}
	if len(domains) == 0 {
		return "Die Anmeldung mit dieser E-Mail-Domain ist nicht freigeschaltet."
	}
	labels := make([]string, len(domains))
	for i, d := range domains {
		labels[i] = "@" + d
	}
	return "Verwende eine E-Mail-Adresse mit " + strings.Join(labels, " oder ") + "."
}

func CreateUserTx(ctx context.Context, tx *sql.Tx, params database.CreateUserParams) (database.User, error) {
	userID, err := publicid.NextInteger(ctx, tx, "users")
	if err != nil {
		return database.User{}, err
	}
	params.ID = userID
	params.Email = normalizeEmail(params.Email)
	user, err := database.New(tx).CreateUser(ctx, params)
	if err != nil {
		return database.User{}, err
	}
	_, err = ensureIntID(ctx, tx, "users", userID)
	return user, err
}

func accountEvent(ctx context.Context, event audit.Event, outcome audit.Outcome, userID int64, email string, details ...slog.Attr) {
	_, domain, _ := strings.Cut(normalizeEmail(email), "@")
	domain = strings.NewReplacer("\r", "", "\n", "").Replace(domain)
	attrs := append([]slog.Attr{slog.String("email_domain", domain)}, details...)
	audit.Audit(ctx, event, outcome, userID, attrs...)
}
