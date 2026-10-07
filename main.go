package main

import (
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// Overridden at build time by goreleaser:
// -ldflags "-X main.version=v1.2.3 -X main.commit=abc123 -X main.date=2026-01-15T00:00:00Z"
var (
	version = "dev"
	commit  = ""
	date    = ""
)

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

// run executes the CLI and maps any error to an exit code in one place.
func run(args []string, stderr io.Writer) int {
	root := newRootCmd()
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		return reportError(stderr, err, globals.json)
	}
	return exitOK
}

func newRootCmd() *cobra.Command {
	// Persistent flags bind to package state; reset it so tests that build the
	// command tree repeatedly start clean.
	globals.json, globals.profile, globals.noInput, globals.noColor = false, "", false, false

	report := newReportCmd()
	root := &cobra.Command{
		Use:   "solidtime",
		Short: "Track time and report hours with solidtime from your terminal",
		Long: "Track time and report hours with solidtime (solidtime.io or self-hosted).\n\n" +
			"Run without a command to see today's hours by project. Every command takes\n" +
			"--json for machine-readable output; see 'solidtime <command> --help'.",
		Example: `  solidtime start --project Website --description "Implement checkout"
  solidtime add --date 2026-01-15 --start 09:00 --duration 2h --project Website
  solidtime entries --from 2026-01-01 --to 2026-01-31 --json`,
		Version:       versionString(),
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		// No subcommand means "report", which is what you want most of the time.
		RunE: report.RunE,
	}
	addGlobalFlags(root)
	root.Flags().AddFlagSet(report.Flags())
	root.SetVersionTemplate("solidtime {{.Version}}\n")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return asUsage(err) })

	root.AddGroup(
		&cobra.Group{ID: "timer", Title: "Timer:"},
		&cobra.Group{ID: "entries", Title: "Time entries:"},
		&cobra.Group{ID: "reports", Title: "Reports:"},
		&cobra.Group{ID: "setup", Title: "Setup:"},
	)
	add := func(group string, cmds ...*cobra.Command) {
		for _, cmd := range cmds {
			cmd.GroupID = group
			root.AddCommand(cmd)
		}
	}
	add("timer", newStartCmd(), newStopCmd(), newToggleCmd(), newStatusCmd())
	add("entries", newAddCmd(), newEntriesCmd(), newEditCmd(), newDeleteCmd())
	add("reports", report, newInvoiceCmd(), newSnapshotCmd())
	add("setup", newOrgsCmd(), newProjectsCmd(), newConfigCmd(), newDoctorCmd(), newVersionCmd())
	root.SetHelpCommandGroupID("setup")
	root.SetCompletionCommandGroupID("setup")

	markArgErrorsAsUsage(root)
	return root
}

// markArgErrorsAsUsage makes a wrong number of positional arguments exit 2.
func markArgErrorsAsUsage(cmd *cobra.Command) {
	if validate := cmd.Args; validate != nil {
		cmd.Args = func(c *cobra.Command, args []string) error { return asUsage(validate(c, args)) }
	}
	for _, child := range cmd.Commands() {
		markArgErrorsAsUsage(child)
	}
}

func versionString() string {
	out := version
	if commit != "" {
		out += " (" + commit
		if date != "" {
			out += ", " + date
		}
		out += ")"
	}
	return out
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "version",
		Short:   "Print the version",
		Example: "  solidtime version\n  solidtime version --json",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if globals.json {
				return printJSON(map[string]string{"version": version, "commit": commit, "date": date})
			}
			fmt.Println("solidtime", versionString())
			return nil
		},
	}
}

// OrgJSON is one organization in `orgs --json`.
type OrgJSON struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	MemberID string `json:"member_id"`
}

func newOrgsCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "orgs",
		Short:   "List the organizations you are a member of",
		Example: "  solidtime orgs\n  solidtime orgs --json | jq -r '.[0].id'",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, err := loadConfig(configOptions{profile: globals.profile})
			if err != nil {
				return err
			}
			if err := cfg.requireToken(); err != nil {
				return err
			}
			memberships, err := newClient(cfg.APIURL, cfg.Token).memberships()
			if err != nil {
				return err
			}

			if globals.json {
				out := make([]OrgJSON, 0, len(memberships))
				for _, m := range memberships {
					out = append(out, OrgJSON{ID: m.Organization.ID, Name: m.Organization.Name, Role: m.Role, MemberID: m.ID})
				}
				return printJSON(out)
			}
			out := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(out, "ID\tNAME\tROLE")
			for _, m := range memberships {
				fmt.Fprintf(out, "%s\t%s\t%s\n", m.Organization.ID, m.Organization.Name, m.Role)
			}
			return out.Flush()
		},
	}
}

func newProjectsCmd() *cobra.Command {
	var showArchived bool

	cmd := &cobra.Command{
		Use:   "projects",
		Short: "List projects with their ids, colors and billable rates",
		Example: `  solidtime projects
  solidtime projects --archived --json | jq -r '.[] | [.id, .name] | @tsv'`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			s, err := newSession("")
			if err != nil {
				return err
			}
			all, err := s.allProjects()
			if err != nil {
				return err
			}
			projects := make([]Project, 0, len(all))
			for _, project := range all {
				if showArchived || !project.IsArchived {
					projects = append(projects, project)
				}
			}

			if globals.json {
				return printJSON(projects)
			}
			color := useColor()
			out := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(out, "NAME\tBILLABLE\tRATE\tID")
			for _, project := range projects {
				rate := "-"
				if project.Rate != nil {
					rate = fmt.Sprintf("%.2f", *project.Rate/100)
				}
				billable := "no"
				if project.IsBillable {
					billable = "yes"
				}
				name := project.Name
				if project.IsArchived {
					name += " (archived)"
				}
				fmt.Fprintf(out, "%s%s\t%s\t%s\t%s\n", colorDot(project.Color, color), name, billable, rate, project.ID)
			}
			return out.Flush()
		},
	}
	cmd.Flags().BoolVar(&showArchived, "archived", false, "include archived projects")
	return cmd
}
