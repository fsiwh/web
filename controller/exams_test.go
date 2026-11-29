package controller

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/testobjects"
	"github.com/fachschaftinformatik/web/model/users"
)

func seedExamPublicIDs(t *testing.T, db *sql.DB) {
	t.Helper()
	for namespace, table := range map[string]string{"modules": "modules", "programs": "programs", "documents": "archive", "submissions": "archive_requests", "users": "users"} {
		rows, err := db.Query("SELECT CAST(id AS TEXT) FROM " + table)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
		for _, id := range ids {
			if _, err := publicid.Ensure(context.Background(), db, namespace, id); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func examPublicID(t *testing.T, db *sql.DB, namespace, id string) string {
	t.Helper()
	value, err := publicid.Lookup(context.Background(), db, namespace, id)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func examInternalID(t *testing.T, db *sql.DB, namespace, id string) string {
	t.Helper()
	value, err := publicid.Resolve(context.Background(), db, namespace, id)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestExamsFilterRetainsStableValuesAndExplicitAll(t *testing.T) {
	program := publicid.New()
	for _, value := range []string{program, "all"} {
		r := httptest.NewRequest("GET", "/exams?program="+value+"&degree=bachelor&version=2023", nil)
		f := examsFilter(r)
		if len(f.Programs) != 1 || f.Programs[0] != value || len(f.Degrees) != 1 || f.Degrees[0] != "bachelor" {
			t.Fatalf("query contract lost: %+v", f)
		}
	}
}

func TestExamsDownloadRequiresLiveAuthenticatedSession(t *testing.T) {
	storage := testobjects.New()
	b, db := identityBrowserWithStorage(t, storage)
	_, err := db.Exec(`
INSERT INTO programs (id,name) VALUES (1,'Informatik (B. Sc.)');
INSERT INTO program_versions (program_id,name) VALUES (1,'2023');
INSERT INTO modules (id,program_id,name) VALUES (10,1,'Datenbanken');
INSERT INTO users (id,email,name,password,active,verified) VALUES (1,'reader@council.example.invalid','Person','unused',1,1);
INSERT INTO archive (id,group_id,user_id,module_id,version,exam_date,access_key,mime_type,nbytes,checksum) VALUES (100,100,1,10,'2023','2026-01-01','key','application/pdf',9,'checksum');`)
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.Upload(context.Background(), "archive/100/source.pdf", strings.NewReader("%PDF-test"), 9, "application/pdf"); err != nil {
		t.Fatal(err)
	}
	seedExamPublicIDs(t, db)
	documentPath := "/exams/documents/" + examPublicID(t, db, "documents", "100")
	protectedPaths := []string{"/exams", "/exams/modules/" + examPublicID(t, db, "modules", "10"), documentPath}
	if status, body, _ := b.get("/"); status != 200 || !strings.Contains(strings.SplitN(body, "</nav>", 2)[0], `href="/exams"`) {
		t.Fatal("anonymous navigation is missing learning material tab")
	}
	for _, path := range protectedPaths {
		if status, _, headers := b.get(path); status != 303 || headers.Get("Location") != "/login" || headers.Get("Cache-Control") != "private, no-store" {
			t.Fatal("anonymous PDF download allowed or cacheable")
		}
	}
	session, err := users.NewService(db, "http://example.org", users.DomainPolicy{Registration: []string{"students.example.invalid"}, Accounts: []string{"students.example.invalid", "council.example.invalid"}}).CreateSession(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse(b.server.URL)
	b.client.Jar.SetCookies(base, []*http.Cookie{{Name: sessionCookie, Value: session.ID, Path: "/"}})
	request, _ := http.NewRequest("GET", b.server.URL+documentPath, nil)
	request.Header.Set("Range", "bytes=0-4")
	response, err := b.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	value, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 206 || string(value) != "%PDF-" || response.Header.Get("Content-Type") != "application/pdf" {
		t.Fatal("authenticated PDF range download failed")
	}
	if status, body, _ := b.request("HEAD", documentPath, "", nil); status != 200 || body != "" {
		t.Fatal("PDF HEAD failed")
	}
	if status, body, _ := b.get("/exams"); status != 200 || !strings.Contains(body, `href="`+documentPath+`"`) || strings.Contains(body, "example.pdf") {
		t.Fatal("archive still uses example downloads")
	}
	for _, path := range protectedPaths {
		if status, body, headers := b.get(path); status != 200 || headers.Get("Cache-Control") != "private, no-store" || path == "/exams" && !strings.Contains(strings.SplitN(body, "</nav>", 2)[0], `href="/exams"`) {
			t.Fatalf("verified access failed at %s: %d", path, status)
		}
	}
	if _, err := db.Exec(`UPDATE users SET verified=0 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	for _, path := range protectedPaths {
		if status, _, headers := b.get(path); status != 303 || headers.Get("Location") != "/login" {
			t.Fatalf("unverified access allowed at %s: %d", path, status)
		}
	}
	if _, err := db.Exec(`UPDATE users SET active=0 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := b.get(documentPath); status != 303 {
		t.Fatal("deactivated user retained PDF access")
	}
}

func TestExamUploadAndReviewHTTPPolicy(t *testing.T) {
	b, db := identityBrowserWithStorage(t, testobjects.New())
	q := database.New(db)
	for _, user := range []database.CreateUserParams{
		{ID: 1, Name: "Author", Email: "author@council.example.invalid", Role: "user", Active: 1, Password: "!"},
		{ID: 900, Name: "Reviewer", Email: "reviewer@council.example.invalid", Role: "editor", Active: 1, Password: "!"},
	} {
		if _, err := q.CreateUser(t.Context(), user); err != nil {
			t.Fatal(err)
		}
		if _, err := q.VerifyUser(t.Context(), user.ID); err != nil {
			t.Fatal(err)
		}
	}
	seedPublicContent(t, db)
	identity := users.NewService(db, "https://example.invalid", users.DomainPolicy{})
	as := func(id int64) string {
		t.Helper()
		s, err := identity.CreateSession(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		b.useSession(s)
		return s.CSRF
	}
	csrf := as(1)
	const create = "/exams/submissions/create"
	program := examPublicID(t, db, "programs", "1")
	module := examPublicID(t, db, "modules", "10")
	var checkPath string
	for _, tc := range []struct {
		name, csrf string
		files      int
		htmx       bool
		status     int
	}{
		{"csrf required", "", 1, false, http.StatusForbidden},
		{"single file only", csrf, 2, false, http.StatusUnprocessableEntity},
		{"enhanced redirect", csrf, 1, true, http.StatusOK},
		{"standard redirect", csrf, 1, false, http.StatusSeeOther},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			for name, value := range map[string]string{"csrf": tc.csrf, "program": program, "degree": "bachelor", "assignment": module + "|2023", "version": "2023", "date": "12.02.2026"} {
				if err := form.WriteField(name, value); err != nil {
					t.Fatal(err)
				}
			}
			for range tc.files {
				part, err := form.CreateFormFile("files", "exam.pdf")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(part, "%PDF-1.7\nfixture\n%%EOF"); err != nil {
					t.Fatal(err)
				}
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.server.URL+create, &body)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", form.FormDataContentType())
			if tc.htmx {
				req.Header.Set("HX-Request", "true")
			}
			response, err := b.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != tc.status {
				t.Fatalf("upload = %d, want %d", response.StatusCode, tc.status)
			}
			if tc.status == http.StatusOK || tc.status == http.StatusSeeOther {
				header := "Location"
				if tc.htmx {
					header = "HX-Redirect"
				}
				path := response.Header.Get(header)
				if !strings.HasPrefix(path, "/exams/submissions/") || !strings.HasSuffix(path, "/check") {
					t.Fatalf("%s = %q, want draft check page", header, path)
				}
				checkPath = path
			}
		})
	}
	if status, _, _ := b.post(checkPath, url.Values{"csrf": {csrf}}); status != http.StatusSeeOther {
		t.Fatalf("confirm submission = %d", status)
	}
	id := strings.TrimSuffix(strings.TrimPrefix(checkPath, "/exams/submissions/"), "/check")
	path := "/admin/submissions/" + id
	if status, _, _ := b.get(path); status != http.StatusForbidden {
		t.Fatalf("ordinary user review = %d, want forbidden", status)
	}
	editPath := path + "/edit"
	if status, _, _ := b.get(editPath); status != http.StatusForbidden {
		t.Fatalf("ordinary user edit = %d, want forbidden", status)
	}
	csrf = as(900)
	status, body, _ := b.get(path)
	_, rest, _ := strings.Cut(body, `name="edit_token" value="`)
	token, _, _ := strings.Cut(rest, `"`)
	if status != http.StatusOK || token == "" {
		t.Fatalf("review page = %d, want rendered version token", status)
	}
	form := url.Values{"csrf": {csrf}, "decision": {"approve"}}
	if status, _, _ := b.post(path+"/review?edit_token="+token, form); status != http.StatusConflict {
		t.Fatalf("query-only review token = %d, want conflict", status)
	}
	form.Set("edit_token", token)
	if status, _, _ := b.post(path+"/review", form); status != http.StatusSeeOther {
		t.Fatalf("review submission = %d, want redirect", status)
	}
	status, body, _ = b.get(editPath)
	_, rest, _ = strings.Cut(body, `name="edit_token" value="`)
	token, _, _ = strings.Cut(rest, `"`)
	if status != http.StatusOK || token == "" {
		t.Fatalf("edit page = %d, want rendered version token", status)
	}
	edit := url.Values{"program": {program}, "degree": {"bachelor"}, "version": {"2023"}, "assignment": {module + "|2023"}, "date": {"27.03.2026"}, "comment": {"Editorial correction"}, "edit_token": {token}}
	if status, _, _ := b.post(editPath, edit); status != http.StatusForbidden {
		t.Fatalf("reviewed edit without CSRF = %d, want forbidden", status)
	}
	edit.Set("csrf", csrf)
	if status, _, h := b.post(editPath, edit); status != http.StatusSeeOther || h.Get("Location") != path {
		t.Fatalf("reviewed edit = %d, Location %q", status, h.Get("Location"))
	}
	if status, _, _ := b.post(editPath, edit); status != http.StatusConflict {
		t.Fatalf("stale reviewed edit = %d, want conflict", status)
	}
}
