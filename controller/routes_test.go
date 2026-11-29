package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/urls"
	"github.com/fachschaftinformatik/web/model"
)

func TestRetiredSensitiveRoutesReturnNotFound(t *testing.T) {
	c, _ := testApplication(t)
	// Keep representative former download, mutation, and token endpoints.
	for _, path := range []string{
		"/api/v1/archive/1/file", "/archive/requests/1/review", "/reset",
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
			t.Run(method+path, func(t *testing.T) {
				w := httptest.NewRecorder()
				c.ServeHTTP(w, httptest.NewRequest(method, path, nil))
				if w.Code != http.StatusNotFound || w.Header().Get("Location") != "" {
					t.Fatalf("%d Location=%q", w.Code, w.Header().Get("Location"))
				}
			})
		}
	}
}

func TestConcreteRoutePolicies(t *testing.T) {
	c, db := testApplication(t)
	b := serveBrowser(t, c)
	for _, path := range []string{"/documents/AAAAAAAAAAA", "/posts/create", "/posts/AAAAAAAAAAA/edit", "/events/create", "/exams/settings", "/exams/documents/AAAAAAAAAAA", "/exams/submissions", "/admin/settings/identity", "/admin/roles/create", "/admin/submissions/AAAAAAAAAAA/review", "/admin/programs", "/admin/regulations", "/admin/modules"} {
		b.expectGet(path, 303, headerIs("Location", "/login"))
	}
	b.login()
	for _, path := range []string{"/logout", "/posts/create", "/events/create", "/exams/settings", "/exams/submissions/create", "/admin/settings/identity", "/admin/users/create", "/admin/roles/create", "/admin/meetings/create", "/admin/programs/create", "/admin/regulations/create", "/admin/modules/create", "/admin/submissions/AAAAAAAAAAA/review", "/admin/users/AAAAAAAAAAA/confirm"} {
		b.expectPost(path, url.Values{}, 403)
	}
	setFixtureRole(t, db, 900, "editor")

	for _, path := range []string{"/admin/settings", "/admin/settings/identity", "/admin/settings/legal", "/admin/roles", "/admin/roles/create", "/admin/meetings", "/admin/meetings/create", "/admin/programs", "/admin/programs/create", "/admin/regulations", "/admin/regulations/create", "/admin/modules", "/admin/modules/create", "/admin/audit", "/admin/submissions"} {
		b.expectGet(path, 200)
	}
}

func TestCanonicalMethodContract(t *testing.T) {
	c, _ := testApplication(t)
	b := serveBrowser(t, c)
	b.login()
	for _, tc := range []struct{ method, path string }{
		{"GET", "/logout"}, {"GET", "/posts/1/vote"}, {"GET", "/posts/1/comments"}, {"GET", "/posts/1/comments/1/edit"}, {"GET", "/admin/members/1/invite"}, {"GET", "/admin/users/900/confirm"},
		{"POST", "/exams"}, {"POST", "/posts"}, {"POST", "/events"}, {"POST", "/admin/members/1"}, {"POST", "/admin/meetings/1"}, {"POST", "/admin/submissions/1"},
	} {
		code, _, h := b.request(tc.method, tc.path, "", nil)
		if code != 404 && code != 405 {
			t.Fatalf("%s %s: %d", tc.method, tc.path, code)
		}
		if h.Get("Location") != "" {
			t.Fatalf("unsupported method redirected: %s", tc.path)
		}
	}
}

func TestAccountBodyPolicyEnforcedBeforeHandler(t *testing.T) {
	c, _ := testApplication(t)
	s := contentSession(t, c, 0)
	form := url.Values{"csrf": {s.CSRF}, "email": {strings.Repeat("x", 65<<10)}}
	for _, path := range []string{"/login", "/register", "/password/forgot"} {
		t.Run(path, func(t *testing.T) { expectHTTP(t, contentForm(c, path, s, form), http.StatusBadRequest) })
	}
}

func TestUnknownRoutesIgnoreInvalidSessionCookie(t *testing.T) {
	c, _ := testApplication(t)
	r := httptest.NewRequest("GET", "/admin/legacy/42", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "invalid"})
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatalf("unknown route: %d", w.Code)
	}
}

func TestEffectiveExamFiltersSurviveModulePagination(t *testing.T) {
	c, db := testApplication(t)
	seedExamCatalogue(t, db)
	must(t, c.exams.SaveSettings(context.Background(), 900, model.ExamFilter{Programs: []string{publicRef(t, db, "programs", "1")}, Degrees: []string{"bachelor"}, Versions: []string{"2023"}}))
	for i := 200; i < 225; i++ {
		fixtureExec(t, db, `INSERT INTO exams(id,group_id,user_id,module_id,version,exam_date,access_key,mime_type,nbytes,checksum) VALUES(?,?,900,11,'2023','2026-01-01',?,'application/pdf',5,?)`, i, i, fmt.Sprint(i), fmt.Sprint(i))
	}
	seedPublicRefs(t, db)
	b := serveBrowser(t, c)
	b.login()
	moduleURL := urls.ExamModule(publicRef(t, db, "modules", "11"))
	b.expectGet(moduleURL+"?program=all&q=ignored&applied=1", 200, hasText("page=2&amp;program=all"), lacksText("q=ignored"), lacksText("applied=1"))
	b.expectGet(moduleURL+"?page=2&program=all", 200, hasText(`href="/exams/documents/`))
	b.expectGet("/exams?q=SQL&seite=2", 200, hasText("2 Module gefunden"), lacksText("q=SQL"), lacksText("seite="))
}

