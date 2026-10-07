package main

import (
	"fmt"
	"net/url"
	"time"

	"github.com/spf13/cobra"
)

type addFlags struct {
	from, to             string
	date, start, end     string
	duration             string
	project, task        string
	description          string
	tags                 []string
	billable, noBillable bool
	dryRun               bool
	timezone             string
}

// AddJSON is what `add --json` prints.
type AddJSON struct {
	Created   bool           `json:"created"`
	Duplicate bool           `json:"duplicate"` // an identical entry already existed
	DryRun    bool           `json:"dry_run"`
	Entry     *EntryJSON     `json:"entry"`             // the created or existing entry
	Request   map[string]any `json:"request,omitempty"` // with --dry-run: the body that would be sent
	Overlaps  []string       `json:"overlaps"`          // ids of your entries this one overlaps
}

const addTimeHelp = "pass --from and --to, or --date with --start and --end or --duration"

// resolveAddTimes turns the three accepted forms into a [start, end) pair:
// --from/--to, --from/--duration, --date/--start with --end or --duration.
func resolveAddTimes(f addFlags, loc *time.Location) (time.Time, time.Time, error) {
	var start time.Time
	var err error
	switch {
	case f.from != "" && (f.date != "" || f.start != ""):
		return time.Time{}, time.Time{}, usageErrorf("use either --from or --date/--start, not both")
	case f.from != "":
		if f.end != "" {
			return time.Time{}, time.Time{}, usageErrorf("--end goes with --date/--start; with --from use --to or --duration")
		}
		if start, err = parseInstant("from", f.from, loc); err != nil {
			return time.Time{}, time.Time{}, err
		}
	case f.date != "" || f.start != "":
		if f.date == "" || f.start == "" {
			return time.Time{}, time.Time{}, usageErrorf("--date and --start go together; %s", addTimeHelp)
		}
		if f.to != "" {
			return time.Time{}, time.Time{}, usageErrorf("--to goes with --from; with --date use --end or --duration")
		}
		date, err := parseDate("date", f.date)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		if start, err = atClock("start", date, f.start, loc); err != nil {
			return time.Time{}, time.Time{}, err
		}
		if f.end != "" {
			if f.duration != "" {
				return time.Time{}, time.Time{}, usageErrorf("pass --end or --duration, not both")
			}
			end, err := atClock("end", date, f.end, loc)
			if err != nil {
				return time.Time{}, time.Time{}, err
			}
			if !end.After(start) {
				return time.Time{}, time.Time{}, usageErrorf("--end %s is not after --start %s; for work past midnight use --duration or --from/--to", f.end, f.start)
			}
			return start, end, nil
		}
	default:
		return time.Time{}, time.Time{}, usageErrorf("missing the time: %s ('solidtime start' runs a live timer)", addTimeHelp)
	}

	switch {
	case f.to != "" && f.duration != "":
		return time.Time{}, time.Time{}, usageErrorf("pass --to or --duration, not both")
	case f.to != "":
		end, err := parseInstant("to", f.to, loc)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		if !end.After(start) {
			return time.Time{}, time.Time{}, usageErrorf("--to must be after --from")
		}
		return start, end, nil
	case f.duration != "":
		d, err := parseDuration("duration", f.duration)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		return start, start.Add(d), nil
	}
	return time.Time{}, time.Time{}, usageErrorf("missing the end: add --to, --end or --duration ('solidtime start' runs a live timer)")
}

func newAddCmd() *cobra.Command {
	var f addFlags
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a finished time entry, past or present",
		Long: "Add a finished time entry. Times are RFC3339 or local \"2026-01-15 09:00\" in\n" +
			"your timezone (--timezone, config, else this machine's).\n\n" +
			"Running the same add twice does not create a second entry: an existing entry\n" +
			"of yours with the same start, end and project is reported instead (exit 0).\n" +
			"Overlaps with your other entries are warned about on stderr; solidtime itself\n" +
			"rejects them only when your organization prevents overlapping entries.\n\n" +
			"Billable defaults to the project's setting; --billable or --no-billable override it.",
		Example: `  solidtime add --date 2026-01-15 --start 09:00 --duration 2h --project Website
  solidtime add --from "2026-01-15 13:00" --to "2026-01-15 17:30" --project Website --description "Checkout flow" --tag review
  solidtime add --from 2026-01-15T09:00:00+01:00 --duration 45m --no-billable --dry-run --json`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runAdd(f)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&f.from, "from", "", "start, RFC3339 or local \"2026-01-15 09:00\"")
	flags.StringVar(&f.to, "to", "", "end, same formats as --from")
	flags.StringVar(&f.date, "date", "", "day of the entry, 2026-01-15, with --start")
	flags.StringVar(&f.start, "start", "", "start time on --date, 09:00")
	flags.StringVar(&f.end, "end", "", "end time on --date, 17:30")
	flags.StringVar(&f.duration, "duration", "", "length instead of an end: 2h, 1h30m, 45m or 1:30")
	flags.StringVar(&f.project, "project", "", "project name, a unique part of it, or its id")
	flags.StringVar(&f.task, "task", "", "task name or id, within --project when given")
	flags.StringVar(&f.description, "description", "", "what the time was spent on")
	flags.StringArrayVar(&f.tags, "tag", nil, "tag name or id; repeat for several")
	flags.BoolVar(&f.billable, "billable", false, "mark billable (default: the project's setting)")
	flags.BoolVar(&f.noBillable, "no-billable", false, "mark not billable")
	flags.BoolVar(&f.dryRun, "dry-run", false, "resolve and validate everything, then print what would be created")
	flags.StringVar(&f.timezone, "timezone", "", "IANA timezone for local times (default from config, else this machine's)")
	cmd.MarkFlagsMutuallyExclusive("billable", "no-billable")
	return cmd
}

