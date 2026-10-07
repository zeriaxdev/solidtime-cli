package main

import (
	"strings"
	"testing"
	"time"
)

func mustLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestParseInstant(t *testing.T) {
	berlin := mustLocation(t, "Europe/Berlin")
	tests := []struct {
		value string
		want  string // UTC, or "" for a usage error
	}{
		{"2026-01-15T09:00:00+01:00", "2026-01-15T08:00:00Z"}, // RFC3339 keeps its own offset
		{"2026-01-15T09:00:00Z", "2026-01-15T09:00:00Z"},
		{"2026-01-15 09:00", "2026-01-15T08:00:00Z"}, // friendly local, winter time
		{"2026-07-15 09:00", "2026-07-15T07:00:00Z"}, // friendly local, summer time
		{"2026-01-15T17:43:20", "2026-01-15T16:43:20Z"},
		{"2026-03-29 02:30", ""}, // skipped when clocks spring forward
		{"2026-10-25 02:30", ""}, // happens twice when clocks fall back
		{"2026-02-30 09:00", ""}, // not a date
		{"tomorrow at nine", ""},
	}
	for _, tc := range tests {
		t.Run(tc.value, func(t *testing.T) {
			got, err := parseInstant("from", tc.value, berlin)
			if tc.want == "" {
				if exit, _ := classify(err); exit != exitUsage {
					t.Errorf("want a usage error, got %v, %v", got, err)
				}
				return
			}
			if err != nil || got.UTC().Format(apiTimeFormat) != tc.want {
				t.Errorf("got %v, %v; want %s", got.UTC(), err, tc.want)
			}
		})
	}
}

func TestAmbiguousTimeSuggestsBothOffsets(t *testing.T) {
	_, err := parseInstant("from", "2026-10-25 02:30", mustLocation(t, "Europe/Berlin"))
	if err == nil || !strings.Contains(err.Error(), "+02:00") || !strings.Contains(err.Error(), "+01:00") {
		t.Errorf("err = %v", err)
	}
}

func TestAtClockAndDuration(t *testing.T) {
	berlin := mustLocation(t, "Europe/Berlin")
	date, _ := parseDate("date", "2026-01-15")
	start, err := atClock("start", date, "09:00", berlin)
	if err != nil || start.UTC().Format(apiTimeFormat) != "2026-01-15T08:00:00Z" {
		t.Errorf("start = %v, %v", start, err)
	}
	if _, err := atClock("start", date, "9am", berlin); err == nil {
		t.Error("9am should be rejected")
	}

	for value, want := range map[string]time.Duration{"2h": 2 * time.Hour, "1h30m": 90 * time.Minute, "45m": 45 * time.Minute, "1:30": 90 * time.Minute} {
		if got, err := parseDuration("duration", value); err != nil || got != want {
			t.Errorf("%s = %v, %v", value, got, err)
		}
	}
	for _, bad := range []string{"0m", "-1h", "1:75", "soon"} {
		if _, err := parseDuration("duration", bad); err == nil {
			t.Errorf("%s should be rejected", bad)
		}
	}
}

func TestFilterRange(t *testing.T) {
	helsinki := mustLocation(t, "Europe/Helsinki")
	now := time.Date(2026, 7, 15, 22, 30, 0, 0, time.UTC) // already the 16th in Helsinki

	start, end, err := filterRange("", "", helsinki, now, false)
	if err != nil || start.Format(time.RFC3339) != "2026-07-16T00:00:00+03:00" || end.Sub(start) != 24*time.Hour {
		t.Errorf("default range = %v..%v, %v", start, end, err)
	}
	// --to as a date is inclusive of that whole day.
	start, end, _ = filterRange("2026-01-01", "2026-01-31", helsinki, now, true)
	if start.UTC().Format(apiTimeFormat) != "2025-12-31T22:00:00Z" || end.UTC().Format(apiTimeFormat) != "2026-01-31T22:00:00Z" {
		t.Errorf("range = %v..%v", start.UTC(), end.UTC())
	}
	if _, _, err := filterRange("", "", helsinki, now, true); err == nil {
		t.Error("an explicit range must be required for bulk changes")
	}
	if _, _, err := filterRange("2026-01-31", "2026-01-01", helsinki, now, false); err == nil {
		t.Error("--to before --from must fail")
	}
	if _, _, err := filterRange("2026-01-01", "", helsinki, now, false); err == nil {
		t.Error("--from alone must fail")
	}
}
