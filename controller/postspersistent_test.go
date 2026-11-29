package controller

import (
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/model/posts"
	"github.com/fachschaftinformatik/web/model/users"
)

func TestCommentEditRecoversOnCommentPage(t *testing.T) {
	c, _ := testApplication(t, users.User{ID: 42, Name: "Other member", Email: "other@students.example.invalid", Verified: true})
	owner, other := contentSession(t, c, 900), contentSession(t, c, 42)
	post, err := c.posts.Save(t.Context(), 900, "", posts.Draft{Type: "discussion", Title: "Kommentarprüfung", Body: "Eine Diskussion zur Fehlerbehandlung."}, "")
	if err != nil {
		t.Fatal(err)
	}
	thread := "/posts/" + post
	comment := "Ein zusätzlicher Kommentar"
	w := contentForm(c, thread+"/comments", owner, url.Values{"csrf": {owner.CSRF}, "text": {comment}})
	location := w.Header().Get("Location")
	prefix := thread + "#comment-"
	if w.Code != 303 || !strings.HasPrefix(location, prefix) {
		t.Fatalf("comment redirect: %d %q", w.Code, location)
	}
	id := strings.TrimPrefix(location, prefix)
	for range 20 {
		if _, err := c.posts.SaveComment(t.Context(), 900, post, "", "Unveränderter Kommentar"); err != nil {
			t.Fatal(err)
		}
	}
	edit := thread + "/comments/" + id + "/edit"
	text := "Beibehalten & anzeigen " + strings.Repeat("ü", 10001)
	if w := contentForm(c, edit, other, url.Values{"csrf": {other.CSRF}, "text": {text}}); w.Code != 403 || strings.Contains(w.Body.String(), "Beibehalten") {
		t.Fatalf("other author edit: %d", w.Code)
	}
	for path, anchor := range map[string]string{edit: "edit-comment-" + id, thread + "/comments": "comment-text"} {
		w := contentForm(c, path, owner, url.Values{"csrf": {owner.CSRF}, "text": {text}})
		if w.Code != 422 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), "Beibehalten &amp; anzeigen") || !strings.Contains(w.Body.String(), `href="#`+anchor+`"`) {
			t.Fatalf("comment form recovery for %s: %d", path, w.Code)
		}
		if path == edit && !strings.Contains(w.Body.String(), `id="comment-`+id+`"`) {
			t.Fatal("edit recovery did not load the comment's page")
		}
	}
	if w := contentRequest(c, "GET", thread+"?page=2", nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), comment) || strings.Contains(w.Body.String(), "Beibehalten") {
		t.Fatalf("invalid edit changed the public comment: %d", w.Code)
	}
	if w := contentForm(c, edit, owner, url.Values{"csrf": {owner.CSRF}, "text": {comment}}); w.Code != 303 || w.Header().Get("Location") != thread+"?page=2#comment-"+id {
		t.Fatalf("edit redirect lost comment page: %d %v", w.Code, w.Header())
	}
}

func TestVoteHTTPContract(t *testing.T) {
	c, _ := testApplication(t)
	s := contentSession(t, c, 900)
	post, err := c.posts.Save(t.Context(), 900, "", posts.Draft{Type: "discussion", Title: "Bewertung prüfen", Body: "Ein Beitrag zur Bewertung."}, "")
	if err != nil {
		t.Fatal(err)
	}
	comment, err := c.posts.SaveComment(t.Context(), 900, post, "", "Ein bewertbarer Kommentar")
	if err != nil {
		t.Fatal(err)
	}
	path := "/posts/" + post
	for _, tc := range []struct {
		who                          *session
		token, value, back, location string
		code                         int
	}{
		{nil, "", "1", "", "/login", 303},
		{s, "bad-token", "1", "", "", 403},
		{s, s.CSRF, "2", "", "", 422},
		{s, s.CSRF, "1", "https://example.org/", path, 303},
		{s, s.CSRF, "0", "/#home-forum", "/#home-forum", 303},
	} {
		w := contentForm(c, path+"/vote", tc.who, url.Values{"csrf": {tc.token}, "vote": {tc.value}, "return": {tc.back}})
		if w.Code != tc.code || w.Header().Get("Location") != tc.location {
			t.Errorf("vote %q returning to %q: %d %q", tc.value, tc.back, w.Code, w.Header().Get("Location"))
		}
	}
	for _, target := range []string{path, path + "/comments/" + comment} {
		w := contentForm(c, target+"/vote", s, url.Values{"csrf": {s.CSRF}, "vote": {"1"}}, "Accept", "application/json")
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(w.Body.String()) != `{"score":1,"selected":1}` {
			t.Errorf("JSON vote: %d %v %s", w.Code, w.Header(), w.Body.String())
		}
	}
}
