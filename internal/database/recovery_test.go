package database

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestFullDatabaseRollsBackAndConnectionRecovers(t *testing.T) {
	db, err := NewConnection(filepath.Join(t.TempDir(), "site.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE records(id INTEGER PRIMARY KEY, body BLOB);
		INSERT INTO records VALUES(1,x'01'); PRAGMA max_page_count=8`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO records VALUES(2,x'02')"); err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec("INSERT INTO records VALUES(3,zeroblob(1048576))")
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code() != sqlite3.SQLITE_FULL {
		t.Fatalf("did not exercise database-full failure: %v", err)
	}
	if err := tx.Commit(); err == nil {
		t.Fatal("failed transaction reported a successful commit")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM records").Scan(&count); err != nil || count != 1 {
		t.Fatal("partial transaction survived full database", count, err)
	}
	if _, err := db.Exec("INSERT INTO records VALUES(4,x'04')"); err != nil {
		t.Fatal("connection unusable after failed commit", err)
	}
	var integrity string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatal("database damaged after full failure", integrity, err)
	}
}

func TestWALSnapshotRestoresCommittedStateAndConstraints(t *testing.T) {
	dir := t.TempDir()
	db, err := NewConnection(filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`PRAGMA wal_autocheckpoint=0;
		CREATE TABLE accounts(id INTEGER PRIMARY KEY, email TEXT NOT NULL UNIQUE);
		CREATE TABLE sessions(id TEXT PRIMARY KEY, account INTEGER REFERENCES accounts(id) ON DELETE CASCADE);
		CREATE TABLE rowids(note TEXT);
		INSERT INTO rowids(rowid,note) VALUES(1234,'preserve rowid');
		INSERT INTO accounts VALUES(1,'snapshot@example.org'); INSERT INTO sessions VALUES('synthetic-session',1)`); err != nil {
		t.Fatal(err)
	}
	// Keep the live handle open: committed rows still depend on the WAL. Use
	// SQLite's consistent snapshot facility, never a copy of just the main file.
	backup := filepath.Join(dir, "snapshot.db")
	// An independent connection's uncommitted transaction must not appear.
	writer, err := NewConnection(filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	tx, err := writer.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO rowids(rowid,note) VALUES(1235,'uncommitted')"); err != nil {
		t.Fatal(err)
	}
	if err := Backup(t.Context(), filepath.Join(dir, "live.db"), backup); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM accounts WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if err := Backup(t.Context(), filepath.Join(dir, "live.db"), backup); !errors.Is(err, os.ErrExist) {
		t.Fatalf("backup did not refuse to overwrite snapshot: %v", err)
	}
	// Restore into a fresh directory, without touching the live WAL or the
	// retained artifact. Re-open it with the application's usual settings.
	snapshot, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	restorePath := filepath.Join(t.TempDir(), "live.db")
	if err := os.WriteFile(restorePath, snapshot, 0600); err != nil {
		t.Fatal(err)
	}
	if cli, err := exec.LookPath("sqlite3"); err == nil {
		output, err := exec.CommandContext(t.Context(), cli, "-readonly", "-batch", "-bail", restorePath,
			"PRAGMA journal_mode; PRAGMA integrity_check; PRAGMA foreign_key_check; SELECT rowid FROM rowids;").CombinedOutput()
		if err != nil || string(output) != "delete\nok\n1234\n" {
			t.Fatalf("independent SQLite restore: %q: %v", output, err)
		}
	}
	restored, err := NewConnection(restorePath)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var rowid int
	if err := restored.QueryRow("SELECT rowid FROM rowids").Scan(&rowid); err != nil || rowid != 1234 {
		t.Fatal("snapshot changed implicit rowid", rowid, err)
	}
	var count int
	if err := restored.QueryRow("SELECT count(*) FROM sessions").Scan(&count); err != nil || count != 1 {
		t.Fatal("snapshot lost committed WAL data", count, err)
	}
	var integrity string
	if err := restored.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatal("restored snapshot corrupt", integrity, err)
	}
	if err := restored.QueryRow("SELECT count(*) FROM pragma_foreign_key_check").Scan(&count); err != nil || count != 0 {
		t.Fatal("restored snapshot has broken references", count, err)
	}
	if _, err := restored.Exec("INSERT INTO sessions VALUES('orphan',999)"); err == nil {
		t.Fatal("restored snapshot lost FK protection")
	}
	if _, err := restored.Exec("DELETE FROM accounts WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if err := restored.QueryRow("SELECT count(*) FROM sessions").Scan(&count); err != nil || count != 0 {
		t.Fatal("restored cascade failed", count, err)
	}
}

func TestBackupDoesNotPublishInvalidSnapshot(t *testing.T) {
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "source.db"), filepath.Join(dir, "snapshot.db")
	db, err := sql.Open("sqlite", source)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`PRAGMA foreign_keys=OFF; CREATE TABLE parent(id INTEGER PRIMARY KEY);
		CREATE TABLE child(parent_id REFERENCES parent(id)); INSERT INTO child VALUES (123)`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := Backup(t.Context(), source, destination); err == nil || err.Error() != "snapshot contains foreign-key violations" {
		t.Fatalf("expected invalid snapshot to be rejected: %v", err)
	}
	if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid snapshot was published: %v", err)
	}
}

func TestBackupCancellationAndStaleSidecars(t *testing.T) {
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "source.db"), filepath.Join(dir, "snapshot.db")
	db, err := NewConnection(source)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE records(id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Backup(ctx, source, destination); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled backup: %v", err)
	}
	if err := os.WriteFile(destination+"-wal", []byte("stale WAL"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Backup(t.Context(), source, destination); err == nil || !strings.Contains(err.Error(), "existing SQLite sidecar") {
		t.Fatalf("expected sidecar collision: %v", err)
	}
	if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected backup file: %v", err)
	}
	if files, err := filepath.Glob(filepath.Join(dir, ".sqlite-backup-*")); err != nil || len(files) != 0 {
		t.Fatalf("unexpected backup scratch directories: %v %v", files, err)
	}
}

func TestDatabaseOpenRejectsCorruptAndMissingFiles(t *testing.T) {
	dir := t.TempDir()
	// A nonexistent read-only path must not silently create an empty database.
	if db, err := NewConnection("file:" + filepath.Join(dir, "missing.db") + "?mode=ro"); err == nil {
		db.Close()
		t.Fatal("missing read-only database accepted")
	}
	path := filepath.Join(dir, "corrupt.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// A valid database header is needed for SQLite to materialize a file; the
	// writable_schema cookie change then makes the schema deliberately invalid.
	if _, err := db.Exec("CREATE TABLE original(id INTEGER); PRAGMA writable_schema=ON; UPDATE sqlite_schema SET sql='not valid SQL' WHERE name='original'"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err := NewConnection(path); err == nil {
		db.Close()
		t.Fatal("malformed database accepted")
	}
}
