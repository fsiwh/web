package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"github.com/fachschaftinformatik/web/internal/urls"
)

const testOrgJSON = `{"Name":"Fachschaft Informatik","FormalName":"Fachschaft Informatik","ShortName":"FSI","Institution":"Hochschule","City":"Stadt","Street":"Str. 1","PostalCode":"12345","Country":"DE","ContactEmail":"info@example.org","LegalUpdated":"2026-01-01","HostingName":"Host","HostingURL":"https://host.example","PrivacyURL":"https://host.example/privacy","SupervisionName":"Aufsicht","SupervisionURL":"https://aufsicht.example","PrivacyAuthorityName":"DS","PrivacyAuthorityURL":"https://ds.example"}`

func TestApplicationLifecycleAndPreflight(t *testing.T) {
	t.Setenv("DOMAIN", "https://example.org")
	t.Setenv("ACCOUNT_DOMAINS", "students.example.invalid")
	t.Setenv("REGISTRATION_DOMAINS", "students.example.invalid")
	t.Setenv("S3_BUCKET", "test-bucket")
	t.Setenv("S3_ACCESS_KEY", "test-key")
	t.Setenv("S3_SECRET_KEY", "test-secret")
	t.Setenv("S3_REGION", "garage")
	t.Setenv("S3_USE_SSL", "false")

	t.Run("S3 preflight blocks startup before migration", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		defer srv.Close()
		t.Setenv("S3_ENDPOINT", strings.TrimPrefix(srv.URL, "http://"))
		err := run(t.Context(), []string{"-database", filepath.Join(t.TempDir(), "site.db"), "-addr", "127.0.0.1:0"})
		if err == nil || !strings.Contains(err.Error(), "check S3 bucket access") {
			t.Fatalf("got %v, want S3 preflight error", err)
		}
	})

	t.Run("migrate, backup, readiness and close", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()
		t.Setenv("S3_ENDPOINT", strings.TrimPrefix(srv.URL, "http://"))

		dbPath := testdb.Path(t)
		db, err := database.NewConnection(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO organization(id,data) VALUES(1,?)`, testOrgJSON); err != nil {
			t.Fatal(err)
		}
		db.Close()

		snapshot := filepath.Join(t.TempDir(), "backup.db")
		if err := run(t.Context(), []string{"-database", dbPath, "-backup-to", snapshot}); err != nil {
			t.Fatalf("backup failed: %v", err)
		}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		app, err := newApplication(ctx, dbPath)
		if err != nil {
			t.Fatalf("newApplication: %v", err)
		}
		for _, tc := range []struct {
			path   string
			status int
		}{{urls.HealthPath, http.StatusOK}, {urls.ReadyPath, http.StatusOK}} {
			w := httptest.NewRecorder()
			app.handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("GET %s = %d (cc=%q)", tc.path, w.Code, w.Header().Get("Cache-Control"))
			}
		}
		if err := app.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		w := httptest.NewRecorder()
		app.handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, urls.ReadyPath, nil))
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("ready after close = %d, want 503", w.Code)
		}
	})
}
