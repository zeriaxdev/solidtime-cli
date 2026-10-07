package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const entriesProjects = `{"data":[
	{"id":"proj-web","name":"Website","color":"#ff0000","is_billable":true},
	{"id":"proj-int","name":"Internal","color":"#00ff00","is_billable":false}
]}`

func TestEntriesFiltersAndJSONShape(t *testing.T) {
	var query url.Values
	fakeSolidtime(t, map[string]http.HandlerFunc{
		"GET /v1/users/me/memberships":       reply(employeeMemberships),
		"GET /v1/organizations/org/projects": reply(entriesProjects),
		"GET /v1/organizations/org/time-entries": func(w http.ResponseWriter, r *http.Request) {
			query = r.URL.Query()
			w.Write([]byte(`{"data":[
				{"id":"e2","start":"2026-01-15T13:00:00Z","end":null,"description":"Checkout flow","project_id":"proj-web","task_id":null,"tags":[],"billable":true,"type":"work"},
				{"id":"e1","start":"2026-01-15T09:00:00Z","end":"2026-01-15T11:00:00Z","description":"Standup","project_id":"proj-web","task_id":null,"tags":["tag-1"],"billable":true,"type":"work"}
			],"meta":{"total":2}}`))
		},
	})

	stdout, stderr, code := runCLI(t, "entries", "--from", "2026-01-15", "--to", "2026-01-15",
		"--project", "web", "--billable", "--description-contains", "CHECKOUT", "--json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	want := map[string]string{
		"member_id": "member-1", "start": "2026-01-15T00:00:00Z", "end": "2026-01-16T00:00:00Z",
		"project_ids[]": "proj-web", "billable": "true", "limit": "500", "offset": "0",
	}
	for key, value := range want {
		if query.Get(key) != value {
			t.Errorf("query %s = %q, want %q", key, query.Get(key), value)
		}
	}

	var entries []map[string]any
	if err := json.Unmarshal([]byte(stdout), &entries); err != nil {
		t.Fatalf("stdout is not a JSON array: %v\n%s", err, stdout)
	}
	if len(entries) != 1 || entries[0]["id"] != "e2" {
		t.Fatalf("description filter: %v", entries)
	}
	running := entries[0]
	if running["end"] != nil || running["duration_seconds"] != nil || running["task"] != nil {
		t.Errorf("absent values must be null: %v", running)
	}
	if running["project"] != "Website" || running["start"] != "2026-01-15T13:00:00Z" {
		t.Errorf("entry = %v", running)
	}
	for _, field := range []string{"id", "start", "end", "duration_seconds", "description", "project_id", "project", "task_id", "task", "tags", "billable", "type"} {
		if _, ok := running[field]; !ok {
			t.Errorf("missing stable field %q", field)
		}
	}
}

func TestEntriesEmptyIsNotAnError(t *testing.T) {
	fakeSolidtime(t, map[string]http.HandlerFunc{
		"GET /v1/users/me/memberships":           reply(employeeMemberships),
		"GET /v1/organizations/org/time-entries": reply(`{"data":[],"meta":{"total":0}}`),
	})
	if stdout, _, code := runCLI(t, "entries", "--json"); code != exitOK || strings.TrimSpace(stdout) != "[]" {
		t.Errorf("exit %d, stdout %q", code, stdout)
	}
	if stdout, stderr, code := runCLI(t, "entries"); code != exitOK || stdout != "" || !strings.Contains(stderr, "No time entries") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestEntriesRejectsConflictingFilters(t *testing.T) {
	fakeSolidtime(t, nil)
	if _, _, code := runCLI(t, "entries", "--billable", "--no-billable"); code != exitUsage {
		t.Errorf("exit %d, want 2", code)
	}
}
