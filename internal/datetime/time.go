package datetime

import (
	"errors"
	"time"
	_ "time/tzdata"
)

var Berlin = func() *time.Location {
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	return zone
}()

func FormatUTC(value time.Time) string { return value.UTC().Format(time.RFC3339) }

func LocalTimestamp(value string) (string, error) {
	const layout = "2006-01-02T15:04"
	date, err := time.ParseInLocation(layout, value, Berlin)
	if err != nil {
		return "", err
	}
	if date.Format(layout) != value {
		return "", errors.New("local time does not exist")
	}
	if date.Add(time.Hour).Format(layout) == value || date.Add(-time.Hour).Format(layout) == value {
		return "", errors.New("local time is ambiguous")
	}
	return FormatUTC(date), nil
}
