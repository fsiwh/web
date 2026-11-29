package controller

import (
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/model/users"
)

func TestContentEditor(t *testing.T) {
	c, _ := testApplication(t, users.User{ID: 42, Name: "Member", Email: "member@students.example.invalid", Verified: true})
	staff, member := contentSession(t, c, 900), contentSession(t, c, 42)
	const editor = "/posts/create"
	expectHTTP(t, contentRequest(c, "GET", editor+"?type=news", member, nil), 403)
	for _, path := range []string{editor, editor + "?type=news"} {
		w := contentRequest(c, "GET", path, staff, nil)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), `name="type"`) {
			t.Fatalf("unexpected editor at %s: %d %v", path, w.Code, w.Header())
		}
	}
	form := url.Values{"csrf": {staff.CSRF}, "title": {"Mein Beitrag"}, "rich_body": {"<p>&nbsp;</p>"}, "type": {"event"}}
	expectHTTP(t, contentForm(c, editor, staff, form), 422, hasText("Mein Beitrag"))
	form.Set("rich_body", "<p><strong>Hallo Studierende</strong></p>")
	w := contentForm(c, editor, staff, form)
	if w.Code != 303 {
		t.Fatalf("rich post submit: %d", w.Code)
	}
	path := w.Header().Get("Location")
	thread, err := c.posts.Lookup(t.Context(), strings.TrimPrefix(path, "/posts/"))
	if err != nil || thread.Type != "discussion" {
		t.Fatalf("posted type overrode route: %q, %v", thread.Type, err)
	}
	expectHTTP(t, contentRequest(c, "GET", path, nil, nil), 200, hasText("<strong>Hallo Studierende</strong>"))
	expectHTTP(t, contentRequest(c, "GET", "/posts/unknown/edit", staff, nil), 404)
	alias := "/posts/" + thread.InternalID
	expectHTTP(t, contentRequest(c, "GET", alias, nil, nil), 404, headerIs("Location", ""))
	expectHTTP(t, contentForm(c, alias+"/edit", staff, form), 404)
	form.Set("body", strings.Repeat("x", 9<<20))
	expectHTTP(t, contentForm(c, editor, staff, form), 400)
}
