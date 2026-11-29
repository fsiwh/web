package database

import (
	"database/sql"
	"io"
	"log"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
)

func TestEmbeddedMigrationsPreserveDataOnRestart(t *testing.T) {
	// The executable must migrate without SQL files in its working directory.
	t.Chdir(t.TempDir())
	dsn := filepath.Join(t.TempDir(), "sqlite.db")
	logger := log.New(io.Discard, "", 0)
	if err := MigrateContext(t.Context(), dsn, logger); err != nil {
		t.Fatal(err)
	}
	db, err := OpenContext(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	q := New(db)
	const email = "kim@students.example.invalid"
	before, err := q.CreateUser(t.Context(), CreateUserParams{ID: 42, Name: "Kim", Email: email, Password: "fixture-hash"})
	if err != nil {
		t.Fatal(err)
	}
	f := fixture.New(db)
	for _, tc := range []struct {
		name, want string
		write      func() error
	}{
		{"mixed-case insert", "email must be lowercase and trimmed", func() error {
			_, err := q.CreateUser(t.Context(), CreateUserParams{ID: 43, Name: "Example", Email: "UPPER@example.invalid", Password: "!"})
			return err
		}},
		{"mixed-case update", "email must be lowercase and trimmed", func() error {
			return f.SetUserEmail(t.Context(), fixture.SetUserEmailParams{ID: before.ID, Email: "UPPER@example.invalid"})
		}},
		{"duplicate email", "UNIQUE constraint failed", func() error {
			_, err := q.CreateUser(t.Context(), CreateUserParams{ID: 44, Name: "Duplicate", Email: email, Password: "!"})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.write(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("write = %v, want %q", err, tc.want)
			}
		})
	}
	const session = "fixture-session"
	owner := sql.NullInt64{Int64: before.ID, Valid: true}
	if err := f.InsertWebSession(t.Context(), fixture.InsertWebSessionParams{ID: session, UserID: owner, ExpiresAt: "2030-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := MigrateContext(t.Context(), dsn, logger); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenContext(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	after, err := New(reopened).GetUserByEmail(t.Context(), email)
	if err != nil || after.ID != before.ID || after.Password != before.Password {
		t.Fatalf("restart did not preserve the account: %v", err)
	}
	if got, err := fixture.New(reopened).WebSessionOwner(t.Context(), session); err != nil || got != owner {
		t.Fatalf("session owner after restart = %v, %v; want %v", got, err, owner)
	}
}
