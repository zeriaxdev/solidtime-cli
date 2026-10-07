package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestResolveRange(t *testing.T) {
	// A Wednesday, so weekday shortcuts have something to bite on.
	now := time.Date(2026, 7, 15, 13, 0, 0, 0, time.UTC)

	tests := []struct {
		name        string
		flags       reportFlags
		start, end  string
		expectError bool
	}{
		{name: "default is today", start: "2026-07-15", end: "2026-07-15"},
		{name: "last month", flags: reportFlags{lastMonth: true}, start: "2026-06-01", end: "2026-06-30"},
		{name: "this month", flags: reportFlags{thisMonth: true}, start: "2026-07-01", end: "2026-07-15"},
		{name: "today", flags: reportFlags{today: true}, start: "2026-07-15", end: "2026-07-15"},
		{name: "yesterday", flags: reportFlags{yesterday: true}, start: "2026-07-14", end: "2026-07-14"},
		{name: "this week starts monday", flags: reportFlags{thisWeek: true}, start: "2026-07-13", end: "2026-07-15"},
		{name: "last week is a full week", flags: reportFlags{lastWeek: true}, start: "2026-07-06", end: "2026-07-12"},
		{
			name:  "explicit range",
			flags: reportFlags{from: "2026-05-01", to: "2026-05-31"},
			start: "2026-05-01", end: "2026-05-31",
		},
		{name: "from without to", flags: reportFlags{from: "2026-05-01"}, expectError: true},
		{name: "to before from", flags: reportFlags{from: "2026-05-31", to: "2026-05-01"}, expectError: true},
		{name: "unparseable date", flags: reportFlags{from: "01/05/2026", to: "2026-05-31"}, expectError: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			start, end, err := resolveRange(tc.flags, now)
			if tc.expectError {
				if err == nil {
					t.Fatal("expected an error, got none")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := start.Format(time.DateOnly); got != tc.start {
				t.Errorf("start = %s, want %s", got, tc.start)
			}
			if got := end.Format(time.DateOnly); got != tc.end {
				t.Errorf("end = %s, want %s", got, tc.end)
			}
		})
	}
}

func TestResolveRangeAcrossYearBoundary(t *testing.T) {
	now := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	start, end, err := resolveRange(reportFlags{lastMonth: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	if start.Format(time.DateOnly) != "2026-12-01" || end.Format(time.DateOnly) != "2026-12-31" {
		t.Fatalf("got %s..%s, want 2026-12-01..2026-12-31", start.Format(time.DateOnly), end.Format(time.DateOnly))
	}
}

func TestAggregateParams(t *testing.T) {
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC)

	params := aggregateParams(reportFlags{group: "project", billable: true}, start, end, Rounding{}, time.UTC)
	if got := params.Get("start"); got != "2026-06-01T00:00:00Z" {
		t.Errorf("start = %q", got)
	}
	// The end date must cover the whole final day, or you silently lose a day of work.
	if got := params.Get("end"); got != "2026-06-30T23:59:59Z" {
		t.Errorf("end = %q, want the last second of the day", got)
	}
	if got := params.Get("billable"); got != "true" {
		t.Errorf("billable = %q", got)
	}
	if params.Has("rounding_type") {
		t.Error("rounding must stay unset when neither flag nor config asks for it")
	}

	rounded := aggregateParams(reportFlags{group: "project", round: 15}, start, end, Rounding{}, time.UTC)
	if rounded.Get("rounding_type") != "nearest" || rounded.Get("rounding_minutes") != "15" {
		t.Errorf("--round did not set both rounding params: %v", rounded)
	}

	fromConfig := aggregateParams(reportFlags{group: "project"}, start, end, Rounding{Type: "up", Minutes: 30}, time.UTC)
	if fromConfig.Get("rounding_type") != "up" || fromConfig.Get("rounding_minutes") != "30" {
		t.Errorf("config rounding ignored: %v", fromConfig)
	}
}

func TestAmountFor(t *testing.T) {
	cfg := Config{Settings: Settings{Rates: map[string]float64{"default": 50, "website": 120}}}
	hour := 3600

	tests := []struct {
		name string
		cost *int
		rate float64
		proj string
		cfg  Config
		want float64
	}{
		{name: "solidtime cost in cents", cost: ptr(855000), want: 8550},
		{name: "flag rate wins over cost", cost: ptr(855000), rate: 100, want: 100},
		{name: "config project rate beats default", cost: nil, proj: "website", cfg: cfg, want: 120},
		{name: "config default rate", cost: nil, proj: "something else", cfg: cfg, want: 50},
		{name: "flag beats config", cost: nil, rate: 10, proj: "website", cfg: cfg, want: 10},
		{name: "null cost with no rates is zero", cost: nil, want: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := amountFor(hour, tc.cost, tc.rate, tc.proj, tc.cfg); got != tc.want {
				t.Errorf("amountFor = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildRowsResolvesNamesAndSorts(t *testing.T) {
	agg := Aggregate{
		GroupedType: "project",
		GroupedData: []Group{
			{Key: ptr("p1"), Seconds: 5400, Cost: ptr(855000)},
			{Key: ptr("p2"), Seconds: 7200, Cost: nil},
			{Key: nil, Seconds: 60},
			{Key: ptr("unknown-uuid"), Seconds: 30},
		},
	}
	names := nameMap{
		"p1": {ID: "p1", Name: "Website", Color: "#ff0000"},
		"p2": {ID: "p2", Name: "Other", Color: "#00ff00"},
	}

	rows := buildRows(agg, names, nameMap{}, "", 0, Config{})
	if len(rows) != 4 {
		t.Fatalf("got %d rows, want 4", len(rows))
	}
	if rows[0].Label != "Other" || rows[1].Label != "Website" {
		t.Errorf("rows not sorted by time desc: %s, %s", rows[0].Label, rows[1].Label)
	}
	if rows[1].Color != "#ff0000" {
		t.Errorf("color not resolved: %q", rows[1].Color)
	}
	if rows[2].Label != "(no project)" {
		t.Errorf("null key label = %q", rows[2].Label)
	}
	// An unresolvable id must stay visible rather than render as an empty row.
	if rows[3].Label != "unknown-uuid" {
		t.Errorf("unknown key label = %q, want the raw key", rows[3].Label)
	}
	if rows[1].Amount != 8550 {
		t.Errorf("amount = %v, want 8550", rows[1].Amount)
	}
}

func TestBuildRowsFilterAndSubGroups(t *testing.T) {
	agg := Aggregate{
		GroupedType: "client",
		GroupedData: []Group{
			{
				Key: ptr("c1"), Seconds: 9000, GroupedType: "project",
				GroupedData: []Group{
					{Key: ptr("p1"), Seconds: 3600},
					{Key: ptr("p2"), Seconds: 5400},
				},
			},
			{Key: ptr("c2"), Seconds: 1800},
		},
	}
	clients := nameMap{"c1": {Name: "Acme"}, "c2": {Name: "Globex"}}
	projects := nameMap{"p1": {Name: "Alpha"}, "p2": {Name: "Beta"}}

	rows := buildRows(agg, clients, projects, "acme", 0, Config{})
	if len(rows) != 1 || rows[0].Label != "Acme" {
		t.Fatalf("filter did not match case-insensitively: %+v", rows)
	}
	if len(rows[0].Sub) != 2 {
		t.Fatalf("got %d sub-rows, want 2", len(rows[0].Sub))
	}
	if rows[0].Sub[0].Label != "Beta" {
		t.Errorf("sub-rows not sorted by time desc: %s", rows[0].Sub[0].Label)
	}
}

// TestClientEndToEnd runs the real client against a fake solidtime, so a change to
// the URL shape or the "data" envelope fails here rather than in your terminal.
func TestClientEndToEnd(t *testing.T) {
	var gotPath, gotQuery, gotAuth string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch {
		case strings.HasSuffix(r.URL.Path, "/time-entries/aggregate"):
			gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
			w.Write([]byte(`{"data":{"seconds":12600,"cost":null,"grouped_type":"project",
				"grouped_data":[{"key":"p1","seconds":9000,"cost":855000,"grouped_type":null,"grouped_data":null},
				               {"key":"p2","seconds":3600,"cost":null,"grouped_type":null,"grouped_data":null}]}}`))
		case strings.HasSuffix(r.URL.Path, "/projects"):
			w.Write([]byte(`{"data":[{"id":"p1","name":"Website","color":"#ff0000","is_billable":true},
			                        {"id":"p2","name":"Other","color":"#00ff00","is_billable":false}]}`))
		default:
			http.Error(w, `{"message":"API resource not found"}`, http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := newClient(server.URL, "test-token")
	params := aggregateParams(
		reportFlags{group: "project"},
		time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 7, 31, 0, 0, 0, 0, time.UTC),
		Rounding{},
		time.UTC,
	)

	agg, err := client.aggregate("org-uuid", params)
	if err != nil {
		t.Fatal(err)
	}
	// Plural "organizations" is the whole reason the first version 404'd.
	if gotPath != "/v1/organizations/org-uuid/time-entries/aggregate" {
		t.Errorf("path = %q", gotPath)
	}
	if !strings.Contains(gotQuery, "group=project") {
		t.Errorf("query = %q", gotQuery)
	}
	if gotAuth != "Bearer test-token" {
		t.Errorf("auth header = %q", gotAuth)
	}

	names, err := lookupNames(client, "org-uuid", "project")
	if err != nil {
		t.Fatal(err)
	}
	rows := buildRows(agg, names, nameMap{}, "", 0, Config{})
	if len(rows) != 2 || rows[0].Label != "Website" {
		t.Fatalf("unexpected rows: %+v", rows)
	}
	if rows[0].Amount != 8550 {
		t.Errorf("amount = %v, want 8550", rows[0].Amount)
	}
}

func TestCurrencySymbol(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"data":{"id":"org","name":"Acme","currency":"EUR","currency_symbol":"€"}}`))
	}))
	defer server.Close()
	client := newClient(server.URL, "t")

	if got := currencySymbol(client, "org", "", true); got != "€" {
		t.Errorf("symbol = %q, want the org's €", got)
	}
	if got := currencySymbol(client, "org", "kr", true); got != "kr" {
		t.Errorf("config override ignored: %q", got)
	}

	// No money column means no reason to spend a request on the org.
	var called bool
	quiet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.Write([]byte(`{"data":{}}`))
	}))
	defer quiet.Close()
	if got := currencySymbol(newClient(quiet.URL, "t"), "org", "", false); got != "" || called {
		t.Errorf("symbol = %q, org fetched = %v; want no fetch", got, called)
	}

	// A broken org lookup must not take the report down with it.
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"nope"}`, http.StatusForbidden)
	}))
	defer broken.Close()
	if got := currencySymbol(newClient(broken.URL, "t"), "org", "", true); got != "" {
		t.Errorf("failed lookup should degrade to no symbol, got %q", got)
	}
}

func TestAggregateParamsUsesTimezone(t *testing.T) {
	helsinki, err := time.LoadLocation("Europe/Helsinki")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC)
	params := aggregateParams(reportFlags{group: "project"}, day, day, Rounding{}, helsinki)
	// Helsinki is UTC+3 in July: its 15th runs from 21:00 UTC on the 14th.
	if params.Get("start") != "2026-07-14T21:00:00Z" || params.Get("end") != "2026-07-15T20:59:59Z" {
		t.Errorf("start %s end %s", params.Get("start"), params.Get("end"))
	}
}

func TestReportScopesEmployeesToTheirOwnTime(t *testing.T) {
	var memberID string
	fakeSolidtime(t, map[string]http.HandlerFunc{
		"GET /v1/users/me/memberships": reply(employeeMemberships),
		"GET /v1/organizations/org/time-entries/aggregate": func(w http.ResponseWriter, r *http.Request) {
			memberID = r.URL.Query().Get("member_id")
			w.Write([]byte(`{"data":{"seconds":0,"cost":null,"grouped_type":"project","grouped_data":[]}}`))
		},
		"GET /v1/organizations/org/projects": reply(`{"data":[]}`),
	})

	stdout, stderr, code := runCLI(t, "report", "--json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if memberID != "member-1" {
		t.Errorf("member_id = %q, want the employee's own", memberID)
	}
	var payload struct {
		Rows []Row `json:"rows"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil || payload.Rows == nil {
		t.Errorf("an empty report must still be JSON with rows: [], got %q", stdout)
	}
}
