package main

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// entryFilter is the one set of selection flags shared by entries, edit and delete.
type entryFilter struct {
	from, to            string
	project             string
	billable            bool
	noBillable          bool
	descriptionContains string
}

func addFilterFlags(cmd *cobra.Command, f *entryFilter, purpose string) {
	cmd.Flags().StringVar(&f.from, "from", "", purpose+" entries starting on or after this date or time")
	cmd.Flags().StringVar(&f.to, "to", "", purpose+" entries starting before the end of this date, or before this time")
	cmd.Flags().StringVar(&f.project, "project", "", purpose+" entries of this project (name or id)")
	cmd.Flags().BoolVar(&f.billable, "billable", false, purpose+" billable entries only")
	cmd.Flags().BoolVar(&f.noBillable, "no-billable", false, purpose+" non-billable entries only")
	cmd.Flags().StringVar(&f.descriptionContains, "description-contains", "", purpose+" entries whose description contains this text, ignoring case")
	cmd.MarkFlagsMutuallyExclusive("billable", "no-billable")
}

func (f entryFilter) any() bool {
	return f.from != "" || f.to != "" || f.project != "" || f.billable || f.noBillable || f.descriptionContains != ""
}

// findEntries returns your own entries matching f, newest first. Every page is
// fetched. Ranges select by start time, which is how solidtime filters.
func (s *session) findEntries(f entryFilter, requireExplicitRange bool) ([]TimeEntry, error) {
	start, end, err := filterRange(f.from, f.to, s.cfg.Location, time.Now(), requireExplicitRange)
	if err != nil {
		return nil, err
	}
	memberID, err := s.myMemberID()
	if err != nil {
		return nil, err
	}

	// Always scoped to your own member: Employees may not read anyone else's
	// entries, and a bulk edit must never reach a colleague's time by accident.
	query := url.Values{
		"member_id": {memberID},
		"start":     {start.UTC().Format(apiTimeFormat)},
		"end":       {end.UTC().Format(apiTimeFormat)},
	}
	if f.project != "" {
		project, err := s.findProject(f.project, true)
		if err != nil {
			return nil, err
		}
		query.Add("project_ids[]", project.ID)
	}
	if f.billable {
		query.Set("billable", "true")
	}
	if f.noBillable {
		query.Set("billable", "false")
	}

	entries, err := s.client.timeEntries(s.org, query)
	if err != nil {
		return nil, err
	}
	if f.descriptionContains == "" {
		return entries, nil
	}
	needle := strings.ToLower(f.descriptionContains)
	matched := entries[:0]
	for _, entry := range entries {
		if entry.Description != nil && strings.Contains(strings.ToLower(*entry.Description), needle) {
			matched = append(matched, entry)
		}
	}
	return matched, nil
}

func newEntriesCmd() *cobra.Command {
	var filter entryFilter
	var timezone string
	var format string

	cmd := &cobra.Command{
		Use:   "entries",
		Short: "List your time entries, with their ids",
		Long: "List your own time entries, newest first, with the ids that edit and delete take.\n\n" +
			"Without --from/--to it lists today. Dates are whole days in your timezone and\n" +
			"--to is inclusive; entries are selected by their start time. An empty result\n" +
			"is not an error.",
		Example: `  solidtime entries
  solidtime entries --from 2026-01-01 --to 2026-01-31 --project Website
  solidtime entries --from 2026-01-01 --to 2026-01-31 --no-billable --json | jq '.[].id'
  solidtime entries --from 2026-01-01 --to 2026-01-31 --project Website --format html > timesheet.html`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if !contains([]string{"table", "html", "csv", "json"}, format) {
				return usageErrorf("--format must be one of: table, html, csv, json")
			}
			s, err := newSession(timezone)
			if err != nil {
				return err
			}
			entries, err := s.findEntries(filter, false)
			if err != nil {
				return err
			}

			if globals.json || format != "table" {
				out := make([]EntryJSON, 0, len(entries))
				for _, entry := range entries {
					out = append(out, s.entryJSON(entry))
				}
				if globals.json || format == "json" {
					return printJSON(out)
				}
				return renderEntryExport(os.Stdout, out, s.cfg.Location, format, filter.from, filter.to)
			}
			if len(entries) == 0 {
				fmt.Fprintln(os.Stderr, "No time entries match.")
				return nil
			}
			return s.renderEntries(entries)
		},
	}
	addFilterFlags(cmd, &filter, "list")
	cmd.Flags().StringVar(&format, "format", "table", "output: table, json, csv, html (print-ready timesheet)")
	cmd.Flags().StringVar(&timezone, "timezone", "", "IANA timezone for dates and display (default from config, else this machine's)")
	return cmd
}
