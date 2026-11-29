package controller

import (
	"bytes"
	"context"
	"io"
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/testobjects"
	"github.com/fachschaftinformatik/web/model"
	"github.com/fachschaftinformatik/web/storage"
)

type meetingRetryBlob struct {
	*testobjects.Store
	fail bool
}

func (b *meetingRetryBlob) Upload(ctx context.Context, key string, r io.Reader, size int64, kind string) error {
	if b.fail {
		return storage.ErrNotFound
	}
	return b.Store.Upload(ctx, key, r, size, kind)
}

func TestMeetingInitialSaveFailureCanRetry(t *testing.T) {
	c, db := testApplication(t)
	s := contentSession(t, c, 900)
	objects := &meetingRetryBlob{Store: testobjects.New(), fail: true}
	var err error
	c.meetings, err = model.NewMeetings(db, objects)
	must(t, err)
	const path = "/admin/meetings/create"
	fields := url.Values{"csrf": {s.CSRF}, "day": {"28"}, "month": {"10"}, "year": {"2028"}, "number": {"45"}, "kind": {"Einladung"}}
	pdf := []byte("%PDF-1.4\nmeeting\n%%EOF")
	body, kind := uploadBody(t, fields, uploadFile{"file", "meeting.pdf", pdf})
	w := contentRequest(c, "POST", path, s, body, "Content-Type", kind)
	page := w.Body.String()
	if w.Code != 422 || !htmlContains(page, `id="admin-form" action="`+path+`"`) || !strings.Contains(page, "Die Datei wurde nicht gespeichert.") || strings.Contains(page, "wird diese Datei beibehalten") {
		t.Fatalf("failed initial upload did not offer a clean retry: %d", w.Code)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM meeting_publications").Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed save committed %d drafts: %v", count, err)
	}
	objects.fail = false
	body, kind = uploadBody(t, fields, uploadFile{"file", "meeting.pdf", pdf})
	w = contentRequest(c, "POST", path, s, body, "Content-Type", kind)
	if location := w.Header().Get("Location"); w.Code != 303 || !strings.HasSuffix(location, "/check") {
		t.Fatalf("retry: %d %q", w.Code, location)
	}
}

func TestMeetingDocumentsAndYears(t *testing.T) {
	c, _ := testApplication(t)
	s := contentSession(t, c, 900)
	for _, pub := range []model.Publication{
		{ID: "m-2030", Owner: "900", Date: "2030-04-05", Number: 1, Kind: "Einladung", Filename: "2030.pdf", Data: []byte("%PDF-1.4\n2030\n%%EOF")},
		{ID: "m-2029", Owner: "900", Date: "2029-03-04", Number: 1, Kind: "Einladung", Filename: "2029.pdf", Data: []byte("%PDF-1.4\n2029\n%%EOF")},
	} {
		must(t, c.meetings.SaveContext(t.Context(), pub))
		must(t, c.meetings.PublishContext(t.Context(), pub.ID, pub.Owner))
	}
	ref, err := c.meetings.PublicID(t.Context(), "m-2030")
	must(t, err)
	path := "/documents/" + ref
	for _, method := range []string{"GET", "HEAD"} {
		w := contentRequest(c, method, path, nil, nil)
		if w.Code != 303 || w.Header().Get("Location") != "/login" || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("meeting PDF without login: %s %d %v", method, w.Code, w.Header())
		}
	}
	for _, tc := range []struct {
		query, want string
		status      int
	}{{"", "05.04.2030", 200}, {"?year=2029", "04.03.2029", 200}, {"?year=1999", "", 404}, {"?year=invalid", "", 404}} {
		w := contentRequest(c, "GET", "/meetings"+tc.query, s, nil)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("year %q: %d, want %d and %q", tc.query, w.Code, tc.status, tc.want)
		}
	}
}

func TestMeetingDraftUsesStableAccountOwner(t *testing.T) {
	c, _ := testApplication(t)
	p := model.Publication{ID: "draft", Owner: "900", Date: "2028-10-28", Number: 45, Kind: "Einladung", Filename: "einladung.pdf", Data: []byte("%PDF-1.4\nmeeting\n%%EOF")}
	must(t, c.meetings.SaveContext(t.Context(), p))
	ref, err := c.meetings.PublicID(t.Context(), p.ID)
	must(t, err)
	owner, other := contentSession(t, c, 900), contentSession(t, c, 901)
	path := "/documents/" + ref
	w := contentRequest(c, "GET", path, owner, nil)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), p.Data) || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Disposition") != `inline; filename="dokument.pdf"` {
		t.Fatalf("new owner session cannot download draft: %d %v", w.Code, w.Header())
	}
	expectHTTP(t, contentRequest(c, "GET", path, other, nil), 404)
	check := "/admin/meetings/" + ref + "/check"
	expectHTTP(t, contentForm(c, check, other, map[string][]string{"csrf": {other.CSRF}}), 404)
	expectHTTP(t, contentForm(c, check, owner, map[string][]string{"csrf": {owner.CSRF}}), 303, headerIs("Location", "/admin/meetings"))
	if w := contentRequest(c, "GET", path, other, nil); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), p.Data) {
		t.Fatalf("published PDF unavailable to another account: %d", w.Code)
	}
}
