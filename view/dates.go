package view

import (
	"strings"
	"time"

	"github.com/fachschaftinformatik/web/internal/datetime"
)

type datePart struct {
	ID, Label, Value, Width string
	Invalid                 bool
}

func dateParts(day, month, year string, invalid func(string) bool) []datePart {
	return []datePart{
		{"day", "Tag", day, "2", invalid("day")},
		{"month", "Monat", month, "2", invalid("month")},
		{"year", "Jahr", year, "4", invalid("year")},
	}
}

type dateControl struct {
	ID, Label, Hint, Error string
	Parts                  []datePart
	PrefixedNames          bool // Also marks controls invalid with aria-invalid.
	DescribeEachError      bool
}

func (e ContentEditor) DateControl() dateControl {
	var fields [3]string
	copy(fields[:], strings.SplitN(e.Draft.Date, ".", 4))
	problem := e.Error("date")
	return dateControl{"date", "Datum (optional)", "Zum Beispiel 30 1 2027", problem,
		dateParts(fields[0], fields[1], fields[2], func(string) bool { return problem != "" }), true, false}
}

func (u UploadPage) DateControl() dateControl {
	return dateControl{"date", "Prüfungsdatum", "", u.Errors["date"], u.DateParts(), true, true}
}

func (f AdminField) DateControl() dateControl {
	return dateControl{ID: f.ID, Parts: dateParts(f.Day, f.Month, f.Year, f.DatePartInvalid)}
}

const displayLocale = "de-DE"

type dateStyle int

const (
	dateStyleDate dateStyle = iota
	dateStyleEvent
	dateStylePosted
)

// Locale controls formatting; the display timezone is configured independently.
// Add another locale's layouts here without changing persisted UTC timestamps.
var dateLayouts = map[string][3]string{
	"de-DE": {"02.01.2006", "02.01.2006, 15:04 Uhr", "15:04 Uhr am 02.01.2006"},
}

func formatDate(value, locale string, style dateStyle) string {
	layouts, ok := dateLayouts[locale]
	if !ok {
		return ""
	}
	date, err := time.Parse(time.RFC3339, value)
	if err == nil {
		return date.In(datetime.Berlin).Format(layouts[style])
	}
	// A calendar date has no timezone and must not move to another day.
	date, err = time.Parse(time.DateOnly, value)
	if err != nil {
		return ""
	}
	return date.Format(layouts[dateStyleDate])
}

// ScheduleFields converts persisted UTC into the local event editor fields.
func ScheduleFields(value string) (string, string) {
	if date, err := time.Parse(time.RFC3339, value); err == nil {
		date = date.In(datetime.Berlin)
		return date.Format(dateLayouts[displayLocale][dateStyleDate]), date.Format("15:04")
	}
	return formatDate(value, displayLocale, dateStyleDate), ""
}
