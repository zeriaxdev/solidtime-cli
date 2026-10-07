package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFindProject(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"data":[
			{"id":"p1","name":"Website","color":"#ff0000","is_billable":true},
			{"id":"p2","name":"Website Redesign","color":"#00ff00","is_billable":false},
			{"id":"p3","name":"Internal","color":"#0000ff","is_billable":false},
			{"id":"p4","name":"Old Website","color":"#ffffff","is_archived":true}
		]}`))
	}))
	defer server.Close()
	s := &session{client: newClient(server.URL, "t"), org: "org"}

	// An exact name wins even though it is also a prefix of another project.
	project, err := s.findProject("Website", false)
	if err != nil || project.ID != "p1" {
		t.Fatalf("exact match = %+v, %v", project, err)
	}
	if project, err := s.findProject("internal", false); err != nil || project.ID != "p3" {
		t.Errorf("case-insensitive match = %+v, %v", project, err)
	}
	if _, err := s.findProject("redes", false); err != nil {
		t.Errorf("unique substring should match: %v", err)
	}
	// Ambiguity must fail loudly: picking one would bill the wrong project.
	if _, err := s.findProject("web", false); err == nil || !strings.Contains(err.Error(), "matches 2 projects") {
		t.Errorf("ambiguous match should error, got %v", err)
	}
	if _, err := s.findProject("nothing", false); err == nil {
		t.Error("unknown project should error")
	}
	// Archived projects are not startable.
	if _, err := s.findProject("Old Website", false); err == nil {
		t.Error("archived project should not match")
	}
}

func TestResolveNameRules(t *testing.T) {
	items := []candidate{
		{ID: "11111111-0000-0000-0000-000000000001", Name: "Website"},
		{ID: "11111111-0000-0000-0000-000000000002", Name: "Website Redesign"},
		{ID: "11111111-0000-0000-0000-000000000003", Name: "Internal"},
		{ID: "11111111-0000-0000-0000-000000000004", Name: "Support"},
		{ID: "11111111-0000-0000-0000-000000000005", Name: "support"},
	}
	tests := []struct {
		needle string
		want   string // expected id suffix, or "" for an error
		exit   int
	}{
		{"11111111-0000-0000-0000-000000000003", "3", 0}, // exact id
		{"WEBSITE", "1", 0},           // exact name beats the partial "Website Redesign"
		{"redesign", "2", 0},          // unique partial
		{"web", "", exitUsage},        // ambiguous partial
		{"support", "", exitUsage},    // ambiguous exact names never pick one
		{"nothing", "", exitNotFound}, // no match
	}
	for _, tc := range tests {
		t.Run(tc.needle, func(t *testing.T) {
			match, err := resolveName("project", tc.needle, items)
			if tc.want != "" {
				if err != nil || !strings.HasSuffix(match.ID, tc.want) {
					t.Errorf("got %+v, %v", match, err)
				}
				return
			}
			if exit, _ := classify(err); exit != tc.exit {
				t.Errorf("exit = %d, want %d (%v)", exit, tc.exit, err)
			}
		})
	}
}

func TestMemberIDComesFromMemberships(t *testing.T) {
	// Employees cannot list /members, so the member id must come from the
	// caller's own memberships.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/users/me/memberships" {
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
		w.Write([]byte(employeeMemberships))
	}))
	defer server.Close()

	s := &session{client: newClient(server.URL, "t"), org: "org"}
	id, err := s.myMemberID()
	if err != nil || id != "member-1" {
		t.Fatalf("member id = %q, %v", id, err)
	}
	if _, err := (&session{client: newClient(server.URL, "t"), org: "other"}).myMemberID(); err == nil {
		t.Error("an organization you are not in must be an error")
	}
}
