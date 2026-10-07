package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
)

func envFrom(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func decodeConfig(t *testing.T, text string) fileConfig {
	t.Helper()
	var file fileConfig
	if _, err := toml.Decode(text, &file); err != nil {
		t.Fatal(err)
	}
	return file
}

const precedenceConfig = `
token = "file-token"
default_org = "file-org"
timezone = "Europe/Berlin"

[rates]
default = 50.0

[profiles.work]
token = "profile-token"
default_org = "profile-org"

[profiles.work.rates]
website = 120.0
`

func TestConfigPrecedence(t *testing.T) {
	file := decodeConfig(t, precedenceConfig)

	t.Run("built-in default", func(t *testing.T) {
		cfg, _, err := resolveConfig(fileConfig{}, envFrom(nil), configOptions{})
		if err != nil || cfg.APIURL != defaultAPIURL || cfg.Location != time.Local {
			t.Errorf("cfg = %+v, %v", cfg.Settings, err)
		}
	})
	t.Run("file over default", func(t *testing.T) {
		cfg, _, _ := resolveConfig(file, envFrom(nil), configOptions{})
		if cfg.Token != "file-token" || cfg.Sources["token"] != "file" || cfg.Location.String() != "Europe/Berlin" {
			t.Errorf("cfg = %+v", cfg.Settings)
		}
	})
	t.Run("profile over file", func(t *testing.T) {
		cfg, _, _ := resolveConfig(file, envFrom(nil), configOptions{profile: "work"})
		if cfg.Token != "profile-token" || cfg.DefaultOrg != "profile-org" || cfg.Sources["token"] != "profile" {
			t.Errorf("cfg = %+v", cfg.Settings)
		}
		// Profile rates add to the base ones rather than replacing the table.
		if cfg.rateFor("Website") != 120 || cfg.rateFor("other") != 50 {
			t.Errorf("rates = %v", cfg.Rates)
		}
	})
	t.Run("env over profile", func(t *testing.T) {
		env := envFrom(map[string]string{"SOLIDTIME_TOKEN": "env-token", "SOLIDTIME_PROFILE": "work"})
		cfg, _, _ := resolveConfig(file, env, configOptions{})
		if cfg.Token != "env-token" || cfg.DefaultOrg != "profile-org" || cfg.Profile != "work" {
			t.Errorf("cfg = %+v profile %q", cfg.Settings, cfg.Profile)
		}
	})
	t.Run("flag over env", func(t *testing.T) {
		env := envFrom(map[string]string{"SOLIDTIME_TIMEZONE": "Asia/Tokyo", "SOLIDTIME_PROFILE": "nope"})
		cfg, _, err := resolveConfig(file, env, configOptions{timezone: "America/New_York", profile: "work"})
		if err != nil || cfg.Location.String() != "America/New_York" || cfg.Sources["timezone"] != "flag" {
			t.Errorf("cfg = %+v, %v", cfg.Settings, err)
		}
		if cfg.Profile != "work" {
			t.Errorf("--profile must beat SOLIDTIME_PROFILE, got %q", cfg.Profile)
		}
	})
}

// time_Local avoids importing time just for one comparison.
func time_Local() any {
	cfg, _, _ := resolveConfig(fileConfig{}, envFrom(nil), configOptions{})
	return cfg.Location
}

func TestUnknownProfileListsTheDefinedOnes(t *testing.T) {
	_, _, err := resolveConfig(decodeConfig(t, precedenceConfig), envFrom(nil), configOptions{profile: "client"})
	if exit, _ := classify(err); exit != exitUsage || !strings.Contains(err.Error(), "available: work") {
		t.Errorf("err = %v", err)
	}
}

func TestDeprecatedEnvVarsStillWorkWithAWarning(t *testing.T) {
	cfg, warnings, _ := resolveConfig(fileConfig{}, envFrom(map[string]string{"SOLIDTIME_API_TOKEN": "old"}), configOptions{})
	if cfg.Token != "old" || len(warnings) != 1 || !strings.Contains(warnings[0], "SOLIDTIME_TOKEN") {
		t.Errorf("token %q, warnings %v", cfg.Token, warnings)
	}
	// The new name wins, silently, when both are set.
	cfg, warnings, _ = resolveConfig(fileConfig{}, envFrom(map[string]string{"SOLIDTIME_API_TOKEN": "old", "SOLIDTIME_TOKEN": "new"}), configOptions{})
	if cfg.Token != "new" || len(warnings) != 0 {
		t.Errorf("token %q, warnings %v", cfg.Token, warnings)
	}
}

func TestUnknownTimezoneIsAUsageError(t *testing.T) {
	_, _, err := resolveConfig(fileConfig{}, envFrom(nil), configOptions{timezone: "Mars/Olympus"})
	if exit, _ := classify(err); exit != exitUsage || !strings.Contains(err.Error(), "--timezone") {
		t.Errorf("err = %v", err)
	}
}

func TestConfigPathHonoursXDG(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path, err := configPath()
	if err != nil || path != filepath.Join(dir, "solidtime", "config.toml") {
		t.Errorf("path = %q, %v", path, err)
	}
}

func TestConfigFileMustBePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix permission bits")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`token = "x"`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readConfigFile(path); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("err = %v", err)
	}
	os.Chmod(path, 0o600)
	if file, _, err := readConfigFile(path); err != nil || file.Token != "x" {
		t.Errorf("file = %+v, %v", file, err)
	}
}
