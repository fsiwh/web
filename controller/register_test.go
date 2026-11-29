package controller

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
)

func TestRegistrationFormHTTPPolicy(t *testing.T) {
	handler, _ := testApplication(t)
	const password = "synthetic registration password"
	for _, tc := range []struct {
		name, person, email, program, anchor string
	}{
		{"invalid account fields", "", "person@council.example.invalid", "", "name"},
		{"unrecognized study program", "Testperson", "person@students.example.invalid", "unknown-program", "program_id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{"name": {tc.person}, "email": {tc.email}, "password": {password}, "program_id": {tc.program}}
			req := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			response := httptest.NewRecorder()
			handler.Register(response, req)
			body := response.Body.String()
			if response.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `href="#`+tc.anchor+`"`) || !strings.Contains(body, "Fehler: Konto erstellen") {
				t.Fatalf("invalid registration: status %d, want 422 and linked %s error", response.Code, tc.anchor)
			}
			if response.Header().Get("Cache-Control") != "no-store" || len(response.Result().Cookies()) > 0 || strings.Contains(body, password) {
				t.Fatal("registration allowed caching, set a cookie, or reflected the password")
			}
		})
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(method, "/register", nil))
		if response.Code != 200 || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("registration page unavailable or cacheable")
		}
	}
}

func TestRegistrationMapsQualificationToAccount(t *testing.T) {
	handler, db := testApplication(t)
	seedPublicContent(t, db)
	program := publicRef(t, db, "study_programs", "1")
	q := database.New(db)
	if _, err := q.CreateProgram(t.Context(), database.CreateProgramParams{ID: 4, Name: "Informatik Master"}); err != nil {
		t.Fatal(err)
	}
	fixtures := fixture.New(db)
	if err := fixtures.SeedMasterQualification(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := fixtures.SeedMasterVersion(t.Context()); err != nil {
		t.Fatal(err)
	}
	publicRef(t, db, "programs", "4")
	const email = "new@students.example.invalid"
	for _, tc := range []struct {
		name, degree, version, errorField string
	}{
		{"degree unavailable", "doctorate", "", "degree"},
		{"version belongs to bachelor", "master", "2023", "version"},
		{"valid master qualification", "master", "2024", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{"name": {"Test Person"}, "email": {email}, "password": {"synthetic registration password"}, "program_id": {program}, "degree": {tc.degree}, "version": {tc.version}}
			req := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			handler.Register(w, req)
			if tc.errorField != "" {
				if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `href="#`+tc.errorField+`"`) {
					t.Fatalf("registration = %d, want linked %s error", w.Code, tc.errorField)
				}
				return
			}
			if w.Code != http.StatusSeeOther {
				t.Fatalf("registration = %d, want redirect", w.Code)
			}
			user, err := q.GetUserByEmail(t.Context(), email)
			if err != nil || user.ProgramID == nil || *user.ProgramID != 4 {
				t.Fatalf("registration did not persist the selected qualification: %v", err)
			}
			if _, err := q.VerifyUser(t.Context(), user.ID); err != nil {
				t.Fatal(err)
			}
			settings, err := handler.exams.Settings(t.Context(), user.ID)
			if err != nil || !slices.Equal(settings.Programs, []string{program}) || !slices.Equal(settings.Degrees, []string{tc.degree}) || !slices.Equal(settings.Versions, []string{tc.version}) {
				t.Fatalf("exam defaults = %+v, %v", settings, err)
			}
		})
	}
}
