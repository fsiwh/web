package users

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/datetime"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/urls"
)

var (
	ErrCredentials = errors.New("E-Mail-Adresse oder Passwort ist falsch.")
	ErrInactive    = errors.New("Dein Konto ist deaktiviert.")
	ErrUnverified  = errors.New("Bestätige zuerst deine E-Mail-Adresse.")
	ErrToken       = errors.New("Der Link ist ungültig oder abgelaufen. Fordere einen neuen Link an.")
	ErrEmailExists = errors.New("Für diese E-Mail-Adresse besteht bereits ein Konto.")
)

type Service struct {
	db      *sql.DB
	queries *database.Queries
	baseURL string
	domains DomainPolicy
}

func NewService(db *sql.DB, baseURL string, domains DomainPolicy) *Service {
	domains.Registration = append([]string{}, domains.Registration...)
	domains.Accounts = append([]string{}, domains.Accounts...)
	return &Service{domains: domains, db: db, queries: database.New(db), baseURL: strings.TrimRight(baseURL, "/")}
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

func (s *Service) CreateSession(ctx context.Context, userID int64) (*Session, error) {
	return s.CreateLoginSession(ctx, userID, false)
}

func (s *Service) CreateLoginSession(ctx context.Context, userID int64, remember bool) (*Session, error) {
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
			idle := datetime.FormatUTC(time.Now().UTC().Add(SessionIdleTimeout))
			params.IdleExpiresAt = &idle
		}
	}
	params.ExpiresAt = datetime.FormatUTC(expires)
	if err := s.queries.CreateWebSession(ctx, params); err != nil {
		return nil, err
	}
	result, err := s.Session(ctx, value)
	if err == nil && result != nil && result.Authenticated {
		audit.Audit(ctx, "session.created", "success", result.UserID)
	}
	return result, err
}

func (s *Service) Session(ctx context.Context, value string) (*Session, error) {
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

func (s *Service) DeleteSession(ctx context.Context, value string) error {
	return s.queries.DeleteWebSession(ctx, digest(value))
}

func (s *Service) Login(ctx context.Context, email, password string) (int64, error) {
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

func (s *Service) Directory(ctx context.Context) (*Directory, error) {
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

func (s *Service) Programs(ctx context.Context) ([]Program, error) {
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

func (s *Service) RegistrationQualification(ctx context.Context, programID, degree string) (*int64, error) {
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

func (s *Service) ProgramVersions(ctx context.Context) ([]string, error) {
	return s.queries.ListAccountProgramVersions(ctx)
}

func (s *Service) RegistrationVersion(ctx context.Context, programID, degree, version string) error {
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

func (s *Service) Register(ctx context.Context, name, email, password, programID, degree, version string) error {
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

func (s *Service) queueToken(ctx context.Context, tx *sql.Tx, userID int64, email, name, kind string) error {
	path := urls.ResetPasswordPath
	if kind == "verify" {
		path = urls.ConfirmEmailPath
	}
	return s.queueLink(ctx, tx, userID, email, name, kind, path)
}

func (s *Service) queueLink(ctx context.Context, tx *sql.Tx, userID int64, email, name, kind, path string) error {
	value, err := token()
	if err != nil {
		return err
	}
	duration := time.Hour
	if kind == "verify" {
		duration = 24 * time.Hour
	}
	q := s.queries.WithTx(tx)
	if err := q.UpsertAccountToken(ctx, database.UpsertAccountTokenParams{ID: digest(value), UserID: userID, Kind: kind, ExpiresAt: datetime.FormatUTC(time.Now().Add(duration))}); err != nil {
		return err
	}
	if err := q.DeleteUserAccountLinkMailByKind(ctx, database.DeleteUserAccountLinkMailByKindParams{UserID: userID, Kind: kind}); err != nil {
		return err
	}
	return q.InsertAccountLinkMail(ctx, database.InsertAccountLinkMailParams{UserID: userID, Kind: kind, Recipient: email, Name: name, Link: s.baseURL + path + "?token=" + url.QueryEscape(value)})
}

func (s *Service) RequestReset(ctx context.Context, email string) error {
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

func (s *Service) ConsumeToken(ctx context.Context, value, kind, password string) error {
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
		valid, err := s.queries.HasAccountResetToken(ctx, database.HasAccountResetTokenParams{ID: digest(value), Now: datetime.FormatUTC(time.Now())})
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
	userID, err := q.ConsumeAccountToken(ctx, database.ConsumeAccountTokenParams{ID: tokenID, Kind: kind, Now: datetime.FormatUTC(time.Now())})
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

func (s *Service) DeliverMail(ctx context.Context, mailer Mailer) error {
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

func (s *Service) PurgeExpired(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := datetime.FormatUTC(time.Now())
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
