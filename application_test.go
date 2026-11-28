package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb"
)

func TestApplicationRejectsInaccessibleBucketBeforeMigration(t *testing.T) {
	t.Setenv("ACCOUNT_DOMAINS", "example.org")
	t.Setenv("REGISTRATION_DOMAINS", "")
	t.Setenv("DOMAIN", "https://example.org")
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.Path != "/test-bucket" || r.Header.Get("Authorization") == "" {
			t.Error("expected signed, read-only bucket check")
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer store.Close()
	t.Setenv("S3_ENDPOINT", strings.TrimPrefix(store.URL, "http://"))
	t.Setenv("S3_BUCKET", "test-bucket")
	t.Setenv("S3_ACCESS_KEY", "test")
	t.Setenv("S3_SECRET_KEY", "test-secret")
	t.Setenv("S3_USE_SSL", "false")
	path := filepath.Join(t.TempDir(), "sqlite.db")
	if app, err := newApplication(t.Context(), path, ""); err == nil {
		app.Close()
		t.Fatal("app started with inaccessible bucket")
	} else if !strings.Contains(err.Error(), "check S3 bucket access") {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("SQLite opened before checking S3: %v", err)
	}
}

func TestApplicationHealthSeparatesReadinessFromLiveness(t *testing.T) {
	t.Setenv("ACCOUNT_DOMAINS", "example.org")
	t.Setenv("DOMAIN", "https://example.org")
	t.Setenv("REGISTRATION_DOMAINS", "")
	t.Setenv("SMTP_HOST", "")
	path := testdb.Path(t)
	db, err := database.NewConnection(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO organization(id, data) VALUES (1, '{
		"Name":"Example","FormalName":"Example Council","ShortName":"Example",
		"Institution":"Example University","Street":"Example 1","PostalCode":"12345",
		"City":"Example City","Country":"Germany","ContactEmail":"contact@example.org",
		"LegalUpdated":"2026-01-01","HostingName":"Example","SupervisionName":"Example",
		"PrivacyAuthorityName":"Example","HostingURL":"https://example.org",
		"PrivacyURL":"https://example.org","SupervisionURL":"https://example.org",
		"PrivacyAuthorityURL":"https://example.org"
	}')`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	app, err := newApplication(t.Context(), path, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	check := func(path string, status int, body string) {
		t.Helper()
		w := httptest.NewRecorder()
		app.handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != status || w.Body.String() != body || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("%s: response %d %q, headers %v", path, w.Code, w.Body, w.Header())
		}
	}
	check("/readyz", http.StatusOK, "ok\n")
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	check("/readyz", http.StatusServiceUnavailable, "not ready\n")
	check("/healthz", http.StatusOK, "ok\n")
}
