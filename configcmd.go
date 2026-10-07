package main

import (
	"bytes"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/BurntSushi/toml"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// configKeys are the settable keys besides rates.<project>, in display order.
var configKeys = []string{"token", "api_url", "default_org", "currency", "timezone", "rounding.type", "rounding.minutes"}

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Read and change the configuration file",
		Long: "Read and change ~/.config/solidtime/config.toml.\n\n" +
			"Keys: " + strings.Join(configKeys, ", ") + ", rates.<project>.\n" +
			"With --profile, set writes into [profiles.<name>] and get/list show the\n" +
			"values that profile resolves to.",
		Args: cobra.NoArgs,
	}

	cmd.AddCommand(&cobra.Command{
		Use:     "init",
		Short:   "Write a commented starter config, mode 0600",
		Example: "  solidtime config init",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			path, err := configPath()
			if err != nil {
				return err
			}
			if err := writeDefaultConfig(path); err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "Wrote %s\nNext: solidtime config set token   (paste the token from Profile -> API Tokens)\n", path)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:     "path",
		Short:   "Print the config file location",
		Example: "  solidtime config path\n  $EDITOR \"$(solidtime config path)\"",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			path, err := configPath()
			if err != nil {
				return err
			}
			fmt.Println(path)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "set <key> [value]",
		Short: "Set a value in the config file, keeping its comments",
		Long: "Set a value in the config file, keeping its comments and layout.\n\n" +
			"The token is never taken as an argument, so it stays out of your shell history:\n" +
			"`config set token` reads it from stdin, or prompts for it without echo.",
		Example: `  solidtime config set token                 # prompts, or: pbpaste | solidtime config set token
  solidtime config set timezone Europe/Berlin
  solidtime config set rates.website 120 --profile freelance`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(_ *cobra.Command, args []string) error {
			key := args[0]
			var value string
			switch {
			case key == "token" && len(args) == 2:
				return usageErrorf("pass the token on stdin, not as an argument, so it stays out of your shell history")
			case key == "token":
				token, err := readSecret(os.Stdin, "API token: ")
				if err != nil {
					return err
				}
				value = token
			case len(args) == 1:
				return usageErrorf("missing value for %s", key)
			default:
				value = args[1]
			}
			return setConfigValue(globals.profile, key, value)
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "get <key>",
		Short: "Print the effective value of one setting",
		Long: "Print the effective value of one setting, after flags, environment and profile.\n" +
			"Exits 3 when the setting is not set. The token is never printed; use\n" +
			"'solidtime doctor' to check it.",
		Example: `  solidtime config get timezone
  solidtime config get default_org --profile freelance
  solidtime config get api_url --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			key := args[0]
			if key == "token" {
				return usageErrorf("the token is never printed; 'solidtime doctor' checks that it works")
			}
			if !isConfigKey(key) {
				return usageErrorf("unknown key %q; keys are %s and rates.<project>", key, strings.Join(configKeys, ", "))
			}
			cfg, err := loadConfig(configOptions{profile: globals.profile})
			if err != nil {
				return err
			}
			for _, row := range configRows(cfg) {
				if row.Key != key {
					continue
				}
				if row.Value == nil {
					return notFoundf("%s is not set", key)
				}
				if globals.json {
					return printJSON(row)
				}
				fmt.Println(*row.Value)
				return nil
			}
			return notFoundf("%s is not set", key)
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "Show every effective setting and where it came from",
		Example: `  solidtime config list
  solidtime config list --profile freelance --json`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, err := loadConfig(configOptions{profile: globals.profile})
			if err != nil {
				return err
			}
			rows := configRows(cfg)
			if globals.json {
				return printJSON(struct {
					Path    string      `json:"path"`
					Profile *string     `json:"profile"`
					Values  []configRow `json:"values"`
				}{cfg.Path, nonEmpty(cfg.Profile), rows})
			}
			fmt.Fprintf(os.Stderr, "# %s", cfg.Path)
			if cfg.Profile != "" {
				fmt.Fprintf(os.Stderr, " (profile %s)", cfg.Profile)
			}
			fmt.Fprintln(os.Stderr)
			out := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(out, "KEY\tVALUE\tSOURCE")
			for _, row := range rows {
				value, source := "", "-"
				if row.Value != nil {
					value, source = *row.Value, row.Source
				}
				fmt.Fprintf(out, "%s\t%s\t%s\n", row.Key, value, source)
			}
			return out.Flush()
		},
	})
	return cmd
}

func isConfigKey(key string) bool {
	name, isRate := strings.CutPrefix(key, "rates.")
	return contains(configKeys, key) || (isRate && name != "")
}

// configRow is one setting in `config get/list --json`.
type configRow struct {
	Key    string  `json:"key"`
	Value  *string `json:"value"`  // null when unset; "<redacted>" for a set token
	Source string  `json:"source"` // flag, env, profile, file or default
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// configRows flattens the effective config for display. The token's value is
// never included, only whether it is set.
func configRows(cfg Config) []configRow {
	values := map[string]string{
		"api_url":     cfg.APIURL,
		"default_org": cfg.DefaultOrg,
		"currency":    cfg.Currency,
		"timezone":    cfg.Timezone,
	}
	if cfg.Token != "" {
		values["token"] = "<redacted>"
	}
	if cfg.Rounding.Type != "" {
		values["rounding.type"] = cfg.Rounding.Type
	}
	if cfg.Rounding.Minutes != 0 {
		values["rounding.minutes"] = strconv.Itoa(cfg.Rounding.Minutes)
	}

	keys := append([]string{}, configKeys...)
	var rateKeys []string
	for name, rate := range cfg.Rates {
		key := "rates." + name
		rateKeys = append(rateKeys, key)
		values[key] = strconv.FormatFloat(rate, 'f', -1, 64)
	}
	sort.Strings(rateKeys)
	keys = append(keys, rateKeys...)

	rows := make([]configRow, 0, len(keys))
	for _, key := range keys {
		row := configRow{Key: key, Source: cfg.Sources[key]}
		if value, ok := values[key]; ok && value != "" {
			row.Value = &value
		}
		rows = append(rows, row)
	}
	return rows
}

// parseConfigValue validates value for key and returns the TOML table it lives
// in (relative to the profile) and the typed value to write.
func parseConfigValue(key, value string) (string, any, error) {
	value = strings.TrimSpace(value)
	switch key {
	case "token", "default_org", "currency":
		if value == "" {
			return "", nil, usageErrorf("%s must not be empty", key)
		}
		return "", value, nil
	case "api_url":
		parsed, err := url.Parse(value)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			return "", nil, usageErrorf("api_url must be an http(s) URL ending in /api, e.g. https://solidtime.example.com/api")
		}
		return "", strings.TrimSuffix(value, "/"), nil
	case "timezone":
		if _, err := loadLocation(value); err != nil {
			return "", nil, asUsage(err)
		}
		return "", value, nil
	case "rounding.type":
		switch value {
		case "up", "down", "nearest":
			return "rounding", value, nil
		}
		return "", nil, usageErrorf("rounding.type must be one of: up, down, nearest")
	case "rounding.minutes":
		minutes, err := strconv.Atoi(value)
		if err != nil || minutes <= 0 {
			return "", nil, usageErrorf("rounding.minutes must be a whole number of minutes above zero")
		}
		return "rounding", int64(minutes), nil
	}
	if name, ok := strings.CutPrefix(key, "rates."); ok && name != "" {
		rate, err := strconv.ParseFloat(value, 64)
		if err != nil || rate < 0 {
			return "", nil, usageErrorf("%s must be a number, e.g. 95 or 87.5", key)
		}
		return "rates", rate, nil
	}
	return "", nil, usageErrorf("unknown key %q; keys are %s and rates.<project>", key, strings.Join(configKeys, ", "))
}

// setConfigValue writes one key into the config file, creating it from the
// template when missing.
func setConfigValue(profile, key, value string) error {
	if profile != "" && !profileNamePattern.MatchString(profile) {
		return usageErrorf("profile names may contain only letters, digits, - and _")
	}
	table, typed, err := parseConfigValue(key, value)
	if err != nil {
		return err
	}
	leaf := key[strings.LastIndex(key, ".")+1:]
	if table == "rates" {
		leaf = strings.ToLower(strings.TrimPrefix(key, "rates."))
	}
	if profile != "" {
		table = strings.TrimSuffix("profiles."+profile+"."+table, ".")
	}

	path, err := configPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := writeDefaultConfig(path); err != nil {
			return err
		}
	}
	if _, _, err := readConfigFile(path); err != nil {
		return err
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	var line bytes.Buffer
	if err := toml.NewEncoder(&line).Encode(map[string]any{leaf: typed}); err != nil {
		return err
	}
	updated := setTOMLKey(string(contents), table, leaf, strings.TrimSpace(line.String()))

	// Never write a file that no longer parses.
	var check fileConfig
	if _, err := toml.Decode(updated, &check); err != nil {
		return fmt.Errorf("refusing to write %s, the edit would not parse: %w", path, err)
	}
	if err := os.WriteFile(path, []byte(updated), 0o600); err != nil {
		return err
	}
	shown := typed
	if key == "token" {
		shown = "<redacted>"
	}
	where := filepath.Base(path)
	if profile != "" {
		where += " [profiles." + profile + "]"
	}
	fmt.Fprintf(os.Stderr, "Set %s = %v in %s\n", key, shown, where)
	return nil
}

// setTOMLKey replaces `key = ...` inside [table] ("" is the top level), or adds
// it. Editing lines rather than re-encoding keeps the user's comments.
func setTOMLKey(contents, table, key, line string) string {
	lines := strings.Split(contents, "\n")
	current := ""
	headerAt, firstHeader := -1, -1
	if table == "" {
		headerAt = 0
	}
	keyNames := []string{key, strconv.Quote(key)}

	for i, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "[") && !strings.HasPrefix(trimmed, "[[") {
			name := strings.TrimSpace(strings.Trim(strings.SplitN(trimmed, "#", 2)[0], " []"))
			current = strings.ReplaceAll(name, " ", "")
			if firstHeader == -1 {
				firstHeader = i
			}
			if current == table {
				headerAt = i
			}
			continue
		}
		if current != table {
			continue
		}
		for _, name := range keyNames {
			if rest, ok := strings.CutPrefix(trimmed, name); ok && strings.HasPrefix(strings.TrimSpace(rest), "=") {
				lines[i] = line
				return strings.Join(lines, "\n")
			}
		}
	}

	switch {
	case table == "" && firstHeader >= 0:
		// Top-level keys must come before the first table.
		lines = append(lines[:firstHeader], append([]string{line, ""}, lines[firstHeader:]...)...)
	case table == "":
		lines = append(lines, line)
	case headerAt >= 0:
		lines = append(lines[:headerAt+1], append([]string{line}, lines[headerAt+1:]...)...)
	default:
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		lines = append(lines, "", "["+table+"]", line, "")
	}
	return strings.Join(lines, "\n")
}

// readSecret reads one line from r, prompting without echo when r is a
// terminal and prompting is allowed.
func readSecret(r *os.File, promptText string) (string, error) {
	if term.IsTerminal(int(r.Fd())) {
		if globals.noInput || globals.json || os.Getenv("CI") != "" {
			return "", usageErrorf("pipe the token on stdin, e.g. printf %%s \"$TOKEN\" | solidtime config set token")
		}
		fmt.Fprint(os.Stderr, promptText)
		secret, err := term.ReadPassword(int(r.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(secret)), nil
	}
	data, err := io.ReadAll(io.LimitReader(r, 64*1024))
	if err != nil {
		return "", err
	}
	secret := strings.TrimSpace(string(data))
	if secret == "" {
		return "", usageErrorf("no token on stdin")
	}
	return secret, nil
}
