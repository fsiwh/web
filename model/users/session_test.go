package users

import (
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/datetime"
)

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
	near := datetime.FormatUTC(time.Now().Add(time.Minute))
	execFixture(t, db, "UPDATE web_sessions SET idle_expires_at=? WHERE id=?", near, digest(session.ID))
	loaded, err := s.Session(ctx, session.ID)
	if err != nil || loaded == nil {
		t.Fatal("live session rejected", err)
	}
	var after string
	if err := db.QueryRow("SELECT idle_expires_at FROM web_sessions WHERE id=?", digest(session.ID)).Scan(&after); err != nil || after != near {
		t.Fatal("status lookup extended inactivity", err)
	}
	mustSucceed(t, s.TouchSession(ctx, loaded))
	if time.Until(loaded.IdleExpires) < 29*time.Minute || !loaded.Expires.Equal(session.Expires) {
		t.Fatal("activity did not renew idle timeout or changed absolute timeout")
	}
	execFixture(t, db, "UPDATE web_sessions SET expires_at=?,idle_expires_at=? WHERE id=?", near, near, digest(session.ID))
	loaded, err = s.Session(ctx, session.ID)
	if err != nil || loaded == nil {
		t.Fatal(err)
	}
	if err := s.TouchSession(ctx, loaded); err != nil || !loaded.Deadline().Equal(loaded.Expires) {
		t.Fatal("absolute timeout was extended", err)
	}
	execFixture(t, db, "UPDATE web_sessions SET idle_expires_at='2000-01-01T00:00:00Z' WHERE id=?", digest(session.ID))
	if err := s.TouchSession(ctx, loaded); err == nil {
		t.Fatal("expired idle session revived")
	}
	if current, err := s.Session(ctx, session.ID); err != nil || current != nil {
		t.Fatal("expired idle session accepted", err)
	}
}
