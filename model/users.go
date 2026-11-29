package model

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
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
	"strconv"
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

var (
	ErrCredentials = errors.New("E-Mail-Adresse oder Passwort ist falsch.")
	ErrInactive    = errors.New("Dein Konto ist deaktiviert.")
	ErrUnverified  = errors.New("Bestätige zuerst deine E-Mail-Adresse.")
	ErrToken       = errors.New("Der Link ist ungültig oder abgelaufen. Fordere einen neuen Link an.")
	ErrEmailExists = errors.New("Für diese E-Mail-Adresse besteht bereits ein Konto.")
)

type Users struct {
	db      *sql.DB
	queries *database.Queries
	baseURL string
	domains DomainPolicy
}

func NewUsers(db *sql.DB, baseURL string, domains DomainPolicy) *Users {
	domains.Registration = append([]string{}, domains.Registration...)
	domains.Accounts = append([]string{}, domains.Accounts...)
	return &Users{domains: domains, db: db, queries: database.New(db), baseURL: strings.TrimRight(baseURL, "/")}
}

type Session struct {
	ID, CSRF      string
	UserID        int64
	Role          string
	Authenticated bool
	Expires       time.Time
	IdleExpires   time.Time
	Remembered    bool
}

func (s Session) CanAdmin() bool { return s.Authenticated && s.Role == "admin" }

func (s Session) CanReview() bool {
	return s.Authenticated && (s.Role == "admin" || s.Role == "editor")
}

func token() (string, error) {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (s *Users) CreateSession(ctx context.Context, userID int64) (*Session, error) {
	return s.CreateLoginSession(ctx, userID, false)
}

func (s *Users) CreateLoginSession(ctx context.Context, userID int64, remember bool) (*Session, error) {
	value, err := token()
	if err != nil {
		return nil, err
	}
	expires := time.Now().UTC().Add(8 * time.Hour)
	params := database.CreateWebSessionParams{ID: digest(value)}
	if userID != 0 {
		role, err := s.queries.GetAccountLoginRole(ctx, userID)
		if err != nil {
			return nil, err
		}
		params.UserID = &userID
		params.LoginRole = role
		if remember && role == "user" {
			params.Remembered = 1
			expires = time.Now().UTC().Add(14 * 24 * time.Hour)
		} else {
			idle := FormatUTC(time.Now().UTC().Add(SessionIdleTimeout))
			params.IdleExpiresAt = &idle
		}
	}
	params.ExpiresAt = FormatUTC(expires)
	if err := s.queries.CreateWebSession(ctx, params); err != nil {
		return nil, err
	}
	result, err := s.Session(ctx, value)
	if err == nil && result != nil && result.Authenticated {
		audit.Audit(ctx, "session.created", "success", result.UserID)
	}
	return result, err
}

func (s *Users) Session(ctx context.Context, value string) (*Session, error) {
	if len(value) != 64 {
		return nil, nil
	}
	row, err := s.queries.GetWebSession(ctx, digest(value))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	expires, err := time.Parse(time.RFC3339, row.ExpiresAt)
	var idleExpiry time.Time
	if row.IdleExpiresAt != nil {
		idleExpiry, _ = time.Parse(time.RFC3339, *row.IdleExpiresAt)
	}
	var userID int64
	if row.UserID != nil {
		userID = *row.UserID
	}
	authenticated := row.UserID != nil
	idleExpired := row.IdleExpiresAt != nil && (idleExpiry.IsZero() || !time.Now().Before(idleExpiry))
	role, loginRole := row.Role, row.LoginRole
	roleChanged := authenticated && ((role == "admin" && loginRole != "admin") || (role == "editor" && loginRole != "admin" && loginRole != "editor"))
	if err != nil || !time.Now().Before(expires) || idleExpired || roleChanged || authenticated && (row.Active != 1 || row.Verified != 1 || role == "") {
		if err := s.DeleteSession(ctx, value); err != nil {
			return nil, err
		}
		event, reason := "session.revoked", "account_access_revoked"
		if err != nil {
			reason = "invalid_expiry"
		} else if !time.Now().Before(expires) {
			event, reason = "session.expired", "expired"
		} else if idleExpired {
			event, reason = "session.expired", "inactive"
		}
		audit.Audit(ctx, event, reason, userID)
		return nil, nil
	}
	return &Session{ID: value, CSRF: digest("csrf:" + value), UserID: userID, Role: role, Authenticated: authenticated, Expires: expires, IdleExpires: idleExpiry, Remembered: row.Remembered == 1}, nil
}

func (s *Users) DeleteSession(ctx context.Context, value string) error {
	return s.queries.DeleteWebSession(ctx, digest(value))
}

func (s *Users) Login(ctx context.Context, email, password string) (int64, error) {
	if s.EmailError(email) != "" {
		audit.Audit(ctx, "account.login", "invalid_email", 0)
		return 0, ErrCredentials
	}
	user, err := s.queries.GetUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if errors.Is(err, sql.ErrNoRows) {
		VerifyPassword("$argon2id$v=19$m=65536,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", password)
		accountEvent(ctx, "account.login", "account_not_found", 0, email)
		return 0, ErrCredentials
	}
	if err != nil {
		return 0, err
	}
	if !VerifyPassword(user.Password, password) {
		accountEvent(ctx, "account.login", "incorrect_password", user.ID, email)
		return 0, ErrCredentials
	}
	if user.Active != 1 {
		accountEvent(ctx, "account.login", "inactive", user.ID, email)
		return 0, ErrInactive
	}
	if user.Verified != 1 {
		accountEvent(ctx, "account.login", "unverified", user.ID, email)
		return 0, ErrUnverified
	}
	accountEvent(ctx, "account.login", "success", user.ID, email)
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
		records[i] = User{ID: row.ID, PublicID: id, Name: row.Name, Email: row.Email, Role: row.Role,
			Program: row.Program, Degree: row.Degree, Active: row.Active == 1, Verified: row.Verified == 1, InvitationPending: row.InvitationPending == 1}
	}
	return NewDirectory(records), nil
}

