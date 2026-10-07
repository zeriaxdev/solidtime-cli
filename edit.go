package main

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
)

type editFlags struct {
	filter         entryFilter
	setProject     string
	setTask        string
	setDescription string
	setBillable    bool
	setTags        []string
	setStart       string
	setEnd         string
	setDuration    string
	yes, dryRun    bool
	timezone       string
}

// EditJSON is what a single-entry `edit --json` prints.
type EditJSON struct {
	Updated bool           `json:"updated"`
	DryRun  bool           `json:"dry_run"`
	ID      string         `json:"id"`
	Changes map[string]any `json:"changes"`
	Entry   *EntryJSON     `json:"entry"` // after the update; null for a dry run
}

func newEditCmd() *cobra.Command {
	var f editFlags
	cmd := &cobra.Command{
		Use:   "edit [id]",
		Short: "Change one entry by id, or many by filter",
		Long: "Change one time entry by id, or every entry of yours matching filters.\n\n" +
			"Changes are --set-* flags; plain flags such as --project are filters, the same\n" +
			"ones `entries` takes. An empty string clears a value: --set-project \"\".\n" +
			"--set-project also clears the task unless --set-task is given.\n\n" +
			"With an id the change is applied at once. With filters it is a bulk edit:\n" +
			"it needs --from and --to, previews the matched entries by default, and\n" +
			"changes them only with --yes. Start and end can only be changed one entry\n" +
			"at a time, because solidtime's bulk endpoint cannot change them.",
		Example: `  solidtime edit 9f1c2a7e-0000-0000-0000-000000000000 --set-description "Checkout flow" --set-billable
  solidtime edit 9f1c2a7e-0000-0000-0000-000000000000 --set-start "2026-01-15 09:15" --set-duration 1h45m
  solidtime edit --from 2026-01-01 --to 2026-01-31 --project Website --set-billable=false --yes`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEdit(cmd, f, args)
		},
	}
	addFilterFlags(cmd, &f.filter, "edit")
	flags := cmd.Flags()
	flags.StringVar(&f.setProject, "set-project", "", "move to this project (name or id); \"\" removes the project")
	flags.StringVar(&f.setTask, "set-task", "", "set the task (name or id); \"\" removes it")
	flags.StringVar(&f.setDescription, "set-description", "", "replace the description")
	flags.BoolVar(&f.setBillable, "set-billable", false, "set billable; --set-billable=false to clear")
	flags.StringArrayVar(&f.setTags, "set-tag", nil, "replace the tags (name or id; repeat); --set-tag \"\" removes all")
	flags.StringVar(&f.setStart, "set-start", "", "new start, RFC3339 or local \"2026-01-15 09:00\" (single entry only)")
	flags.StringVar(&f.setEnd, "set-end", "", "new end, same formats (single entry only)")
	flags.StringVar(&f.setDuration, "set-duration", "", "new length from --set-start: 2h, 1h30m, 1:30 (single entry only)")
	flags.BoolVar(&f.yes, "yes", false, "apply a bulk edit instead of previewing it")
	flags.BoolVar(&f.dryRun, "dry-run", false, "show what would change without changing anything")
	flags.StringVar(&f.timezone, "timezone", "", "IANA timezone for dates and local times (default from config, else this machine's)")
	cmd.MarkFlagsMutuallyExclusive("set-end", "set-duration")
	cmd.MarkFlagsMutuallyExclusive("yes", "dry-run")
	return cmd
}

