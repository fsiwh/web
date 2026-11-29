package controller

import (
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/model/users"
)

func TestLivePostsRoutingCSRFAndRestart(t *testing.T) {
	c, db := testApplication(t, users.User{ID: 42, Name: "Autor", Email: "author@students.example.invalid", Verified: true}, users.User{ID: 43, Name: "Other", Email: "other@students.example.invalid", Verified: true})
	author, other := contentSession(t, c, 42), contentSession(t, c, 43)
	const create = "/posts/create"
	if w := contentRequest(c, "GET", create, nil, nil); w.Code != 303 || w.Header().Get("Location") != "/login" {
		t.Fatalf("anonymous editor: %d %v", w.Code, w.Header())
	}
	form := url.Values{"title": {"Dauerhafter Forumsbeitrag"}, "body": {"Ein vollständiger Beitragstext."}}
	if w := contentForm(c, create, author, form); w.Code != 403 {
		t.Fatalf("editor without CSRF: %d", w.Code)
	}
	form.Set("csrf", author.CSRF)
	w := contentForm(c, create, author, form)
	path := w.Header().Get("Location")
	if id, ok := strings.CutPrefix(path, "/posts/"); w.Code != 303 || !ok || !publicid.Valid(id) {
		t.Fatalf("invalid public post redirect: %d %q", w.Code, path)
	}
	comment := url.Values{"text": {"Ein dauerhafter Kommentar."}}
	if w := contentForm(c, path+"/comments", author, comment); w.Code != 403 {
		t.Fatalf("comment without CSRF: %d", w.Code)
	}
	comment.Set("csrf", author.CSRF)
	if w := contentForm(c, path+"/comments", author, comment); w.Code != 303 {
		t.Fatalf("comment submit: %d", w.Code)
	}
	form.Set("csrf", other.CSRF)
	for method, w := range map[string]int{"GET": contentRequest(c, "GET", path+"/edit", other, nil).Code, "POST": contentForm(c, path+"/edit", other, form).Code} {
		if w != 403 {
			t.Errorf("other author %s edit: %d", method, w)
		}
	}
	restarted, err := New(persistentServices(t, db, nil), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{path, "/"} {
		w := contentRequest(restarted, "GET", path, nil, nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "Dauerhafter Forumsbeitrag") || (path != "/" && !strings.Contains(w.Body.String(), "Ein dauerhafter Kommentar.")) {
			t.Fatalf("restart lost content at %s: %d", path, w.Code)
		}
	}
	if _, err := database.New(db).SetUserActive(t.Context(), database.SetUserActiveParams{ID: 43, Active: 0}); err != nil {
		t.Fatal(err)
	}
	if w := contentRequest(restarted, "GET", create, other, nil); w.Code != 303 || w.Header().Get("Location") != "/login" {
		t.Fatalf("inactive account editor: %d %v", w.Code, w.Header())
	}
}
