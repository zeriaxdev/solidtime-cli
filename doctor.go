package main

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
)

// Check is one line of `doctor` output.
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warn, fail or skip
	Detail string `json:"detail"`
}

// DoctorJSON is what `doctor --json` prints.
type DoctorJSON struct {
	OK     bool    `json:"ok"`
	Checks []Check `json:"checks"`
}

func newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check configuration, connectivity and permissions",
		Long: "Check that the CLI can reach solidtime and act for you: config file, token,\n" +
			"API URL, organization, member id and what your role allows. It changes\n" +
			"nothing and never prints the token. Exits 1 when any check fails.",
		Example: "  solidtime doctor\n  solidtime doctor --profile freelance --json",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			checks := diagnose()
			report := DoctorJSON{OK: true, Checks: checks}
			for _, check := range checks {
				if check.Status == "fail" {
					report.OK = false
				}
			}
			if globals.json {
				if err := printJSON(report); err != nil {
					return err
				}
			} else {
				marks := map[string]string{"ok": "✓", "warn": "!", "fail": "✗", "skip": "-"}
				for _, check := range checks {
					fmt.Printf("%s %-12s %s\n", marks[check.Status], check.Name, check.Detail)
				}
			}
			if !report.OK {
				return fmt.Errorf("some checks failed")
			}
			return nil
		},
	}
}

// diagnose runs every check it can; one that cannot run because an earlier
// one failed is reported as skipped rather than hidden.
func diagnose() []Check {
	var checks []Check
	add := func(name, status, format string, args ...any) {
		checks = append(checks, Check{Name: name, Status: status, Detail: fmt.Sprintf(format, args...)})
	}
	skipRest := func(names ...string) []Check {
		for _, name := range names {
			add(name, "skip", "needs the checks above")
		}
		return checks
	}

	path, err := configPath()
	if err != nil {
		add("config", "fail", "%v", err)
		return skipRest("token", "api", "organization", "member", "permissions", "timezone")
	}
	if _, exists, err := readConfigFile(path); err != nil {
		add("config", "fail", "%v", err)
		return skipRest("token", "api", "organization", "member", "permissions", "timezone")
	} else if exists {
		add("config", "ok", "%s", path)
	} else {
		add("config", "warn", "%s does not exist; using environment variables only", path)
	}

	cfg, err := loadConfig(configOptions{profile: globals.profile})
	if err != nil {
		add("config", "fail", "%v", err)
		return skipRest("token", "api", "organization", "member", "permissions", "timezone")
	}
	if cfg.Profile != "" {
		add("profile", "ok", "%s", cfg.Profile)
	}
	if cfg.Token == "" {
		add("token", "fail", "not set: run 'solidtime config set token' or set SOLIDTIME_TOKEN")
		return skipRest("api", "organization", "member", "permissions", "timezone")
	}
	add("token", "ok", "set (from %s)", cfg.Sources["token"])

	client := newClient(cfg.APIURL, cfg.Token)
	user, err := client.me()
	if err != nil {
		hint := ""
		if _, code := classify(err); code == "unauthenticated" {
			hint = " — the token is wrong, expired or for another instance"
		}
		add("api", "fail", "%s: %v%s", cfg.APIURL, err, hint)
		return skipRest("organization", "member", "permissions", "timezone")
	}
	add("api", "ok", "%s, signed in as %s (server version is not exposed by the API)", cfg.APIURL, user.Name)

	memberships, err := client.memberships()
	if err != nil {
		add("organization", "fail", "%v", err)
		return skipRest("member", "permissions", "timezone")
	}
	orgID, err := resolveOrg(memberships, cfg.DefaultOrg)
	if err != nil {
		add("organization", "fail", "%v", err)
		return skipRest("member", "permissions", "timezone")
	}
	membership, err := findMembership(memberships, orgID)
	if err != nil {
		add("organization", "fail", "%v", err)
		return skipRest("member", "permissions", "timezone")
	}
	source := "only membership"
	if cfg.DefaultOrg != "" {
		source = "from " + cfg.Sources["default_org"]
	}
	add("organization", "ok", "%s (%s, %s)", membership.Organization.Name, orgID, source)
	add("member", "ok", "%s, role %s", membership.ID, membership.Role)

	if canViewAll(membership.Role) {
		add("permissions", "ok", "may read everyone's time; entries, edit and delete still act on yours only")
	} else {
		add("permissions", "ok", "%s: reads and changes your own time only; reports cover your time", membership.Role)
	}
	if org, err := client.organization(orgID); err != nil {
		add("settings", "warn", "could not read organization settings: %v", err)
	} else {
		overlap := "allowed"
		if org.PreventOverlappingTimeEntries {
			overlap = "rejected by the server"
		}
		add("settings", "ok", "currency %s, overlapping entries %s", org.Currency, overlap)
		if !canViewAll(membership.Role) && !org.EmployeesCanSeeBillableRates {
			add("billing", "warn", "billable amounts are hidden from your role; configure [rates] to see money in reports")
		}
	}

	local := cfg.Location.String()
	if user.Timezone != "" && user.Timezone != local && !(local == "Local" && sameZone(user.Timezone)) {
		add("timezone", "warn", "CLI uses %s, your solidtime profile uses %s; set one with 'solidtime config set timezone %s'", local, user.Timezone, user.Timezone)
	} else {
		add("timezone", "ok", "%s", local)
	}
	return checks
}

// sameZone reports whether name currently has this machine's offset, so a
// Local timezone matching the profile's is not flagged.
func sameZone(name string) bool {
	loc, err := time.LoadLocation(name)
	if err != nil {
		return false
	}
	now := time.Now()
	_, a := now.In(loc).Zone()
	_, b := now.Zone()
	return a == b
}
