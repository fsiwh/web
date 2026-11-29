package controller

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/model/posts"
)

func contentRequest(h http.Handler, method, path string, s *session, body io.Reader, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, body)
	if s != nil {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: s.ID})
	}
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func contentForm(h http.Handler, path string, s *session, form url.Values, headers ...string) *httptest.ResponseRecorder {
	return contentRequest(h, "POST", path, s, strings.NewReader(form.Encode()), append(headers, "Content-Type", "application/x-www-form-urlencoded")...)
}

func contentSession(t *testing.T, c *Handler, id int64) *session {
	t.Helper()
	s, err := c.identity.CreateSession(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAnnouncementAndForumSearchPagination(t *testing.T) {
	c, _ := testApplication(t)
	for _, kind := range []string{"news", "discussion"} {
		for i := range 22 {
			if _, err := c.posts.Save(t.Context(), 900, "", posts.Draft{Type: kind, Title: fmt.Sprintf("Pagination %s %02d", kind, i), Body: "Unique needle content"}, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct{ path, kind, other string }{{"/news", "news", "discussion"}, {"/posts", "discussion", "news"}} {
		for _, query := range []string{"?page=2&search=Unique+needle", "?page=2"} {
			w := contentRequest(c, "GET", tc.path+query, nil, nil)
			body := w.Body.String()
			if w.Code != 200 || !strings.Contains(body, "Seite 2 von 2") || strings.Count(body, ">Pagination "+tc.kind) != 2 || strings.Contains(body, "Pagination "+tc.other) {
				t.Fatalf("%s%s page 2: status %d, wrong page contents", tc.path, query, w.Code)
			}
			if strings.Contains(query, "search=") && !strings.Contains(body, `rel="canonical" href="`+tc.path+`?page=2&amp;search=Unique&#43;needle"`) {
				t.Fatal("canonical URL lost the search or page")
			}
		}
		for query, want := range map[string]int{"?page=3&search=Unique+needle": 404, "?page=2&search=nonexistentneedle": 404, "?search=nonexistentneedle": 200} {
			if w := contentRequest(c, "GET", tc.path+query, nil, nil); w.Code != want {
				t.Errorf("%s%s: status %d, want %d", tc.path, query, w.Code, want)
			}
		}
	}
}

func TestPublicProfilesAreUnavailable(t *testing.T) {
	c, db := testApplication(t)
	path := "/users/" + publicRef(t, db, "users", "900")
	for _, method := range []string{"GET", "HEAD"} {
		if w := contentRequest(c, method, path, nil, nil); w.Code != 404 || w.Header().Get("Location") != "" {
			t.Errorf("%s profile: %d %v", method, w.Code, w.Header())
		}
	}
}
