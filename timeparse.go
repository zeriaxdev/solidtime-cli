package main

import (
	"strconv"
	"strings"
	"time"
)

// localLayouts are the friendly forms accepted wherever a timestamp is. They
// are read in the configured timezone; RFC3339 input carries its own offset.
var localLayouts = []string{
	"2006-01-02 15:04",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04",
	"2006-01-02T15:04:05",
}

const timestampHelp = `RFC3339 ("2026-01-15T09:00:00+01:00") or local "2026-01-15 09:00"`

// parseInstant reads a point in time from flag value. RFC3339 is exact; the
// friendly local forms are resolved in loc and must name a real, unambiguous
// local time.
func parseInstant(flag, value string, loc *time.Location) (time.Time, error) {
	value = strings.TrimSpace(value)
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t, nil
	}
	for _, layout := range localLayouts {
		parsed, err := time.Parse(layout, value)
		if err != nil {
			continue
		}
		return wallClock(flag, value, parsed, loc)
	}
	return time.Time{}, usageErrorf("--%s %q: expected %s", flag, value, timestampHelp)
}

// wallClock places a parsed wall-clock reading (whose own zone is ignored) in
// loc. Around a DST change a local time can be skipped or happen twice; both
// are refused instead of silently picking an instant.
func wallClock(flag, value string, wall time.Time, loc *time.Location) (time.Time, error) {
	t := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), 0, loc)
	const layout = "2006-01-02 15:04:05"
	want := wall.Format(layout)

	if t.Format(layout) != want {
		return time.Time{}, usageErrorf("--%s %q does not exist in %s (the clocks skip it for daylight saving time); pass RFC3339 with an explicit offset",
			flag, value, loc)
	}
	_, before := t.Add(-24 * time.Hour).Zone()
	_, after := t.Add(24 * time.Hour).Zone()
	if shift := time.Duration(before-after) * time.Second; shift != 0 {
		for _, other := range []time.Time{t.Add(shift), t.Add(-shift)} {
			if other.Format(layout) == want && !other.Equal(t) {
				return time.Time{}, usageErrorf("--%s %q happens twice in %s (daylight saving time ends); pass RFC3339 with an explicit offset, e.g. %s or %s",
					flag, value, loc, earliest(t, other).Format(time.RFC3339), latest(t, other).Format(time.RFC3339))
			}
		}
	}
	return t, nil
}

func earliest(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// parseDate reads YYYY-MM-DD.
func parseDate(flag, value string) (time.Time, error) {
	date, err := time.Parse(time.DateOnly, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}, usageErrorf("--%s %q: expected a date like 2026-01-15", flag, value)
	}
	return date, nil
}

// atClock combines a date with an HH:MM or HH:MM:SS clock time in loc.
func atClock(flag string, date time.Time, clock string, loc *time.Location) (time.Time, error) {
	clock = strings.TrimSpace(clock)
	var parsed time.Time
	var err error
	for _, layout := range []string{"15:04", "15:04:05"} {
		if parsed, err = time.Parse(layout, clock); err == nil {
			break
		}
	}
	if err != nil {
		return time.Time{}, usageErrorf("--%s %q: expected a time like 09:00 or 17:45:30", flag, clock)
	}
	wall := time.Date(date.Year(), date.Month(), date.Day(), parsed.Hour(), parsed.Minute(), parsed.Second(), 0, time.UTC)
	return wallClock(flag, date.Format(time.DateOnly)+" "+clock, wall, loc)
}

// parseDuration accepts Go durations ("2h", "1h30m", "45m") and clock style "1:30".
func parseDuration(flag, value string) (time.Duration, error) {
	value = strings.TrimSpace(value)
	var d time.Duration
	if hours, minutes, ok := strings.Cut(value, ":"); ok {
		h, errH := strconv.Atoi(hours)
		m, errM := strconv.Atoi(minutes)
		if errH != nil || errM != nil || h < 0 || m < 0 || m > 59 {
			return 0, usageErrorf("--%s %q: expected a duration like 2h, 1h30m, 45m or 1:30", flag, value)
		}
		d = time.Duration(h)*time.Hour + time.Duration(m)*time.Minute
	} else {
		parsed, err := time.ParseDuration(value)
		if err != nil {
			return 0, usageErrorf("--%s %q: expected a duration like 2h, 1h30m, 45m or 1:30", flag, value)
		}
		d = parsed
	}
	if d <= 0 {
		return 0, usageErrorf("--%s must be longer than zero", flag)
	}
	return d, nil
}

// parseRangeBound reads a --from/--to filter: a date (the whole day in loc) or
// any timestamp parseInstant accepts. A date as the upper bound is inclusive, so
// it resolves to the start of the following day.
func parseRangeBound(flag, value string, loc *time.Location, upper bool) (time.Time, error) {
	if date, err := time.Parse(time.DateOnly, strings.TrimSpace(value)); err == nil {
		if upper {
			date = date.AddDate(0, 0, 1)
		}
		// Midnight can itself be skipped by DST in a few zones; take the first
		// instant of that local day rather than refusing a plain date.
		return time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc), nil
	}
	t, err := parseInstant(flag, value, loc)
	if err != nil {
		return time.Time{}, usageErrorf("--%s %q: expected a date like 2026-01-15 or %s", flag, value, timestampHelp)
	}
	return t, nil
}

// filterRange turns --from/--to into a half-open [start, end) instant range.
// With neither, it is today in loc. requireExplicit refuses that default, for
// commands where an implicit range would be dangerous.
func filterRange(from, to string, loc *time.Location, now time.Time, requireExplicit bool) (time.Time, time.Time, error) {
	if from == "" && to == "" {
		if requireExplicit {
			return time.Time{}, time.Time{}, usageErrorf("pass --from and --to: bulk changes never default to a date range")
		}
		today := now.In(loc)
		start := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)
		return start, start.AddDate(0, 0, 1), nil
	}
	if from == "" || to == "" {
		return time.Time{}, time.Time{}, usageErrorf("--from and --to must be given together")
	}
	start, err := parseRangeBound("from", from, loc, false)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	end, err := parseRangeBound("to", to, loc, true)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if !end.After(start) {
		return time.Time{}, time.Time{}, usageErrorf("--to must be after --from")
	}
	return start, end, nil
}
