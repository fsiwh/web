package model

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"golang.org/x/crypto/bcrypt"
)

func testService(t *testing.T) (*Users, *sql.DB) {
	t.Helper()
	path := testdb.Path(t)
	db, err := database.NewConnection(path)
	mustSucceed(t, err)
	t.Cleanup(func() { db.Close() })
	return NewUsers(db, "https://example.org", DomainPolicy{Registration: []string{"students.example.invalid"}, Accounts: []string{"students.example.invalid", "council.example.invalid"}}), db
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
	restarted := NewUsers(db, "https://example.org", DomainPolicy{Registration: []string{"students.example.invalid"}, Accounts: []string{"students.example.invalid", "council.example.invalid"}})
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
	mustSucceed(t, db.QueryRow(`SELECT json_extract(payload,'$.link') FROM jobs WHERE kind='mail' AND json_extract(payload,'$.type')=?`, kind).Scan(&link))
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
	if err := db.QueryRow(`SELECT count(DISTINCT json_extract(details, '$.reason')) FROM audit WHERE outcome = 'failure' AND json_extract(details, '$.reason') IN ('email_exists','invalid_or_expired_link')`).Scan(&rejected); err != nil || rejected != 2 || strings.Contains(logs.String(), "audit persistence failed") {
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
	if err := db.QueryRow(`SELECT count(*) FROM jobs WHERE kind='mail'`).Scan(&pending); err != nil || pending != 1 {
		t.Fatal("failed message not retained")
	}
	mailer.failTo = ""
	mustSucceed(t, s.DeliverMail(ctx, mailer))
	if len(mailer.delivered) != 2 {
		t.Fatal("retry lost or duplicated mail")
	}
	mustSucceed(t, s.RequestReset(ctx, "first@students.example.invalid"))
	value := queuedToken(t, db, "reset")
	execFixture(t, db, `UPDATE tokens SET expires_at='2000-01-01T00:00:00Z' WHERE kind='reset'`)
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

func TestSessionTimeoutsAndRememberedPrivileges(t *testing.T) {
	s, db := testService(t)
	ctx := t.Context()
	execFixture(t, db, `INSERT INTO users(id,email,name,password,role,active,verified) VALUES(42,'test@council.example.invalid','Test','unused','user',1,1)`)
	for _, role := range []string{"user", "editor", "admin"} {
		t.Run(role, func(t *testing.T) {
			execFixture(t, db, "UPDATE users SET role=? WHERE id=42", role)
			remembered, err := s.CreateLoginSession(ctx, 42, true)
			mustSucceed(t, err)
			if role == "user" {
				if !remembered.Remembered || !remembered.IdleExpires.IsZero() || time.Until(remembered.Expires) < 13*24*time.Hour {
					t.Fatal("ordinary remembered login not persisted")
				}
				execFixture(t, db, "UPDATE users SET role='admin' WHERE id=42")
				if loaded, err := s.Session(ctx, remembered.ID); err != nil || loaded != nil {
					t.Fatal("remembered login acquired elevated privileges", err)
				}
			} else if remembered.Remembered || remembered.IdleExpires.IsZero() || time.Until(remembered.Expires) > 8*time.Hour {
				t.Fatal("privileged login can be remembered")
			}
		})
	}
	session, err := s.CreateSession(ctx, 42)
	mustSucceed(t, err)
	near := FormatUTC(time.Now().Add(time.Minute))
	execFixture(t, db, "UPDATE sessions SET idle_expires_at=? WHERE id=?", near, digest(session.ID))
	loaded, err := s.Session(ctx, session.ID)
	if err != nil || loaded == nil {
		t.Fatal("live session rejected", err)
	}
	var after string
	if err := db.QueryRow("SELECT idle_expires_at FROM sessions WHERE id=?", digest(session.ID)).Scan(&after); err != nil || after != near {
		t.Fatal("status lookup extended inactivity", err)
	}
	mustSucceed(t, s.TouchSession(ctx, loaded))
	if time.Until(loaded.IdleExpires) < 29*time.Minute || !loaded.Expires.Equal(session.Expires) {
		t.Fatal("activity did not renew idle timeout or changed absolute timeout")
	}
	execFixture(t, db, "UPDATE sessions SET expires_at=?,idle_expires_at=? WHERE id=?", near, near, digest(session.ID))
	loaded, err = s.Session(ctx, session.ID)
	if err != nil || loaded == nil {
		t.Fatal(err)
	}
	if err := s.TouchSession(ctx, loaded); err != nil || !loaded.Deadline().Equal(loaded.Expires) {
		t.Fatal("absolute timeout was extended", err)
	}
	execFixture(t, db, "UPDATE sessions SET idle_expires_at='2000-01-01T00:00:00Z' WHERE id=?", digest(session.ID))
	if err := s.TouchSession(ctx, loaded); err == nil {
		t.Fatal("expired idle session revived")
	}
	if current, err := s.Session(ctx, session.ID); err != nil || current != nil {
		t.Fatal("expired idle session accepted", err)
	}
}

func TestConcurrentVerificationConsumersAreSingleUse(t *testing.T) {
	s, db := testService(t)
	preferenceUser(t, db)
	if _, err := db.Exec("UPDATE users SET verified=0 WHERE id=42"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := s.queueToken(ctx, tx, 42, "old@students.example.invalid", "Example", "verify"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	value := queuedToken(t, db, "verify")
	var path string
	if err := db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	otherDB, err := database.NewConnection(path)
	if err != nil {
		t.Fatal(err)
	}
	defer otherDB.Close()
	other := NewUsers(otherDB, "https://example.org", s.Domains())
	start := make(chan struct{})
	finished := make(chan error, 2)
	for _, service := range []*Users{s, other} {
		go func() { <-start; finished <- service.ConsumeToken(ctx, value, "verify", "") }()
	}
	close(start)
	successes, rejected := 0, 0
	for range 2 {
		select {
		case err := <-finished:
			if err == nil {
				successes++
			} else if errors.Is(err, ErrToken) {
				rejected++
			} else {
				t.Fatalf("concurrent consumption returned a database failure: %v", err)
			}
		case <-ctx.Done():
			t.Fatal("token consumers did not finish")
		}
	}
	if successes != 1 || rejected != 1 {
		t.Fatalf("consumption was not single-use: successes=%d rejected=%d", successes, rejected)
	}
	var verified, tokens int
	if err := db.QueryRow("SELECT verified FROM users WHERE id=42").Scan(&verified); err != nil || verified != 1 {
		t.Fatal("account not verified", verified, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM tokens").Scan(&tokens); err != nil || tokens != 0 {
		t.Fatal("consumed token retained", tokens, err)
	}
}

func TestAccountSQLInputsCannotSelectOrModifyAnotherUser(t *testing.T) {
	s, db := testService(t)
	preferenceUser(t, db)
	if _, err := db.Exec(`INSERT INTO users(id,email,name,password,role,active,verified) VALUES(43,'admin@council.example.invalid','Administrator','hash','admin',1,1)`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, payload := range []string{"' OR 1=1 --", "x'; DROP TABLE users; --", "x\x00' OR '1'='1", "＇ OR 1=1 --"} {
		if _, err := database.New(db).GetUserByEmail(ctx, payload); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("SQL-looking lookup was not treated as data: %q: %v", payload, err)
		}
		err := s.ChangeName(ctx, 42, payload)
		if NameError(payload) != "" {
			if err == nil {
				t.Fatal("invalid name accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal("bound value failed to round-trip", err)
		}
		var name, role string
		if err := db.QueryRow("SELECT name,role FROM users WHERE id=42").Scan(&name, &role); err != nil || name != payload || role != "user" {
			t.Fatal("input changed SQL semantics", name, role, err)
		}
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM users").Scan(&count); err != nil || count != 2 {
		t.Fatal("input damaged account table", count, err)
	}
	var name, role string
	if err := db.QueryRow("SELECT name,role FROM users WHERE id=43").Scan(&name, &role); err != nil || name != "Administrator" || role != "admin" {
		t.Fatal("input modified another account", name, role, err)
	}
}
