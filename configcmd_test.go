package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetTOMLKey(t *testing.T) {
	const base = "# my notes\ntoken = \"\"\n\n[rates]\ndefault = 50.0\n"
	tests := []struct {
		name, table, key, line, want string
	}{
		{"replaces a top-level key", "", "token", `token = "x"`,
			"# my notes\ntoken = \"x\"\n\n[rates]\ndefault = 50.0\n"},
		{"adds a top-level key before the first table", "", "timezone", `timezone = "UTC"`,
			"# my notes\ntoken = \"\"\n\ntimezone = \"UTC\"\n\n[rates]\ndefault = 50.0\n"},
		{"replaces inside a table", "rates", "default", `default = 60.0`,
			"# my notes\ntoken = \"\"\n\n[rates]\ndefault = 60.0\n"},
		{"adds inside a table", "rates", "website", `website = 120.0`,
			"# my notes\ntoken = \"\"\n\n[rates]\nwebsite = 120.0\ndefault = 50.0\n"},
		{"creates a missing table", "profiles.work", "token", `token = "w"`,
			"# my notes\ntoken = \"\"\n\n[rates]\ndefault = 50.0\n\n[profiles.work]\ntoken = \"w\"\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := setTOMLKey(base, tc.table, tc.key, tc.line); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

// pipeStdin replaces os.Stdin with text for the rest of the test.
func pipeStdin(t *testing.T, text string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	w.WriteString(text)
	w.Close()
	original := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = original })
}

func TestConfigSetGetList(t *testing.T) {
	fakeSolidtime(t, nil)
	t.Setenv("SOLIDTIME_TOKEN", "")
	t.Setenv("SOLIDTIME_TIMEZONE", "")
	path, _ := configPath()

	// The token is refused as an argument and accepted on stdin.
	if _, _, code := runCLI(t, "config", "set", "token", "abc"); code != exitUsage {
		t.Errorf("token as argument: exit %d", code)
	}
	pipeStdin(t, "piped-secret\n")
	if _, stderr, code := runCLI(t, "config", "set", "token"); code != exitOK || strings.Contains(stderr, "piped-secret") {
		t.Fatalf("set token: exit %d, stderr %q", code, stderr)
	}
	if _, _, code := runCLI(t, "config", "set", "timezone", "Europe/Berlin"); code != exitOK {
		t.Fatal("set timezone failed")
	}
	if _, _, code := runCLI(t, "config", "set", "rates.Website", "120", "--profile", "freelance"); code != exitOK {
		t.Fatal("set profile rate failed")
	}
	if _, _, code := runCLI(t, "config", "set", "rounding.type", "sideways"); code != exitUsage {
		t.Error("invalid rounding type must be a usage error")
	}

	contents, _ := os.ReadFile(path)
	text := string(contents)
	if !strings.Contains(text, `token = "piped-secret"`) || !strings.Contains(text, "[profiles.freelance.rates]") ||
		!strings.Contains(text, "# solidtime-cli configuration") {
		t.Errorf("config file:\n%s", text)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 && filepath.Separator == '/' {
		t.Errorf("mode = %v", info.Mode().Perm())
	}

	if stdout, _, code := runCLI(t, "config", "get", "timezone"); code != exitOK || stdout != "Europe/Berlin\n" {
		t.Errorf("get timezone = %q (%d)", stdout, code)
	}
	if _, _, code := runCLI(t, "config", "get", "currency"); code != exitNotFound {
		t.Errorf("unset key: exit %d, want 3", code)
	}
	if _, _, code := runCLI(t, "config", "get", "token"); code != exitUsage {
		t.Errorf("get token: exit %d, want 2", code)
	}

	stdout, _, code := runCLI(t, "config", "list", "--profile", "freelance", "--json")
	if code != exitOK || strings.Contains(stdout, "piped-secret") {
		t.Fatalf("list leaked the token or failed (%d): %s", code, stdout)
	}
	var listed struct {
		Profile *string     `json:"profile"`
		Values  []configRow `json:"values"`
	}
	if err := json.Unmarshal([]byte(stdout), &listed); err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, row := range listed.Values {
		if row.Value != nil {
			found[row.Key] = *row.Value + " (" + row.Source + ")"
		}
	}
	if found["token"] != "<redacted> (file)" || found["rates.website"] != "120 (profile)" || found["timezone"] != "Europe/Berlin (file)" {
		t.Errorf("values = %v", found)
	}
}
