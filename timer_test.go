package main

import (
	"testing"
	"time"
)

func TestElapsedAndFormatDuration(t *testing.T) {
	now := time.Date(2026, 7, 15, 14, 30, 0, 0, time.UTC)
	entry := TimeEntry{Start: "2026-07-15T13:25:00Z"}

	if got := elapsed(entry, now); got != 65*time.Minute {
		t.Errorf("elapsed = %v, want 65m", got)
	}
	if got := formatDuration(elapsed(entry, now)); got != "1:05" {
		t.Errorf("formatDuration = %q, want 1:05", got)
	}
	// An unparseable start must not render as a wild duration.
	if got := elapsed(TimeEntry{Start: "nonsense"}, now); got != 0 {
		t.Errorf("elapsed on bad start = %v, want 0", got)
	}
	// Clock skew between machine and server should floor at zero, not go negative.
	if got := formatDuration(-5 * time.Minute); got != "0:00" {
		t.Errorf("negative duration = %q, want 0:00", got)
	}
}
