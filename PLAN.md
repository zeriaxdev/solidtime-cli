# solidtime-cli: developer notes

What the CLI is for, how it is laid out, and the solidtime API behavior it depends on. The API notes
were verified against `solidtime-io/solidtime@main` source (`routes/api.php`, controllers, form
requests, resources), not the published `openapi.json`, which is stale. Re-verify there before
relying on anything new.

## Scope

Make the common solidtime workflow fast from a terminal, and give scripts and agents a stable
non-interactive interface: timer, past entries, entry listing/editing/deleting, reports, setup.
Not a replacement for the web app's administration: members, invitations, importers and
project/client/task CRUD stay out. Add a command only after wanting it twice.

Deliberately deferred: batch import (JSONL), `tags`/`clients`/`tasks` list commands (names resolve
inside the commands that take them), `default_project`/`default_billable`/`default_tags`, a
`work_gap_minutes` setting (no clear behavior yet), auto-detecting the project from the directory,
git integration, daemons, a TUI, offline sync.

## Layout

Flat `package main`, one file per responsibility, tests beside the code they test.

```
main.go       root command, global flags, version, orgs, projects
errors.go     exit codes and the JSON error shape
session.go    config + client + org for a command; cached lookups; name/id resolution
client.go     HTTP, error decoding, pagination, rate-limit retry, endpoints
types.go      API response structs
config.go     config file, profiles, env vars, precedence, timezone
configcmd.go  config init/path/get/set/list, comment-preserving edits
timeparse.go  RFC3339 / local time parsing, DST checks, ranges
entry.go      the public JSON shape of an entry, human entry table
timer.go      start, stop, toggle, status
entries.go    entries, and the filters edit/delete share
add.go        add
edit.go       edit
delete.go     delete
bulk.go       preview/confirm/apply for bulk edit and delete
report.go     report: aggregate + name resolution
render.go     report output formats
invoice.go    invoice, picker.go its prompts
snapshot.go   one JSON document for menu bar apps
doctor.go     doctor
```

Dependencies: `spf13/cobra`, `BurntSushi/toml`, `golang.org/x/term` (hidden token prompt, picker).
Everything else is stdlib.

## Public interface

Commands, flags, config keys, environment variables, exit codes and `--json` output are the public
API. Before 1.0 they may change in a minor release, called out in `CHANGELOG.md`; after 1.0, only in a
major one. Table output is not part of it.

- Exit codes: 0 ok, 1 failure, 2 usage, 3 not found / nothing matched. Mapped in `errors.go` only.
- `--json`: stdout carries only JSON; errors go to stderr as `{"error": {code, message, status?, details?}}`.
- Timestamps in JSON are RFC3339 UTC as solidtime returns them; absent values are `null`.
- `edit`/`delete` changes are `--set-*`; plain flags are always filters.

## API notes

### General

- Base URL `https://app.solidtime.io/api`; self-hosted instances serve the same routes under their
  own `/api`. Auth: `Authorization: Bearer <token>`.
- **Routes are `/v1/organizations/{org}/...`, plural.** The committed `openapi.json` says
  `organization` and documents four endpoints.
- Payloads are wrapped in `{"data": ...}`, except bulk endpoints and exports.
- Timestamps in and out are `Y-m-d\TH:i:s\Z`: UTC, whole seconds, literal `Z`. Anything else is a
  422.
- Errors: Laravel validation is **422** `{message, errors: {field: [messages]}}`. solidtime's own
  `ApiException`s are **400** `{error: true, key, message}`, e.g. key `overlapping_time_entry`.
  Authorization failures are 403, unknown ids 404.
- Rate limit: 200 requests a minute per user by default (`API_RATE_LIMIT_AUTH_PER_MINUTE`, so
  self-hosted instances may differ). 429 carries `Retry-After`.
- There is no endpoint exposing the server version.

### Pagination

- **Projects, clients, tasks, tags and members are Laravel-paginated at 15 per page** (env
  `PAGINATION_PER_PAGE_DEFAULT`) and ignore `limit`. Follow `?page=N` until `meta.last_page`.
- Projects and clients default to `archived=false`; pass `archived=all` to resolve names of entries
  on archived projects. Tasks filter by `project_id` and `done`.
