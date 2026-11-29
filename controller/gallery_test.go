package controller

import (
	"net/url"
	"testing"

	"github.com/fachschaftinformatik/web/model/users"
)

func TestGalleryManagement(t *testing.T) {
	c, db := testApplication(t, users.User{ID: 42, Name: "Member", Email: "member@students.example.invalid", Verified: true})
	fixtureExec(t, db, `INSERT INTO events(id,title) VALUES(10,'LAN Party');
INSERT INTO media(id,event_id,user_id,title,description,access_key,mime_type,nbytes,homepage_visible) VALUES(101,10,900,'Foto','Teilnehmende','101','image/jpeg',5,1);`)
	publicRef(t, db, "albums", "10")
	staff, member := contentSession(t, c, 900), contentSession(t, c, 42)
	photo := publicRef(t, db, "media", "101")
	for who, want := range map[*session]int{nil: 303, member: 403, staff: 200} {
		expectHTTP(t, contentRequest(c, "GET", "/media/manage", who, nil), want)
	}
	path, image := "/media/"+photo+"/visibility", "/images/"+photo+"/1200"
	for _, tc := range []struct {
		who         *session
		token, page string
		status      int
	}{{staff, "invalid", "1", 403}, {member, member.CSRF, "1", 403}, {staff, staff.CSRF, "0", 400}} {
		expectHTTP(t, contentForm(c, path, tc.who, url.Values{"csrf": {tc.token}, "page": {tc.page}}), tc.status)
	}
	expectHTTP(t, contentRequest(c, "GET", "/", nil, nil), 200, hasText(image))
	expectHTTP(t, contentForm(c, path, staff, url.Values{"csrf": {staff.CSRF}, "page": {"2"}}), 303, headerIs("Location", "/media/manage?page=2&saved=1"))
	expectHTTP(t, contentRequest(c, "GET", "/", nil, nil), 200, lacksText(image))
	expectHTTP(t, contentRequest(c, "GET", "/media/"+photo, nil, nil), 200)
}
