package controller

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/testobjects"
)

func examInternalID(t *testing.T, db *sql.DB, namespace, id string) string {
	t.Helper()
	value, err := publicid.Resolve(context.Background(), db, namespace, id)
	must(t, err)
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
	must(t, err)
	must(t, storage.Upload(context.Background(), "archive/100/source.pdf", strings.NewReader("%PDF-test"), 9, "application/pdf"))
	seedPublicRefs(t, db)
	documentPath := "/exams/documents/" + publicRef(t, db, "documents", "100")
	protectedPaths := []string{"/exams", "/exams/modules/" + publicRef(t, db, "modules", "10"), documentPath}
	if status, body, _ := b.get("/"); status != 200 || !strings.Contains(strings.SplitN(body, "</nav>", 2)[0], `href="/exams"`) {
		t.Fatal("anonymous navigation is missing learning material tab")
	}
	for _, path := range protectedPaths {
		b.expectGet(path, 303, headerIs("Location", "/login"), headerIs("Cache-Control", "private, no-store"))
	}
	b.signInAs(1)
	status, value, headers := b.request("GET", documentPath, "", nil, "Range", "bytes=0-4")
	if status != 206 || value != "%PDF-" || headers.Get("Content-Type") != "application/pdf" {
		t.Fatal("authenticated PDF range download failed")
	}
	if status, body, _ := b.request("HEAD", documentPath, "", nil); status != 200 || body != "" {
		t.Fatal("PDF HEAD failed")
	}
	b.expectGet("/exams", 200, hasText(`href="`+documentPath+`"`), lacksText("example.pdf"))
	for _, path := range protectedPaths {
		if status, body, headers := b.get(path); status != 200 || headers.Get("Cache-Control") != "private, no-store" || path == "/exams" && !strings.Contains(strings.SplitN(body, "</nav>", 2)[0], `href="/exams"`) {
			t.Fatalf("verified access failed at %s: %d", path, status)
		}
	}
	fixtureExec(t, db, `UPDATE users SET verified=0 WHERE id=1`)
	for _, path := range protectedPaths {
		b.expectGet(path, 303, headerIs("Location", "/login"))
	}
	q := database.New(db)
	_, err = q.VerifyUser(t.Context(), 1)
	must(t, err)
	b.signInAs(1)
	b.expectGet(documentPath, 200)
	_, err = q.SetUserActive(t.Context(), database.SetUserActiveParams{ID: 1, Active: 0})
	must(t, err)
	b.expectGet(documentPath, 303)
}

func TestExamUploadAndReviewHTTPPolicy(t *testing.T) {
	b, db := identityBrowserWithStorage(t, testobjects.New())
	for _, user := range []database.CreateUserParams{
		{ID: 1, Name: "Author", Email: "author@council.example.invalid", Role: "user", Active: 1, Password: "!"},
		{ID: 900, Name: "Reviewer", Email: "reviewer@council.example.invalid", Role: "editor", Active: 1, Password: "!"},
	} {
		seedAccount(t, db, user, true)
	}
	seedExamCatalogue(t, db)
	b.signInAs(1)
	csrf := b.csrf
	const create = "/exams/submissions/create"
	program := publicRef(t, db, "programs", "1")
	module := publicRef(t, db, "modules", "10")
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
			fields := url.Values{"csrf": {tc.csrf}, "program": {program}, "degree": {"bachelor"}, "assignment": {module + "|2023"}, "version": {"2023"}, "date": {"12.02.2026"}}
			files := make([]uploadFile, tc.files)
			for i := range files {
				files[i] = uploadFile{"files", "exam.pdf", []byte("%PDF-1.7\nfixture\n%%EOF")}
			}
			body, kind := uploadBody(t, fields, files...)
			var headers []string
			if tc.htmx {
				headers = []string{"HX-Request", "true"}
			}
			status, _, responseHeaders := b.request("POST", create, kind, body, headers...)
			if status != tc.status {
				t.Fatalf("upload = %d, want %d", status, tc.status)
			}
			if tc.status == http.StatusOK || tc.status == http.StatusSeeOther {
				header := "Location"
				if tc.htmx {
					header = "HX-Redirect"
				}
				path := responseHeaders.Get(header)
				if !strings.HasPrefix(path, "/exams/submissions/") || !strings.HasSuffix(path, "/check") {
					t.Fatalf("%s = %q, want draft check page", header, path)
				}
				checkPath = path
			}
		})
	}
	b.expectPost(checkPath, url.Values{"csrf": {csrf}}, http.StatusSeeOther)
	id := strings.TrimSuffix(strings.TrimPrefix(checkPath, "/exams/submissions/"), "/check")
	path := "/admin/submissions/" + id
	b.expectGet(path, http.StatusForbidden)
	editPath := path + "/edit"
	b.expectGet(editPath, http.StatusForbidden)
	b.signInAs(900)
	csrf = b.csrf
	status, body, _ := b.get(path)
	_, rest, _ := strings.Cut(body, `name="edit_token" value="`)
	token, _, _ := strings.Cut(rest, `"`)
	if status != http.StatusOK || token == "" {
		t.Fatalf("review page = %d, want rendered version token", status)
	}
	form := url.Values{"csrf": {csrf}, "decision": {"approve"}}
	b.expectPost(path+"/review?edit_token="+token, form, http.StatusConflict)
	form.Set("edit_token", token)
	b.expectPost(path+"/review", form, http.StatusSeeOther)
	status, body, _ = b.get(editPath)
	_, rest, _ = strings.Cut(body, `name="edit_token" value="`)
	token, _, _ = strings.Cut(rest, `"`)
	if status != http.StatusOK || token == "" {
		t.Fatalf("edit page = %d, want rendered version token", status)
	}
	edit := url.Values{"program": {program}, "degree": {"bachelor"}, "version": {"2023"}, "assignment": {module + "|2023"}, "date": {"27.03.2026"}, "comment": {"Editorial correction"}, "edit_token": {token}}
	b.expectPost(editPath, edit, http.StatusForbidden)
	edit.Set("csrf", csrf)
	b.expectPost(editPath, edit, http.StatusSeeOther, headerIs("Location", path))
	b.expectPost(editPath, edit, http.StatusConflict)
}
