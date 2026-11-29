package controller

import (
	"bytes"
	"image"
	"image/png"
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/testobjects"
	"github.com/fachschaftinformatik/web/model/events"
	"github.com/fachschaftinformatik/web/model/users"
)

func TestEventPublicationWorkflow(t *testing.T) {
	c, db := testApplication(t, users.User{ID: 42, Name: "Member", Email: "member@students.example.invalid", Verified: true})
	staff, member := contentSession(t, c, 900), contentSession(t, c, 42)
	const create = "/events/create"
	for who, want := range map[*session]int{nil: 303, member: 403, staff: 200} {
		expectHTTP(t, contentRequest(c, "GET", create, who, nil), want)
	}
	var pngData bytes.Buffer
	must(t, png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 120, 200))))
	fields := url.Values{"csrf": {"invalid"}, "title": {"Sommergrillen"}, "body": {"Gemeinsam im Innenhof grillen."}, "date-day": {"30"}, "date-month": {"6"}, "date-year": {"2027"}, "time": {"17:00"}, "location": {"Innenhof"}, "cover_alt": {"Plakat zum Sommergrillen"}}
	body, kind := uploadBody(t, fields, uploadFile{"cover", "poster.png", pngData.Bytes()})
	expectHTTP(t, contentRequest(c, "POST", create, staff, body, "Content-Type", kind), 403)
	fields.Set("csrf", staff.CSRF)
	body, kind = uploadBody(t, fields, uploadFile{"cover", "poster.png", pngData.Bytes()})
	w := contentRequest(c, "POST", create, staff, body, "Content-Type", kind)
	if w.Code != 303 {
		t.Fatalf("event upload: %d", w.Code)
	}
	path := w.Header().Get("Location")
	event, err := c.events.Lookup(t.Context(), strings.TrimPrefix(path, "/events/"))
	if err != nil || event.EventDate != "2027-06-30T15:00:00Z" {
		t.Fatalf("split date did not preserve Berlin time: %q %v", event.EventDate, err)
	}
	form := url.Values{"csrf": {staff.CSRF}, "title": {fields.Get("title")}, "body": {fields.Get("body")}, "date-day": {"30"}, "date-year": {"2027"}, "time": {"17:00"}}
	expectHTTP(t, contentForm(c, path+"/edit", staff, form), 422, hasText(`id="date-error"`), hasText(`value="2027"`))
	expectHTTP(t, contentRequest(c, "GET", path, nil, nil), 200, hasText("Plakat zum Sommergrillen"), lacksText("Veranstaltung bearbeiten"))
	expectHTTP(t, contentRequest(c, "GET", path+"/cover", nil, nil), 200, headerIs("Content-Type", "image/jpeg"))
	expectHTTP(t, contentRequest(c, "GET", path+"/edit", member, nil), 403)
	expectHTTP(t, contentRequest(c, "GET", "/posts", nil, nil), 200, lacksText("Sommergrillen"))
	c.events = events.NewService(db, testobjects.New())
	expectHTTP(t, contentRequest(c, "GET", path+"/cover", nil, nil), 503, headerIs("Cache-Control", "no-store"))
}
