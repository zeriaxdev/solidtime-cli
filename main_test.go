package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func ptr[T any](v T) *T { return &v }

// testToken is what every fake server expects. Tests assert it never leaks.
const testToken = "test-token-do-not-print"

// fakeSolidtime serves routes keyed by "METHOD /path" and points the CLI at it
// through the environment, with an empty config directory.
func fakeSolidtime(t *testing.T, routes map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			http.Error(w, `{"message":"Unauthenticated."}`, http.StatusUnauthorized)
			return
		}
		if handler, ok := routes[r.Method+" "+r.URL.Path]; ok {
			handler(w, r)
			return
		}
		http.Error(w, `{"message":"no route in fake for `+r.Method+" "+r.URL.Path+`"}`, http.StatusNotFound)
	}))
	t.Cleanup(server.Close)

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SOLIDTIME_TOKEN", testToken)
	t.Setenv("SOLIDTIME_API_URL", server.URL)
	t.Setenv("SOLIDTIME_ORG", "org")
	t.Setenv("SOLIDTIME_TIMEZONE", "UTC")
	t.Setenv("SOLIDTIME_PROFILE", "")
	t.Setenv("CI", "")
	return server
}

// reply returns a handler that writes body as JSON.
func reply(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	}
}

const employeeMemberships = `{"data":[{"id":"member-1","organization":{"id":"org","name":"Acme"},"role":"employee"}]}`

// runCLI runs the CLI in-process and captures stdout, stderr and the exit code.
func runCLI(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	capture := func(target **os.File) func() string {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		original := *target
		*target = w
		done := make(chan string)
		go func() {
			out, _ := io.ReadAll(r)
			done <- string(out)
		}()
		return func() string {
			w.Close()
			*target = original
			return <-done
		}
	}
	stopOut := capture(&os.Stdout)
	stopErr := capture(&os.Stderr)
	code := run(args, os.Stderr)
	return stopOut(), stopErr(), code
}

func TestExitCodes(t *testing.T) {
	fakeSolidtime(t, map[string]http.HandlerFunc{
		"GET /v1/users/me/time-entries/active": reply(`{"data":null}`),
	})

	tests := []struct {
		name string
		args []string
		want int
	}{
		{"success", []string{"status"}, exitOK},
		{"unknown flag", []string{"status", "--bogus"}, exitUsage},
		{"unknown command", []string{"frobnicate"}, exitUsage},
		{"unexpected argument", []string{"stop", "now"}, exitUsage},
		{"bad flag value", []string{"report", "--group", "planet"}, exitUsage},
		{"missing target", []string{"orgs"}, exitNotFound}, // the fake has no memberships route
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, stderr, code := runCLI(t, tc.args...); code != tc.want {
				t.Errorf("exit = %d, want %d (stderr: %s)", code, tc.want, stderr)
			}
		})
	}
}

func TestMissingTokenIsUsageError(t *testing.T) {
	fakeSolidtime(t, nil)
	t.Setenv("SOLIDTIME_TOKEN", "")
	_, stderr, code := runCLI(t, "status")
	if code != exitUsage || !strings.Contains(stderr, "config set token") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

func TestJSONErrorsGoToStderrOnly(t *testing.T) {
	fakeSolidtime(t, map[string]http.HandlerFunc{
		"GET /v1/users/me/time-entries/active": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"message":"This action is unauthorized."}`)
		},
	})

	stdout, stderr, code := runCLI(t, "status", "--json")
	if code != exitFailure {
		t.Errorf("exit = %d", code)
	}
	if stdout != "" {
		t.Errorf("stdout must stay empty on error, got %q", stdout)
	}
	var payload errorJSON
	if err := json.Unmarshal([]byte(stderr), &payload); err != nil {
		t.Fatalf("stderr is not JSON: %v\n%s", err, stderr)
	}
	if payload.Error.Code != "forbidden" || payload.Error.Status != 403 || payload.Error.Message == "" {
		t.Errorf("error payload = %+v", payload.Error)
	}
}

func TestVersionJSON(t *testing.T) {
	stdout, _, code := runCLI(t, "version", "--json")
	var payload map[string]string
	if code != exitOK || json.Unmarshal([]byte(stdout), &payload) != nil || payload["version"] == "" {
		t.Errorf("exit %d, stdout %q", code, stdout)
	}
}
