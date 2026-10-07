package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestResolveAddTimes(t *testing.T) {
	berlin := mustLocation(t, "Europe/Berlin")
	tests := []struct {
		name       string
		flags      addFlags
		start, end string // UTC; empty start means a usage error
	}{
		{"from and to", addFlags{from: "2026-01-15 09:00", to: "2026-01-15 11:30"}, "2026-01-15T08:00:00Z", "2026-01-15T10:30:00Z"},
		{"from and duration", addFlags{from: "2026-01-15T09:00:00Z", duration: "45m"}, "2026-01-15T09:00:00Z", "2026-01-15T09:45:00Z"},
		{"date, start, end", addFlags{date: "2026-07-15", start: "09:00", end: "17:30"}, "2026-07-15T07:00:00Z", "2026-07-15T15:30:00Z"},
		{"date, start, duration", addFlags{date: "2026-01-15", start: "22:00", duration: "3h"}, "2026-01-15T21:00:00Z", "2026-01-16T00:00:00Z"},
		// A duration across the autumn DST change is real elapsed time.
		{"duration across DST", addFlags{date: "2026-10-25", start: "01:00", duration: "3h"}, "2026-10-24T23:00:00Z", "2026-10-25T02:00:00Z"},
		{"no time at all", addFlags{}, "", ""},
		{"no end", addFlags{from: "2026-01-15 09:00"}, "", ""},
		{"both end forms", addFlags{from: "2026-01-15 09:00", to: "2026-01-15 10:00", duration: "1h"}, "", ""},
		{"mixed forms", addFlags{from: "2026-01-15 09:00", date: "2026-01-15", start: "09:00"}, "", ""},
		{"start without date", addFlags{start: "09:00", duration: "1h"}, "", ""},
		{"end before start", addFlags{date: "2026-01-15", start: "17:00", end: "09:00"}, "", ""},
		{"to before from", addFlags{from: "2026-01-15 17:00", to: "2026-01-15 09:00"}, "", ""},
		{"skipped by DST", addFlags{date: "2026-03-29", start: "02:30", duration: "1h"}, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			start, end, err := resolveAddTimes(tc.flags, berlin)
			if tc.start == "" {
				if exit, _ := classify(err); exit != exitUsage {
					t.Errorf("want a usage error, got %v..%v, %v", start, end, err)
				}
				return
			}
			if err != nil || start.UTC().Format(apiTimeFormat) != tc.start || end.UTC().Format(apiTimeFormat) != tc.end {
				t.Errorf("got %v..%v, %v", start.UTC(), end.UTC(), err)
			}
		})
	}
}

