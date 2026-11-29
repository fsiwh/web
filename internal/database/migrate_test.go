package database

import (
	"database/sql"
	"io"
	"log"
	"path/filepath"
	"testing"
)

func TestEmbeddedMigrationsPreserveDataOnRestart(t *testing.T) {
	// The executable must migrate without SQL files in its working directory.
	t.Chdir(t.TempDir())
	dsn := filepath.Join(t.TempDir(), "sqlite.db")
	logger := log.New(io.Discard, "", 0)
	if err := MigrateContext(t.Context(), dsn, logger); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	q := New(db)
	const email = "kim@students.example.invalid"
	before, err := q.CreateUser(t.Context(), CreateUserParams{ID: 42, Name: "Kim", Email: email, Password: "fixture-hash"})
	if err != nil {
		t.Fatal(err)
	}
	if err := MigrateContext(t.Context(), dsn, logger); err != nil {
		t.Fatal(err)
	}
	after, err := q.GetUserByEmail(t.Context(), email)
	if err != nil || after.ID != before.ID || after.Password != before.Password {
		t.Fatalf("restart did not preserve the account: %v", err)
	}
}
