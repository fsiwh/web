package users

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"golang.org/x/crypto/bcrypt"
)

func testService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	path := testdb.Path(t)
	db, err := database.NewConnection(path)
	mustSucceed(t, err)
	t.Cleanup(func() { db.Close() })
	return NewService(db, "https://example.org", DomainPolicy{Registration: []string{"students.example.invalid"}, Accounts: []string{"students.example.invalid", "council.example.invalid"}}), db
}

func TestExistingCredentialsAndPersistentSessionPolicy(t *testing.T) {
	s, db := testService(t)
	ctx := context.Background()
	hash, err := bcrypt.GenerateFromPassword([]byte("existing password"), bcrypt.MinCost)
	mustSucceed(t, err)
	execFixture(t, db, `INSERT INTO users (id,email,name,password,role,active,verified) VALUES (42,'existing@council.example.invalid','Existing',?,'admin',1,1)`, string(hash))
	id, err := s.Login(ctx, "existing@council.example.invalid", "existing password")
	if err != nil || id != 42 {
		t.Fatalf("legacy login: %d %v", id, err)
	}
	session, err := s.CreateSession(ctx, id)
	mustSucceed(t, err)
	restarted := NewService(db, "https://example.org", DomainPolicy{Registration: []string{"students.example.invalid"}, Accounts: []string{"students.example.invalid", "council.example.invalid"}})
	loaded, err := restarted.Session(ctx, session.ID)
	if err != nil || loaded == nil || !loaded.CanAdmin() || loaded.CSRF != session.CSRF {
		t.Fatalf("persisted session: %+v %v", loaded, err)
	}
	execFixture(t, db, `UPDATE users SET role='user' WHERE id=42`)
	loaded, err = restarted.Session(ctx, session.ID)
	if err != nil || loaded == nil || loaded.CanAdmin() {
		t.Fatal("role changes did not take effect")
	}
	execFixture(t, db, `UPDATE users SET active=0 WHERE id=42`)
	loaded, err = restarted.Session(ctx, session.ID)
	if err != nil || loaded != nil {
		t.Fatal("inactive user retained session")
	}
	if _, err := s.Login(ctx, "existing@council.example.invalid", "existing password"); !errors.Is(err, ErrInactive) {
		t.Fatal(err)
	}
}

func queuedToken(t *testing.T, db *sql.DB, kind string) string {
	t.Helper()
	var link string
	mustSucceed(t, db.QueryRow(`SELECT link FROM mail_outbox WHERE kind=?`, kind).Scan(&link))
	u, err := url.Parse(link)
	mustSucceed(t, err)
	wantPath := "/email/confirm"
	if kind == "reset" {
		wantPath = "/password/reset"
	}
	if u.Path != wantPath {
		t.Fatalf("queued %s link path = %q, want %q", kind, u.Path, wantPath)
	}
	return u.Query().Get("token")
}

func TestRegistrationVerificationAndSingleUseReset(t *testing.T) {
	s, db := testService(t)
	var logs bytes.Buffer
	ctx := audit.WithLogger(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)))
	ctx = audit.WithRecorder(ctx, audit.NewStore(db))
	password := strings.Repeat("🔐", 40)
	mustSucceed(t, s.Register(ctx, "Kim Beispiel", "KIM@students.example.invalid", password, "", "", ""))
	if _, err := s.Login(ctx, "kim@students.example.invalid", password); !errors.Is(err, ErrUnverified) {
		t.Fatal(err)
	}
	if err := s.Register(ctx, "Kim Beispiel", "kim@students.example.invalid", password, "", "", ""); !errors.Is(err, ErrEmailExists) {
		t.Fatal("duplicate registration was not rejected", err)
	}
	verify := queuedToken(t, db, "verify")
	mustSucceed(t, s.ConsumeToken(ctx, verify, "verify", ""))
	if err := s.ConsumeToken(ctx, verify, "verify", ""); !errors.Is(err, ErrToken) {
		t.Fatal("verification link reused")
	}
	var rejected int
	if err := db.QueryRow(`SELECT count(DISTINCT outcome) FROM audit_events WHERE outcome IN ('email_exists','invalid_or_expired_link')`).Scan(&rejected); err != nil || rejected != 2 || strings.Contains(logs.String(), "audit persistence failed") {
		t.Fatal("transactional rejections did not persist their audit outcomes", rejected, err)
	}
	userID, err := s.Login(ctx, "kim@students.example.invalid", password)
	mustSucceed(t, err)
	session, err := s.CreateSession(ctx, userID)
	mustSucceed(t, err)
	if session.CanAdmin() {
		t.Fatal("registration granted administration")
	}
	mustSucceed(t, s.RequestReset(ctx, "missing@council.example.invalid"))
	mustSucceed(t, s.RequestReset(ctx, "kim@students.example.invalid"))
	reset := queuedToken(t, db, "reset")
	mustSucceed(t, s.ConsumeToken(ctx, reset, "reset", "new password"))
	if err := s.ConsumeToken(ctx, reset, "reset", "other password"); !errors.Is(err, ErrToken) {
		t.Fatal("reset link reused")
	}
	if loaded, err := s.Session(ctx, session.ID); err != nil || loaded != nil {
		t.Fatal("password reset retained session")
	}
	if _, err := s.Login(ctx, "kim@students.example.invalid", password); !errors.Is(err, ErrCredentials) {
		t.Fatal("old password still works")
	}
	if _, err := s.Login(ctx, "kim@students.example.invalid", "new password"); err != nil {
		t.Fatal(err)
	}
}

