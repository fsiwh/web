package database

import (
	"bytes"
	"database/sql"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestMigrateRejectsCorruptSQLite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "site.db")
	var logs bytes.Buffer
	logger := log.New(&logs, "", 0)
	if err := Migrate(path, logger); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	var pageSize, rootPage int64
	if err := db.QueryRow("PRAGMA page_size").Scan(&pageSize); err != nil {
		db.Close()
		t.Fatal(err)
	}
	err = db.QueryRow("SELECT rootpage FROM sqlite_schema WHERE name = 'users'").Scan(&rootPage)
	db.Close()
	if err != nil || rootPage < 2 {
		t.Fatalf("invalid users root page %d: %v", rootPage, err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteAt([]byte{0}, (rootPage-1)*pageSize)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	err = Migrate(path, logger)
	if err == nil || !strings.Contains(err.Error(), "SQLite quick check") {
		t.Fatalf("expected quick check to reject corrupt SQLite: %v", err)
	}
	if strings.Contains(logs.String(), "successfully") {
		t.Fatal("reported successful migration for corrupt SQLite")
	}
}

func TestMigrateRejectsBrokenReferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "site.db")
	var logs bytes.Buffer
	logger := log.New(&logs, "", 0)
	if err := Migrate(path, logger); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO sessions(id,user_id,expires_at) VALUES('private-session-value',999999,'2030-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	err = Migrate(path, logger)
	if err == nil || !strings.Contains(err.Error(), "foreign-key violations") {
		t.Fatalf("migration accepted broken references: %v", err)
	}
	if strings.Contains(logs.String(), "successfully") || strings.Contains(err.Error(), "private-session-value") {
		t.Fatal("misleading or sensitive diagnostic", logs.String(), err)
	}
	if _, err := db.Exec("DELETE FROM sessions"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(path, logger); err != nil {
		t.Fatal("migration could not resume after repair", err)
	}
}

func TestNormalizeSchemaMigrationPreservesData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upgrade.db")
	db, err := openConnection(t.Context(), path, true)
	if err != nil {
		t.Fatal(err)
	}
	// Apply all migrations prior to normalize_schema by running up to 20261129070000.
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), 20261129070000); err != nil {
		t.Fatal(err)
	}
	seed := `
		INSERT INTO users(id,email,name,password,role,active,verified) VALUES (1,'a@example.org','Alice','!','admin',1,1);
		INSERT INTO web_sessions(id,user_id,expires_at) VALUES ('sess1',1,'2030-01-01T00:00:00Z');
		INSERT INTO user_tokens(id,user_id,kind,expires_at) VALUES ('tok1',1,'verify','2030-01-01T00:00:00Z');
		INSERT INTO mail_outbox(user_id,kind,recipient,name,link) VALUES (1,'verify','a@example.org','Alice','https://example.org/v');
		INSERT INTO account_change_mail(user_id,kind,recipient,name) VALUES (1,'password_changed','a@example.org','Alice');
		INSERT INTO archive_requests(id,user_id,status) VALUES ('sub1',1,'pending');
		INSERT INTO submission_mail_outbox(submission_id,user_id) VALUES ('sub1',1);
		INSERT INTO submission_decision_mail_outbox(submission_id,status) VALUES ('sub1','approved');
		INSERT INTO events(id,title) VALUES (10,'Summer Party');
		INSERT INTO media(id,event_id,user_id,title,access_key,mime_type,nbytes) VALUES (100,10,1,'Photo','k1','image/jpeg',42);
		INSERT INTO calendar_events(id,title,body,user_id) VALUES (20,'Meeting','Body',1);
		INSERT INTO discussion_posts(id,title,body,user_id) VALUES (30,'Hello','World',1);
		INSERT INTO organization(id,data) VALUES (1,'{"ChairResponsibility":"chair"}');
		INSERT INTO functions(id,group_name,title,email,position) VALUES ('chair','board','Chair','c@example.org',0);
		INSERT INTO user_functions(user_id,function_id,position) VALUES (1,'chair',0);
		INSERT INTO audit_events(occurred_at,event,outcome,user_id) VALUES ('2026-11-29T00:00:00Z','account.login','success',1);
	`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	db.Close()

	var logs bytes.Buffer
	if err := Migrate(path, log.New(&logs, "", 0)); err != nil {
		t.Fatalf("upgrade migration failed: %v", err)
	}

	upgraded, err := openConnection(t.Context(), path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()

	var mailJobs, sessions, photos, albums, events, posts, auditRows int
	if err := upgraded.QueryRow(`SELECT count(*) FROM jobs WHERE kind='mail'`).Scan(&mailJobs); err != nil || mailJobs != 4 {
		t.Fatalf("migrated mail jobs = %d, err = %v; want 4", mailJobs, err)
	}
	if err := upgraded.QueryRow(`SELECT count(*) FROM sessions`).Scan(&sessions); err != nil || sessions != 1 {
		t.Fatalf("sessions = %d, err = %v; want 1", sessions, err)
	}
	if err := upgraded.QueryRow(`SELECT count(*) FROM public_photos`).Scan(&photos); err != nil || photos != 1 {
		t.Fatalf("public_photos = %d, err = %v; want 1", photos, err)
	}
	if err := upgraded.QueryRow(`SELECT count(*) FROM public_albums`).Scan(&albums); err != nil || albums != 1 {
		t.Fatalf("public_albums = %d, err = %v; want 1", albums, err)
	}
	if err := upgraded.QueryRow(`SELECT count(*) FROM events`).Scan(&events); err != nil || events != 1 {
		t.Fatalf("events = %d, err = %v; want 1", events, err)
	}
	if err := upgraded.QueryRow(`SELECT count(*) FROM posts`).Scan(&posts); err != nil || posts != 1 {
		t.Fatalf("posts = %d, err = %v; want 1", posts, err)
	}
	if err := upgraded.QueryRow(`SELECT count(*) FROM audit`).Scan(&auditRows); err != nil || auditRows != 1 {
		t.Fatalf("audit = %d, err = %v; want 1", auditRows, err)
	}
	// Verify rewritten legal-responsibility trigger works on renamed roles/settings tables.
	if _, err := upgraded.Exec(`UPDATE roles SET email='new-chair@example.org' WHERE id='chair'`); err != nil {
		t.Fatalf("trigger on renamed roles/settings failed: %v", err)
	}
	var legalUpdated string
	if err := upgraded.QueryRow(`SELECT json_extract(data,'$.LegalUpdated') FROM settings WHERE id=1`).Scan(&legalUpdated); err != nil || legalUpdated == "" {
		t.Fatalf("legal trigger did not update settings: %q, err = %v", legalUpdated, err)
	}
}