- `GET /time-entries` pages by `limit` (default 100, max 500) and `offset`, ordered by start
  descending then id, with `meta.total`. Do not use `only_full_dates`: it trims the last date of a
  full page.

### Members and permissions

- `GET /v1/users/me/memberships` returns `{id, organization: {id, name, currency}, role}`. **`id` is
  your member id** in that organization; time entries belong to members, not users.
- `GET /members` needs `members:view`, which the Employee role lacks. Do not use it to find your own
  member id.
- Employees have `time-entries:view:own` but not `:view:all`. `GET /time-entries`, `/aggregate` and
  `/aggregate/export` without `member_id` (or with someone else's) are refused for them. Owners,
  admins and managers have `:view:all`.
- `cost` in aggregates is integer cents and `null` when the role may not see billable rates (Employee
  with `employees_can_see_billable_rates` off).
- `GET /v1/users/me` includes the user's `timezone`.

### Time entries

- **List** `GET /time-entries`: filters `member_id`, `member_ids[]`, `project_ids[]`, `client_ids[]`,
  `tag_ids[]`, `task_ids[]`, `billable=true|false`, `active`, `type`. `start` and `end` **both filter
  on the entry's start**: `start >= start` and `start < end`. An entry that began before the range
  but runs into it is not returned.
- **There is no `GET /time-entries/{id}`.** Reading one entry back means listing.
- **Create** `POST /time-entries`: `member_id` and `billable` are required (billable is not derived
  from the project; the web app copies the project's `is_billable`). `task_id` requires `project_id`.
  A second running entry (no `end`) is refused (`time_entry_still_running`).
- **Overlap** is only checked when the organization has `prevent_overlapping_time_entries` on, and
  only against the same member's finished entries. The server otherwise accepts overlaps.
- **Update** `PUT /time-entries/{id}`: partial, only keys present change. Changing `project_id` does
  not clear an old `task_id` from another project, so the CLI sends `task_id: null` with it. An entry
  that has an end cannot be restarted by setting `end: null`.
- **Bulk update** `PATCH /time-entries` `{ids, changes}`: `changes` may hold `member_id`,
  `project_id`, `task_id`, `billable`, `type`, `description`, `tags`, **but not `start` or `end`**.
  Moving to a different project without a task clears the task. Answers **200** with
  `{success: [ids], error: [ids]}`; ids that are unknown, someone else's or invalid land in
  `error` without a reason. Entries are saved one by one: **not transactional.**
- **Delete** `DELETE /time-entries/{id}` answers 204. **Bulk delete** `DELETE /time-entries` takes
  `ids[]` **in the query string** and answers like bulk update.
- Entries have `type` `work` or `break`. Breaks cannot be billable or have a project, task or tags,
  and only exist when the organization has `breaks_enabled`.

### Aggregates and exports

- `/time-entries/aggregate` **never returns names or colors.** The controller calls
  `getAggregatedTimeEntries()`, not `...WithDescriptions()`, so group keys are bare UUIDs that the
  client resolves from `/projects`, `/clients`, `/tasks`, `/tags`.
- Params: `group`, `sub_group` (`day|week|month|year|user|project|task|client|billable|description|
  tag|type`), `start`/`end`, `billable`, `member_id`, `project_ids[]`, `client_ids[]`, `tag_ids[]`,
  `task_ids[]`, `rounding_type` (`up|down|nearest`), `rounding_minutes`. Rounding is premium-gated
  and silently ignored otherwise.
- `/time-entries/aggregate/export` needs `group`, `sub_group`, `history_group` and `format`
  (`pdf|xlsx|ods|csv`) and answers `{download_url}`, a pre-signed URL valid five minutes. PDF needs a
  paid plan, and on self-hosted instances a Gotenberg renderer.
- The active timer is `GET /v1/users/me/time-entries/active`, which answers **404, not null**, when
  nothing runs.

## Testing

`go test ./...` runs everything against `httptest` fakes; nothing touches a real instance. Tests sit
beside the file they cover. `main_test.go` holds `fakeSolidtime` and `runCLI`, which run the real
command tree in-process and capture stdout, stderr and the exit code: prefer those for behavior that
is part of the public interface.
