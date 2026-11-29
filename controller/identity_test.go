package controller

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
	"github.com/fachschaftinformatik/web/internal/testobjects"
	"github.com/fachschaftinformatik/web/model/events"
	"github.com/fachschaftinformatik/web/model/exams"
	"github.com/fachschaftinformatik/web/model/media"
	"github.com/fachschaftinformatik/web/model/meetings"
	"github.com/fachschaftinformatik/web/model/members"
	"github.com/fachschaftinformatik/web/model/organization"
	"github.com/fachschaftinformatik/web/model/posts"
	"github.com/fachschaftinformatik/web/model/users"
	objectstore "github.com/fachschaftinformatik/web/storage"
	"golang.org/x/crypto/bcrypt"
)

func identityBrowser(t *testing.T) (*adminBrowser, *sql.DB) {
	return identityBrowserWithStorage(t, nil)
}

func identityBrowserWithStorage(t *testing.T, storage exams.Storage) (*adminBrowser, *sql.DB) {
	t.Helper()
	db := controllerDB(t)
	return serveBrowser(t, newTestHandler(t, db, storage)), db
}

func controllerDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := database.NewConnection(testdb.Path(t))
	must(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func newTestHandler(t *testing.T, db *sql.DB, storage exams.Storage) *Handler {
	t.Helper()
	handler, err := New(persistentServices(t, db, storage), false)
	must(t, err)
	return handler
}

func persistentServices(t *testing.T, db *sql.DB, storage exams.Storage) Services {
	t.Helper()

	content, err := json.Marshal(organization.Details{
		Name: "Example Council", FormalName: "Example Representative Body", ShortName: "Example Council", Institution: "Example University",
		City: "Example City", Street: "Example Street 1", PostalCode: "12345", Country: "Deutschland", Office: "A1",
		ContactEmail: "contact@example.org", ChairRole: "1", PublicityRole: "6", LegalUpdated: "2026-01-01",
		HostingName: "Example Host", HostingURL: "https://example.org/hosting", PrivacyURL: "https://example.org/privacy",
		SupervisionName: "Example Supervision", SupervisionURL: "https://example.org/supervision",
		PrivacyAuthorityName: "Example Privacy Authority", PrivacyAuthorityURL: "https://example.org/authority",
		SocialLinks:     []organization.Link{{Title: "Social", URL: "https://social.example.org/"}},
		ElectionLinks:   []organization.Link{{Title: "Election", URL: "https://example.org/election"}},
		RegulationLinks: []organization.Link{{Title: "Satzung der Studierendenschaft", URL: "https://example.org/rules.pdf"}},
	})
	must(t, err)
	if _, err = db.Exec(`INSERT INTO organization(id,data) VALUES(1,?) ON CONFLICT(id) DO NOTHING`, string(content)); err != nil {
		t.Fatal(err)
	}
	for _, record := range []struct {
		year int
		date string
	}{{2030, "2030-04-05"}, {2029, "2029-03-04"}, {2028, ""}} {
		file := fmt.Sprintf("%d-example.pdf", record.year)
		data := historicalTestPDF(file)
		digest := fmt.Sprintf("%x", sha256.Sum256(data))
		sources, _ := json.Marshal([]string{file})
		fixtureExec(t, db, `INSERT INTO historical_meeting_documents(file,year,number,date,kind,note,bytes,sha256,sources,blob_key) VALUES(?,?,1,?,'Einladung','',?,?,?,?) ON CONFLICT(file) DO NOTHING`, file, record.year, record.date, len(data), digest, string(sources), "meetings/historical/"+digest)
		publicRef(t, db, "historical_documents", file)
	}
	if _, err = db.Exec(`INSERT OR IGNORE INTO users(id,name,email,password,public_email,role) VALUES(800,'Example Chair','chair@example.org','!','chair@example.org','editor'); INSERT OR IGNORE INTO functions(id,group_name,title,email,position) VALUES('1','board','Vorsitz','chair@example.org',0),('6','departments','Öffentlichkeit','public@example.org',1); INSERT OR IGNORE INTO user_functions(function_id,user_id,position) VALUES('1',800,0)`); err != nil {
		t.Fatal(err)
	}
	seedPublicRefs(t, db)
	org, err := organization.NewStore(context.Background(), db)
	must(t, err)
	team, err := members.Open(context.Background(), db)
	must(t, err)
	provider, ok := storage.(objectstore.Provider)
	if !ok {
		provider = testobjects.New()
		storage = provider
	}
	meetingStore, err := meetings.NewStore(db, provider)
	must(t, err)
	return Services{Audit: audit.NewStore(db), Organization: org, Users: users.NewService(db, "https://example.org", users.DomainPolicy{Registration: []string{"students.example.invalid"}, Accounts: []string{"students.example.invalid", "council.example.invalid"}}), Exams: exams.NewService(db, storage), Members: team, Meetings: meetingStore, Posts: posts.NewService(db), Media: media.NewService(db, provider), Events: events.NewService(db, provider)}
}

func historicalTestPDF(file string) []byte { return []byte("%PDF-1.4\n" + file + "\n%%EOF") }

func TestPersistentLoginAuthorizationAndLogout(t *testing.T) {
	b, db := identityBrowser(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("existing password"), bcrypt.MinCost)
	must(t, err)
	fixtureExec(t, db, `INSERT INTO users (id,email,name,password,role,active,verified) VALUES (42,'person@council.example.invalid','Person',?,'user',1,1)`, string(hash))
	seedPublicRefs(t, db)
	_, body, _ := b.get("/login")
	if strings.Contains(body, "Demozugang") {
		t.Fatal("persistent login advertises demo credentials")
	}
	csrf := csrfFrom(t, body)
	b.expectPost("/login", url.Values{"email": {"person@council.example.invalid"}, "password": {"existing password"}}, 403)
	b.expectPost("/login", url.Values{"email": {"admin"}, "password": {"admin"}, "csrf": {csrf}}, 422)
	status, _, headers := b.post("/login", url.Values{"email": {"person@council.example.invalid"}, "password": {"existing password"}, "csrf": {csrf}})
	if status != 303 || headers.Get("Location") != "/" {
		t.Fatalf("login: %d %v", status, headers)
	}
	_, body, _ = b.get("/exams")
	rotated := csrfFrom(t, body)
	if rotated == csrf {
		t.Fatal("login did not rotate session")
	}
	if strings.Contains(body, `href="/admin"`) {
		t.Fatal("normal user sees administration link")
	}
	b.expectGet("/admin", 403)
	setFixtureRole(t, db, 42, "admin")
	b.expectGet("/admin/users", 303)
	_, body, _ = b.get("/login")
	b.expectPost("/login", url.Values{"email": {"person@council.example.invalid"}, "password": {"existing password"}, "csrf": {csrfFrom(t, body)}}, 303)
	b.expectGet("/admin/users", 200, hasText("person@council.example.invalid"))
	_, body, _ = b.get("/admin")
	rotated = csrfFrom(t, body)
	// Build a fresh handler and service, keeping only the database and browser cookie.
	handler, err := New(persistentServices(t, db, nil), false)
	must(t, err)
	restarted := httptest.NewServer(handler)
	defer restarted.Close()
	b.server = restarted
	b.expectGet("/admin", 200)
	b.expectPost("/logout", url.Values{"csrf": {rotated}}, 303)
	b.expectGet("/admin", 303, headerIs("Location", "/login"))
}

func mailTokenPath(t *testing.T, db *sql.DB, recipient, kind string) string {
	t.Helper()
	link, err := fixture.New(db).UserMailLink(t.Context(), fixture.UserMailLinkParams{Recipient: recipient, Kind: kind})
	must(t, err)
	u, err := url.Parse(link)
	must(t, err)
	return u.RequestURI()
}

func TestPersistentRegistrationAndRecoveryJourney(t *testing.T) {
	b, db := identityBrowser(t)
	const email = "kim@students.example.invalid"
	_, body, _ := b.get("/register")
	csrf := csrfFrom(t, body)
	form := url.Values{"name": {"Kim Beispiel"}, "email": {"  KIM@STUDENTS.EXAMPLE.INVALID  "}, "password": {"eight 🔐🔐🔐"}, "csrf": {csrf}}
	b.expectPost("/register", url.Values{}, 403)
	b.expectPost("/register", form, 303, headerIs("Location", "/register"))
	b.expectGet("/register", 200, hasText("Dein Konto wurde erstellt."))
	verifyPath := mailTokenPath(t, db, email, "verify")
	_, body, _ = b.get(verifyPath)
	if user, err := database.New(db).GetUserByEmail(t.Context(), email); err != nil || user.Verified != 0 {
		t.Fatal("GET consumed verification token")
	}
	u, _ := url.Parse(verifyPath)
	b.expectPost("/email/confirm", url.Values{"csrf": {csrfFrom(t, body)}, "token": {u.Query().Get("token")}}, 303, headerIs("Location", "/email/confirm"))
	_, body, _ = b.get("/password/forgot")
	b.expectPost("/password/forgot", url.Values{"csrf": {csrfFrom(t, body)}, "email": {email}}, 303, headerIs("Location", "/password/forgot"))
	b.expectGet("/password/forgot", 200, hasText("Wenn ein Konto"))
	resetPath := mailTokenPath(t, db, email, "reset")
	_, body, _ = b.get(resetPath)
	u, _ = url.Parse(resetPath)
	reset := url.Values{"csrf": {csrfFrom(t, body)}, "token": {u.Query().Get("token")}, "password": {"replacement 🔐"}}
	b.expectPost("/password/reset", reset, 303)
	b.expectPost("/password/reset", reset, 422)
	s := users.NewService(db, "https://example.org", users.DomainPolicy{Registration: []string{"students.example.invalid"}, Accounts: []string{"students.example.invalid", "council.example.invalid"}})
	if _, err := s.Login(t.Context(), email, "replacement 🔐"); err != nil {
		t.Fatal(err)
	}
}
