package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	_ "time/tzdata" // IANA zones on systems without a zoneinfo database, such as Windows

	"github.com/BurntSushi/toml"
)

const defaultAPIURL = "https://app.solidtime.io/api"

// Settings are the values that can live at the top of the config file and,
// overriding them, inside a [profiles.<name>] table.
type Settings struct {
	DefaultOrg string             `toml:"default_org"`
	APIURL     string             `toml:"api_url"`
	Token      string             `toml:"token"`
	Currency   string             `toml:"currency"`
	Timezone   string             `toml:"timezone"`
	Rates      map[string]float64 `toml:"rates"`
	Rounding   Rounding           `toml:"rounding"`
}

// Rounding mirrors solidtime's rounding_type / rounding_minutes query params.
type Rounding struct {
	Type    string `toml:"type"`
	Minutes int    `toml:"minutes"`
}

// fileConfig is the on-disk shape of config.toml.
type fileConfig struct {
	Settings
	Profiles map[string]Settings `toml:"profiles"`
}

// Config is the effective configuration after every source has been applied.
type Config struct {
	Settings
	Profile  string            // selected profile, empty for none
	Path     string            // the config file consulted
	Location *time.Location    // resolved from Timezone
	Sources  map[string]string // key -> flag, env, profile, file or default
}

// configOptions carries the command-line inputs that take part in resolution.
type configOptions struct {
	profile  string // --profile
	timezone string // --timezone, on the commands that take one
}

// envVars maps each setting to its environment variable. One name per setting.
var envVars = []struct{ key, name string }{
	{"token", "SOLIDTIME_TOKEN"},
	{"api_url", "SOLIDTIME_API_URL"},
	{"default_org", "SOLIDTIME_ORG"},
	{"currency", "SOLIDTIME_CURRENCY"},
	{"timezone", "SOLIDTIME_TIMEZONE"},
}

// deprecatedEnvVars are names used before v0.6. They still work, with a
// warning, so existing setups keep running; they go away before 1.0.
var deprecatedEnvVars = []struct{ key, name, replacement string }{
	{"token", "SOLIDTIME_API_TOKEN", "SOLIDTIME_TOKEN"},
	{"default_org", "SOLIDTIME_ORGANIZATION_ID", "SOLIDTIME_ORG"},
}

var profileNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// configPath follows XDG on Unix, including macOS, where os.UserConfigDir would
// point at ~/Library/Application Support — not where a CLI's config belongs.
// Windows uses the platform's own %AppData%.
func configPath() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "solidtime", "config.toml"), nil
	}
	if runtime.GOOS == "windows" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "solidtime", "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "solidtime", "config.toml"), nil
}

// readConfigFile parses the config file. A missing file is not an error:
// environment variables alone are a valid setup.
func readConfigFile(path string) (fileConfig, bool, error) {
	var file fileConfig
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return file, false, nil
	}
	if err != nil {
		return file, false, err
	}
	// Windows has no Unix permission bits to check.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return file, true, fmt.Errorf("%s is readable by other users, run: chmod 600 %s", path, path)
	}
	if _, err := toml.DecodeFile(path, &file); err != nil {
		return file, true, fmt.Errorf("parsing %s: %w", path, err)
	}
	return file, true, nil
}

// loadConfig resolves the configuration from the real file and environment.
func loadConfig(opts configOptions) (Config, error) {
	path, err := configPath()
	if err != nil {
		return Config{}, err
	}
	file, _, err := readConfigFile(path)
	if err != nil {
		return Config{}, err
	}
	cfg, warnings, err := resolveConfig(file, os.Getenv, opts)
	for _, warning := range warnings {
		fmt.Fprintln(os.Stderr, "warning:", warning)
	}
	cfg.Path = path
	return cfg, err
}

