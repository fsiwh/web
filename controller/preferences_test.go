package controller

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
)

func TestAccountPreferencesRoutesAndOwnership(t *testing.T) {
	c, db := testApplication(t)
	ctx := context.Background()
	hash := fixturePassword(t, "current password")
	fixtureExec(t, db, `INSERT INTO users(id,name,email,password,role,active,verified) VALUES(9042,'My Name','me@students.example.invalid',?,'user',1,1),(9043,'Other Name','other@students.example.invalid',?,'admin',1,1)`, hash, hash)
	s := contentSession(t, c, 9042)
	get := func(path string) *httptest.ResponseRecorder { return contentRequest(c, "GET", path, s, nil) }
	post := func(path string, form url.Values) *httptest.ResponseRecorder { return contentForm(c, path, s, form) }
	for _, path := range []string{"/account", "/account/name", "/account/email", "/account/password", "/account/studies"} {
		if w := contentRequest(c, "GET", path, nil, nil); w.Code != 303 || w.Header().Get("Location") != "/login" {
			t.Fatalf("anonymous %s: %d", path, w.Code)
		}
		w := get(path)
		if headings := strings.Count(w.Body.String(), "<h1"); headings != 1 {
			t.Fatalf("%s has %d page headings, want one", path, headings)
		}
		if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" || strings.Contains(w.Body.String(), "Other Name") {
			t.Fatalf("authenticated %s: %d", path, w.Code)
		}
		if path != "/account" {
			body := w.Body.String()
			back := strings.Index(body, `class="govuk-back-link"`)
			main := strings.Index(body, "<main")
			if back < 0 || main < 0 || back > main || strings.Contains(body, `class="govuk-breadcrumbs"`) {
				t.Fatalf("%s must have a back link above main instead of breadcrumbs", path)
			}
			if w := post(path, url.Values{"name": {"Changed Name"}}); w.Code != 403 {
				t.Fatalf("missing CSRF accepted at %s: %d", path, w.Code)
			}
		}
	}
	if w := post("/account/name", url.Values{"csrf": {s.CSRF}, "name": {"New Name"}, "id": {"9043"}, "role": {"admin"}}); w.Code != 303 {
		t.Fatalf("name update: %d %s", w.Code, w.Body.String())
	}
	q := database.New(db)
	mine, err := q.GetUser(t.Context(), 9042)
	must(t, err)
	other, err := q.GetUser(t.Context(), 9043)
	must(t, err)
	if mine.Name != "New Name" || other.Name != "Other Name" || mine.Role != "user" {
		t.Fatal("name form changed another account or role")
	}
	for _, path := range []string{"/account/email", "/account/password"} {
		w := post(path, url.Values{"csrf": {s.CSRF}, "email": {"new@students.example.invalid"}, "current-password": {"wrong-secret-value"}, "password": {"new-secret-value"}})
		body := w.Body.String()
		if w.Code != 422 || !strings.Contains(body, "govuk-error-summary") || !strings.Contains(body, `href="#current-password"`) || !strings.Contains(body, "Fehler:") {
			t.Fatalf("invalid current password %s: %d %s", path, w.Code, body)
		}
		if strings.Contains(body, "wrong-secret-value") || strings.Contains(body, "new-secret-value") {
			t.Fatal("validation response reflected a password")
		}
	}
	w := post("/account/email", url.Values{"csrf": {s.CSRF}, "email": {"new@students.example.invalid"}, "current-password": {"current password"}})
	if w.Code != 303 {
		t.Fatalf("email request: %d %s", w.Code, w.Body.String())
	}
	var link string
	must(t, db.QueryRow(`SELECT json_extract(payload,'$.link') FROM jobs WHERE kind='mail' AND json_extract(payload,'$.user_id')=9042 AND json_extract(payload,'$.type')='verify'`).Scan(&link))
	u, err := url.Parse(link)
	must(t, err)
	if w := get(u.RequestURI()); w.Code != 200 {
		t.Fatal("confirmation GET failed", w.Code)
	}
	p, err := c.identity.Preferences(ctx, 9042)
	if err != nil || p.Email != "me@students.example.invalid" || p.PendingEmail != "new@students.example.invalid" {
		t.Fatal("GET confirmation consumed link or wrong pending email", p, err)
	}
	w = get("/account")
	if !strings.Contains(w.Body.String(), "Bestätige deine neue E-Mail-Adresse") || !strings.Contains(w.Body.String(), "new@students.example.invalid") {
		t.Fatal("missing pending email instructions")
	}
	w = post("/email/confirm", url.Values{"csrf": {s.CSRF}, "token": {u.Query().Get("token")}})
	if w.Code != 303 {
		t.Fatalf("email confirmation: %d %s", w.Code, w.Body.String())
	}
	p, err = c.identity.Preferences(ctx, 9042)
	if err != nil || p.Email != "new@students.example.invalid" || p.PendingEmail != "" {
		t.Fatal("confirmation did not update address", p, err)
	}
	w = post("/account/password", url.Values{"csrf": {s.CSRF}, "current-password": {"current password"}, "password": {"replacement password"}})
	if w.Code != 303 {
		t.Fatalf("password update: %d %s", w.Code, w.Body.String())
	}
	w = get("/account")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Dein Passwort wurde geändert") {
		t.Fatal("password change lost login or success feedback", w.Code)
	}
}
