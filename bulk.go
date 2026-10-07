package main

import (
	"fmt"
	"os"
	"strings"
)

// BulkJSON is what bulk edit and delete print with --json, previews included.
type BulkJSON struct {
	DryRun    bool           `json:"dry_run"`
	Matched   int            `json:"matched"`
	Changes   map[string]any `json:"changes,omitempty"` // edit only: the change applied to every match
	Succeeded []string       `json:"succeeded"`
	Failed    []string       `json:"failed"`
	Entries   []EntryJSON    `json:"entries"` // the matched entries, as they were before
}

// runBulk previews or applies one change to every matched entry. Nothing is
// written without apply. Solidtime's bulk endpoints are not transactional and
// answer 200 even when some ids fail, so a partial result is always reported
// as a failure, naming the ids that were and were not changed.
func (s *session) runBulk(verb string, entries []TimeEntry, changes map[string]any, apply bool,
	send func(ids []string) (BulkResult, error)) error {
	if len(entries) == 0 {
		return notFoundf("no entries match the filters; nothing %s", pastTense(verb))
	}

	result := BulkJSON{DryRun: !apply, Matched: len(entries), Changes: changes, Succeeded: []string{}, Failed: []string{}}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.ID)
		result.Entries = append(result.Entries, s.entryJSON(entry))
	}

	if !apply {
		if globals.json {
			return printJSON(result)
		}
		if err := s.renderEntries(entries); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "\nDry run: would %s %d entries%s. Re-run with --yes to apply.\n", verb, len(entries), describeChanges(changes))
		return nil
	}

	outcome, sendErr := send(ids)
	result.Succeeded = append(result.Succeeded, outcome.Success...)
	result.Failed = append(result.Failed, outcome.Error...)
	if globals.json {
		if err := printJSON(result); err != nil {
			return err
		}
	} else {
		fmt.Printf("%s %d of %d entries.\n", strings.ToUpper(pastTense(verb)[:1])+pastTense(verb)[1:], len(result.Succeeded), len(entries))
	}

	if sendErr != nil {
		return fmt.Errorf("stopped after %s %d of %d entries: %w", pastTense(verb), len(result.Succeeded), len(entries), sendErr)
	}
	if len(result.Failed) > 0 {
		return fmt.Errorf("%d of %d entries were not %s: %s (solidtime gives no reason; usually the entry was deleted meanwhile or is not yours)",
			len(result.Failed), len(entries), pastTense(verb), strings.Join(result.Failed, ", "))
	}
	return nil
}

func pastTense(verb string) string {
	if strings.HasSuffix(verb, "e") {
		return verb + "d"
	}
	return verb + "ed"
}

func describeChanges(changes map[string]any) string {
	if len(changes) == 0 {
		return ""
	}
	parts := make([]string, 0, len(changes))
	for _, key := range []string{"project_id", "task_id", "description", "billable", "tags"} {
		if value, ok := changes[key]; ok {
			parts = append(parts, fmt.Sprintf("%s=%v", key, value))
		}
	}
	return ", setting " + strings.Join(parts, " ")
}
