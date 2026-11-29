package controller

import (
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/model/users"
)

func TestGalleryManagement(t *testing.T) {
	c, db := testApplication(t, users.User{ID: 42, Name: "Member", Email: "member@students.example.invalid", Verified: true})
	seedPublicContent(t, db)
	staff, member := contentSession(t, c, 900), contentSession(t, c, 42)
	photo := publicRef(t, db, "media", "140126343856652289")
	for who, want := range map[*session]int{nil: 303, member: 403, staff: 200} {
		if w := contentRequest(c, "GET", "/media/manage", who, nil); w.Code != want {
			t.Errorf("gallery management: %d, want %d", w.Code, want)
		}
	}
	path, image := "/media/"+photo+"/visibility", "/images/"+photo+"/1200"
	for _, tc := range []struct {
		who         *session
		token, page string
		status      int
	}{{staff, "invalid", "1", 403}, {member, member.CSRF, "1", 403}, {staff, staff.CSRF, "0", 400}} {
		if w := contentForm(c, path, tc.who, url.Values{"csrf": {tc.token}, "page": {tc.page}}); w.Code != tc.status {
			t.Errorf("invalid visibility change: %d, want %d", w.Code, tc.status)
		}
	}
	if w := contentRequest(c, "GET", "/", nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), image) {
		t.Fatalf("selected homepage image missing: %d", w.Code)
	}
	if w := contentForm(c, path, staff, url.Values{"csrf": {staff.CSRF}, "page": {"2"}}); w.Code != 303 || w.Header().Get("Location") != "/media/manage?page=2&saved=1" {
		t.Fatalf("visibility redirect: %d %v", w.Code, w.Header())
	}
	if w := contentRequest(c, "GET", "/", nil, nil); w.Code != 200 || strings.Contains(w.Body.String(), image) {
		t.Fatalf("unselected image remained on homepage: %d", w.Code)
	}
	if w := contentRequest(c, "GET", "/media/"+photo, nil, nil); w.Code != 200 {
		t.Fatalf("unselected image disappeared from public viewer: %d", w.Code)
	}
}
