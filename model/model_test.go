package model

import (
	"database/sql"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"golang.org/x/crypto/bcrypt"
)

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

func reference(t *testing.T, db *sql.DB, namespace, recordID string) string {
	t.Helper()
	id, err := publicid.Ensure(t.Context(), db, namespace, recordID)
	mustSucceed(t, err)
	return id
}

func postDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := database.NewConnection(path)
	mustSucceed(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func preferenceUser(t *testing.T, db *sql.DB) {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("current password"), bcrypt.MinCost)
	mustSucceed(t, err)
	execFixture(t, db, `INSERT INTO users(id,name,email,password,role,active,verified) VALUES(42,'Original Name','old@students.example.invalid',?,'user',1,1)`, string(hash))
}

func reviewService(t *testing.T) (*Exams, *sql.DB) {
	t.Helper()
	s, db := examsService(t)
	execFixture(t, db, `INSERT INTO users(id,email,name,password,role,active,verified) VALUES (2,'reviewer@council.example.invalid','Reviewer','unused','editor',1,1),(3,'reader@council.example.invalid','Reader','unused','user',1,1)`)
	seedPublicIDs(t, db, "users", "2", "3")
	return s, db
}
