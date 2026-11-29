package controller

import (
	"net/url"
	"testing"
)

func TestSubmissionMailSettingsAuthorizationAndPersistence(t *testing.T) {
	b, db := identityBrowser(t)
	fixtureExec(t, db, `INSERT INTO users(id,email,name,password,role,active,verified) VALUES(1,'reviewer@portal.example.invalid','Reviewer','unused','user',1,1)`)
	seedPublicRefs(t, db)
	b.signInAs(1)
	b.expectGet("/exams/settings", 200, lacksText(`name="submission_mail"`))
	form := url.Values{"csrf": {b.csrf}, "intent": {"submission-mail"}, "submission_mail": {"on"}}
	b.expectPost("/exams/settings", form, 403)
	setFixtureRole(t, db, 1, "editor")
	b.signInAs(1)
	form.Set("csrf", b.csrf)
	b.expectGet("/exams/settings", 200, hasText(`name="submission_mail"`))
	noCSRF := url.Values{"intent": {"submission-mail"}, "submission_mail": {"on"}}
	b.expectPost("/exams/settings", noCSRF, 403)
	b.expectPost("/exams/settings", form, 303, headerIs("Location", "/exams/settings"))
	var subscribed bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM submission_mail_subscriptions WHERE user_id=1)`).Scan(&subscribed); err != nil || !subscribed {
		t.Fatal("notification preference was not persisted", err)
	}
	b.expectGet("/exams/settings", 200, hasText("checked"))
	// Saving catalogue filters is independent of the notification form.
	b.expectPost("/exams/settings", url.Values{"csrf": {b.csrf}}, 303)
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM submission_mail_subscriptions WHERE user_id=1)`).Scan(&subscribed); err != nil || !subscribed {
		t.Fatal("saving filters cleared notification preference", err)
	}
	form.Del("submission_mail")
	b.expectPost("/exams/settings", form, 303)
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM submission_mail_subscriptions WHERE user_id=1)`).Scan(&subscribed); err != nil || subscribed {
		t.Fatal("unsubscribe was not persisted", err)
	}
}
