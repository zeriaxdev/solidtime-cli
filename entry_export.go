package main

import (
	"encoding/csv"
	"fmt"
	"html/template"
	"io"
	"sort"
	"strconv"
	"time"
)

type entryExportRow struct {
	ID, Date, Start, End, Project, Description, Billable, Hours, Seconds string
}

type entryExportReport struct {
	Rows                       []entryExportRow
	From, To, Zone, TotalHours string
	Running                    int
}

// renderEntryExport preserves one row per entry. Running timers are displayed
// but excluded from the completed total, so a report never bills an estimate.
func renderEntryExport(w io.Writer, entries []EntryJSON, loc *time.Location, format, from, to string) error {
	ordered := append([]EntryJSON(nil), entries...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Start == ordered[j].Start {
			return ordered[i].ID < ordered[j].ID
		}
		return ordered[i].Start < ordered[j].Start
	})

	report := entryExportReport{From: from, To: to, Zone: loc.String()}
	var total int64
	for _, entry := range ordered {
		start, err := time.Parse(time.RFC3339, entry.Start)
		if err != nil {
			return fmt.Errorf("entry %s start: %w", entry.ID, err)
		}
		local := start.In(loc)
		row := entryExportRow{
			ID: entry.ID, Date: local.Format(time.DateOnly), Start: local.Format("15:04:05"),
			Description: entry.Description, Billable: "No",
			End: "Running", Hours: "-", Project: "-",
		}
		if entry.Billable {
			row.Billable = "Yes"
		}
		if entry.Project != nil {
			row.Project = *entry.Project
		} else if entry.ProjectID != nil {
			row.Project = *entry.ProjectID
		}
		if entry.End != nil {
			end, err := time.Parse(time.RFC3339, *entry.End)
			if err != nil {
				return fmt.Errorf("entry %s end: %w", entry.ID, err)
			}
			if end.Before(start) {
				return fmt.Errorf("entry %s ends before it starts", entry.ID)
			}
			seconds := int64(end.Sub(start) / time.Second)
			total += seconds
			row.Seconds = strconv.FormatInt(seconds, 10)
			row.Hours = fmt.Sprintf("%.2f", float64(seconds)/3600)
			row.End = end.In(loc).Format("15:04:05")
			if end.In(loc).Format(time.DateOnly) != row.Date {
				row.End = end.In(loc).Format("2006-01-02 15:04:05")
			}
		} else {
			report.Running++
		}
		report.Rows = append(report.Rows, row)
	}
	report.TotalHours = fmt.Sprintf("%.2f", float64(total)/3600)

	switch format {
	case "html":
		return entryExportHTML.Execute(w, report)
	case "csv":
		out := csv.NewWriter(w)
		if err := out.Write([]string{"id", "date", "start", "end", "timezone", "project", "description", "billable", "duration_seconds", "hours"}); err != nil {
			return err
		}
		for _, row := range report.Rows {
			if err := out.Write([]string{row.ID, row.Date, row.Start, row.End, report.Zone, row.Project, row.Description, row.Billable, row.Seconds, row.Hours}); err != nil {
				return err
			}
		}
		out.Flush()
		return out.Error()
	default:
		return usageErrorf("unsupported entry export: %s", format)
	}
}

var entryExportHTML = template.Must(template.New("timesheet").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Time report</title>
<style>
  :root { color-scheme: light; }
  body { font: 14px/1.5 system-ui, sans-serif; color: #202124; max-width: 62rem; margin: 3rem auto; padding: 0 1.5rem; }
  h1 { font-size: 24px; margin: 0 0 .4rem; }
  p { color: #555; margin: 0 0 1.5rem; }
  table { width: 100%; border-collapse: collapse; }
  th, td { padding: .6rem .5rem; text-align: left; vertical-align: top; border-bottom: 1px solid #ddd; }
  th { font-size: 12px; color: #444; }
  .n { text-align: right; white-space: nowrap; font-variant-numeric: tabular-nums; }
  .date { white-space: nowrap; font-variant-numeric: tabular-nums; }
  .description { white-space: pre-wrap; overflow-wrap: anywhere; }
  tfoot td { font-weight: 600; border-top: 2px solid #333; }
  @page { margin: 15mm; }
  @media print { body { margin: 0; padding: 0; font-size: 11px; } thead { display: table-header-group; } tfoot { display: table-row-group; } tr { break-inside: avoid; } }
</style>
</head>
<body>
<h1>Time report</h1>
<p>{{if .From}}From {{.From}} &middot; {{end}}{{if .To}}To {{.To}} &middot; {{end}}{{.Zone}} &middot; {{len .Rows}} entries</p>
<table>
<thead><tr><th>Date</th><th>Time</th><th>Project</th><th>Description</th><th>Billable</th><th class="n">Hours</th></tr></thead>
<tbody>
{{range .Rows}}<tr><td class="date">{{.Date}}</td><td>{{.Start}} &ndash; {{.End}}</td><td>{{.Project}}</td><td class="description">{{.Description}}</td><td>{{.Billable}}</td><td class="n">{{.Hours}}</td></tr>
{{else}}<tr><td colspan="6">No time entries match.</td></tr>{{end}}
</tbody>
<tfoot><tr><td colspan="5">Completed total</td><td class="n">{{.TotalHours}}</td></tr></tfoot>
</table>
{{if .Running}}<p>{{.Running}} running timer(s) excluded from the total.</p>{{end}}
</body>
</html>
`))
