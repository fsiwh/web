package controller

import (
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
)

func TestEditorContentAccessDoesNotGrantAccountAdministration(t *testing.T) {
	c, db := testApplication(t)
	q := database.New(db)
	if _, err := q.SetUserRole(t.Context(), database.SetUserRoleParams{ID: 900, Role: "editor"}); err != nil {
		t.Fatal(err)
	}
	s := contentSession(t, c, 900)
	ref := publicRef(t, db, "users", "800")
	member := "/admin/team/" + ref + "/edit"
	for _, path := range []string{"/admin", "/admin/roles", member} {
		w := contentRequest(c, "GET", path, s, nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), "/admin/users/") || strings.Contains(w.Body.String(), `name="email"`) {
			t.Errorf("editor content controls at %s: %d", path, w.Code)
		}
	}
	if w := contentForm(c, member, s, url.Values{"csrf": {s.CSRF}, "name": {"Editorial display name"}}); w.Code != 303 {
		t.Fatalf("public profile save: %d", w.Code)
	}
	account, err := q.GetUser(t.Context(), 800)
	if err != nil || account.Name != "Example Chair" || account.Email != "chair@example.org" {
		t.Fatalf("editing public profile changed account: %v", err)
	}
	if w := contentRequest(c, "GET", "/team", nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Editorial display name") {
		t.Fatalf("public name not persisted: %d", w.Code)
	}
	user := "/admin/users/" + ref
	for _, path := range []string{"/admin/users", user, user + "/reset", "/admin/users/create"} {
		if w := contentRequest(c, "GET", path, s, nil); w.Code != 403 {
			t.Errorf("editor account GET %s: %d", path, w.Code)
		}
	}
	for _, path := range []string{"/admin/users/create", user + "/edit", user + "/confirm", user + "/reset"} {
		if w := contentForm(c, path, s, url.Values{"csrf": {s.CSRF}}); w.Code != 403 {
			t.Errorf("editor account POST %s: %d", path, w.Code)
		}
	}
	for _, field := range []string{"identity", "legal", "links"} {
		path := "/admin/settings/" + field
		want := 303
		if field != "links" {
			want = 403
			if w := contentRequest(c, "GET", path, s, nil); w.Code != 200 || strings.Contains(w.Body.String(), `id="admin-form"`) {
				t.Errorf("editor restricted settings at %s: %d", path, w.Code)
			}
		}
		if w := contentForm(c, path, s, url.Values{"csrf": {s.CSRF}, "SocialLinksTitle": {"Editorial"}, "SocialLinksURL": {"https://example.org/editorial"}}); w.Code != want {
			t.Errorf("editor settings POST %s: %d, want %d", path, w.Code, want)
		}
	}
}

func TestEditorActivitiesExcludeAccountsSecurityAndDrafts(t *testing.T) {
	c, db := testApplication(t)
	if _, err := database.New(db).SetUserRole(t.Context(), database.SetUserRoleParams{ID: 900, Role: "editor"}); err != nil {
		t.Fatal(err)
	}
	s := contentSession(t, c, 900)
	store := audit.NewStore(db)
	for _, event := range []string{"account.login", "submission.draft_saved", "content.unapproved_future_event"} {
		if err := store.Record(t.Context(), audit.Record{Time: time.Now(), Event: event, Outcome: "security-only-outcome", ActorUserID: 42, Details: []slog.Attr{slog.String("content_label", "Private draft title")}}); err != nil {
			t.Fatal(err)
		}
	}
	ctx := audit.WithRecorder(t.Context(), store)
	for range 21 {
		audit.Content(ctx, "content.news_saved", "Editorial news", "/news")
	}
	for _, query := range []string{"?event=account.login&outcome=security-only-outcome", "?page=2"} {
		w := contentRequest(c, "GET", "/admin/audit"+query, s, nil)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "21 Aktivitäten") || !strings.Contains(body, "Editorial news") || strings.Contains(body, "Private draft title") || strings.Contains(body, "security-only-outcome") || strings.Contains(body, "Kim Muster") {
			t.Errorf("editor audit visibility at %s: %d", query, w.Code)
		}
	}
	if w := contentRequest(c, "GET", "/admin/audit?search=Private+draft+title", s, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "0 Aktivitäten") {
		t.Fatalf("editor search disclosed private drafts: %d", w.Code)
	}
	if w := contentRequest(c, "GET", "/admin/audit?page=3", s, nil); w.Code != 404 {
		t.Fatalf("editor pagination included hidden rows: %d", w.Code)
	}
}
