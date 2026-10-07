package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
)

func deleteFake(t *testing.T, bulkReply string) *[]string {
	t.Helper()
	var sent []string
	fakeSolidtime(t, map[string]http.HandlerFunc{
		"GET /v1/users/me/memberships":           reply(employeeMemberships),
		"GET /v1/organizations/org/projects":     reply(entriesProjects),
		"GET /v1/organizations/org/time-entries": reply(twoEntries),
		"DELETE /v1/organizations/org/time-entries": func(w http.ResponseWriter, r *http.Request) {
			sent = append(sent, r.URL.Query()["ids[]"]...)
			w.Write([]byte(bulkReply))
		},
		"DELETE /v1/organizations/org/time-entries/e1": func(w http.ResponseWriter, _ *http.Request) {
			sent = append(sent, "e1")
			w.WriteHeader(http.StatusNoContent)
		},
	})
	return &sent
}

func TestDeleteSingle(t *testing.T) {
	sent := deleteFake(t, "")
	stdout, _, code := runCLI(t, "delete", "e1", "--json")
	var result DeleteJSON
	json.Unmarshal([]byte(stdout), &result)
	if code != exitOK || len(*sent) != 1 || !result.Deleted || result.ID != "e1" {
		t.Errorf("exit %d, sent %v, result %+v", code, *sent, result)
	}
	if _, _, code := runCLI(t, "delete", "nope"); code != exitNotFound {
		t.Errorf("missing entry: exit %d, want 3", code)
	}
}

func TestBulkDeleteDefaultsToDryRun(t *testing.T) {
	sent := deleteFake(t, "")
	stdout, _, code := runCLI(t, "delete", "--from", "2026-01-15", "--to", "2026-01-16", "--json")
	var result BulkJSON
	json.Unmarshal([]byte(stdout), &result)
	if code != exitOK || len(*sent) != 0 || !result.DryRun || result.Matched != 2 {
		t.Errorf("exit %d, sent %v, result %+v", code, *sent, result)
	}
}

func TestBulkDeleteWithYes(t *testing.T) {
	sent := deleteFake(t, `{"success":["e1","e2"],"error":[]}`)
	_, stderr, code := runCLI(t, "delete", "--from", "2026-01-15", "--to", "2026-01-16", "--yes")
	if code != exitOK || len(*sent) != 2 {
		t.Errorf("exit %d, sent %v: %s", code, *sent, stderr)
	}
}

func TestBulkDeletePartialFailureExitsNonZero(t *testing.T) {
	deleteFake(t, `{"success":["e1"],"error":["e2"]}`)
	if _, _, code := runCLI(t, "delete", "--from", "2026-01-15", "--to", "2026-01-16", "--yes"); code != exitFailure {
		t.Errorf("exit %d, want 1", code)
	}
}

func TestBulkDeleteNeedsAnExplicitRange(t *testing.T) {
	sent := deleteFake(t, "")
	for _, args := range [][]string{
		{"delete", "--yes"},
		{"delete", "--project", "Website", "--yes"},
		{"delete", "e1", "--project", "Website"},
	} {
		if _, _, code := runCLI(t, args...); code != exitUsage {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	if len(*sent) != 0 {
		t.Errorf("nothing may be deleted, sent %v", *sent)
	}
}

func TestBulkDeleteChunksIDs(t *testing.T) {
	ids := make([]string, 120)
	for i := range ids {
		ids[i] = "id" + url.QueryEscape(string(rune('a'+i%26)))
	}
	var requests int
	server := fakeSolidtime(t, map[string]http.HandlerFunc{
		"DELETE /v1/organizations/org/time-entries": func(w http.ResponseWriter, r *http.Request) {
			requests++
			w.Write([]byte(`{"success":[],"error":[]}`))
		},
	})
	if _, err := newClient(server.URL, testToken).deleteEntries("org", ids); err != nil || requests != 3 {
		t.Errorf("requests = %d, err %v", requests, err)
	}
}