func runAdd(f addFlags) error {
	// Parse times before any network call, so a typo fails fast and offline.
	cfg, err := loadConfig(configOptions{profile: globals.profile, timezone: f.timezone})
	if err != nil {
		return err
	}
	start, end, err := resolveAddTimes(f, cfg.Location)
	if err != nil {
		return err
	}

	s, err := newSession(f.timezone)
	if err != nil {
		return err
	}
	memberID, err := s.myMemberID()
	if err != nil {
		return err
	}

	request := map[string]any{
		"member_id": memberID,
		"start":     start.UTC().Format(apiTimeFormat),
		"end":       end.UTC().Format(apiTimeFormat),
		"billable":  f.billable,
	}
	if f.description != "" {
		request["description"] = f.description
	}
	if err := s.applyAssignment(request, f.project, f.task, f.tags, !f.billable && !f.noBillable); err != nil {
		return err
	}
	projectID, _ := request["project_id"].(string)

	// One query serves both the duplicate check and the overlap warning. The
	// API filters on start time only, so look back a day for entries that
	// began earlier and still run into this one.
	existing, err := s.client.timeEntries(s.org, url.Values{
		"member_id": {memberID},
		"start":     {start.Add(-24 * time.Hour).UTC().Format(apiTimeFormat)},
		"end":       {end.UTC().Format(apiTimeFormat)},
	})
	if err != nil {
		return err
	}
	result := AddJSON{DryRun: f.dryRun, Overlaps: []string{}}
	for _, entry := range existing {
		entryStart, entryEnd, ok := entryTimes(entry)
		if !ok {
			continue
		}
		sameProject := (entry.ProjectID == nil && projectID == "") || (entry.ProjectID != nil && *entry.ProjectID == projectID)
		if entryEnd != nil && entryStart.Equal(start) && entryEnd.Equal(end) && sameProject {
			out := s.entryJSON(entry)
			result.Duplicate, result.Entry = true, &out
			if globals.json {
				return printJSON(result)
			}
			fmt.Printf("Already exists, nothing added: %s\n", s.summarize(entry))
			return nil
		}
		effectiveEnd := time.Now()
		if entryEnd != nil {
			effectiveEnd = *entryEnd
		}
		if entryStart.Before(end) && effectiveEnd.After(start) {
			result.Overlaps = append(result.Overlaps, entry.ID)
			warnf("overlaps your entry %s", s.summarize(entry))
		}
	}

	if f.dryRun {
		result.Request = request
		if globals.json {
			return printJSON(result)
		}
		fmt.Printf("Would add %s–%s (%s)", start.In(s.cfg.Location).Format("Mon 2006-01-02 15:04"),
			end.In(s.cfg.Location).Format("15:04"), formatDuration(end.Sub(start)))
		if name := s.projectName(nonEmpty(projectID)); name != nil {
			fmt.Printf("  %s", *name)
		}
		fmt.Printf("  billable=%v\n", request["billable"])
		return nil
	}

	created, err := s.client.createEntry(s.org, request)
	if err != nil {
		return err
	}
	out := s.entryJSON(created)
	result.Created, result.Entry = true, &out
	if globals.json {
		return printJSON(result)
	}
	fmt.Printf("Added %s\n", s.summarize(created))
	return nil
}

// summarize is a one-line human description of an entry, id first.
func (s *session) summarize(entry TimeEntry) string {
	line := entry.ID
	if start, end, ok := entryTimes(entry); ok {
		line += "  " + start.In(s.cfg.Location).Format("Mon 2006-01-02 15:04") + "–"
		if end != nil {
			line += end.In(s.cfg.Location).Format("15:04") + " (" + formatDuration(end.Sub(start)) + ")"
		} else {
			line += "now"
		}
	}
	if name := s.projectName(entry.ProjectID); name != nil {
		line += "  " + *name
	}
	if entry.Description != nil && *entry.Description != "" {
		line += "  " + *entry.Description
	}
	return line
}