// resolveConfig applies, lowest first: built-in default, base config, selected
// profile, environment, command-line flag. It is pure so tests can cover every
// precedence rule without touching the real environment.
func resolveConfig(file fileConfig, getenv func(string) string, opts configOptions) (Config, []string, error) {
	var warnings []string
	cfg := Config{Sources: map[string]string{}}
	set := func(key, value, source string) {
		if value == "" {
			return
		}
		switch key {
		case "token":
			cfg.Token = value
		case "api_url":
			cfg.APIURL = value
		case "default_org":
			cfg.DefaultOrg = value
		case "currency":
			cfg.Currency = value
		case "timezone":
			cfg.Timezone = value
		}
		cfg.Sources[key] = source
	}
	applySettings := func(s Settings, source string) {
		set("token", s.Token, source)
		set("api_url", s.APIURL, source)
		set("default_org", s.DefaultOrg, source)
		set("currency", s.Currency, source)
		set("timezone", s.Timezone, source)
		for name, rate := range s.Rates {
			if cfg.Rates == nil {
				cfg.Rates = map[string]float64{}
			}
			cfg.Rates[strings.ToLower(name)] = rate
			cfg.Sources["rates."+strings.ToLower(name)] = source
		}
		if s.Rounding.Type != "" {
			cfg.Rounding.Type = s.Rounding.Type
			cfg.Sources["rounding.type"] = source
		}
		if s.Rounding.Minutes != 0 {
			cfg.Rounding.Minutes = s.Rounding.Minutes
			cfg.Sources["rounding.minutes"] = source
		}
	}

	set("api_url", defaultAPIURL, "default")
	set("timezone", "Local", "default")
	applySettings(file.Settings, "file")

	cfg.Profile = opts.profile
	if cfg.Profile == "" {
		cfg.Profile = getenv("SOLIDTIME_PROFILE")
	}
	if cfg.Profile != "" {
		profile, ok := file.Profiles[cfg.Profile]
		if !ok {
			names := make([]string, 0, len(file.Profiles))
			for name := range file.Profiles {
				names = append(names, name)
			}
			sort.Strings(names)
			available := "none are defined"
			if len(names) > 0 {
				available = "available: " + strings.Join(names, ", ")
			}
			return cfg, warnings, usageErrorf("profile %q is not defined in the config file (%s)", cfg.Profile, available)
		}
		applySettings(profile, "profile")
	}

	for _, old := range deprecatedEnvVars {
		if value := getenv(old.name); value != "" && getenv(old.replacement) == "" {
			set(old.key, value, "env")
			warnings = append(warnings, fmt.Sprintf("%s is deprecated, use %s", old.name, old.replacement))
		}
	}
	for _, env := range envVars {
		set(env.key, getenv(env.name), "env")
	}
	set("timezone", opts.timezone, "flag")

	cfg.APIURL = strings.TrimSuffix(cfg.APIURL, "/")
	location, err := loadLocation(cfg.Timezone)
	if err != nil {
		source := cfg.Sources["timezone"]
		if source == "flag" {
			source = "--timezone"
		}
		return cfg, warnings, usageErrorf("timezone from %s: %v", source, err)
	}
	cfg.Location = location
	return cfg, warnings, nil
}

// loadLocation accepts an IANA name, "UTC" or "Local".
func loadLocation(name string) (*time.Location, error) {
	if name == "" || strings.EqualFold(name, "local") {
		return time.Local, nil
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("unknown timezone %q, use an IANA name such as Europe/Berlin, America/New_York or UTC", name)
	}
	return location, nil
}

// requireToken is the check every API-backed command starts with.
func (c Config) requireToken() error {
	if c.Token == "" {
		return usageErrorf("no API token: run 'solidtime config set token' (reads it from stdin) or set SOLIDTIME_TOKEN")
	}
	return nil
}

// rateFor returns the flat hourly override for a project name, falling back to
// [rates].default. Zero means "use solidtime's own billable cost instead".
func (c Config) rateFor(projectName string) float64 {
	if rate, ok := c.Rates[strings.ToLower(projectName)]; ok {
		return rate
	}
	return c.Rates["default"]
}

const configTemplate = `# solidtime-cli configuration
#
# Precedence, highest first: command-line flag, environment variable, the
# selected [profiles.<name>] table, the values at the top of this file.
# Environment variables: SOLIDTIME_TOKEN, SOLIDTIME_API_URL, SOLIDTIME_ORG,
# SOLIDTIME_CURRENCY, SOLIDTIME_TIMEZONE, SOLIDTIME_PROFILE.

# API token from the web app: Profile -> API Tokens.
# Set it without putting it in your shell history: solidtime config set token
token = ""

# Leave empty to auto-detect when you belong to one organization (see: solidtime orgs)
default_org = ""

# Only needed for self-hosted instances
# api_url = "https://solidtime.example.com/api"

# IANA timezone for friendly times like "09:00" and for report day boundaries.
# Defaults to this machine's timezone.
# timezone = "Europe/Berlin"

# Overrides the symbol from your organization's currency setting. Display only.
# currency = "€"

# Flat hourly rates, used when solidtime has no billable rate configured.
# Keys are lowercased project names; "default" applies to the rest.
# [rates]
# default = 95.0

# Rounds every entry in reports before totaling. Premium-gated server-side.
# [rounding]
# type = "nearest"
# minutes = 15

# A profile overrides any of the values above when selected with
# --profile freelance or SOLIDTIME_PROFILE=freelance.
# [profiles.freelance]
# token = ""
# default_org = "00000000-0000-0000-0000-000000000000"
`

// writeDefaultConfig creates the config file from the template, mode 0600.
func writeDefaultConfig(path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists, not overwriting", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(configTemplate), 0o600)
}