type queuedMailer struct {
	failTo    string
	delivered []string
}

func (m *queuedMailer) SendAccountChangedEmail(to, name, kind string) error {
	return m.SendVerificationEmail(to, name, kind)
}

func (m *queuedMailer) SendVerificationEmail(to, name, link string) error {
	if to == m.failTo {
		return errors.New("SMTP unavailable")
	}
	m.delivered = append(m.delivered, to)
	return nil
}

func (m *queuedMailer) SendPasswordResetEmail(to, name, link string) error {
	return m.SendVerificationEmail(to, name, link)
}

func TestOutboxRetriesAndExpiredTokens(t *testing.T) {
	s, db := testService(t)
	ctx := context.Background()
	execFixture(t, db, `INSERT INTO users(id,email,name,password,active,verified) VALUES
		(1,'first@students.example.invalid','First','!',1,0),(2,'second@students.example.invalid','Second','!',1,0)`)
	for _, user := range []int64{1, 2} {
		if queued, err := s.ResendConfirmation(ctx, user); err != nil || !queued {
			t.Fatalf("queue confirmation for %d: queued=%t, %v", user, queued, err)
		}
	}
	mailer := &queuedMailer{failTo: "first@students.example.invalid"}
	if err := s.DeliverMail(ctx, mailer); err == nil {
		t.Fatal("delivery failure not reported")
	}
	if len(mailer.delivered) != 1 || mailer.delivered[0] != "second@students.example.invalid" {
		t.Fatal("one failed message blocked later mail")
	}
	var pending int
	if err := db.QueryRow(`SELECT count(*) FROM mail_outbox`).Scan(&pending); err != nil || pending != 1 {
		t.Fatal("failed message not retained")
	}
	mailer.failTo = ""
	mustSucceed(t, s.DeliverMail(ctx, mailer))
	if len(mailer.delivered) != 2 {
		t.Fatal("retry lost or duplicated mail")
	}
	mustSucceed(t, s.RequestReset(ctx, "first@students.example.invalid"))
	value := queuedToken(t, db, "reset")
	execFixture(t, db, `UPDATE user_tokens SET expires_at='2000-01-01T00:00:00Z' WHERE kind='reset'`)
	if err := s.ConsumeToken(ctx, value, "reset", "changed password"); !errors.Is(err, ErrToken) {
		t.Fatal("expired link accepted")
	}
	mustSucceed(t, s.DeliverMail(ctx, mailer))
	if len(mailer.delivered) != 2 {
		t.Fatal("expired link was sent")
	}
}

func TestInvalidResetLinkRejectedBeforePasswordWork(t *testing.T) {
	s, _ := testService(t)
	// An invalid link takes precedence even over invalid password input.
	if err := s.ConsumeToken(context.Background(), strings.Repeat("a", 64), "reset", ""); !errors.Is(err, ErrToken) {
		t.Fatalf("unknown link reached password handling: %v", err)
	}
}

func TestInvitationPromotionRevokesExistingSessions(t *testing.T) {
	s, db := testService(t)
	ctx := context.Background()
	execFixture(t, db, `INSERT INTO users (id,email,name,password,role,active,verified) VALUES (42,'existing@council.example.invalid','Existing','!','user',1,1)`)
	session, err := s.CreateSession(ctx, 42)
	mustSucceed(t, err)
	tx, err := db.BeginTx(ctx, nil)
	mustSucceed(t, err)
	defer tx.Rollback()
	user, err := s.Invite(ctx, tx, "Existing", "existing@council.example.invalid")
	mustSucceed(t, err)
	mustSucceed(t, tx.Commit())
	if user.Role != "editor" {
		t.Fatal("invitation did not promote member")
	}
	if loaded, err := s.Session(ctx, session.ID); err != nil || loaded != nil {
		t.Fatalf("old session gained editor privileges: %+v %v", loaded, err)
	}
}

func mustSucceed(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func execFixture(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), query, args...)
	mustSucceed(t, err)
}
