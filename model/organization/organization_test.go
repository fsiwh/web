package organization

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
)

const oldRevision = "2000-01-01"

func settingsStore(t *testing.T) (*Store, *fixture.Queries) {
	t.Helper()
	db, err := database.NewConnection(testdb.Path(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := t.Context()
	q := fixture.New(db)
	for _, seed := range []func(context.Context) error{q.SeedOrganizationUsers, q.SeedOtherOrganization, q.SeedOrganizationFunctions} {
		if err := seed(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.AssignOrganizationFunction(ctx, fixture.AssignOrganizationFunctionParams{UserID: 2, FunctionID: "chair"}); err != nil {
		t.Fatal(err)
	}
	if err := q.SeedOrganizationDetails(ctx, `{
		"Name":"Example Council","FormalName":"Example Student Council","ShortName":"Council","Institution":"Example University",
		"City":"Example City","Street":"Example Street 1","PostalCode":"12345","Country":"Example Country",
		"ContactEmail":"council@example.invalid","ChairResponsibility":"chair","PublicityResponsibility":"publicity",
		"LegalUpdated":"2000-01-01","HostingName":"Example Hosting","HostingURL":"https://hosting.example.invalid",
		"PrivacyURL":"https://hosting.example.invalid/privacy","SupervisionName":"Example Supervisor","SupervisionURL":"https://supervision.example.invalid",
		"PrivacyAuthorityName":"Example Authority","PrivacyAuthorityURL":"https://authority.example.invalid",
		"SocialLinks":[{"Title":"News","URL":"https://news.example.invalid"}]
	}`); err != nil {
		t.Fatal(err)
	}
	s, err := NewStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	return s, q
}

func utcDate() string { return time.Now().UTC().Format(time.DateOnly) }

func TestOrganizationPolicyAndLegalRevision(t *testing.T) {
	const admin, editor = 1, 2
	s, _ := settingsStore(t)
	for _, tt := range []struct {
		name      string
		actor     int64
		edit      func(*Details)
		forbidden bool
		field     string
		revise    bool
	}{
		{name: "ordinary account", actor: 3, forbidden: true},
		{name: "unverified editor", actor: 4, forbidden: true},
		{name: "inactive editor", actor: 5, forbidden: true},
		{name: "deleted admin", actor: 6, forbidden: true},
		{name: "editor cannot edit identity", actor: editor, edit: func(d *Details) { d.Name = "Changed Council" }, forbidden: true},
		{name: "editor cannot edit legal links", actor: editor, edit: func(d *Details) { d.HostingURL = "https://new-host.example.invalid" }, forbidden: true},
		{name: "editor can edit links", actor: editor, edit: func(d *Details) {
			d.SocialLinks[0].URL = "https://new-news.example.invalid"
			d.ElectionLinks = []Link{{Title: "Election", URL: "https://vote.example.invalid"}}
		}},

		{name: "submitted date is ignored", actor: admin, edit: func(d *Details) { d.LegalUpdated = "1900-01-01" }},
		{name: "relative legal URL", actor: admin, edit: func(d *Details) { d.HostingURL = "/hosting" }, field: "HostingURL"},
		{name: "unsupported link scheme", actor: editor, edit: func(d *Details) { d.SocialLinks[0].URL = "ftp://news.example.invalid" }, field: "SocialLinks"},
		{name: "unknown chair", actor: editor, edit: func(d *Details) { d.ChairRole = "missing" }, field: "ChairRole"},
		{name: "chair from another organization", actor: editor, edit: func(d *Details) { d.ChairRole = "outside" }, field: "ChairRole"},
		{name: "publicity role in wrong group", actor: editor, edit: func(d *Details) { d.PublicityRole = "chair" }, field: "PublicityRole"},
		{name: "editor contact change revises legal information", actor: editor, edit: func(d *Details) { d.ContactEmail = "new@example.invalid" }, revise: true},
		{name: "admin legal change revises legal information", actor: admin, edit: func(d *Details) { d.HostingURL = "https://new-host.example.invalid" }, revise: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := s
			if tt.revise {
				store, _ = settingsStore(t)
			}
			before, draft := store.Current(), store.Current()
			if tt.edit != nil {
				tt.edit(&draft)
			}
			start := utcDate()
			fields, err := store.Save(t.Context(), tt.actor, draft)
			want := before
			switch {
			case tt.forbidden:
				if !errors.Is(err, ErrForbidden) || len(fields) != 0 {
					t.Errorf("Save: fields %v, error %v; want ErrForbidden", fields, err)
				}
			case tt.field != "":
				if err != nil || len(fields) != 1 || fields[tt.field] == "" {
					t.Errorf("Save: fields %v, error %v; want %s error", fields, err, tt.field)
				}
			default:
				if err != nil || len(fields) != 0 {
					t.Fatalf("Save: fields %v, error %v", fields, err)
				}
				want = draft
				want.LegalUpdated = before.LegalUpdated
				if tt.revise {
					date := store.Current().LegalUpdated
					if end := utcDate(); date != start && date != end {
						t.Errorf("revision = %q, want UTC date %q or %q", date, start, end)
					}
					want.LegalUpdated = date
				}
			}
			if got := store.Current(); !reflect.DeepEqual(got, want) {
				t.Errorf("Current() = %+v, want %+v", got, want)
			}
			if got, err := store.Read(t.Context()); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("Read() = %+v, %v; want %+v", got, err, want)
			}
		})
	}

	t.Run("persisted contact keys", func(t *testing.T) {
		s, q := settingsStore(t)
		d := s.Current()
		if d.ChairRole != "chair" || d.PublicityRole != "publicity" {
			t.Fatalf("legacy contacts loaded as %q, %q", d.ChairRole, d.PublicityRole)
		}
		d.ChairRole = "deputy"
		if fields, err := s.Save(t.Context(), admin, d); err != nil || len(fields) != 0 {
			t.Fatalf("Save: fields %v, error %v", fields, err)
		}
		raw, err := q.OrganizationDetails(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &fields); err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]string{"ChairResponsibility": `"deputy"`, "PublicityResponsibility": `"publicity"`, "Name": `"Example Council"`} {
			if got := string(fields[key]); got != want {
				t.Errorf("persisted %s = %s, want %s", key, got, want)
			}
		}
		for _, key := range []string{"ChairRole", "PublicityRole"} {
			if _, exists := fields[key]; exists {
				t.Errorf("introduced incompatible JSON key %s", key)
			}
		}
	})

	for _, tt := range []struct {
		name   string
		change func(context.Context, *fixture.Queries) error
		revise bool
	}{
		{name: "unchanged chair name", change: func(ctx context.Context, q *fixture.Queries) error {
			return q.SetOrganizationUserPublicName(ctx, fixture.SetOrganizationUserPublicNameParams{ID: editor, PublicName: ""})
		}},
		{name: "unlinked name", change: func(ctx context.Context, q *fixture.Queries) error {
			return q.SetOrganizationUserPublicName(ctx, fixture.SetOrganizationUserPublicNameParams{ID: 3, PublicName: "Unlinked Public Name"})
		}},
		{name: "chair name", revise: true, change: func(ctx context.Context, q *fixture.Queries) error {
			return q.SetOrganizationUserPublicName(ctx, fixture.SetOrganizationUserPublicNameParams{ID: editor, PublicName: "New Public Chair"})
		}},
		{name: "chair function email", revise: true, change: func(ctx context.Context, q *fixture.Queries) error {
			return q.SetOrganizationFunctionEmail(ctx, fixture.SetOrganizationFunctionEmailParams{ID: "chair", Email: "chair@example.invalid"})
		}},
		{name: "chair assignment added", revise: true, change: func(ctx context.Context, q *fixture.Queries) error {
			return q.AssignOrganizationFunction(ctx, fixture.AssignOrganizationFunctionParams{UserID: admin, FunctionID: "chair"})
		}},
		{name: "chair assignment removed", revise: true, change: func(ctx context.Context, q *fixture.Queries) error {
			return q.UnassignOrganizationFunction(ctx, fixture.UnassignOrganizationFunctionParams{UserID: editor, FunctionID: "chair"})
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, q := settingsStore(t)
			stale := s.Current()
			start := utcDate()
			if err := tt.change(t.Context(), q); err != nil {
				t.Fatal(err)
			}
			got, err := s.Read(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			date := got.LegalUpdated
			if end := utcDate(); tt.revise && date != start && date != end || !tt.revise && date != oldRevision {
				t.Errorf("Read revision = %q after contact change (revise: %t)", date, tt.revise)
			}
			if fields, err := s.Save(t.Context(), admin, stale); err != nil || len(fields) != 0 {
				t.Fatalf("Save: fields %v, error %v", fields, err)
			}
			if got := s.Current().LegalUpdated; got != date {
				t.Errorf("revision after unchanged save = %q, want %q", got, date)
			}
		})
	}
}
