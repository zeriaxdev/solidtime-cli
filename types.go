package main

// apiTimeFormat is the only timestamp shape solidtime accepts: UTC, seconds, Z.
const apiTimeFormat = "2006-01-02T15:04:05Z"

// Aggregate is the payload of GET /v1/organizations/{org}/time-entries/aggregate.
//
// Note: this endpoint always returns null for Description and Color. The controller
// calls getAggregatedTimeEntries(), not the ...WithDescriptions() variant, so group
// keys are bare UUIDs that we resolve ourselves. See PLAN.md.
type Aggregate struct {
	Seconds     int     `json:"seconds"`
	Cost        *int    `json:"cost"`
	GroupedType string  `json:"grouped_type"`
	GroupedData []Group `json:"grouped_data"`
}

// Group is one row of an aggregation, possibly holding a second level of grouping.
type Group struct {
	Key         *string `json:"key"`
	Seconds     int     `json:"seconds"`
	Cost        *int    `json:"cost"`
	GroupedType string  `json:"grouped_type"`
	GroupedData []Group `json:"grouped_data"`
}

// Project is one entry of GET /v1/organizations/{org}/projects.
type Project struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Color      string   `json:"color"`
	ClientID   *string  `json:"client_id"`
	IsArchived bool     `json:"is_archived"`
	IsBillable bool     `json:"is_billable"`
	Rate       *float64 `json:"billable_rate"`
}

// Named covers the id/name-shaped collections: clients and tags.
type Named struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Task is one entry of GET /v1/organizations/{org}/tasks. Tasks belong to a project.
type Task struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ProjectID string `json:"project_id"`
	IsDone    bool   `json:"is_done"`
}

// Organization is GET /v1/organizations/{org}. CurrencySymbol is derived
// server-side from Currency, so it is already the right glyph for the org.
type Organization struct {
	ID                            string `json:"id"`
	Name                          string `json:"name"`
	Currency                      string `json:"currency"`
	CurrencySymbol                string `json:"currency_symbol"`
	PreventOverlappingTimeEntries bool   `json:"prevent_overlapping_time_entries"`
	EmployeesCanSeeBillableRates  bool   `json:"employees_can_see_billable_rates"`
}

// TimeEntry is a single tracked interval. End is nil while the timer runs.
type TimeEntry struct {
	ID          string   `json:"id"`
	Start       string   `json:"start"`
	End         *string  `json:"end"`
	Duration    *int     `json:"duration"`
	Description *string  `json:"description"`
	ProjectID   *string  `json:"project_id"`
	TaskID      *string  `json:"task_id"`
	Tags        []string `json:"tags"`
	Billable    bool     `json:"billable"`
	Type        string   `json:"type"` // "work" or "break"
}

// User is GET /v1/users/me.
type User struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Timezone string `json:"timezone"`
}

// Membership is one entry of GET /v1/users/me/memberships. ID is your member
// id in that organization, which time entries belong to; it is not your user id.
type Membership struct {
	ID           string `json:"id"`
	Organization struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"organization"`
	Role string `json:"role"`
}
