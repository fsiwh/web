package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/testdb"
	"github.com/fachschaftinformatik/web/internal/urls"
)

const testTimeout = 5 * time.Second

func TestCommandModes(t *testing.T) {
	// Operator commands can be used before application settings are installed.
	t.Setenv("ACCOUNT_DOMAINS", "")
	t.Setenv("DOMAIN", "not an origin")
	t.Setenv("S3_ENDPOINT", "")

	t.Run("command validation", func(t *testing.T) {
		dir := t.TempDir()
		path, snapshot := filepath.Join(dir, "site.db"), filepath.Join(dir, "backup.db")
		for _, tc := range []struct {
			name    string
			args    []string
			wantErr string
		}{
			{"help", []string{"-help"}, ""},
			{"unknown flag", []string{"-not-a-mode"}, "flag provided but not defined"},
			{"positional argument", []string{"-version", "extra"}, "unexpected arguments"},
			{"backup with migration", []string{"-backup-to", snapshot, "-migrate-only"}, "cannot be combined"},
			{"backup with import", []string{"-backup-to", snapshot, "-import-regulations", dir}, "cannot be combined"},
			{"backup with version", []string{"-backup-to", snapshot, "-version"}, "cannot be combined"},
			{"backup with health check", []string{"-backup-to", snapshot, "-check-health", "not a URL"}, "cannot be combined"},
			{"nonpositive backup timeout", []string{"-backup-to", snapshot, "-backup-timeout", "0s"}, "-backup-timeout must be positive"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				args := append([]string{"-database", path}, tc.args...)
				checkCommandError(t, args, tc.wantErr)
				checkAbsent(t, path)
				checkAbsent(t, snapshot)
			})
		}
	})

	t.Run("version output", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "site.db")
		out, err := os.Create(filepath.Join(dir, "stdout"))
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		func() {
			stdout := os.Stdout
			os.Stdout = out
			defer func() { os.Stdout = stdout }()
			checkCommandError(t, []string{"-database", path, "-version"}, "")
		}()
		got, err := os.ReadFile(out.Name())
		if err != nil {
			t.Fatal(err)
		}
		if want := Version + "\n"; string(got) != want {
			t.Errorf("version output = %q, want %q", got, want)
		}
		checkAbsent(t, path)
	})

	t.Run("health probe", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			status  int
			wantErr string
		}{
			{"OK", http.StatusOK, ""},
			{"other success status", http.StatusNoContent, "health check returned HTTP 204"},
			{"unavailable", http.StatusServiceUnavailable, "health check returned HTTP 503"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet || r.URL.Path != urls.HealthPath {
						t.Errorf("probe = %s %s, want GET %s", r.Method, r.URL.Path, urls.HealthPath)
					}
					w.WriteHeader(tc.status)
				}))
				defer server.Close()
				path := filepath.Join(t.TempDir(), "site.db")
				checkCommandError(t, []string{"-database", path, "-check-health", server.URL + urls.HealthPath}, tc.wantErr)
				checkAbsent(t, path)
			})
		}
	})

	t.Run("migration without site settings", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "site.db")
		// A fresh database runs the entire migration history under the race
		// detector. Use the overall test deadline, not the HTTP test timeout.
		if err := run(t.Context(), []string{"-database", path, "-migrate-only"}); err != nil {
			t.Fatal(err)
		}
		db := openDB(t, path)
		var name string
		if err := db.QueryRowContext(t.Context(), "SELECT name FROM sqlite_schema WHERE type='table' AND name='organization'").Scan(&name); err != nil {
			t.Fatalf("read migrated organization schema: %v", err)
		}
		checkAbsent(t, filepath.Join(filepath.Dir(path), "blobs"))
	})

	t.Run("backup to separate file", func(t *testing.T) {
		dir := t.TempDir()
		path, snapshot := filepath.Join(dir, "site.db"), filepath.Join(dir, "backup.db")
		db := openDB(t, path)
		const marker = "synthetic backup record"
		if _, err := db.ExecContext(t.Context(), `CREATE TABLE records (label TEXT); INSERT INTO records VALUES (?)`, marker); err != nil {
			t.Fatal(err)
		}
		checkCommandError(t, []string{"-database", path, "-backup-to", snapshot}, "")
		if _, err := os.Stat(snapshot); err != nil {
			t.Fatalf("backup file: %v", err)
		}
		var got string
		if err := openDB(t, snapshot).QueryRowContext(t.Context(), "SELECT label FROM records").Scan(&got); err != nil || got != marker {
			t.Fatalf("backup record = %q, %v; want %q", got, err, marker)
		}
	})

	t.Run("import reports missing input", func(t *testing.T) {
		setConfig(t)
		setS3(t, http.StatusOK)
		input := t.TempDir()
		args := []string{"-database", siteDB(t), "-import-regulations", input, "-addr", "missing-port"}
		var pathErr *os.PathError
		if err := run(t.Context(), args); !errors.Is(err, os.ErrNotExist) || !errors.As(err, &pathErr) || filepath.Dir(pathErr.Path) != filepath.Clean(input) {
			t.Fatalf("import error = %v, want missing input under %s", err, input)
		}
	})
}

