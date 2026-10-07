package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func doctorFake(t *testing.T) {
	t.Helper()
	fakeSolidtime(t, map[string]http.HandlerFunc{
		"GET /v1/users/me":             reply(`{"data":{"id":"u1","name":"Alex Example","timezone":"UTC"}}`),
		"GET /v1/users/me/memberships": reply(employeeMemberships),
		"GET /v1/organizations/org": reply(`{"data":{"id":"org","name":"Acme","currency":"EUR",
			"prevent_overlapping_time_entries":true,"employees_can_see_billable_rates":false}}`),
	})
}

func TestDoctorReportsEveryCheck(t *testing.T) {
	doctorFake(t)
	stdout, stderr, code := runCLI(t, "doctor", "--json")
	if code != exitOK {
		t.Fatalf("exit %d: %s %s", code, stdout, stderr)
	}
	var report DoctorJSON
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatal(err)
	}
	statuses := map[string]string{}
	for _, check := range report.Checks {
		statuses[check.Name] = check.Status
	}
	if !report.OK || statuses["api"] != "ok" || statuses["member"] != "ok" || statuses["billing"] != "warn" {
		t.Errorf("checks = %+v", report.Checks)
	}
	if strings.Contains(stdout, testToken) {
		t.Error("doctor printed the token")
	}
	if !strings.Contains(stdout, "rejected by the server") {
		t.Errorf("the overlap setting should be reported: %s", stdout)
	}
}

func TestDoctorFailsOnABadToken(t *testing.T) {
	doctorFake(t)
	t.Setenv("SOLIDTIME_TOKEN", "wrong-token")
	stdout, _, code := runCLI(t, "doctor")
	if code != exitFailure || !strings.Contains(stdout, "✗ api") || !strings.Contains(stdout, "- organization") {
		t.Errorf("exit %d:\n%s", code, stdout)
	}
	if strings.Contains(stdout, "wrong-token") {
		t.Error("doctor printed the token")
	}
}
