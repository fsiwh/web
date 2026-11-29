package controller

import (
	"net/url"
	"strings"
	"testing"
)

func TestAccountFormHTTPPolicy(t *testing.T) {
	c, _ := testApplication(t)
	s := contentSession(t, c, 0)
	const password = "synthetic account password"
	for _, tc := range []struct {
		name, path string
		form       url.Values
		message    string
	}{
		{"login empty", "/login", nil, "Gib deine E-Mail-Adresse ein."},
		{"missing password", "/login", url.Values{"email": {"name@students.example.invalid"}}, "Gib dein Passwort ein."},
		{"unknown user", "/login", url.Values{"email": {"name@students.example.invalid"}, "password": {password}}, "E-Mail-Adresse oder Passwort ist falsch."},
		{"forgot empty", "/password/forgot", nil, "Gib deine E-Mail-Adresse ein."},
		{"invalid email", "/password/forgot", url.Values{"email": {"not-an-email"}}, "Gib eine vollständige E-Mail-Adresse ein"},
		{"other domain", "/password/forgot", url.Values{"email": {"person@example.org"}}, "Verwende eine E-Mail-Adresse mit"},
		{"lookalike domain", "/password/forgot", url.Values{"email": {"person@council.example.invalid.example.org"}}, "Verwende eine E-Mail-Adresse mit"},
		{"missing name", "/register", url.Values{"email": {"person@council.example.invalid"}, "password": {password}}, `href="#name"`},
		{"unknown programme", "/register", url.Values{"name": {"Testperson"}, "email": {"person@students.example.invalid"}, "password": {password}, "program_id": {"unknown-program"}}, `href="#program_id"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.form == nil {
				tc.form = url.Values{}
			}
			tc.form.Set("csrf", s.CSRF)
			w := contentForm(c, tc.path, s, tc.form)
			title := map[string]string{"/login": "Anmelden", "/register": "Konto erstellen", "/password/forgot": "Passwort vergessen"}[tc.path]
			expectHTTP(t, w, 422, headerIs("Cache-Control", "no-store"), hasText("Fehler: "+title), hasText("govuk-error-summary"), hasText(tc.message), lacksText(password))
			if tc.path == "/password/forgot" && !strings.Contains(w.Body.String(), `href="#email"`) {
				t.Error("missing link to the invalid email field")
			}
			if len(w.Result().Cookies()) > 0 {
				t.Error("validation replaced the anonymous session")
			}
		})
	}
	for _, address := range []string{"person@students.example.invalid", "person@council.example.invalid", "  Person@COUNCIL.EXAMPLE.INVALID  "} {
		w := contentForm(c, "/password/forgot", s, url.Values{"csrf": {s.CSRF}, "email": {address}})
		expectHTTP(t, w, 303, headerIs("Location", "/password/forgot"), headerIs("Cache-Control", "no-store"), headerIs("Set-Cookie", ""))
	}
	// Use a fresh session so a prior POST's receipt cannot replace the form.
	expectHTTP(t, contentRequest(c, "GET", "/password/forgot", nil, nil), 200, hasText("Link anfordern"), headerIs("Cache-Control", "no-store"))
	for _, method := range []string{"GET", "HEAD"} {
		expectHTTP(t, contentRequest(c, method, "/register", nil, nil), 200, headerIs("Cache-Control", "no-store"))
	}
}
