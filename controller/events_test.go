package controller

import (
	"bytes"
	"image"
	"image/png"
	"mime/multipart"
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/testobjects"
	"github.com/fachschaftinformatik/web/model/events"
	"github.com/fachschaftinformatik/web/model/users"
)

func contentUpload(t *testing.T, fields map[string]string, field, filename string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := w.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	file, err := w.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return &body, w.FormDataContentType()
}

func TestEventPublicationWorkflow(t *testing.T) {
	c, db := testApplication(t, users.User{ID: 42, Name: "Member", Email: "member@students.example.invalid", Verified: true})
	staff, member := contentSession(t, c, 900), contentSession(t, c, 42)
	const create = "/events/create"
	for who, want := range map[*session]int{nil: 303, member: 403, staff: 200} {
		if w := contentRequest(c, "GET", create, who, nil); w.Code != want {
			t.Errorf("event editor: %d, want %d", w.Code, want)
		}
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 120, 200))); err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{"csrf": "invalid", "title": "Sommergrillen", "body": "Gemeinsam im Innenhof grillen.", "date-day": "30", "date-month": "6", "date-year": "2027", "time": "17:00", "location": "Innenhof", "cover_alt": "Plakat zum Sommergrillen"}
	body, kind := contentUpload(t, fields, "cover", "poster.png", pngData.Bytes())
	if w := contentRequest(c, "POST", create, staff, body, "Content-Type", kind); w.Code != 403 {
		t.Fatalf("event without valid CSRF: %d", w.Code)
	}
	fields["csrf"] = staff.CSRF
	body, kind = contentUpload(t, fields, "cover", "poster.png", pngData.Bytes())
	w := contentRequest(c, "POST", create, staff, body, "Content-Type", kind)
	if w.Code != 303 {
		t.Fatalf("event upload: %d", w.Code)
	}
	path := w.Header().Get("Location")
	event, err := c.events.Lookup(t.Context(), strings.TrimPrefix(path, "/events/"))
	if err != nil || event.EventDate != "2027-06-30T15:00:00Z" {
		t.Fatalf("split date did not preserve Berlin time: %q %v", event.EventDate, err)
	}
	form := url.Values{"csrf": {staff.CSRF}, "title": {fields["title"]}, "body": {fields["body"]}, "date-day": {"30"}, "date-year": {"2027"}, "time": {"17:00"}}
	if w := contentForm(c, path+"/edit", staff, form); w.Code != 422 || !strings.Contains(w.Body.String(), `id="date-error"`) || !strings.Contains(w.Body.String(), `value="2027"`) {
		t.Fatalf("incomplete split date recovery: %d", w.Code)
	}
	if w := contentRequest(c, "GET", path, nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Plakat zum Sommergrillen") || strings.Contains(w.Body.String(), "Veranstaltung bearbeiten") {
		t.Fatalf("public event detail: %d", w.Code)
	}
	if w := contentRequest(c, "GET", path+"/cover", nil, nil); w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("public cover: %d %v", w.Code, w.Header())
	}
	if w := contentRequest(c, "GET", path+"/edit", member, nil); w.Code != 403 {
		t.Fatalf("member event edit: %d", w.Code)
	}
	if w := contentRequest(c, "GET", "/posts", nil, nil); w.Code != 200 || strings.Contains(w.Body.String(), "Sommergrillen") {
		t.Fatalf("calendar event appeared in the forum: %d", w.Code)
	}
	c.events = events.NewService(db, testobjects.New())
	if w := contentRequest(c, "GET", path+"/cover", nil, nil); w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unavailable event cover: %d %v", w.Code, w.Header())
	}
}
