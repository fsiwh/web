package users

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/audit"
)

func TestAccountAuditSanitizesUntrustedEmailDomain(t *testing.T) {
	_, db := testService(t)
	for _, separator := range []string{"", "\r", "\n", "\r\n"} {
		t.Run(separator, func(t *testing.T) {
			execFixture(t, db, `DELETE FROM audit_events`)
			var logs bytes.Buffer
			ctx := audit.WithLogger(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)))
			ctx = audit.WithRecorder(ctx, audit.NewStore(db))
			email := "private-local-part@EXAMPLE.ORG" + separator + "forged-entry"
			accountEvent(ctx, "account.login", "account_not_found", 0, email)
			var entry struct {
				Event  string `json:"event"`
				Domain string `json:"email_domain"`
			}
			if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
				t.Fatal("expected one valid audit entry", err)
			}
			if entry.Event != "account.login" || entry.Domain != "example.orgforged-entry" {
				t.Fatalf("unsafe or missing audit details: %+v", entry)
			}
			var details string
			mustSucceed(t, db.QueryRow(`SELECT details FROM audit_events WHERE event='account.login'`).Scan(&details))
			var stored map[string]string
			mustSucceed(t, json.Unmarshal([]byte(details), &stored))
			if stored["email_domain"] != entry.Domain {
				t.Fatalf("persisted audit domain differs: %q", stored["email_domain"])
			}
			if strings.Contains(logs.String()+details, "private-local-part") {
				t.Fatal("audit exposed the email local part")
			}
		})
	}
}

func TestSessionExpiryAuditsPreserveAccountAndHideSecrets(t *testing.T) {
	s, db := testService(t)
	execFixture(t, db, `INSERT INTO users(id,email,name,password,role,active,verified) VALUES(42,'person@students.example.invalid','Person','unused','user',1,1)`)
	for _, purge := range []bool{false, true} {
		var logs bytes.Buffer
		ctx := audit.WithLogger(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)))
		session, err := s.CreateSession(ctx, 42)
		mustSucceed(t, err)
		want := 1
		if purge {
			_, err := s.CreateSession(ctx, 0)
			mustSucceed(t, err)
			want++
		}
		execFixture(t, db, `UPDATE web_sessions SET expires_at='2000-01-01T00:00:00Z'`)
		if purge {
			mustSucceed(t, s.PurgeExpired(ctx))
		} else if loaded, err := s.Session(ctx, session.ID); err != nil || loaded != nil {
			t.Fatal("expired session was not rejected", err)
		}
		if output := logs.String(); !strings.Contains(output, `"user_id":42`) || strings.Count(output, `"event":"session.expired"`) != want || strings.Contains(output, session.ID) || strings.Contains(output, session.CSRF) {
			t.Fatalf("unsafe or missing expiry audits (background=%t)", purge)
		}
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM web_sessions`).Scan(&count); err != nil || count != 0 {
			t.Fatal("expired sessions retained", err)
		}
	}
}

func TestRegistrationRollbackDoesNotEmitSuccessAudit(t *testing.T) {
	s, db := testService(t)
	execFixture(t, db, `CREATE TRIGGER fail_registration BEFORE INSERT ON mail_outbox BEGIN SELECT RAISE(FAIL,'outbox unavailable'); END`)
	var logs bytes.Buffer
	ctx := audit.WithLogger(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)))
	if err := s.Register(ctx, "Student", "person@students.example.invalid", "test password", "", "", ""); err == nil {
		t.Fatal("registration unexpectedly committed")
	}
	if strings.Contains(logs.String(), "verification_queued") {
		t.Fatal("rolled-back account creation emitted success audit")
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM users`).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed registration persisted account", err)
	}
}