func TestApplicationReadinessAndClose(t *testing.T) {
	setConfig(t)

	for _, tc := range []struct {
		name   string
		status int
		err    string
	}{
		{"S3 is required", 0, "configure S3"},
		{"S3 preflight before migration", http.StatusForbidden, "check S3 bucket access"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.status != 0 {
				setS3(t, tc.status)
			}
			path := filepath.Join(t.TempDir(), "site.db")
			err := run(t.Context(), []string{"-database", path, "-addr", "missing-port"})
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("startup error = %v, want %q", err, tc.err)
			}
			if tc.status != 0 {
				var response interface{ HTTPStatusCode() int }
				if !errors.As(err, &response) || response.HTTPStatusCode() != tc.status {
					t.Fatalf("startup error = %v, want S3 HTTP %d", err, tc.status)
				}
			}
			checkAbsent(t, path)
		})
	}

	t.Run("readiness versus liveness after close", func(t *testing.T) {
		setS3(t, http.StatusOK)
		ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
		defer cancel()
		app, err := newApplication(ctx, siteDB(t))
		if err != nil {
			t.Fatal(err)
		}
		checkProbe := func(path string, status int, body string) {
			t.Helper()
			w := httptest.NewRecorder()
			app.handler.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
			if w.Code != status || w.Body.String() != body {
				t.Errorf("GET %s = %d %q, want %d %q", path, w.Code, w.Body.String(), status, body)
			}
			if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Set-Cookie") != "" {
				t.Errorf("GET %s headers = %v, want no-store and no cookies", path, w.Header())
			}
		}
		checkProbe(urls.ReadyPath, http.StatusOK, "ok\n")
		closed := make(chan struct{})
		var closeErr error
		go func() {
			closeErr = app.Close()
			close(closed)
		}()
		wait(t, ctx, closed, "application close")
		if closeErr != nil {
			t.Fatal(closeErr)
		}
		// Check the probe state after Close; this does not establish the order
		// of resource teardown and maintenance exit.
		checkProbe(urls.ReadyPath, http.StatusServiceUnavailable, "not ready\n")
		checkProbe(urls.HealthPath, http.StatusOK, "ok\n")
	})
}

