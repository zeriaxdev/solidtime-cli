package main

import (
	"fmt"
	"os"
	"text/tabwriter"
	"time"
)

// EntryJSON is the public JSON shape of a time entry. Field names are a
// compatibility promise: add fields freely, never rename or repurpose one.
type EntryJSON struct {
	ID              string   `json:"id"`
	Start           string   `json:"start"`            // RFC3339, UTC
	End             *string  `json:"end"`              // null while running
	DurationSeconds *int     `json:"duration_seconds"` // null while running
	Description     string   `json:"description"`
	ProjectID       *string  `json:"project_id"`
	Project         *string  `json:"project"` // resolved name
	TaskID          *string  `json:"task_id"`
	Task            *string  `json:"task"` // resolved name
	Tags            []string `json:"tags"` // tag ids
	Billable        bool     `json:"billable"`
	Type            string   `json:"type"`
}

func (s *session) entryJSON(entry TimeEntry) EntryJSON {
	out := EntryJSON{
		ID:        entry.ID,
		Start:     entry.Start,
		End:       entry.End,
		ProjectID: entry.ProjectID,
		Project:   s.projectName(entry.ProjectID),
		TaskID:    entry.TaskID,
		Task:      s.taskName(entry.TaskID),
		Tags:      entry.Tags,
		Billable:  entry.Billable,
		Type:      entry.Type,
	}
	if out.Tags == nil {
		out.Tags = []string{}
	}
	if out.Type == "" {
		out.Type = "work"
	}
	if entry.Description != nil {
		out.Description = *entry.Description
	}
	if start, end, ok := entryTimes(entry); ok && end != nil {
		seconds := int(end.Sub(start).Seconds())
		out.DurationSeconds = &seconds
	}
	return out
}

// entryTimes parses an entry's start and, when it has one, its end.
func entryTimes(entry TimeEntry) (time.Time, *time.Time, bool) {
	start, err := time.Parse(time.RFC3339, entry.Start)
	if err != nil {
		return time.Time{}, nil, false
	}
	if entry.End == nil {
		return start, nil, true
	}
	end, err := time.Parse(time.RFC3339, *entry.End)
	if err != nil {
		return start, nil, false
	}
	return start, &end, true
}

// renderEntries prints a human table. Its layout is not a stable interface;
// scripts should use --json.
func (s *session) renderEntries(entries []TimeEntry) error {
	out := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(out, "ID\tDATE\tTIME\tHOURS\tPROJECT\tBILLABLE\tDESCRIPTION")
	var total time.Duration
	for _, entry := range entries {
		row := s.entryJSON(entry)
		date, span, hours := "?", "?", "-"
		if start, end, ok := entryTimes(entry); ok {
			local := start.In(s.cfg.Location)
			date = local.Format("Mon 2006-01-02")
			span = local.Format("15:04") + "–"
			if end != nil {
				span += end.In(s.cfg.Location).Format("15:04")
				hours = formatDuration(end.Sub(start))
				total += end.Sub(start)
			} else {
				span += "now"
				hours = formatDuration(time.Since(start))
			}
		}
		project := "-"
		if row.Project != nil {
			project = *row.Project
		}
		billable := "no"
		if row.Billable {
			billable = "yes"
		}
		fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", row.ID, date, span, hours, project, billable, row.Description)
	}
	if err := out.Flush(); err != nil {
		return err
	}
	fmt.Printf("\n%d entries, %s h\n", len(entries), formatDuration(total))
	return nil
}
