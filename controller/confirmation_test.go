package controller

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/model"
)

func TestResendAccountConfirmationAndMemberInvitation(t *testing.T) {
	b, db := identityBrowser(t)
	ctx := context.Background()
	fixtureExec(t, db, `INSERT INTO users(id,email,name,password,role,active,verified) VALUES
		(42,'admin@council.example.invalid','Admin','unchanged','admin',1,1),
		(43,'student@students.example.invalid','Student','unchanged','user',1,0),
		(44,'member@students.example.invalid','Member','unchanged','editor',1,0)`)
	fixtureExec(t, db, `UPDATE users SET invitation_pending=1 WHERE id=44`)
	seedPublicRefs(t, db)
	identity := b.handler.identity
	b.signInAs(42)
	for _, entry := range []struct{ id, label, path string }{{"43", "Bestätigung erneut senden", "/email/confirm"}, {"44", "Einladung erneut senden", "/invitation/accept"}} {
		path := "/admin/users/" + publicRef(t, db, "users", entry.id)
		status, body, _ := b.get(path)
		if status != 200 || !strings.Contains(body, entry.label) || !strings.Contains(body, "Passwort zurücksetzen") {
			t.Fatal("account resend action missing")
		}
		csrf := csrfFrom(t, body)
		action := path + "/confirm"
		b.expectPost(action, url.Values{}, 403)
		var previous string
		for i := 0; i < 2; i++ {
			b.expectPost(action, url.Values{"csrf": {csrf}}, 303, headerIs("Location", path))
			var link string
			must(t, db.QueryRow(`SELECT json_extract(payload,'$.link') FROM jobs WHERE kind='mail' AND json_extract(payload,'$.user_id')=CAST(? AS INTEGER) AND json_extract(payload,'$.type')='verify'`, entry.id).Scan(&link))
			u, err := url.Parse(link)
			if err != nil || u.Path != entry.path {
				t.Fatal("incorrect confirmation journey")
			}
			current := u.Query().Get("token")
			if current == previous {
				t.Fatal("resend did not rotate token")
			}
			if i == 1 {
				if err := identity.ConsumeToken(ctx, previous, "verify", ""); !errors.Is(err, model.ErrToken) {
					t.Fatal("old confirmation link remained valid")
				}
			}
			previous = current
		}
		var password string
		var verified int
		if err := db.QueryRow(`SELECT password,verified FROM users WHERE id=?`, entry.id).Scan(&password, &verified); err != nil || password != "unchanged" || verified != 0 {
			t.Fatal("resend changed account credentials or confirmation")
		}
		if entry.path == "/email/confirm" {
			must(t, identity.ConsumeToken(ctx, previous, "verify", ""))
			if _, body, _ := b.get(path); strings.Contains(body, entry.label) {
				t.Fatal("verified account still offers confirmation resend")
			}
		} else {
			if _, err := identity.Invitation(ctx, previous); err != nil {
				t.Fatal("resent member invitation cannot be opened")
			}
		}
	}
	b.expectPost("/admin/users/999/confirm", url.Values{"csrf": {b.csrf}}, 404)
	setFixtureRole(t, db, 42, "editor")
	b.signInAs(42)
	b.expectPost("/admin/users/"+publicRef(t, db, "users", "43")+"/confirm", url.Values{"csrf": {b.csrf}}, 403)
}
