package users

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/datetime"
)

type Preferences struct {
	Name, Email, PendingEmail string
}

var ErrCurrentPassword = errors.New("Dein aktuelles Passwort ist falsch.")
var ErrEmailUnchanged = errors.New("Gib eine andere E-Mail-Adresse als deine aktuelle ein.")

func (s *Service) Preferences(ctx context.Context, userID int64) (Preferences, error) {
	p, err := s.queries.GetAccountPreferences(ctx, database.GetAccountPreferencesParams{UserID: userID, Now: datetime.FormatUTC(time.Now())})
	return Preferences{Name: p.Name, Email: p.Email, PendingEmail: p.PendingEmail}, err
}

func (s *Service) ChangeName(ctx context.Context, userID int64, name string) error {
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

func (s *Service) preferenceCredential(ctx context.Context, userID int64, password string) (string, error) {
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

func (s *Service) RequestEmailChange(ctx context.Context, userID int64, email, password string) error {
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

func (s *Service) ChangePassword(ctx context.Context, userID int64, sessionID, current, password string) error {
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
