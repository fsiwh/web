package controller

import (
	"maps"
	"testing"

	"github.com/fachschaftinformatik/web/view"
)

func TestDateInputValidation(t *testing.T) {
	const (
		invalidDate = "Gib ein gültiges Prüfungsdatum ein."
		invalidYear = "Gib beim Prüfungsdatum ein vierstelliges Jahr ein."
	)
	for _, test := range []struct {
		name                  string
		day, month, year      string
		wantDate, wantMessage string
		wantInvalid           []string
	}{
		{"numeric date", "7", "3", "2026", "2026-03-07", "", nil},
		{"German month", "27", "März", "2026", "2026-03-27", "", nil},
		{"German abbreviation", "27", "MRZ.", "2026", "2026-03-27", "", nil},
		{"leap day", "29", "02", "2024", "2024-02-29", "", nil},
		{"leap century", "29", "Februar", "2000", "2000-02-29", "", nil},
		{"non-leap century", "29", "Feb.", "1900", "", invalidDate, []string{"day", "month", "year"}},
		{"short month", "31", "4", "2026", "", invalidDate, []string{"day", "month", "year"}},
		// Pacific/Apia skipped this day locally, but it was a valid UTC date.
		{"date independent of local timezone", "30", "12", "2011", "2011-12-30", "", nil},
		{"lowest positive year", "1", "1", "0001", "0001-01-01", "", nil},
		{"highest four-digit year", "31", "12", "9999", "9999-12-31", "", nil},
		{"day out of range", "0", "3", "2026", "", invalidDate, []string{"day"}},
		{"month out of range", "27", "13", "2026", "", invalidDate, []string{"month"}},
		{"short year", "27", "3", "26", "", invalidYear, []string{"year"}},
		{"year zero", "1", "1", "0000", "", invalidYear, []string{"year"}},
		{"year message takes precedence", "32", "unknown", "26", "", invalidYear, []string{"day", "month", "year"}},
		{"missing month", "27", "", "2026", "", "Ergänze beim Prüfungsdatum: Monat.", []string{"month"}},
		{"missing day and year", "", "3", "", "", "Ergänze beim Prüfungsdatum: Tag und Jahr.", []string{"day", "year"}},
		{"empty date", "", "", "", "", "Gib das Prüfungsdatum ein.", []string{"day", "month", "year"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := view.DateInput{Day: test.day, Month: test.month, Year: test.year, Invalid: map[string]bool{"day": true, "month": true, "year": true}}
			date, message := parseDate(&d)
			if date != test.wantDate || message != test.wantMessage {
				t.Errorf("parseDate(%q, %q, %q) = %q, %q; want %q, %q", test.day, test.month, test.year, date, message, test.wantDate, test.wantMessage)
			}
			if d.Day != test.day || d.Month != test.month || d.Year != test.year {
				t.Errorf("retained input = %q, %q, %q; want %q, %q, %q", d.Day, d.Month, d.Year, test.day, test.month, test.year)
			}
			wantInvalid := make(map[string]bool, len(test.wantInvalid))
			for _, field := range test.wantInvalid {
				wantInvalid[field] = true
			}
			if !maps.Equal(d.Invalid, wantInvalid) {
				t.Errorf("invalid fields = %v; want %v", d.Invalid, wantInvalid)
			}
		})
	}
}
