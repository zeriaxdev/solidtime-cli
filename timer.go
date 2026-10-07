package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// elapsed is how long a running entry has been going.
func elapsed(entry TimeEntry, now time.Time) time.Duration {
	start, err := time.Parse(apiTimeFormat, entry.Start)
	if err != nil {
		return 0
	}
	return now.UTC().Sub(start)
}

// formatDuration renders a duration as 1:05, the shape a status line wants.
func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return fmt.Sprintf("%d:%02d", int(d.Hours()), int(d.Minutes())%60)
}

// describe names an entry: its description, else its project, else a placeholder.
func (s *session) describe(entry TimeEntry) string {
	if entry.Description != nil && *entry.Description != "" {
		return *entry.Description
	}
	if name := s.projectName(entry.ProjectID); name != nil {
		return *name
	}
	return "(no description)"
}

// TimerJSON is what start, stop and toggle print with --json.
type TimerJSON struct {
	Action  string     `json:"action"` // "started", "stopped" or "none"
	Entry   *EntryJSON `json:"entry"`
	Stopped *EntryJSON `json:"stopped_entry,omitempty"` // the timer start --force replaced
}

type startFlags struct {
	description string
	project     string
	task        string
	tags        []string
	billable    bool
	force       bool
}

func addStartFlags(cmd *cobra.Command, f *startFlags) {
	cmd.Flags().StringVar(&f.description, "description", "", "what you are working on (or pass it as arguments)")
	cmd.Flags().StringVarP(&f.project, "project", "p", "", "project name, a unique part of it, or its id")
	cmd.Flags().StringVar(&f.task, "task", "", "task name or id, within --project when given")
	cmd.Flags().StringArrayVar(&f.tags, "tag", nil, "tag name or id; repeat for several")
	cmd.Flags().BoolVarP(&f.billable, "billable", "b", false, "mark the entry billable (default: the project's setting)")
}

func runStart(f startFlags, args []string) error {
	description := f.description
	if len(args) > 0 {
		if description != "" {
			return usageErrorf("give the description either as arguments or with --description, not both")
		}
		description = strings.Join(args, " ")
	}

	s, err := newSession("")
	if err != nil {
		return err
	}
	running, err := s.client.activeEntry()
	if err != nil {
		return err
	}

	var stopped *EntryJSON
	if running != nil {
		if !f.force {
			return usageErrorf("a timer is already running: %s (%s); run 'solidtime stop' first, or pass --force to switch",
				s.describe(*running), formatDuration(elapsed(*running, time.Now())))
		}
		entry, err := s.client.stopEntry(s.org, running.ID, time.Now())
		if err != nil {
			return err
		}
		out := s.entryJSON(entry)
		stopped = &out
	}

	memberID, err := s.myMemberID()
	if err != nil {
		return err
	}
	entry := map[string]any{
		"member_id": memberID,
		"start":     time.Now().UTC().Format(apiTimeFormat),
		"billable":  f.billable,
	}
	if description != "" {
		entry["description"] = description
	}
	if err := s.applyAssignment(entry, f.project, f.task, f.tags, !f.billable); err != nil {
		return err
	}

	started, err := s.client.createEntry(s.org, entry)
	if err != nil {
		return err
	}
	if globals.json {
		out := s.entryJSON(started)
		return printJSON(TimerJSON{Action: "started", Entry: &out, Stopped: stopped})
	}
	if stopped != nil {
		fmt.Printf("Stopped %s\n", s.describe(*running))
	}
	fmt.Printf("Started %s\n", s.describe(started))
	return nil
}

// applyAssignment resolves project, task and tags into an entry payload. When
// inheritBillable, a billable project makes the entry billable, as in the web app.
func (s *session) applyAssignment(entry map[string]any, project, task string, tags []string, inheritBillable bool) error {
	projectID := ""
	if project != "" {
		match, err := s.findProject(project, false)
		if err != nil {
			return err
		}
		projectID = match.ID
		entry["project_id"] = match.ID
		if inheritBillable && match.IsBillable {
			entry["billable"] = true
		}
	}
	if task != "" {
		match, err := s.findTask(task, projectID)
		if err != nil {
			return err
		}
		entry["task_id"] = match.ID
		// Solidtime requires the task's project alongside it.
		if projectID == "" {
			entry["project_id"] = match.ProjectID
		}
	}
	if len(tags) > 0 {
		ids, err := s.findTags(tags)
		if err != nil {
			return err
		}
		entry["tags"] = ids
	}
	return nil
}

