package controller

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

type adminBrowser struct {
	t       *testing.T
	server  *httptest.Server
	handler *Handler
	client  *http.Client
	csrf    string
}

func serveBrowser(t *testing.T, h *Handler) *adminBrowser {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	b := newAdminBrowser(t, server)
	b.handler = h
	return b
}

func newAdminBrowser(t *testing.T, server *httptest.Server) *adminBrowser {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	return &adminBrowser{t: t, server: server, client: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (b *adminBrowser) request(method, path, contentType string, body io.Reader, headers ...string) (int, string, http.Header) {
	b.t.Helper()
	r, err := http.NewRequest(method, b.server.URL+path, body)
	must(b.t, err)
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	response, err := b.client.Do(r)
	must(b.t, err)
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	must(b.t, err)
	return response.StatusCode, string(data), response.Header
}
func (b *adminBrowser) get(path string) (int, string, http.Header) {
	return b.request("GET", path, "", nil)
}
func (b *adminBrowser) post(path string, form url.Values) (int, string, http.Header) {
	return b.request("POST", path, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
}
func csrfFrom(t *testing.T, body string) string {
	t.Helper()
	match := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(body)
	if match == nil {
		t.Fatal("missing CSRF token")
	}
	return match[1]
}
func (b *adminBrowser) login() {
	b.loginAs("admin@council.example.invalid")
}

func (b *adminBrowser) signInAs(id int64) {
	b.t.Helper()
	b.useSession(contentSession(b.t, b.handler, id))
}

func (b *adminBrowser) useSession(s *session) {
	b.t.Helper()
	b.client.Jar.SetCookies(mustURL(b.t, b.server.URL), []*http.Cookie{{Name: sessionCookie, Value: s.ID, Path: "/"}})
	b.csrf = s.CSRF
}

func (b *adminBrowser) loginAs(email string) {
	b.t.Helper()
	_, body, _ := b.get("/login")
	token := csrfFrom(b.t, body)
	status, _, headers := b.post("/login", url.Values{"email": {email}, "password": {"test password"}, "csrf": {token}})
	if status != 303 || headers.Get("Location") != "/admin" {
		b.t.Fatalf("login failed: %d", status)
	}
	_, body, _ = b.get("/admin")
	b.csrf = csrfFrom(b.t, body)
	if b.csrf == token {
		b.t.Fatal("session not rotated at login")
	}
}
func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	must(t, err)
	return u
}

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
	must(t, err)
	return s
}

type uploadFile struct {
	field, name string
	data        []byte
}

func uploadBody(t *testing.T, fields url.Values, files ...uploadFile) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for name, values := range fields {
		for _, value := range values {
			must(t, w.WriteField(name, value))
		}
	}
	for _, file := range files {
		part, err := w.CreateFormFile(file.field, file.name)
		must(t, err)
		_, err = part.Write(file.data)
		must(t, err)
	}
	must(t, w.Close())
	return &body, w.FormDataContentType()
}

func (b *adminBrowser) upload(path string, fields url.Values, data []byte) (int, string, http.Header) {
	b.t.Helper()
	var files []uploadFile
	if data != nil {
		files = append(files, uploadFile{"file", "beispiel.pdf", data})
	}
	body, kind := uploadBody(b.t, fields, files...)
	return b.request("POST", path, kind, body)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// A response check describes just the public contract a test cares about.
type responseCheck func(t *testing.T, label, body string, headers http.Header)

func hasText(snippet string) responseCheck {
	return func(t *testing.T, label, body string, _ http.Header) {
		t.Helper()
		if !strings.Contains(body, snippet) {
			t.Errorf("%s: missing %q", label, snippet)
		}
	}
}

func lacksText(snippet string) responseCheck {
	return func(t *testing.T, label, body string, _ http.Header) {
		t.Helper()
		if strings.Contains(body, snippet) {
			t.Errorf("%s: unexpected %q", label, snippet)
		}
	}
}

func headerIs(name, value string) responseCheck {
	return func(t *testing.T, label, _ string, headers http.Header) {
		t.Helper()
		if got := headers.Get(name); got != value {
			t.Errorf("%s: %s = %q, want %q", label, name, got, value)
		}
	}
}

func checkHTTP(t *testing.T, label string, got, want int, body string, headers http.Header, checks ...responseCheck) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: status = %d, want %d", label, got, want)
	}
	for _, check := range checks {
		check(t, label, body, headers)
	}
}

func (b *adminBrowser) expectGet(path string, want int, checks ...responseCheck) {
	b.t.Helper()
	got, body, headers := b.get(path)
	checkHTTP(b.t, "GET "+path, got, want, body, headers, checks...)
}

func (b *adminBrowser) expectPost(path string, form url.Values, want int, checks ...responseCheck) {
	b.t.Helper()
	got, body, headers := b.post(path, form)
	checkHTTP(b.t, "POST "+path, got, want, body, headers, checks...)
}

func expectHTTP(t *testing.T, w *httptest.ResponseRecorder, want int, checks ...responseCheck) {
	t.Helper()
	checkHTTP(t, "response", w.Code, want, w.Body.String(), w.Header(), checks...)
}
