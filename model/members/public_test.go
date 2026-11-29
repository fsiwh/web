package members

import (
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
)

func TestPublicMemberProjection(t *testing.T) {
	db := memberDB(t)
	seed(t, fixture.New(db).SeedProjectionUsers, fixture.New(db).SeedProjectionOrganization, fixture.New(db).SeedProjectionRoles, fixture.New(db).SeedProjectionAssignments)
	s := openStore(t, db)

	t.Run("public cards", func(t *testing.T) {
		want := []Group{
			{ID: "board", Title: "Vorstand", Sections: []TeamSection{{Title: "Vorstand", Members: []TeamMember{
				{Name: "Robin Example", Role: "Finance", Email: "finance@example.invalid"},
				{Name: "Alex Public", Role: "Finance", Email: "finance@example.invalid"},
			}}}},
			{ID: "departments", Title: "Referate", Sections: []TeamSection{{Title: "Sport", Members: []TeamMember{
				{Name: "Alex Public", Role: "Sport", Email: "alex-public@example.invalid"},
				{Name: "Robin Example", Role: "Sport"},
			}}}},
			{ID: "project", Title: "Projektstellen"},
		}
		got := s.Groups()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Groups() = %+v, want %+v", got, want)
		}
		for i, want := range []string{"finance@example.invalid", ""} {
			if email := got[i].Sections[0].SharedEmail(); email != want {
				t.Errorf("%s SharedEmail() = %q, want %q", got[i].ID, email, want)
			}
		}
	})

	t.Run("rename policy", func(t *testing.T) {
		for _, tt := range []struct {
			name   string
			actor  int64
			target string
			want   error
		}{
			{"ordinary account", 2, "1", ErrForbidden},
			{"deleted editor", 3, "1", ErrForbidden},
			{"unverified editor", 5, "1", ErrForbidden},
			{"inactive editor", 6, "1", ErrForbidden},
			{"deleted target", 1, "3", sql.ErrNoRows},
		} {
			t.Run(tt.name, func(t *testing.T) {
				fields, err := s.SavePublicName(t.Context(), tt.actor, tt.target, "Changed Name")
				if !errors.Is(err, tt.want) || len(fields) != 0 {
					t.Errorf("SavePublicName: fields %v, error %v; want %v", fields, err, tt.want)
				}
			})
		}
		if publicName, err := fixture.New(db).PublicName(t.Context(), 1); err != nil || publicName != "Alex Public" {
			t.Errorf("denied rename changed public name: %q, %v", publicName, err)
		}
	})

	t.Run("rename leaves account intact", func(t *testing.T) {
		if fields, err := s.SavePublicName(t.Context(), 1, "2", "  Robin Public  "); err != nil || len(fields) != 0 {
			t.Fatalf("SavePublicName: fields %v, error %v", fields, err)
		}
		want := TeamMember{Name: "Robin Public", Role: "Finance", Email: "finance@example.invalid"}
		for _, store := range []*Store{s, openStore(t, db)} {
			got := store.Groups()[0].Sections[0].Members[0]
			if got != want {
				t.Errorf("projected member = %+v, want %+v", got, want)
			}
		}
		u, err := fixture.New(db).Account(t.Context(), 2)
		if err != nil || u.Name != "Robin Example" || u.Email != "robin-login@example.invalid" || u.Role != "user" {
			t.Errorf("rename changed account identity: %+v, %v", u, err)
		}
	})
}
