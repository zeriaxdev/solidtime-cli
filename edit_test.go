package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

const twoEntries = `{"data":[
	{"id":"e1","start":"2026-01-15T09:00:00Z","end":"2026-01-15T11:00:00Z","project_id":"proj-web","billable":false},
	{"id":"e2","start":"2026-01-16T09:00:00Z","end":"2026-01-16T10:00:00Z","project_id":"proj-web","billable":false}
],"meta":{"total":2}}`

// editFake records write requests so tests can assert nothing was sent.
type editFake struct {
	method string
	body   map[string]any
}

func newEditFake(t *testing.T, bulkReply string) *editFake {
	t.Helper()
	fake := &editFake{}
	record := func(answer string, status int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			fake.method = r.Method
			data, _ := io.ReadAll(r.Body)
			json.Unmarshal(data, &fake.body)
			w.WriteHeader(status)
			w.Write([]byte(answer))
		}
	}
	fakeSolidtime(t, map[string]http.HandlerFunc{
		"GET /v1/users/me/memberships":                   reply(employeeMemberships),
		"GET /v1/organizations/org/projects":             reply(entriesProjects),
		"GET /v1/organizations/org/tasks":                reply(`{"data":[{"id":"task-1","name":"Checkout","project_id":"proj-int"}]}`),
		"GET /v1/organizations/org/time-entries":         reply(twoEntries),
		"PATCH /v1/organizations/org/time-entries":       record(bulkReply, http.StatusOK),
		"PUT /v1/organizations/org/time-entries/e1":      record(`{"data":{"id":"e1","start":"2026-01-15T09:15:00Z","end":"2026-01-15T11:00:00Z","project_id":"proj-int","billable":true}}`, http.StatusOK),
		"PUT /v1/organizations/org/time-entries/missing": record(`{"message":"Not found"}`, http.StatusNotFound),
	})
	return fake
}

func TestEditSingleSendsOnlyChangedFields(t *testing.T) {
	fake := newEditFake(t, "")
	stdout, stderr, code := runCLI(t, "edit", "e1", "--set-start", "2026-01-15 09:15", "--set-billable", "--set-project", "internal", "--json")
	if code != exitOK || fake.method != http.MethodPut {
		t.Fatalf("exit %d, method %s: %s", code, fake.method, stderr)
	}
	want := map[string]any{"start": "2026-01-15T09:15:00Z", "billable": true, "project_id": "proj-int", "task_id": nil}
	if len(fake.body) != len(want) {
		t.Errorf("body = %v, want exactly %v", fake.body, want)
	}
	for key, value := range want {
		if got, ok := fake.body[key]; !ok || got != value {
			t.Errorf("%s = %v, want %v", key, got, value)
		}
	}
	var result EditJSON
	if json.Unmarshal([]byte(stdout), &result); !result.Updated || result.Entry == nil || result.Entry.ID != "e1" {
		t.Errorf("result = %s", stdout)
	}
}

func TestEditSetTaskBringsItsProject(t *testing.T) {
	fake := newEditFake(t, "")
	if _, stderr, code := runCLI(t, "edit", "e1", "--set-task", "checkout"); code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if fake.body["task_id"] != "task-1" || fake.body["project_id"] != "proj-int" {
		t.Errorf("body = %v", fake.body)
	}
}

func TestEditUsageErrors(t *testing.T) {
	tests := map[string][]string{
		"filters with an id":        {"edit", "e1", "--project", "Website", "--set-billable"},
		"times in bulk":             {"edit", "--from", "2026-01-01", "--to", "2026-01-31", "--set-start", "2026-01-15 09:00"},
		"nothing to change":         {"edit", "e1"},
		"duration without start":    {"edit", "e1", "--set-duration", "1h"},
		"bulk without a range":      {"edit", "--project", "Website", "--set-billable"},
		"end and duration together": {"edit", "e1", "--set-start", "2026-01-15 09:00", "--set-end", "2026-01-15 10:00", "--set-duration", "1h"},
	}
	for name, args := range tests {
		t.Run(name, func(t *testing.T) {
			fake := newEditFake(t, "")
			if _, stderr, code := runCLI(t, args...); code != exitUsage || fake.method != "" {
				t.Errorf("exit %d, sent %s: %s", code, fake.method, stderr)
			}
		})
	}
}

func TestEditMissingEntryIsNotFound(t *testing.T) {
	newEditFake(t, "")
	if _, _, code := runCLI(t, "edit", "missing", "--set-billable"); code != exitNotFound {
		t.Errorf("exit %d, want 3", code)
	}
}

func TestBulkEditDefaultsToDryRun(t *testing.T) {
	fake := newEditFake(t, "")
	stdout, stderr, code := runCLI(t, "edit", "--from", "2026-01-01", "--to", "2026-01-31", "--set-billable", "--json")
	if code != exitOK || fake.method != "" {
		t.Fatalf("exit %d, sent %q: %s", code, fake.method, stderr)
	}
	var result BulkJSON
	json.Unmarshal([]byte(stdout), &result)
	if !result.DryRun || result.Matched != 2 || len(result.Entries) != 2 || result.Changes["billable"] != true {
		t.Errorf("result = %+v", result)
	}
}

func TestBulkEditAppliesWithYes(t *testing.T) {
	fake := newEditFake(t, `{"success":["e1","e2"],"error":[]}`)
	stdout, stderr, code := runCLI(t, "edit", "--from", "2026-01-01", "--to", "2026-01-31", "--set-billable", "--yes", "--json")
	if code != exitOK || fake.method != http.MethodPatch {
		t.Fatalf("exit %d, method %q: %s", code, fake.method, stderr)
	}
	ids, _ := fake.body["ids"].([]any)
	changes, _ := fake.body["changes"].(map[string]any)
	if len(ids) != 2 || changes["billable"] != true || len(changes) != 1 {
		t.Errorf("body = %v", fake.body)
	}
	var result BulkJSON
	json.Unmarshal([]byte(stdout), &result)
	if result.DryRun || len(result.Succeeded) != 2 || len(result.Failed) != 0 {
		t.Errorf("result = %+v", result)
	}
}

func TestBulkEditReportsPartialFailure(t *testing.T) {
	newEditFake(t, `{"success":["e1"],"error":["e2"]}`)
	stdout, stderr, code := runCLI(t, "edit", "--from", "2026-01-01", "--to", "2026-01-31", "--set-billable", "--yes", "--json")
	if code != exitFailure {
		t.Fatalf("a partial failure must not exit 0, got %d", code)
	}
	var result BulkJSON
	json.Unmarshal([]byte(stdout), &result)
	if len(result.Succeeded) != 1 || len(result.Failed) != 1 || result.Failed[0] != "e2" {
		t.Errorf("result = %+v", result)
	}
	if !strings.Contains(stderr, "e2") {
		t.Errorf("stderr should name the failed id: %s", stderr)
	}
}

func TestBulkEditWithNoMatchesIsNotFound(t *testing.T) {
	fakeSolidtime(t, map[string]http.HandlerFunc{
		"GET /v1/users/me/memberships":           reply(employeeMemberships),
		"GET /v1/organizations/org/time-entries": reply(`{"data":[],"meta":{"total":0}}`),
	})
	if _, _, code := runCLI(t, "edit", "--from", "2026-01-01", "--to", "2026-01-31", "--set-billable", "--yes"); code != exitNotFound {
		t.Errorf("exit %d, want 3", code)
	}
}
