package view

import (
	"fmt"
	"html/template"
	"io"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestPageBodyCannotReadOtherFeatureData(t *testing.T) {
	page := Page{Posts: PostsPage{Thread: &Thread{}}, Invite: InvitationPage{Value: "invite-token"}}
	for _, tc := range []struct{ page, field string }{
		{"posts", "Invite"}, {"invite", "Posts"}, {"contact", "Posts"}, {"exams", "Invite"},
	} {
		t.Run(tc.page, func(t *testing.T) {
			probe := template.Must(template.New("probe").Parse("{{ ." + tc.field + " }}"))
			if err := probe.Execute(io.Discard, pageContent(tc.page, page)); err == nil {
				t.Fatalf("%s body can access unrelated %s data", tc.page, tc.field)
			}
		})
	}
}

func TestAllPageContracts(t *testing.T) {
	renderer, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	for name := range renderer.pages {
		for _, signedIn := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/signed-in=%t", name, signedIn), func(t *testing.T) {
				t.Parallel()
				page := contractPage(name, signedIn)
				var out strings.Builder
				if err := renderer.RenderPage(&out, name, page); err != nil {
					t.Fatal(err)
				}
				body := out.String()
				if strings.Contains(body, "<no value>") || strings.Contains(body, "#ZgotmplZ") || strings.Contains(body, "<unsafe>") {
					t.Fatal("rendered missing data or unescaped content")
				}
				root, err := html.Parse(strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				var main, title int
				var walk func(*html.Node)
				walk = func(n *html.Node) {
					if n.Type == html.ElementNode {
						if n.Data == "main" {
							main++
						}
						if n.Data == "title" {
							title++
						}
					}
					for child := n.FirstChild; child != nil; child = child.NextSibling {
						walk(child)
					}
				}
				walk(root)
				if main != 1 || title != 1 {
					t.Fatalf("expected one document title and main landmark, got %d and %d", title, main)
				}
				if !strings.Contains(body, name+" &lt;unsafe&gt;") {
					t.Fatal("page title missing or replaced by another page's template")
				}
			})
		}
	}
}

func contractPage(name string, signedIn bool) Page {
	p := Page{
		Title: name + " <unsafe>", Active: name, SignedIn: signedIn, CSRF: "test-csrf",
		Organization: Organization{Name: "Testfachschaft", ShortName: "FS Test"},
	}
	post := Post{ID: "example", Title: "Beitrag <unsafe>", Body: "Ein Beitrag", Created: "2026-10-31T12:00:00Z"}
	switch name {
	case "landing":
		p.Active = "home"
		p.Home.Posts = []HomePost{HomeItem(post)}
		p.Home.Events = []Event{{ID: "event", Title: "Veranstaltung", EventDate: "2026-11-01T12:00:00Z"}}
	case "posts", "news", "profile":
		p.Community = true
		p.Posts = PostsPage{Posts: []Post{post}, CanWrite: signedIn}
	case "thread":
		p.Active, p.Community = "posts", true
		p.Posts = PostsPage{Thread: &Thread{Post: post, Replies: []Comment{{ID: "reply", Text: "Antwort", Created: post.Created}}}, CanWrite: signedIn}
	case "editor":
		p.Active, p.Community = "posts", true
		p.Editor = &ContentEditor{Action: "/posts", Draft: EditorDraft{Title: "Entwurf"}}
	case "events":
		p.Community = true
		p.Events = EventsPage{Upcoming: []Event{{ID: "event", Title: "Veranstaltung", EventDate: "2026-11-01T12:00:00Z"}}}
	case "exams", "module", "examsettings", "upload", "submission", "submissions":
		p.Active = "exams"
		if name == "module" {
			p.Exams.Module = &Module{Title: "Modul"}
		}
		if name == "submission" {
			p.Submission = &SubmissionPage{Entry: Submission{Status: "pending"}}
		}
	case "media":
		p.Community = true
	case "admin":
		p.Admin = &AdminPage{View: "index"}
		p.CanAdmin = true
	case "team", "about", "elections", "regulations", "content":
		p.About = true
		if name == "team" {
			p.Team = []TeamGroup{{ID: "project", Title: "Projekte"}}
		}
	case "sessionexpired":
		p.Active = "session-expired"
	}
	return p
}

func TestExplicitFragmentContracts(t *testing.T) {
	renderer, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := renderer.RenderFragment(&out, "exams", "results", contractPage("exams", false)); err != nil {
		t.Fatal(err)
	}
	if out.Len() == 0 || strings.Contains(out.String(), "<!doctype") || strings.Contains(out.String(), "<head>") {
		t.Fatal("results fragment must contain only result markup")
	}
	for _, target := range []struct{ page, fragment string }{
		{"exams", "layout"}, {"exams", "sidebar"}, {"posts", "results"}, {"missing", "results"},
	} {
		out.Reset()
		if err := renderer.RenderFragment(&out, target.page, target.fragment, Page{}); err == nil || out.Len() != 0 {
			t.Fatalf("unexposed fragment %s/%s should fail before writing", target.page, target.fragment)
		}
	}
}

func TestInvalidFormControls(t *testing.T) {
	renderer, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	const problem = "Bitte prüfe die Eingabe."
	for _, tc := range []struct {
		page, field, inputType string
		configure              func(*Page)
	}{
		{"login", "password", "password", func(p *Page) { p.Login.PasswordError = problem }},
		{"upload", "files", "file", func(p *Page) {
			p.Upload = UploadPage{Action: "/exams/upload", Errors: map[string]string{"files": problem}}
		}},
		{"admin", "name", "text", func(p *Page) {
			p.Admin = &AdminPage{View: "form", Action: "/admin/settings", Fields: []AdminField{{ID: "name", Label: "Name", Kind: "text", Error: problem}}}
		}},
		{"preferences", "new-password", "password", func(p *Page) {
			p.Preferences = PreferencesPage{Section: "password", Action: "/account/password", Fields: []AccountField{{ID: "new-password", Label: "Neues Passwort", Type: "password", Error: problem}}}
		}},
	} {
		t.Run(tc.page, func(t *testing.T) {
			page := contractPage(tc.page, tc.page != "login")
			tc.configure(&page)
			var out strings.Builder
			if err := renderer.RenderPage(&out, tc.page, page); err != nil {
				t.Fatal(err)
			}
			root, err := html.Parse(strings.NewReader(out.String()))
			if err != nil {
				t.Fatal(err)
			}
			var anchor, field, csrf, toggle bool
			for node := range root.Descendants() {
				attrs := make(map[string]string, len(node.Attr))
				for _, a := range node.Attr {
					attrs[a.Key] = a.Val
				}
				anchor = anchor || node.Data == "a" && attrs["href"] == "#"+tc.field && node.FirstChild != nil && node.FirstChild.Data == problem
				field = field || node.Data == "input" && attrs["id"] == tc.field && attrs["type"] == tc.inputType
				csrf = csrf || node.Data == "input" && attrs["name"] == "csrf" && attrs["type"] == "hidden" && attrs["value"] == page.CSRF
				toggle = toggle || node.Data == "button" && attrs["aria-controls"] == tc.field
			}
			if !anchor || !field || !csrf || tc.inputType == "password" && !toggle {
				t.Fatalf("invalid form: summary link=%t field=%t csrf=%t password toggle=%t", anchor, field, csrf, toggle)
			}
		})
	}
}
