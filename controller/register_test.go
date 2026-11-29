package controller

import (
	"net/url"
	"slices"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
)

func TestRegistrationMapsQualificationToAccount(t *testing.T) {
	handler, db := testApplication(t)
	seedExamCatalogue(t, db)
	s := contentSession(t, handler, 0)
	program := publicRef(t, db, "study_programs", "1")
	q := database.New(db)
	if _, err := q.CreateProgram(t.Context(), database.CreateProgramParams{ID: 4, Name: "Informatik Master"}); err != nil {
		t.Fatal(err)
	}
	fixtures := fixture.New(db)
	must(t, fixtures.SeedMasterQualification(t.Context()))
	must(t, fixtures.SeedMasterVersion(t.Context()))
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
			form.Set("csrf", s.CSRF)
			w := contentForm(handler, "/register", s, form)
			if tc.errorField != "" {
				expectHTTP(t, w, 422, hasText(`href="#`+tc.errorField+`"`))
				return
			}
			expectHTTP(t, w, 303, headerIs("Location", "/register"))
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
