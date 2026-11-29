package content_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/content"
)

func TestRichTextAndContentValidation(t *testing.T) {
	t.Run("sanitize", func(t *testing.T) {
		for _, tt := range []struct {
			name, input  string
			want, absent []string
		}{
			{"headings", `<h2>Programm</h2><h3>Vorträge</h3>`, []string{"<h2>Programm</h2>", "<h3>Vorträge</h3>"}, nil},
			{"emphasis", `<p><strong>Wichtig</strong>, <em>bitte</em></p>`, []string{"<strong>Wichtig</strong>", "<em>bitte</em>"}, nil},
			{"list", `<ul><li>Austausch</li></ul>`, []string{"<ul>", "<li>Austausch</li>"}, nil},
			{"quote", `<blockquote>Ein Zitat</blockquote>`, []string{"<blockquote>Ein Zitat</blockquote>"}, nil},
			{"link", `<a href="https://example.org">Quelle</a>`, []string{`href="https://example.org"`, `rel="nofollow"`, ">Quelle</a>"}, nil},
			{"unsupported heading", `<h1>Seitentitel</h1>`, []string{"Seitentitel"}, []string{"<h1"}},
			{"image", `<img src="https://example.org/photo.png" alt="Foto">`, nil, []string{"<img"}},
			{"attributes", `<h2 style="color:red" onclick="">Programm</h2>`, []string{"Programm"}, []string{"style=", "onclick="}},
			{"script element", `<p>Programm</p><script type="text/plain">Editor metadata</script>`, []string{"Programm"}, []string{"<script", "Editor metadata"}},
			{"unsupported scheme", `<a href="ftp://example.org/file">Datei</a>`, []string{"Datei"}, []string{"href="}},
			{"executable scheme", `<a href="javascript:">Datei</a>`, []string{"Datei"}, []string{"href="}},
			{"relative link", `<a href="/events">Events</a>`, []string{"Events"}, []string{"href="}},
			{"malformed URL", `<a href="https://example.org/%ZZ">Quelle</a>`, []string{"Quelle"}, []string{"href="}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				checkMarkup(t, content.SanitizeRichText(tt.input), tt.want, tt.absent)
			})
		}
	})

	t.Run("markdown", func(t *testing.T) {
		for _, tt := range []struct {
			name, input  string
			want, absent []string
		}{
			{"emphasis", "**Wichtig**, *bitte*", []string{"<strong>Wichtig</strong>", "<em>bitte</em>"}, nil},
			{"list", "- Austausch", []string{"<ul>", "<li>Austausch</li>"}, nil},
			{"line break", "Vortrag\nDiskussion", []string{"Vortrag<br", "Diskussion"}, nil},
			{"link", "[Programm](https://example.org/event)", []string{`href="https://example.org/event"`, ">Programm</a>"}, nil},
			{"raw HTML", "Programm\n\n<p>Raw HTML</p>", []string{"Programm"}, []string{"Raw HTML"}},
			{"generated markup uses allowlist", "# Programm", []string{"Programm"}, []string{"<h1"}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				checkMarkup(t, content.MarkdownRichText(tt.input), tt.want, tt.absent)
			})
		}
	})

	t.Run("plain conversion", func(t *testing.T) {
		const link = `<a href="https://example.org">Quelle</a>`
		for _, tt := range []struct {
			name        string
			convert     func(string) string
			input, want string
		}{
			{"editable link keeps destination", content.RichTextPlain, link, "Quelle (https://example.org)"},
			{"identical label is not repeated", content.RichTextPlain, `<a href="https://example.org">https://example.org</a>`, "https://example.org"},
			{"visible text omits destination", content.RichTextVisible, link, "Quelle"},
			{"blank editor", content.RichTextPlain, `<p>&nbsp;</p><ul><li><br></li></ul>`, ""},
			{"block separation", content.RichTextVisible, `<h2>Programm</h2><p>Vortrag &amp; Diskussion</p>`, "Programm\n\nVortrag & Diskussion"},
		} {
			t.Run(tt.name, func(t *testing.T) {
				if got := tt.convert(tt.input); got != tt.want {
					t.Errorf("got %q, want %q", got, tt.want)
				}
			})
		}
		t.Run("literal HTML and line break", func(t *testing.T) {
			got := content.PlainRichText("<em>literal</em>\r\nsecond line")
			checkMarkup(t, got, []string{"&lt;em&gt;literal&lt;/em&gt;", "<br", "second line"}, []string{"<em", "\r"})
		})
	})

	t.Run("text validation", func(t *testing.T) {
		const title, body = "Termin", "Vortrag und Diskussion"
		const titleLength = "Der Titel muss zwischen 3 und 255 Zeichen lang sein."
		for _, tt := range []struct {
			name, title, body string
			want              []content.FieldError
		}{
			{"trimmed minimum", "\tÄÖÜ ", " 1234567890\n", nil},
			{"Unicode maximum", strings.Repeat("ä", 255), strings.Repeat("界", 10000), nil},
			{"blank fields", " \t", "\n ", []content.FieldError{{Field: "title", Message: "Bitte gib einen Titel an."}, {Field: "body", Message: "Gib einen Beitragstext ein."}}},
			{"short title", "ÄÖ", body, []content.FieldError{{Field: "title", Message: titleLength}}},
			{"long title", strings.Repeat("a", 256), body, []content.FieldError{{Field: "title", Message: titleLength}}},
			{"short body", title, "123456789", []content.FieldError{{Field: "body", Message: "Der Beitragstext muss mindestens 10 Zeichen lang sein."}}},
			{"long body", title, strings.Repeat("a", 10001), []content.FieldError{{Field: "body", Message: "Der Beitragstext darf höchstens 10.000 Zeichen lang sein."}}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				if got := content.ValidateText(tt.title, tt.body); !slices.Equal(got, tt.want) {
					t.Errorf("ValidateText() = %+v, want %+v", got, tt.want)
				}
			})
		}
	})

	t.Run("schedule validation", func(t *testing.T) {
		for _, tt := range []struct {
			name, date, clock string
			want              []content.FieldError
		}{
			{"optional", "", "", nil},
			{"date only", "30.01.2027", "", nil},
			{"trimmed date and time", " 30.01.2027 ", " 17:00 ", nil},
			{"invalid date", "31.02.2027", "", []content.FieldError{{Field: "date", Message: "Gib ein gültiges Datum ein, zum Beispiel 30.01.2027."}}},
			{"invalid time", "30.01.2027", "24:00", []content.FieldError{{Field: "time", Message: "Gib eine gültige Uhrzeit ein, zum Beispiel 17:00."}}},
			{"time requires date", "", "17:00", []content.FieldError{{Field: "date", Message: "Gib auch das Datum der Veranstaltung ein."}}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				if got := content.ValidateSchedule(tt.date, tt.clock); !slices.Equal(got, tt.want) {
					t.Errorf("ValidateSchedule(%q, %q) = %+v, want %+v", tt.date, tt.clock, got, tt.want)
				}
			})
		}
	})
}

func checkMarkup(t *testing.T, got string, want, absent []string) {
	t.Helper()
	for _, part := range want {
		if !strings.Contains(got, part) {
			t.Errorf("output %q is missing %q", got, part)
		}
	}
	for _, part := range absent {
		if strings.Contains(got, part) {
			t.Errorf("output %q contains unexpected %q", got, part)
		}
	}
}