// addFake is a solidtime with two projects, one tag, and the given existing entries.
func addFake(t *testing.T, existing string, posted *map[string]any) {
	t.Helper()
	fakeSolidtime(t, map[string]http.HandlerFunc{
		"GET /v1/users/me/memberships":           reply(employeeMemberships),
		"GET /v1/organizations/org/projects":     reply(entriesProjects),
		"GET /v1/organizations/org/tags":         reply(`{"data":[{"id":"tag-review","name":"review"}]}`),
		"GET /v1/organizations/org/time-entries": reply(`{"data":[` + existing + `],"meta":{"total":1}}`),
		"POST /v1/organizations/org/time-entries": func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			json.Unmarshal(body, posted)
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"data":{"id":"new-entry","start":"2026-01-15T09:00:00Z","end":"2026-01-15T11:00:00Z","description":"Checkout","project_id":"proj-web","tags":["tag-review"],"billable":true,"type":"work"}}`))
		},
	})
}

func TestAddCreatesEntry(t *testing.T) {
	var posted map[string]any
	addFake(t, "", &posted)

	stdout, stderr, code := runCLI(t, "add", "--date", "2026-01-15", "--start", "09:00", "--duration", "2h",
		"--project", "website", "--tag", "review", "--description", "Checkout", "--json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	want := map[string]any{
		"member_id": "member-1", "start": "2026-01-15T09:00:00Z", "end": "2026-01-15T11:00:00Z",
		"project_id": "proj-web", "description": "Checkout",
		"billable": true, // inherited from the billable project
	}
	for key, value := range want {
		if posted[key] != value {
			t.Errorf("posted %s = %v, want %v", key, posted[key], value)
		}
	}
	if tags, _ := posted["tags"].([]any); len(tags) != 1 || tags[0] != "tag-review" {
		t.Errorf("tags = %v", posted["tags"])
	}

	var result AddJSON
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}
	if !result.Created || result.Duplicate || result.Entry == nil || result.Entry.ID != "new-entry" {
		t.Errorf("result = %+v", result)
	}
}

func TestAddIsIdempotent(t *testing.T) {
	var posted map[string]any
	addFake(t, `{"id":"old-entry","start":"2026-01-15T09:00:00Z","end":"2026-01-15T11:00:00Z","project_id":"proj-web","billable":true}`, &posted)

	stdout, stderr, code := runCLI(t, "add", "--from", "2026-01-15 09:00", "--to", "2026-01-15 11:00", "--project", "Website", "--json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if posted != nil {
		t.Fatalf("an identical entry exists, nothing may be created; posted %v", posted)
	}
	var result AddJSON
	json.Unmarshal([]byte(stdout), &result)
	if result.Created || !result.Duplicate || result.Entry.ID != "old-entry" {
		t.Errorf("result = %+v", result)
	}
}

func TestAddWarnsAboutOverlapButLetsSolidtimeDecide(t *testing.T) {
	var posted map[string]any
	addFake(t, `{"id":"busy","start":"2026-01-15T10:00:00Z","end":"2026-01-15T12:00:00Z","project_id":"proj-int","billable":false}`, &posted)

	stdout, stderr, code := runCLI(t, "add", "--date", "2026-01-15", "--start", "09:00", "--duration", "2h", "--project", "Website", "--json")
	if code != exitOK || posted == nil {
		t.Fatalf("exit %d, posted %v: %s", code, posted, stderr)
	}
	if !strings.Contains(stderr, "overlaps your entry busy") {
		t.Errorf("stderr = %q", stderr)
	}
	var result AddJSON
	json.Unmarshal([]byte(stdout), &result)
	if len(result.Overlaps) != 1 || result.Overlaps[0] != "busy" {
		t.Errorf("overlaps = %v", result.Overlaps)
	}
}

func TestAddSurfacesServerOverlapRejection(t *testing.T) {
	fakeSolidtime(t, map[string]http.HandlerFunc{
		"GET /v1/users/me/memberships":           reply(employeeMemberships),
		"GET /v1/organizations/org/time-entries": reply(`{"data":[],"meta":{"total":0}}`),
		"POST /v1/organizations/org/time-entries": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":true,"key":"overlapping_time_entry","message":"The time entry overlaps with another one."}`))
		},
	})
	_, stderr, code := runCLI(t, "add", "--from", "2026-01-15 09:00", "--duration", "1h", "--json")
	var payload errorJSON
	json.Unmarshal([]byte(stderr), &payload)
	if code != exitFailure || payload.Error.Code != "overlapping_time_entry" {
		t.Errorf("exit %d, stderr %s", code, stderr)
	}
}

func TestAddDryRunSendsNothing(t *testing.T) {
	var posted map[string]any
	addFake(t, "", &posted)
	stdout, _, code := runCLI(t, "add", "--from", "2026-01-15 09:00", "--duration", "1h", "--project", "Internal", "--dry-run", "--json")
	var result AddJSON
	json.Unmarshal([]byte(stdout), &result)
	if code != exitOK || posted != nil || !result.DryRun || result.Request["project_id"] != "proj-int" || result.Request["billable"] != false {
		t.Errorf("exit %d, posted %v, result %+v", code, posted, result)
	}
}

func TestAddRejectsAmbiguousProject(t *testing.T) {
	var posted map[string]any
	fakeSolidtime(t, map[string]http.HandlerFunc{
		"GET /v1/users/me/memberships": reply(employeeMemberships),
		"GET /v1/organizations/org/projects": reply(`{"data":[
			{"id":"p1","name":"Website EU"},{"id":"p2","name":"Website US"}]}`),
		"POST /v1/organizations/org/time-entries": func(http.ResponseWriter, *http.Request) { posted = map[string]any{} },
	})
	_, stderr, code := runCLI(t, "add", "--from", "2026-01-15 09:00", "--duration", "1h", "--project", "website")
	if code != exitUsage || posted != nil || !strings.Contains(stderr, "Website EU (p1)") {
		t.Errorf("exit %d, posted %v, stderr %q", code, posted, stderr)
	}
}

func TestAddValidatesTimesBeforeAnyRequest(t *testing.T) {
	fakeSolidtime(t, nil) // any request would 404 and exit 3
	_, stderr, code := runCLI(t, "add", "--date", "2026-01-15", "--start", "9am", "--duration", "1h")
	if code != exitUsage || !strings.Contains(stderr, "--start") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}