func runEdit(cmd *cobra.Command, f editFlags, args []string) error {
	single := len(args) == 1
	changed := cmd.Flags().Changed
	timeChange := changed("set-start") || changed("set-end") || changed("set-duration")
	if single && f.filter.any() {
		return usageErrorf("filters such as --from or --project select entries for a bulk edit; with an id, use --set-* flags to change it")
	}
	if !single && timeChange {
		return usageErrorf("start and end can only be changed one entry at a time: pass the entry id (see 'solidtime entries')")
	}
	if changed("set-duration") && !changed("set-start") {
		return usageErrorf("--set-duration needs --set-start (solidtime cannot read back a single entry's start); or use --set-end")
	}

	s, err := newSession(f.timezone)
	if err != nil {
		return err
	}
	changes, err := s.editChanges(cmd, f)
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		return usageErrorf("nothing to change: pass at least one --set-* flag")
	}

	if !single {
		entries, err := s.findEntries(f.filter, true)
		if err != nil {
			return err
		}
		return s.runBulk("update", entries, changes, f.yes, func(ids []string) (BulkResult, error) {
			return s.client.updateEntries(s.org, ids, changes)
		})
	}

	id := args[0]
	if f.dryRun {
		if globals.json {
			return printJSON(EditJSON{DryRun: true, ID: id, Changes: changes})
		}
		fmt.Printf("Would update %s%s\n", id, describeChanges(changes))
		return nil
	}
	updated, err := s.client.updateEntry(s.org, id, changes)
	if err != nil {
		if isNotFound(err) {
			return notFoundf("no time entry %s in this organization", id)
		}
		return err
	}
	if globals.json {
		out := s.entryJSON(updated)
		return printJSON(EditJSON{Updated: true, ID: id, Changes: changes, Entry: &out})
	}
	fmt.Printf("Updated %s\n", s.summarize(updated))
	return nil
}

// editChanges turns the --set-* flags into an API change set. Keys are only
// present for flags that were given, so nothing else is touched.
func (s *session) editChanges(cmd *cobra.Command, f editFlags) (map[string]any, error) {
	changed := cmd.Flags().Changed
	changes := map[string]any{}

	projectID := ""
	if changed("set-project") {
		if f.setProject == "" {
			changes["project_id"] = nil
		} else {
			project, err := s.findProject(f.setProject, false)
			if err != nil {
				return nil, err
			}
			projectID = project.ID
			changes["project_id"] = project.ID
		}
		// A task belongs to one project; keeping the old one would leave the
		// entry pointing at another project's task.
		if !changed("set-task") {
			changes["task_id"] = nil
		}
	}
	if changed("set-task") {
		if f.setTask == "" {
			changes["task_id"] = nil
		} else {
			task, err := s.findTask(f.setTask, projectID)
			if err != nil {
				return nil, err
			}
			changes["task_id"] = task.ID
			// Solidtime requires project_id alongside task_id.
			changes["project_id"] = task.ProjectID
		}
	}
	if changed("set-description") {
		changes["description"] = f.setDescription
	}
	if changed("set-billable") {
		changes["billable"] = f.setBillable
	}
	if changed("set-tag") {
		var names []string
		for _, tag := range f.setTags {
			if tag != "" {
				names = append(names, tag)
			}
		}
		ids := []string{}
		if len(names) > 0 {
			var err error
			if ids, err = s.findTags(names); err != nil {
				return nil, err
			}
		}
		changes["tags"] = ids
	}

	if changed("set-start") {
		start, err := parseInstant("set-start", f.setStart, s.cfg.Location)
		if err != nil {
			return nil, err
		}
		changes["start"] = start.UTC().Format(apiTimeFormat)
		if changed("set-duration") {
			d, err := parseDuration("set-duration", f.setDuration)
			if err != nil {
				return nil, err
			}
			changes["end"] = start.Add(d).UTC().Format(apiTimeFormat)
		}
	}
	if changed("set-end") {
		end, err := parseInstant("set-end", f.setEnd, s.cfg.Location)
		if err != nil {
			return nil, err
		}
		changes["end"] = end.UTC().Format(apiTimeFormat)
		if start, ok := changes["start"].(string); ok {
			if parsed, _ := time.Parse(apiTimeFormat, start); !end.After(parsed) {
				return nil, usageErrorf("--set-end must be after --set-start")
			}
		}
	}
	return changes, nil
}