func TestEventPostEditorUsesLinkedEventID(t *testing.T) {
	c, db := testApplication(t)
	fixtureExec(t, db, `INSERT INTO posts(id,title,body,user_id,type) VALUES(50,'Thread for event','Discussion remains readable',900,'event'); INSERT INTO events(id,title,body,user_id,legacy_post_id) VALUES(50,'Unrelated calendar event','Other',900,NULL),(60,'Linked calendar event','Event',900,50)`)
	b := serveBrowser(t, c)
	b.login()
	postURL := urls.Post(publicRef(t, db, "posts", "50"))
	eventURL := urls.EditEvent(publicRef(t, db, "events", "60"))
	b.expectGet(postURL+"/edit", 303, headerIs("Location", eventURL))
	b.expectGet(postURL, 200, headerIs("Location", ""), hasText("Discussion remains readable"))
}

func TestCanonicalRoutesAndPagination(t *testing.T) {
	c, _ := testApplication(t)
	for _, tc := range []struct {
		method, path string
		status       int
		location     string
	}{
		{"GET", "/about/", 308, "/about"},
		{"GET", "https://untrusted.example/about/", 308, "/about"},
		{"HEAD", "/posts/?page=1&search=Go", 308, "/posts?search=Go"},
		{"GET", "/posts?page=01", 308, "/posts"},
		{"GET", "/missing/", 404, ""},
		{"GET", "/posts/0001/", 404, ""},
		{"GET", "/posts/AAAAAAAAAAB/", 404, ""},
		{"GET", "/posts?page=", 400, ""},
		{"GET", "/posts?page=0", 400, ""},
		{"GET", "/posts?page=-1", 400, ""},
		{"GET", "/posts?page=1&page=2", 400, ""},
		{"GET", "/posts?page=wat", 400, ""},
		{"GET", "/posts?page=999999", 404, ""},
		{"GET", "/events?page=999999", 404, ""},
		{"GET", "/media?page=999999", 404, ""},
		{"POST", "/about/", 404, ""},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			c.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != tc.status || w.Header().Get("Location") != tc.location {
				t.Fatalf("status=%d location=%q", w.Code, w.Header().Get("Location"))
			}
			if strings.Contains(w.Body.String(), `rel="canonical"`) {
				t.Fatal("non-success response has canonical metadata")
			}
		})
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "https://untrusted.example/about?tracking=1", nil)
	c.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `rel="canonical" href="/about"`) || strings.Contains(w.Body.String(), "untrusted.example") {
		t.Fatalf("public canonical metadata: status=%d", w.Code)
	}
}

func TestCanonicalMetadataAllowlist(t *testing.T) {
	for _, tc := range []struct{ pattern, target, want string }{
		{urls.PostsPath, "/posts?page=2&search=Go&tracking=x", "/posts?page=2&search=Go"},
		{urls.PostPattern, "/posts/m7Qp2Vx9aK4?page=2&search=Go", "/posts/m7Qp2Vx9aK4?page=2"},
		{urls.MeetingsPath, "/meetings?year=2029&tracking=x", "/meetings?year=2029"},
		{urls.ExamModulePattern, "/exams/modules/AAAAAAAAAAA?page=2&program=all", "/exams/modules/AAAAAAAAAAA?page=2&program=all"},
		{urls.LoginPath, "/login?token=secret", ""},
		{urls.EditPostPattern, "/posts/AAAAAAAAAAA/edit", ""},
		{urls.SubmissionPattern, "/exams/submissions/AAAAAAAAAAA", ""},
		{urls.AdminUserPattern, "/admin/users/AAAAAAAAAAA", ""},
	} {
		r := httptest.NewRequest("GET", tc.target, nil)
		r.Pattern = "GET " + tc.pattern
		if got := canonicalURL(r); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.target, got, tc.want)
		}
	}
}

func TestMeetingYearCanonicalAndEmptyCatalogue(t *testing.T) {
	c, _ := testApplication(t)
	for _, path := range []string{"/meetings", "/meetings?year=2029"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			w := contentRequest(c, method, path, nil, nil)
			checkHTTP(t, method+" "+path, w.Code, 303, w.Body.String(), w.Header(), headerIs("Location", "/login"), headerIs("Cache-Control", "private, no-store"))
		}
	}
	s := contentSession(t, c, 900)
	expectHTTP(t, contentRequest(c, "GET", "/meetings", s, nil), 200)
	pub := model.Publication{ID: "m-2029", Owner: "900", Date: "2029-03-04", Number: 1, Kind: "Einladung", Filename: "2029.pdf", Data: []byte("%PDF-1.4\n2029\n%%EOF")}
	must(t, c.meetings.SaveContext(t.Context(), pub))
	must(t, c.meetings.PublishContext(t.Context(), pub.ID, pub.Owner))
	expectHTTP(t, contentRequest(c, "GET", "/meetings?year=2029", s, nil), 200, hasText(`rel="canonical" href="/meetings?year=2029"`))
}
