package controller

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/datetime"
)

func TestSessionWarningAndExtensionPolicy(t *testing.T) {
	handler, db := testApplication(t)
	b := serveBrowser(t, handler)
	b.expectGet("/session", 401)
	b.login()
	_, body, _ := b.get("/admin")
	if !strings.Contains(body, `id="session-warning"`) || !strings.Contains(body, `aria-live="polite"`) {
		t.Fatal("accessible warning missing")
	}
	b.expectGet("/login", 200, lacksText(`id="session-warning"`))
	near := datetime.FormatUTC(time.Now().Add(time.Minute))
	fixtureExec(t, db, "UPDATE web_sessions SET idle_expires_at=? WHERE user_id=900", near)
	status, body, _ := b.get("/session")
	if status != 200 {
		t.Fatal("status unavailable")
	}
	var before struct{ Deadline, Absolute, Now int64 }
	must(t, json.Unmarshal([]byte(body), &before))
	if before.Deadline-before.Now > 61_000 {
		t.Fatal("background status extended session")
	}
	b.expectPost("/session/extend", url.Values{"csrf": {"invalid"}}, 403)
	status, body, _ = b.post("/session/extend", url.Values{"csrf": {b.csrf}})
	if status != 200 {
		t.Fatalf("extension failed: %d", status)
	}
	var after struct{ Deadline, Absolute, Now int64 }
	must(t, json.Unmarshal([]byte(body), &after))
	if after.Deadline-after.Now < 29*60_000 || after.Absolute != before.Absolute {
		t.Fatal("incorrect extension limits")
	}
	fixtureExec(t, db, "UPDATE web_sessions SET idle_expires_at='2000-01-01T00:00:00Z' WHERE user_id=900")
	b.expectGet("/session", 401)
	b.expectGet("/admin", 303, headerIs("Location", "/login"))
	b.expectGet("/session/expired", 200, hasText("Deine Sitzung ist abgelaufen"), hasText("Erneut anmelden"))
}