func newStartCmd() *cobra.Command {
	var f startFlags
	cmd := &cobra.Command{
		Use:   "start [description]",
		Short: "Start the timer",
		Example: `  solidtime start --project Website --description "Implement checkout"
  solidtime start "Code review" -p website --tag review
  solidtime start --force --project Internal   # stop the running timer first`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			return runStart(f, args)
		},
	}
	addStartFlags(cmd, &f)
	cmd.Flags().BoolVar(&f.force, "force", false, "stop a running timer first instead of failing")
	return cmd
}

func runStop() error {
	s, err := newSession("")
	if err != nil {
		return err
	}
	running, err := s.client.activeEntry()
	if err != nil {
		return err
	}
	if running == nil {
		if globals.json {
			return printJSON(TimerJSON{Action: "none"})
		}
		fmt.Println("No timer is running.")
		return nil
	}

	took := elapsed(*running, time.Now())
	stopped, err := s.client.stopEntry(s.org, running.ID, time.Now())
	if err != nil {
		return err
	}
	if globals.json {
		out := s.entryJSON(stopped)
		return printJSON(TimerJSON{Action: "stopped", Entry: &out})
	}
	fmt.Printf("Stopped %s after %s\n", s.describe(*running), formatDuration(took))
	return nil
}

func newStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the running timer",
		Long:  "Stop the running timer. Stopping when nothing runs is not an error.",
		Example: `  solidtime stop
  solidtime stop --json | jq -r .entry.id`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runStop()
		},
	}
}

func newToggleCmd() *cobra.Command {
	var f startFlags
	cmd := &cobra.Command{
		Use:   "toggle [description]",
		Short: "Stop the timer if it is running, otherwise start it",
		Long:  "Stop the timer if it is running, otherwise start it. Built for a single button or hotkey.",
		Example: `  solidtime toggle
  solidtime toggle --project Website "Implement checkout"`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			s, err := newSession("")
			if err != nil {
				return err
			}
			running, err := s.client.activeEntry()
			if err != nil {
				return err
			}
			if running != nil {
				return runStop()
			}
			return runStart(f, args)
		},
	}
	addStartFlags(cmd, &f)
	return cmd
}

func newStatusCmd() *cobra.Command {
	var short bool

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the running timer, if any",
		Example: `  solidtime status
  solidtime status --short    # "1:05 Implement checkout", or nothing when idle
  solidtime status --json`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			s, err := newSession("")
			if err != nil {
				return err
			}
			running, err := s.client.activeEntry()
			if err != nil {
				return err
			}

			if globals.json {
				var projects []Project
				if running != nil && running.ProjectID != nil {
					projects, _ = s.allProjects()
				}
				return printJSON(buildStatus(running, projects))
			}

			if running == nil {
				if short {
					// Empty output keeps a status line from showing a stale label.
					return nil
				}
				fmt.Println("No timer is running.")
				return nil
			}

			since := formatDuration(elapsed(*running, time.Now()))
			if short {
				fmt.Printf("%s %s\n", since, s.describe(*running))
				return nil
			}
			fmt.Printf("%s\nrunning for %s\n", s.describe(*running), since)
			return nil
		},
	}

	// A status line polls this constantly; --short keeps it to one terse line.
	cmd.Flags().BoolVar(&short, "short", false, "one line, empty when nothing is running")
	return cmd
}

// StatusJSON is the stable shape `status --json` prints. Start is included so a
// caller can tick its own clock instead of polling every second.
type StatusJSON struct {
	Running     bool   `json:"running"`
	ID          string `json:"id,omitempty"`
	Description string `json:"description,omitempty"`
	Project     string `json:"project,omitempty"`
	ProjectID   string `json:"project_id,omitempty"`
	Color       string `json:"color,omitempty"`
	Billable    bool   `json:"billable,omitempty"`
	Start       string `json:"start,omitempty"`
	Seconds     int    `json:"seconds,omitempty"`
}

// buildStatus describes the running entry using an already-fetched project list.
func buildStatus(entry *TimeEntry, projects []Project) StatusJSON {
	if entry == nil {
		return StatusJSON{}
	}
	status := StatusJSON{
		Running:  true,
		ID:       entry.ID,
		Billable: entry.Billable,
		Start:    entry.Start,
		Seconds:  int(elapsed(*entry, time.Now()).Seconds()),
	}
	if entry.Description != nil {
		status.Description = *entry.Description
	}
	if entry.ProjectID != nil {
		status.ProjectID = *entry.ProjectID
		for _, project := range projects {
			if project.ID == *entry.ProjectID {
				status.Project, status.Color = project.Name, project.Color
			}
		}
	}
	return status
}

// warnf prints a diagnostic to stderr, where it never pollutes piped output.
func warnf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "warning: "+format+"\n", args...)
}
