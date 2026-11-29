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
	if w := contentRequest(c, "GET", editor+"?type=news", member, nil); w.Code != 403 {
		t.Fatalf("member news editor: %d", w.Code)
	}
	for _, path := range []string{editor, editor + "?type=news"} {
		w := contentRequest(c, "GET", path, staff, nil)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), `name="type"`) {
			t.Fatalf("unexpected editor at %s: %d %v", path, w.Code, w.Header())
		}
	}
	form := url.Values{"csrf": {staff.CSRF}, "title": {"Mein Beitrag"}, "rich_body": {"<p>&nbsp;</p>"}, "type": {"event"}}
	if w := contentForm(c, editor, staff, form); w.Code != 422 || !strings.Contains(w.Body.String(), "Mein Beitrag") {
		t.Fatalf("visually empty rich text: %d", w.Code)
	}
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
	if w := contentRequest(c, "GET", path, nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "<strong>Hallo Studierende</strong>") {
		t.Fatalf("rich post detail: %d", w.Code)
	}
	if w := contentRequest(c, "GET", "/posts/unknown/edit", staff, nil); w.Code != 404 {
		t.Fatalf("unknown post edit: %d", w.Code)
	}
	alias := "/posts/" + thread.InternalID
	if w := contentRequest(c, "GET", alias, nil, nil); w.Code != 404 || w.Header().Get("Location") != "" {
		t.Fatalf("numeric read alias: %d %v", w.Code, w.Header())
	}
	if w := contentForm(c, alias+"/edit", staff, form); w.Code != 404 {
		t.Fatalf("numeric edit alias: %d", w.Code)
	}
	form.Set("body", strings.Repeat("x", 9<<20))
	if w := contentForm(c, editor, staff, form); w.Code != 400 {
		t.Fatalf("oversized post: %d", w.Code)
	}
}
