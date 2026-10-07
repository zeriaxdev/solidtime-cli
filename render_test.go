package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRenderTableTotalsOnlyVisibleRows(t *testing.T) {
	rows := []Row{
		{Label: "Alpha", Seconds: 3600, Amount: 100},
		{Label: "Beta", Seconds: 1800, Amount: 50},
	}
	var buf bytes.Buffer
	renderTable(&buf, rows, "2026-07-01 .. 2026-07-31", "$", true, false)

	out := buf.String()
	if !strings.Contains(out, "1.50 h") {
		t.Errorf("total hours missing from:\n%s", out)
	}
	if !strings.Contains(out, "$150.00") {
		t.Errorf("total amount missing from:\n%s", out)
	}
}

func TestRenderPlainIsUnstyled(t *testing.T) {
	rows := []Row{
		{Label: "Acme", Seconds: 3600, Amount: 120, Color: "#ff0000", Sub: []Row{
			{Label: "Alpha", Seconds: 3600, Amount: 120},
		}},
	}
	var buf bytes.Buffer
	renderPlain(&buf, rows, true)

	want := "Acme\t1.00\t120.00\nAcme/Alpha\t1.00\t120.00\n"
	if got := buf.String(); got != want {
		t.Errorf("renderPlain =\n%q\nwant\n%q", got, want)
	}
	if strings.Contains(buf.String(), "\x1b") {
		t.Error("plain output must never contain escape codes")
	}
}

func TestTotalOfSumsOnlyTopLevel(t *testing.T) {
	rows := []Row{
		{Label: "Acme", Seconds: 9000, Amount: 300, Sub: []Row{
			{Label: "Alpha", Seconds: 3600, Amount: 120},
			{Label: "Beta", Seconds: 5400, Amount: 180},
		}},
		{Label: "Globex", Seconds: 1800, Amount: 60},
	}
	// Sub-rows are already inside their parent; counting them would double the invoice.
	if got := totalOf(rows); got.Seconds != 10800 || got.Amount != 360 || got.Hours != 3 {
		t.Errorf("totalOf = %+v, want 10800s / 360 / 3h", got)
	}
}

func TestRenderTableSkipsRedundantTotal(t *testing.T) {
	var buf bytes.Buffer
	renderTable(&buf, []Row{{Label: "Alpha", Seconds: 3600}}, "heading", "€", false, false)
	if strings.Contains(buf.String(), "TOTAL") {
		t.Errorf("single-row report should not repeat itself as a total:\n%s", buf.String())
	}
}

func TestRenderJSONTotals(t *testing.T) {
	rows := []Row{{Label: "Alpha", Seconds: 5400, Hours: 1.5, Amount: 120}}
	var buf bytes.Buffer
	if err := renderJSON(&buf, rows, "2026-07-01", "2026-07-31"); err != nil {
		t.Fatal(err)
	}

	var out struct {
		TotalSeconds int     `json:"total_seconds"`
		TotalHours   float64 `json:"total_hours"`
		TotalAmount  float64 `json:"total_amount"`
	}
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.TotalSeconds != 5400 || out.TotalHours != 1.5 || out.TotalAmount != 120 {
		t.Errorf("bad totals: %+v", out)
	}
}

func TestColorDot(t *testing.T) {
	if got, want := colorDot("#ff8800", true), "\x1b[38;2;255;136;0m●\x1b[0m "; got != want {
		t.Errorf("colorDot = %q, want %q", got, want)
	}
	if got := colorDot("#ff8800", false); got != "" {
		t.Errorf("color disabled should render nothing, got %q", got)
	}
	if got := colorDot("nonsense", true); got != "" {
		t.Errorf("malformed hex should render nothing, got %q", got)
	}
}
