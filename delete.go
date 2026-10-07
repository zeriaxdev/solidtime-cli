package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

// DeleteJSON is what a single-entry `delete --json` prints.
type DeleteJSON struct {
	Deleted bool   `json:"deleted"`
	DryRun  bool   `json:"dry_run"`
	ID      string `json:"id"`
}

func newDeleteCmd() *cobra.Command {
	var filter entryFilter
	var yes, dryRun bool
	var timezone string

	cmd := &cobra.Command{
		Use:   "delete [id]",
		Short: "Delete one entry by id, or many by filter",
		Long: "Delete one time entry by id, or every entry of yours matching filters.\n\n" +
			"With an id the entry is deleted at once. With filters it is a bulk delete:\n" +
			"it needs --from and --to, previews the matched entries by default, and deletes\n" +
			"them only with --yes. Deleted entries cannot be restored.",
		Example: `  solidtime delete 9f1c2a7e-0000-0000-0000-000000000000
  solidtime delete --from 2026-01-15 --to 2026-01-15 --description-contains "test entry"
  solidtime delete --from 2026-01-15 --to 2026-01-15 --description-contains "test entry" --yes`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 1 && filter.any() {
				return usageErrorf("filters select entries for a bulk delete; pass either an id or filters")
			}
			s, err := newSession(timezone)
			if err != nil {
				return err
			}

			if len(args) == 0 {
				entries, err := s.findEntries(filter, true)
				if err != nil {
					return err
				}
				return s.runBulk("delete", entries, nil, yes, func(ids []string) (BulkResult, error) {
					return s.client.deleteEntries(s.org, ids)
				})
			}

			id := args[0]
			if dryRun {
				if globals.json {
					return printJSON(DeleteJSON{DryRun: true, ID: id})
				}
				fmt.Printf("Would delete %s\n", id)
				return nil
			}
			if err := s.client.deleteEntry(s.org, id); err != nil {
				if isNotFound(err) {
					return notFoundf("no time entry %s in this organization", id)
				}
				return err
			}
			if globals.json {
				return printJSON(DeleteJSON{Deleted: true, ID: id})
			}
			fmt.Printf("Deleted %s\n", id)
			return nil
		},
	}
	addFilterFlags(cmd, &filter, "delete")
	cmd.Flags().BoolVar(&yes, "yes", false, "apply a bulk delete instead of previewing it")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be deleted without deleting")
	cmd.Flags().StringVar(&timezone, "timezone", "", "IANA timezone for dates (default from config, else this machine's)")
	cmd.MarkFlagsMutuallyExclusive("yes", "dry-run")
	return cmd
}
