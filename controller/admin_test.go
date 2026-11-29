package controller

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/model/users"
)

func TestAdminAuthenticationAndMutations(t *testing.T) {
	handler, db := testApplication(t)
	member := publicRef(t, db, "users", "800")
	b := serveBrowser(t, handler)
	for _, path := range []string{"/admin", "/admin/users", "/admin/users/" + member + "/edit", "/admin/meetings/create"} {
		b.expectGet(path, 303, headerIs("Location", "/login"))
	}
	b.signInAs(900)
	for _, alias := range []string{"/admin/users/42", "/admin/members/1/edit", "/admin/roles/1/edit"} {
		b.expectGet(alias, 404, headerIs("Location", ""))
	}
	b.expectGet("/admin/users?search=kim", 200, hasText("Kim Muster"), lacksText("Alex Beispiel"), headerIs("Cache-Control", "no-store"))
	b.expectGet("/admin/users/missing", 404)
	b.expectPost("/admin/users/"+member+"/edit", url.Values{"name": {"Changed"}}, 403)
	b.expectPost("/admin/users/"+member+"/edit", url.Values{"csrf": {b.csrf}, "name": {""}, "public_email": {"not-email"}}, 422, hasText("govuk-error-summary"))
	b.expectPost("/admin/users/"+member+"/edit", url.Values{"csrf": {b.csrf}, "name": {"Demo-Vorsitz"}, "public_email": {"demo@students.example.invalid"}}, 303)
	if _, body, _ := b.get("/team"); !strings.Contains(body, "Demo-Vorsitz") {
		t.Fatal("public team did not reflect edit")
	}
	b.expectPost("/admin/roles/create", url.Values{"csrf": {b.csrf}, "title": {"Demo-Referat"}, "group": {"departments"}, "members": {member}}, 303, headerIs("Location", "/admin/roles"))
	if _, body, _ := b.get("/team"); !strings.Contains(body, "Demo-Referat") {
		t.Fatal("public responsibility missing")
	}
	b.expectGet("/admin/users/"+member, 200, hasText("Demo-Vorsitz"), hasText("Demo-Referat"))
	b.expectGet("/admin/roles", 200, hasText("Demo-Referat"), hasText("Demo-Vorsitz"))
	oldCookies := b.client.Jar.Cookies(mustURL(t, b.server.URL))
	b.expectPost("/logout", url.Values{"csrf": {b.csrf}}, 303)
	b.client.Jar.SetCookies(mustURL(t, b.server.URL), oldCookies)
	b.expectGet("/admin", 303)
}

func TestPublicationReviewAndVisibility(t *testing.T) {
	handler, _ := testApplication(t)
	b := serveBrowser(t, handler)
	b.login()
	other := newAdminBrowser(t, b.server)
	other.loginAs("other@council.example.invalid")
	pdf, err := os.ReadFile("testdata/example.pdf")
	must(t, err)
	fields := url.Values{"csrf": {b.csrf}, "day": {"28"}, "month": {"10"}, "year": {"2027"}, "number": {"45"}, "kind": {"Einladung"}}
	if status, _, _ := b.upload("/admin/meetings/create", fields, []byte("not a PDF")); status != 422 {
		t.Fatal("invalid file accepted")
	}
	fields.Set("day", "32")
	status, body, _ := b.upload("/admin/meetings/create", fields, pdf)
	if status != 422 || !strings.Contains(body, "beibehalten") {
		t.Fatal("file was not retained through validation")
	}
	match := regexp.MustCompile(`id="admin-form"\s+action="([^"]+)"`).FindStringSubmatch(body)
	if match == nil {
		t.Fatal("draft form missing")
	}
	editPath := match[1]
	fields.Set("day", "28")
	status, _, headers := b.upload(editPath, fields, nil)
	if status != 303 {
		t.Fatalf("valid draft status %d", status)
	}
	review := headers.Get("Location")
	b.expectGet(review, 200, hasText("Veröffentlichung prüfen"))
	document := "/documents/" + strings.TrimSuffix(strings.TrimPrefix(editPath, "/admin/meetings/"), "/edit")
	other.expectGet(review, 404)
	other.expectGet(document, 404)
	b.expectGet(document, 200)
	if _, body, _ := other.get("/meetings"); strings.Contains(body, document) {
		t.Fatal("draft published before confirmation")
	}
	b.expectPost(review, url.Values{"csrf": {b.csrf}}, 303)
	other.expectGet("/meetings?year=2027", 200, hasText(document))
	guest := newAdminBrowser(t, b.server)
	guest.expectGet(document, 303, headerIs("Location", "/login"))
	if status, body, headers := other.get(document); status != 200 || body != string(pdf) || headers.Get("Content-Type") != "application/pdf" {
		t.Fatal("published PDF unavailable after login")
	}
	// Repeated publish is idempotent rather than adding another document.
	_, body, _ = other.get("/meetings?year=2027")
	count := strings.Count(body, document)
	b.post(review, url.Values{"csrf": {b.csrf}})
	_, body, _ = other.get("/meetings?year=2027")
	if count == 0 || strings.Count(body, document) != count {
		t.Fatal("duplicate publication")
	}
}

func TestPasswordResetConfirmationPreview(t *testing.T) {
	handler, db := testApplication(t, []users.User{{ID: 42, Name: "Kim Beispiel", Email: "Kim@STUDENTS.EXAMPLE.INVALID", Role: "editor", Active: true}}...)
	account := "/admin/users/" + publicRef(t, db, "users", "42")
	b := serveBrowser(t, handler)
	path := account + "/reset"
	b.expectGet(path, 303)
	b.login()
	b.expectGet(account, 200, hasText("kim@students.example.invalid"), lacksText("Kim@STUDENTS"), hasText(`<dialog`))
	b.expectGet(path, 200, hasText("Link zum Zurücksetzen senden"))
	b.expectPost(path, url.Values{}, 403)
	status, body, _ := b.post(path, url.Values{"csrf": {b.csrf}})
	if status != 303 {
		t.Fatalf("reset was not queued: %d %s", status, body)
	}
	b.expectGet("/admin/users/missing/reset", 404)
}

func TestUserPaginationKeepsSearchContext(t *testing.T) {
	var records []users.User
	for i := 1; i <= 45; i++ {
		records = append(records, users.User{ID: int64(i), Name: fmt.Sprintf("Beispiel %02d", i), Email: fmt.Sprintf("user%d@students.example.invalid", i), Verified: i%2 == 0, Active: true})
	}
	handler, _ := testApplication(t, records...)
	b := serveBrowser(t, handler)
	b.login()
	status, body, _ := b.get("/admin/users?search=Beispiel&page=2")
	if status != 200 || !strings.Contains(body, "Benutzerkonten – Seite 2 von 3") || !htmlContains(body, `aria-current="page">2`) || !strings.Contains(body, `page=3&amp;search=Beispiel`) || !strings.Contains(body, "Beispiel 21") || strings.Contains(body, "Beispiel 01</a>") {
		t.Fatal("numbered pagination lost page/search context")
	}
	for _, tc := range []struct {
		value  string
		status int
	}{{"0", 400}, {"999", 404}, {"invalid", 400}} {
		status, _, headers := b.get("/admin/users?search=Beispiel&page=" + tc.value)
		if status != tc.status || headers.Get("Location") != "" {
			t.Fatalf("invalid page %q: status %d, location %q", tc.value, status, headers.Get("Location"))
		}
	}
	_, body, _ = b.get("/admin/users?search=absent")
	if strings.Contains(body, `aria-label="Benutzerseiten"`) {
		t.Fatal("pagination shown for empty results")
	}
}
