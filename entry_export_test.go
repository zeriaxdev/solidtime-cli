package main

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"
	"time"
)

func TestEntryExportHTML(t *testing.T) {
	end := "2026-11-02T10:15:00Z"
	project := "Website"
	entries := []EntryJSON{
		{ID: "running", Start: "2026-11-03T08:00:00Z", Description: "Ongoing"},
		{ID: "finished", Start: "2026-11-02T09:00:00Z", End: &end, Project: &project, Description: "Design <script>alert(1)</script>", Billable: true},
	}
	var out bytes.Buffer
	loc := time.FixedZone("EET", 2*60*60)
	if err := renderEntryExport(&out, entries, loc, "html", "2026-11-01", "2026-11-30"); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	for _, want := range []string{"2026-11-02", "11:00:00", "12:15:00", "Website", "Design &lt;script&gt;", "1.25", "1 running timer", "2026-11-30"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in HTML", want)
		}
	}
	if strings.Contains(html, "<script>") || strings.Index(html, "Design") > strings.Index(html, "Ongoing") {
		t.Error("unsafe HTML or entries not chronological")
	}
}

func TestEntryExportCSV(t *testing.T) {
	end := "2026-12-01T10:30:00Z"
	var out bytes.Buffer
	entries := []EntryJSON{{ID: "one", Start: "2026-12-01T09:00:00Z", End: &end, Description: "Fix, review\nnext", Billable: true}}
	if err := renderEntryExport(&out, entries, time.UTC, "csv", "", ""); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&out).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[1][6] != entries[0].Description || rows[1][8] != "5400" || rows[1][9] != "1.50" {
		t.Fatalf("unexpected CSV: %#v", rows)
	}
}

func TestEntryExportInvalidTime(t *testing.T) {
	var out bytes.Buffer
	if err := renderEntryExport(&out, []EntryJSON{{ID: "bad", Start: "invalid"}}, time.UTC, "html", "", ""); err == nil {
		t.Fatal("invalid timestamps must fail, not disappear from the total")
	}
}

func TestEntryExportEmpty(t *testing.T) {
	var out bytes.Buffer
	if err := renderEntryExport(&out, nil, time.UTC, "html", "", ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "No time entries match.") {
		t.Fatal("missing empty state")
	}
}
