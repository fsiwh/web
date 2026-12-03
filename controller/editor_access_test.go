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
	expectHTTP(t, contentForm(c, member, s, url.Values{"csrf": {s.CSRF}, "name": {"Editorial display name"}}), 303)
	account, err := q.GetUser(t.Context(), 800)
	if err != nil || account.Name != "Example Chair" || account.Email != "chair@example.org" {
		t.Fatalf("editing public profile changed account: %v", err)
	}
	expectHTTP(t, contentRequest(c, "GET", "/team", nil, nil), 200, hasText("Editorial display name"))
	user := "/admin/users/" + ref
	for _, path := range []string{"/admin/users", user, user + "/reset", "/admin/users/create"} {
		expectHTTP(t, contentRequest(c, "GET", path, s, nil), 403)
	}
	for _, path := range []string{"/admin/users/create", user + "/edit", user + "/confirm", user + "/reset"} {
		expectHTTP(t, contentForm(c, path, s, url.Values{"csrf": {s.CSRF}}), 403)
	}
	for _, field := range []string{"identity", "legal", "links"} {
		path := "/admin/settings/" + field
		want := 303
		if field != "links" {
			want = 403
			expectHTTP(t, contentRequest(c, "GET", path, s, nil), 200, lacksText(`id="admin-form"`))
		}
		expectHTTP(t, contentForm(c, path, s, url.Values{"csrf": {s.CSRF}, "SocialLinksTitle": {"Editorial"}, "SocialLinksURL": {"https://example.org/editorial"}}), want)
	}
}

func TestEditorActivitiesExcludeAccountsSecurityAndDrafts(t *testing.T) {
	c, db := testApplication(t)
	if _, err := database.New(db).SetUserRole(t.Context(), database.SetUserRoleParams{ID: 900, Role: "editor"}); err != nil {
		t.Fatal(err)
	}
	s := contentSession(t, c, 900)
	store := audit.NewStore(db)
	for _, event := range []audit.Event{audit.EventAccountLogin, audit.EventExamDraftSaved, audit.Event("content.unapproved_future_event")} {
		must(t, store.Record(t.Context(), audit.Record{Time: time.Now(), Event: event, Outcome: audit.OutcomeDenied, ActorUserID: 42, Details: []slog.Attr{slog.String("content_label", "Private draft title")}}))
	}
	ctx := audit.WithRecorder(t.Context(), store)
	for range 21 {
		audit.Content(ctx, audit.EventContentNewsSaved, "Editorial news", "/news")
	}
	for _, query := range []string{"?category=account&outcome=security-only-outcome", "?page=2"} {
		w := contentRequest(c, "GET", "/admin/audit"+query, s, nil)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "21 Aktivitäten") || !strings.Contains(body, "Editorial news") || strings.Contains(body, "Private draft title") || strings.Contains(body, "security-only-outcome") || strings.Contains(body, "Kim Muster") {
			t.Errorf("editor audit visibility at %s: %d", query, w.Code)
		}
	}
	expectHTTP(t, contentRequest(c, "GET", "/admin/audit?search=Private+draft+title", s, nil), 200, hasText("0 Aktivitäten"))
	expectHTTP(t, contentRequest(c, "GET", "/admin/audit?page=3", s, nil), 404)
}