func (s *Users) Programs(ctx context.Context) ([]Program, error) {
	rows, err := s.queries.ListAccountStudyPrograms(ctx)
	if err != nil {
		return nil, err
	}
	var result []Program
	for _, row := range rows {
		result = append(result, Program{ID: row.PublicID, Name: row.Name})
	}
	return result, nil
}

func (s *Users) RegistrationQualification(ctx context.Context, programID, degree string) (*int64, error) {
	if programID == "" && degree == "" {
		return nil, nil
	}
	if !publicid.Valid(programID) || degree != "bachelor" && degree != "master" {
		return nil, ErrQualification
	}
	id, err := s.queries.GetAccountQualification(ctx, database.GetAccountQualificationParams{PublicID: programID, Degree: degree})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrQualification
	}
	return &id, err
}

var ErrQualification = errors.New("Wähle einen gültigen Studiengang und Abschluss aus.")

var ErrProgramVersion = errors.New("Wähle eine gültige Prüfungsordnung für deinen Studiengang und Abschluss aus.")

func (s *Users) ProgramVersions(ctx context.Context) ([]string, error) {
	return s.queries.ListAccountProgramVersions(ctx)
}

func (s *Users) RegistrationVersion(ctx context.Context, programID, degree, version string) error {
	if version == "" {
		return nil
	}
	program, err := s.RegistrationQualification(ctx, programID, degree)
	if err != nil {
		return err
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

func (s *Users) Register(ctx context.Context, name, email, password, programID, degree, version string) error {
	a, b, c := s.RegistrationErrors(name, email, password)
	if a != "" || b != "" || c != "" {
		return errors.New("Prüfe die Angaben im Formular.")
	}
	program, err := s.RegistrationQualification(ctx, programID, degree)
	if err != nil {
		return err
	}
	if err := s.RegistrationVersion(ctx, programID, degree, version); err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.queries.WithTx(tx)
	taken, err := q.AccountEmailInUse(ctx, strings.TrimSpace(email))
	if err != nil {
		return err
	}
	if taken {
		if err := tx.Rollback(); err != nil {
			return err
		}
		accountEvent(ctx, "account.register", "email_exists", 0, email)
		return ErrEmailExists
	}
	user, err := CreateUserTx(ctx, tx, database.CreateUserParams{Email: strings.ToLower(strings.TrimSpace(email)), Name: strings.TrimSpace(name), Password: hash, Role: "user", Active: 1, ProgramID: program})
	if err != nil {
		return err
	}
	if version != "" {
		programs, _ := json.Marshal([]string{programID})
		degrees, _ := json.Marshal([]string{degree})
		versions, _ := json.Marshal([]string{version})
		if err := q.InsertAccountArchivePreferences(ctx, database.InsertAccountArchivePreferencesParams{UserID: user.ID, Programs: string(programs), Degrees: string(degrees), Versions: string(versions)}); err != nil {
			return err
		}
	}
	if err := s.queueToken(ctx, tx, user.ID, strings.ToLower(strings.TrimSpace(email)), strings.TrimSpace(name), "verify"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	accountEvent(ctx, "account.register", "verification_queued", user.ID, email)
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
	if err := q.UpsertAccountToken(ctx, database.UpsertAccountTokenParams{ID: digest(value), UserID: userID, Kind: kind, ExpiresAt: FormatUTC(time.Now().Add(duration))}); err != nil {
		return err
	}
	if err := q.DeleteUserAccountLinkMailByKind(ctx, database.DeleteUserAccountLinkMailByKindParams{UserID: userID, Kind: kind}); err != nil {
		return err
	}
	return q.InsertAccountLinkMail(ctx, database.InsertAccountLinkMailParams{UserID: userID, Kind: kind, Recipient: email, Name: name, Link: s.baseURL + path + "?token=" + url.QueryEscape(value)})
}

func (s *Users) RequestReset(ctx context.Context, email string) error {
	if s.EmailError(email) != "" {
		audit.Audit(ctx, "account.password_reset_requested", "invalid_email", 0)
		return ErrCredentials
	}
	user, err := s.queries.GetUserByEmail(ctx, strings.TrimSpace(email))
	if errors.Is(err, sql.ErrNoRows) {
		accountEvent(ctx, "account.password_reset_requested", "account_not_found", 0, email)
		return nil
	}
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.queueToken(ctx, tx, user.ID, strings.ToLower(user.Email), user.Name, "reset"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	accountEvent(ctx, "account.password_reset_requested", "mail_queued", user.ID, email)
	return nil
}

func (s *Users) ConsumeToken(ctx context.Context, value, kind, password string) error {
	if len(value) != 64 || kind != "verify" && kind != "reset" {
		audit.Audit(ctx, "account.token", "invalid_link", 0)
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
		valid, err := s.queries.HasAccountResetToken(ctx, database.HasAccountResetTokenParams{ID: digest(value), Now: FormatUTC(time.Now())})
		if err != nil {
			return err
		}
		if !valid {
			audit.Audit(ctx, "account.password_reset", "invalid_or_expired_link", 0)
			return ErrToken
		}
		message := PasswordError(password)
		if message != "" {
			return errors.New(message)
		}
		hash, err = HashPassword(password)
		if err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.queries.WithTx(tx)
	tokenID := digest(value)
	var replacement, previous string
	if err := q.LockAccountTokenForWrite(ctx, tokenID); err != nil {
		return err
	}
	if kind == "verify" {
		change, err := q.GetPendingAccountEmailChange(ctx, tokenID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		replacement, previous = change.Email, change.PreviousEmail
		pending, err := q.HasPendingAccountEmailChange(ctx, tokenID)
		if err != nil {
			return err
		}
		if pending && (replacement == "" || s.EmailError(replacement) != "") {
			return ErrToken
		}
	}
	userID, err := q.ConsumeAccountToken(ctx, database.ConsumeAccountTokenParams{ID: tokenID, Kind: kind, Now: FormatUTC(time.Now())})
	if errors.Is(err, sql.ErrNoRows) {
		if err := tx.Rollback(); err != nil {
			return err
		}
		audit.Audit(ctx, "account.token", "invalid_or_expired_link", 0)
		return ErrToken
	}
	if err != nil {
		return err
	}
	if replacement != "" {
		taken, lookupErr := q.OtherAccountEmailInUse(ctx, database.OtherAccountEmailInUseParams{Email: replacement, UserID: userID})
		if lookupErr != nil {
			return lookupErr
		}
		if taken {
			return ErrEmailExists
		}
		err = q.ApplyAccountEmailChange(ctx, database.ApplyAccountEmailChangeParams{Email: replacement, UserID: userID, PreviousEmail: previous})
		if err == nil {
			err = revokeAccountLinks(ctx, q, userID)
		}
		if err == nil {
			err = queueAccountChange(ctx, q, userID, "email_changed", previous)
		}
	} else if kind == "verify" {
		_, err = q.VerifyUser(ctx, userID)
	} else {
		_, err = q.UpdateUserPassword(ctx, database.UpdateUserPasswordParams{ID: userID, Password: hash})
		if err == nil {
			err = q.DeleteUserWebSessions(ctx, &userID)
		}
		if err == nil {
			err = q.DeleteUserSessions(ctx, userID)
		}
		if err == nil {
			err = revokeAccountLinks(ctx, q, userID)
		}
		if err == nil {
			err = queueAccountChange(ctx, q, userID, "password_changed", "")
		}
	}
	if err != nil {
		return err
	}
	if err := q.DeleteUserAccountLinkMailByKind(ctx, database.DeleteUserAccountLinkMailByKindParams{UserID: userID, Kind: kind}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if replacement != "" {
		audit.Audit(ctx, "account.email_changed", "success", userID)
	} else if kind == "verify" {
		audit.Audit(ctx, "account.email_confirmed", "success", userID)
	} else {
		audit.Audit(ctx, "account.password_reset", "success", userID)
		audit.Audit(ctx, "session.revoked", "password_reset", userID)
	}
	return nil
}

type Mailer interface {
	SendVerificationEmail(to, name, link string) error
	SendPasswordResetEmail(to, name, link string) error
	SendAccountChangedEmail(to, name, kind string) error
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
		change := m.Kind == "password_changed" || m.Kind == "email_changed"
		if change {
			err = mailer.SendAccountChangedEmail(m.Recipient, m.Name, m.Kind)
		} else if m.Kind == "verify" {
			err = mailer.SendVerificationEmail(m.Recipient, m.Name, m.Link)
		} else {
			err = mailer.SendPasswordResetEmail(m.Recipient, m.Name, m.Link)
		}
		if err != nil {
			audit.Audit(ctx, "account.mail", "smtp_failed", m.UserID, slog.Int64("mail_id", m.ID), slog.String("kind", m.Kind))
			failures = append(failures, fmt.Errorf("deliver queued mail: %w", err))
			continue
		}
		if change {
			err = s.queries.DeleteAccountChangeMail(ctx, m.ID)
		} else {
			err = s.queries.DeleteAccountLinkMail(ctx, m.ID)
		}
		if err != nil {
			return err
		}
		audit.Audit(ctx, "account.mail", "smtp_accepted", m.UserID, slog.Int64("mail_id", m.ID), slog.String("kind", m.Kind))
	}
	return errors.Join(failures...)
}

func (s *Users) PurgeExpired(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := FormatUTC(time.Now())
	q := s.queries.WithTx(tx)
	sessions, err := q.PurgeExpiredWebSessions(ctx, now)
	if err != nil {
		return err
	}
	expired := map[int64]int64{}
	for _, userID := range sessions {
		if userID == nil {
			expired[0]++
		} else {
			expired[*userID]++
		}
	}
	tokens, err := q.PurgeExpiredAccountTokens(ctx, now)
	if err != nil {
		return err
	}
	mail, err := q.PurgeRevokedAccountLinkMail(ctx)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for userID, count := range expired {
		audit.Audit(ctx, "session.expired", "purged", userID, slog.Int64("count", count))
	}
	if count, err := tokens.RowsAffected(); err == nil && count > 0 {
		audit.Audit(ctx, "account.tokens_expired", "purged", 0, slog.Int64("count", count))
	}
	if count, err := mail.RowsAffected(); err == nil && count > 0 {
		audit.Audit(ctx, "account.mail", "expired_or_revoked", 0, slog.Int64("count", count))
	}
	return nil
}

const SessionIdleTimeout = 30 * time.Minute

func (s Session) Deadline() time.Time {
	if !s.IdleExpires.IsZero() && s.IdleExpires.Before(s.Expires) {
		return s.IdleExpires
	}
	return s.Expires
}

func (s *Users) TouchSession(ctx context.Context, session *Session) error {
	if !session.Authenticated || session.IdleExpires.IsZero() {
		return nil
	}
	now := time.Now().UTC()
	idle := minTime(now.Add(SessionIdleTimeout), session.Expires)
	idleAt := FormatUTC(idle)
	n, err := s.queries.TouchWebSession(ctx, database.TouchWebSessionParams{IdleExpiresAt: &idleAt, ID: digest(session.ID), Now: FormatUTC(now)})
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	session.IdleExpires = idle
	return nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (s *Users) RegistrationErrors(name, email, password string) (nameError, emailError, passwordError string) {
	nameError = NameError(name)
	emailError = validateEmail(email, s.domains.Registration)
	passwordError = PasswordError(password)
	return
}

func NameError(name string) string {
	switch length := utf8.RuneCountInString(strings.TrimSpace(name)); {
	case length == 0:
		return "Bitte gib einen Namen an."
	case length < 2 || length > 64:
		return "Der Name muss zwischen 2 und 64 Zeichen lang sein."
	}
	return ""
}

func PasswordError(password string) string {
	switch length := utf8.RuneCountInString(password); {
	case length == 0:
		return "Bitte lege ein Passwort fest."
	case length < 8:
		return "Das Passwort muss mindestens 8 Zeichen lang sein."
	}
	return ""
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
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != 16 {
		return false
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) != 32 {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
	return subtle.ConstantTimeCompare(actual, key) == 1
}

func (s *Users) Invite(ctx context.Context, tx *sql.Tx, name, email string) (database.User, error) {
	return s.InviteAccess(ctx, tx, name, email, "editor")
}

func (s *Users) InviteAccess(ctx context.Context, tx *sql.Tx, name, email, role string) (database.User, error) {
	if role != "editor" && role != "admin" {
		return database.User{}, ErrCredentials
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if s.EmailError(email) != "" {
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
			err = q.DeleteUserWebSessions(ctx, &user.ID)
		}
		if err == nil {
			err = q.DeleteUserSessions(ctx, user.ID)
		}
	}
	if err != nil {
		return database.User{}, err
	}
	if _, err := publicid.Ensure(ctx, tx, "users", strconv.FormatInt(user.ID, 10)); err != nil {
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

type Invitation struct{ Name, Email string }

func (s *Users) Invitation(ctx context.Context, value string) (Invitation, error) {
	if len(value) != 64 {
		return Invitation{}, ErrToken
	}
	row, err := s.queries.GetAccountInvitation(ctx, database.GetAccountInvitationParams{ID: digest(value), Now: FormatUTC(time.Now())})
	if errors.Is(err, sql.ErrNoRows) {
		return Invitation{}, ErrToken
	}
	return Invitation{Name: row.Name, Email: strings.ToLower(row.Email)}, err
}

func (s *Users) AcceptInvitation(ctx context.Context, value, password string) error {
	if _, err := s.Invitation(ctx, value); err != nil {
		return err
	}
	message := PasswordError(password)
	if message != "" {
		return errors.New(message)
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.queries.WithTx(tx)
	userID, err := q.ConsumeAccountInvitation(ctx, database.ConsumeAccountInvitationParams{ID: digest(value), Now: FormatUTC(time.Now())})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrToken
	}
	if err != nil {
		return err
	}
	if _, err := q.UpdateUserPassword(ctx, database.UpdateUserPasswordParams{ID: userID, Password: hash}); err != nil {
		return err
	}
	if _, err := q.VerifyUser(ctx, userID); err != nil {
		return err
	}
	if err := q.SetAccountInvitationPending(ctx, database.SetAccountInvitationPendingParams{UserID: userID, Pending: 0}); err != nil {
		return err
	}
	if err := q.DeleteUserWebSessions(ctx, &userID); err != nil {
		return err
	}
	if err := q.DeleteUserSessions(ctx, userID); err != nil {
		return err
	}
	if err := q.DeleteUserAccountLinkMailByKind(ctx, database.DeleteUserAccountLinkMailByKindParams{UserID: userID, Kind: "verify"}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	audit.Audit(ctx, "account.invitation_accepted", "success", userID)
	audit.Audit(ctx, "session.revoked", "invitation_accepted", userID)
	return nil
}

func (s *Users) ResendConfirmation(ctx context.Context, userID int64) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	user, err := database.New(tx).GetUser(ctx, userID)
	if err != nil {
		return false, err
	}
	if user.Verified == 1 {
		return false, nil
	}
	path := urls.ConfirmEmailPath
	if user.InvitationPending == 1 {
		path = urls.AcceptInvitationPath
	}
	if err := s.queueLink(ctx, tx, user.ID, user.Email, user.Name, "verify", path); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	accountEvent(ctx, "account.confirmation_resent", "mail_queued", user.ID, user.Email)
	return true, nil
}

type Preferences struct {
	Name, Email, PendingEmail string
}

var ErrCurrentPassword = errors.New("Dein aktuelles Passwort ist falsch.")
var ErrEmailUnchanged = errors.New("Gib eine andere E-Mail-Adresse als deine aktuelle ein.")

func (s *Users) Preferences(ctx context.Context, userID int64) (Preferences, error) {
	p, err := s.queries.GetAccountPreferences(ctx, database.GetAccountPreferencesParams{UserID: userID, Now: FormatUTC(time.Now())})
	return Preferences{Name: p.Name, Email: p.Email, PendingEmail: p.PendingEmail}, err
}

func (s *Users) ChangeName(ctx context.Context, userID int64, name string) error {
	name = strings.TrimSpace(name)
	if message := NameError(name); message != "" {
		return errors.New(message)
	}
	n, err := s.queries.UpdateAccountName(ctx, database.UpdateAccountNameParams{UserID: userID, Name: name})
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	audit.Audit(ctx, "account.name_changed", "success", userID)
	return nil
}

func (s *Users) preferenceCredential(ctx context.Context, userID int64, password string) (string, error) {
	hash, err := s.queries.GetAccountPreferenceCredential(ctx, userID)
	if err != nil {
		return "", err
	}
	if !VerifyPassword(hash, password) {
		audit.Audit(ctx, "account.preferences", "incorrect_password", userID)
		return "", ErrCurrentPassword
	}
	return hash, nil
}

func (s *Users) RequestEmailChange(ctx context.Context, userID int64, email, password string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if message := s.EmailError(email); message != "" {
		return errors.New(message)
	}
	hash, err := s.preferenceCredential(ctx, userID, password)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.queries.WithTx(tx)
	identity, err := q.GetAccountIdentityWithCredential(ctx, database.GetAccountIdentityWithCredentialParams{UserID: userID, Password: hash})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrCurrentPassword
	} else if err != nil {
		return err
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
	if err := q.DeletePendingAccountEmailChange(ctx, userID); err != nil {
		return err
	}
	if err := s.queueToken(ctx, tx, userID, email, identity.Name, "verify"); err != nil {
		return err
	}
	if err := q.InsertPendingAccountEmailChange(ctx, database.InsertPendingAccountEmailChangeParams{Email: email, PreviousEmail: identity.Email, UserID: userID}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	audit.Audit(ctx, "account.email_change_requested", "mail_queued", userID)
	return nil
}

func (s *Users) ChangePassword(ctx context.Context, userID int64, sessionID, current, password string) error {
	if message := PasswordError(password); message != "" {
		return errors.New(message)
	}
	previous, err := s.preferenceCredential(ctx, userID, current)
	if err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.queries.WithTx(tx)
	n, err := q.UpdateAccountPasswordWithCredential(ctx, database.UpdateAccountPasswordWithCredentialParams{Password: hash, UserID: userID, PreviousPassword: previous})
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrCurrentPassword
	}
	if err := q.DeleteOtherUserWebSessions(ctx, database.DeleteOtherUserWebSessionsParams{UserID: &userID, SessionID: digest(sessionID)}); err != nil {
		return err
	}
	if err := q.DeleteUserSessions(ctx, userID); err != nil {
		return err
	}
	if err := revokeAccountLinks(ctx, q, userID); err != nil {
		return err
	}
	if err := queueAccountChange(ctx, q, userID, "password_changed", ""); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	audit.Audit(ctx, "account.password_changed", "success", userID)
	audit.Audit(ctx, "session.revoked", "password_changed_other_sessions", userID)
	return nil
}

func revokeAccountLinks(ctx context.Context, q *database.Queries, userID int64) error {
	if err := q.DeleteAccountTokens(ctx, userID); err != nil {
		return err
	}
	return q.DeleteUserAccountLinkMail(ctx, userID)
}

func queueAccountChange(ctx context.Context, q *database.Queries, userID int64, kind, previousEmail string) error {
	return q.InsertAccountChangeMail(ctx, database.InsertAccountChangeMailParams{Kind: kind, UserID: userID, PreviousEmail: previousEmail})
}

type User struct {
	ID                int64
	Name, Email, Role string
	PublicID          string
	Program           string
	Degree            string
	Active            bool
	Verified          bool
	InvitationPending bool
}

type Directory struct {
	users []User
}

func NewDirectory(records []User) *Directory {
	records = slices.Clone(records)
	for i := range records {
		records[i].Email = strings.ToLower(records[i].Email)
	}
	return &Directory{users: records}
}

func (d *Directory) Get(id string) (User, bool) {
	for _, user := range d.users {
		if publicid.Valid(id) && user.PublicID == id {
			return user, true
		}
	}
	return User{}, false
}

const UsersPerPage = 20

type UserPage struct {
	Users                []User
	Number, Pages, Total int
}

type DirectoryFilter struct {
	Query  string
	Roles  []string
	Status string
}

func (d *Directory) Filter(filter DirectoryFilter, number int) (UserPage, bool) {
	records := search(d.users, filter.Query)
	records = slices.DeleteFunc(records, func(user User) bool {
		if len(filter.Roles) > 0 && !slices.Contains(filter.Roles, user.Role) {
			return true
		}
		switch filter.Status {
		case "verified":
			return !user.Verified
		case "unverified":
			return user.Verified
		case "active":
			return !user.Active
		case "inactive":
			return user.Active
		}
		return false
	})
	page := UserPage{Number: number, Pages: max(1, (len(records)+UsersPerPage-1)/UsersPerPage), Total: len(records)}
	if number < 1 || number > page.Pages {
		return page, false
	}
	start := (number - 1) * UsersPerPage
	page.Users = records[start:min(start+UsersPerPage, len(records))]
	return page, true
}

func search(all []User, query string) []User {
	var result []User
	query = strings.ToLower(strings.TrimSpace(query))
	for _, user := range all {
		if strings.Contains(strings.ToLower(user.Name+" "+user.Email), query) {
			result = append(result, user)
		}
	}
	return result
}

type Program struct{ ID, Name string }

var ErrProfileNotFound = errors.New("public profile not found")

type PublicProfile struct {
	ID       int64
	PublicID string
	Name     string
}

func (s *Users) PublicProfile(ctx context.Context, value string) (PublicProfile, error) {
	var profile PublicProfile
	id, err := s.ResolvePublicID(ctx, value)
	if errors.Is(err, sql.ErrNoRows) {
		return profile, ErrProfileNotFound
	}
	if err != nil {
		return profile, err
	}
	row, err := s.queries.GetAccountPublicProfile(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrProfileNotFound
	}
	return PublicProfile{ID: row.ID, PublicID: value, Name: row.Name}, err
}

func (s *Users) PublicID(ctx context.Context, internal int64) (string, error) {
	return publicid.Ensure(ctx, s.db, "users", strconv.FormatInt(internal, 10))
}

func (s *Users) ResolvePublicID(ctx context.Context, value string) (int64, error) {
	if !publicid.Valid(value) {
		return 0, sql.ErrNoRows
	}
	internal, err := publicid.Resolve(ctx, s.db, "users", value)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(internal, 10, 64)
}

type DomainPolicy struct{ Registration, Accounts []string }

func (s *Users) Domains() DomainPolicy {
	return DomainPolicy{Registration: slices.Clone(s.domains.Registration), Accounts: slices.Clone(s.domains.Accounts)}
}

func (s *Users) EmailError(email string) string { return validateEmail(email, s.domains.Accounts) }

func validateEmail(email string, domains []string) string {
	if email == "" {
		return "Gib deine E-Mail-Adresse ein."
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Name != "" || (address.Address != email && address.String() != "<"+email+">") {
		return "Gib eine vollständige E-Mail-Adresse ein."
	}
	domain := email[strings.LastIndex(email, "@")+1:]
	for _, allowed := range domains {
		if strings.EqualFold(domain, allowed) {
			return ""
		}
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
	params.Email = strings.ToLower(strings.TrimSpace(params.Email))
	user, err := database.New(tx).CreateUser(ctx, params)
	if err != nil {
		return database.User{}, err
	}
	if _, err := publicid.Ensure(ctx, tx, "users", strconv.FormatInt(userID, 10)); err != nil {
		return database.User{}, err
	}
	return user, nil
}

func accountEvent(ctx context.Context, event, outcome string, userID int64, email string) {
	_, domain, _ := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	domain = strings.ReplaceAll(domain, "\r", "")
	domain = strings.ReplaceAll(domain, "\n", "")
	audit.Audit(ctx, event, outcome, userID, slog.String("email_domain", domain))
}
