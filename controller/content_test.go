package controller

import (
	"bytes"
	"context"
	"io"
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/testobjects"
	"github.com/fachschaftinformatik/web/model/meetings"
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
	c.meetings, err = meetings.NewStore(db, objects)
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

func TestMeetingDocuments(t *testing.T) {
	c, db := testApplication(t)
	s := contentSession(t, c, 900)
	objects := testobjects.New()
	var err error
	c.meetings, err = meetings.NewStore(db, objects)
	must(t, err)
	records, err := c.meetings.AllContext(t.Context())
	if err != nil || len(records) == 0 || len(records[0].Documents) == 0 {
		t.Fatalf("missing historical document: %v", err)
	}
	doc := records[0].Documents[0]
	pdf := historicalTestPDF(doc.File)
	must(t, objects.Upload(t.Context(), "meetings/historical/"+doc.SHA256, bytes.NewReader(pdf), int64(len(pdf)), "application/pdf"))
	path := documentView(doc).URL()
	for _, method := range []string{"GET", "HEAD"} {
		w := contentRequest(c, method, path, nil, nil)
		if w.Code != 303 || w.Header().Get("Location") != "/login" || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("historical PDF without login: %s %d %v", method, w.Code, w.Header())
		}
	}
	w := contentRequest(c, "GET", path, s, nil)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), pdf) || w.Header().Get("Content-Type") != "application/pdf" || w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("historical PDF download: %d %v", w.Code, w.Header())
	}
}

func TestMeetingDraftUsesStableAccountOwner(t *testing.T) {
	c, _ := testApplication(t)
	p := meetings.Publication{ID: "draft", Owner: "900", Date: "2028-10-28", Number: 45, Kind: "Einladung", Filename: "einladung.pdf", Data: []byte("%PDF-1.4\nmeeting\n%%EOF")}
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

func TestMeetingYears(t *testing.T) {
	c, _ := testApplication(t)
	s := contentSession(t, c, 900)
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
