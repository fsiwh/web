package meetings

import "testing"

func TestPublicationValidation(t *testing.T) {
	p := Publication{ID: "first", Owner: "1", Date: "2027-10-28", Number: 45, Kind: "Einladung", Filename: "einladung.pdf", Data: []byte("%PDF-1.4\nexample\n%%EOF")}
	for _, test := range []struct {
		field  string
		mutate func(*Publication)
	}{
		{"date", func(p *Publication) { p.Date = "2027-02-30" }},
		{"number", func(p *Publication) { p.Number = 0 }},
		{"kind", func(p *Publication) { p.Kind = "Other" }},
		{"file", func(p *Publication) { p.Data = []byte("not pdf") }},
		{"file", func(p *Publication) { p.Data = make([]byte, MaxPDFBytes+1) }},
	} {
		copy := p
		test.mutate(&copy)
		if ValidatePublication(copy)[test.field] == "" {
			t.Fatalf("missing %s validation", test.field)
		}
	}
}
