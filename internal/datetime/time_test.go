package datetime

import (
	"testing"
	"time"
)

func TestBerlinWallClockConversion(t *testing.T) {
	for _, tc := range []struct {
		name, wallClock, utc string // An empty utc means the value must be rejected.
	}{
		{"winter standard time", "2026-01-14T18:05", "2026-01-14T17:05:00Z"},
		{"summer daylight time", "2026-07-14T18:05", "2026-07-14T16:05:00Z"},
		{"Berlin midnight on the previous UTC date", "2026-07-15T00:10", "2026-07-14T22:10:00Z"},
		{"skipped spring hour", "2026-03-29T02:15", ""},
		{"repeated autumn hour", "2026-10-25T02:45", ""},
		{"ordinary hour after the autumn change", "2026-10-25T03:00", "2026-10-25T02:00:00Z"},
		{"invalid calendar date", "2026-04-31T13:00", ""},
		{"not a local minute-precision form value", "2026-07-14T18:05:00Z", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := LocalTimestamp(tc.wallClock)
			if got != tc.utc || (err != nil) != (tc.utc == "") {
				t.Errorf("LocalTimestamp(%q) = %q, %v; want %q (error: %t)", tc.wallClock, got, err, tc.utc, tc.utc == "")
			}
		})
	}

	t.Run("storage uses UTC at second precision for a non-Berlin instant", func(t *testing.T) {
		value := time.Date(2026, time.July, 14, 22, 10, 42, 987_000_000, time.FixedZone("input", -7*60*60))
		if got, want := FormatUTC(value), "2026-07-15T05:10:42Z"; got != want {
			t.Errorf("FormatUTC(%v) = %q; want %q", value, got, want)
		}
	})
}