func TestRunAndServeLifecycle(t *testing.T) {
	t.Run("run reports listen failure", func(t *testing.T) {
		setConfig(t)
		setS3(t, http.StatusOK)
		ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
		defer cancel()
		args := []string{"-database", siteDB(t), "-addr", "missing-port"}
		var listenErr *net.OpError
		if err := run(ctx, args); !errors.As(err, &listenErr) || listenErr.Op != "listen" {
			t.Fatalf("run error = %v, want listen failure", err)
		}
	})

	t.Run("serve reports accept failure", func(t *testing.T) {
		listener := listen(t)
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
		defer cancel()
		if err := serve(ctx, listener, http.NotFoundHandler()); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("serve error = %v, want closed-listener error", err)
		}
	})

	t.Run("active request survives listener closure", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
		defer cancel()
		shutdown, stop := context.WithCancel(ctx)
		defer stop()
		listener := &closeSignalListener{Listener: listen(t), closed: make(chan struct{})}
		entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		const body = "request completed\n"
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(entered)
			select {
			case <-release:
				_, _ = io.WriteString(w, body)
			case <-r.Context().Done():
			case <-ctx.Done():
			}
		})
		var serveErr error
		go func() {
			serveErr = serve(shutdown, listener, handler)
			close(finished)
		}()
		t.Cleanup(func() {
			cleanup, cancel := context.WithTimeout(context.Background(), testTimeout)
			defer cancel()
			wait(t, cleanup, finished, "server cleanup")
		})

		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		deadline, _ := ctx.Deadline()
		if err := conn.SetDeadline(deadline); err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := request.Write(conn); err != nil {
			t.Fatal(err)
		}
		wait(t, ctx, entered, "active request")
		stop()
		// The response must survive listener closure. This does not establish
		// whether serve returned before or after the handler finished.
		wait(t, ctx, listener.closed, "listener closure")
		unblock()
		response, err := http.ReadResponse(bufio.NewReader(conn), request)
		if err != nil {
			t.Fatalf("read response during shutdown: %v", err)
		}
		defer response.Body.Close()
		got, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != http.StatusOK || string(got) != body {
			t.Errorf("response = %d %q, %v; want 200 %q", response.StatusCode, got, err, body)
		}
		wait(t, ctx, finished, "serve return")
		if serveErr != nil {
			t.Errorf("serve returned %v after graceful shutdown", serveErr)
		}
	})
}

func checkCommandError(t *testing.T, args []string, wantErr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
	defer cancel()
	err := run(ctx, args)
	if wantErr == "" {
		if err != nil {
			t.Fatalf("run(%q) = %v, want success", args, err)
		}
	} else if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("run(%q) = %v, want error containing %q", args, err, wantErr)
	}
}

func checkAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat %s = %v, want path to remain absent", path, err)
	}
}

func setConfig(t *testing.T) {
	t.Helper()
	t.Setenv("ACCOUNT_DOMAINS", "example.invalid")
	t.Setenv("REGISTRATION_DOMAINS", "")
	t.Setenv("DOMAIN", "https://example.invalid")
	t.Setenv("SMTP_HOST", "")
	t.Setenv("S3_ENDPOINT", "")
}

func setS3(t *testing.T, status int) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.Path != "/test-bucket" || r.Header.Get("Authorization") == "" {
			t.Errorf("preflight = %s %s, signed: %t; want signed HEAD /test-bucket", r.Method, r.URL.Path, r.Header.Get("Authorization") != "")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	t.Setenv("S3_ENDPOINT", strings.TrimPrefix(server.URL, "http://"))
	t.Setenv("S3_BUCKET", "test-bucket")
	t.Setenv("S3_ACCESS_KEY", "test-key")
	t.Setenv("S3_SECRET_KEY", "test-secret")
	t.Setenv("S3_REGION", "us-east-1")
	t.Setenv("S3_USE_SSL", "false")
}

func siteDB(t *testing.T) string {
	t.Helper()
	path := testdb.Path(t)
	db := openDB(t, path)
	_, err := db.ExecContext(t.Context(), `INSERT INTO organization(id, data) VALUES (1, '{
		"Name":"Example","FormalName":"Example Council","ShortName":"Example",
		"Institution":"Example University","Street":"Example 1","PostalCode":"12345",
		"City":"Example City","Country":"Germany","ContactEmail":"contact@example.invalid",
		"LegalUpdated":"2026-01-01","HostingName":"Example","SupervisionName":"Example",
		"PrivacyAuthorityName":"Example","HostingURL":"https://example.invalid",
		"PrivacyURL":"https://example.invalid","SupervisionURL":"https://example.invalid",
		"PrivacyAuthorityURL":"https://example.invalid"
	}')`)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func openDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

type closeSignalListener struct {
	net.Listener
	closed chan struct{}
}

func (l *closeSignalListener) Close() error {
	err := l.Listener.Close()
	close(l.closed)
	return err
}

func wait(t *testing.T, ctx context.Context, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatalf("waiting for %s: %v", what, ctx.Err())
	}
}
