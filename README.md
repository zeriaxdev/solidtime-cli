# solidtime-cli

> Track time and report hours with [solidtime](https://www.solidtime.io) from your terminal, and give scripts and AI agents a stable, non-interactive interface to it.

```sh
solidtime start --project Website --description "Implement checkout"
solidtime status
solidtime stop

solidtime add --date 2026-01-15 --start 09:00 --duration 2h --project Website
solidtime entries --from 2026-01-01 --to 2026-01-31
```

Works with solidtime.io and self-hosted instances. Every command takes `--json`.

## Table of Contents

- [Install](#install)
- [Set up](#set-up)
- [Usage](#usage)
  - [The timer](#the-timer)
  - [Adding past time](#adding-past-time)
  - [Listing, editing and deleting entries](#listing-editing-and-deleting-entries)
  - [Reports and invoices](#reports-and-invoices)
- [Scripts and agents](#scripts-and-agents)
- [Configuration](#configuration)
- [Versioning](#versioning)
- [Contributing](#contributing)
- [License](#license)

## Install

```sh
brew install zeriaxdev/tap/solidtime
```

Or download an archive for macOS, Linux or Windows from the
[releases page](https://github.com/zeriaxdev/solidtime-cli/releases) (checksums included), or build
with Go 1.25 or newer:

```sh
go install github.com/zeriaxdev/solidtime-cli@latest
```

That installs the binary as `solidtime-cli`; rename it to `solidtime` if you like.

## Set up

Create an API token in the solidtime web app under **Profile → API Tokens**, then:

```sh
solidtime config set token      # prompts without echo; or pipe it: pbpaste | solidtime config set token
solidtime doctor                # checks the token, organization and permissions
```

The token is never taken as a command-line argument, so it stays out of your shell history, and no
command ever prints it. If you belong to several organizations, `solidtime orgs` lists them and
`solidtime config set default_org <id>` picks one.

**Self-hosted solidtime:** point the CLI at your instance's API, including the `/api` suffix:

```sh
solidtime config set api_url https://solidtime.example.com/api
```

## Usage

`solidtime --help` lists every command, and each command's `--help` has examples. Projects, tasks and
tags are accepted by id, by exact name, or by a unique part of a name; an ambiguous name is an error
that lists the candidates, never a guess.

### The timer

```sh
solidtime start --project Website --description "Implement checkout" --tag review
solidtime start --force --project Internal     # switch: stop the running timer first
solidtime status --short                       # "1:05 Implement checkout", empty when idle
solidtime stop
solidtime toggle                               # for a hotkey or a menu bar button
```

An entry is billable when its project is; `--billable` makes it billable regardless.

### Adding past time

```sh
solidtime add --date 2026-01-15 --start 09:00 --end 17:30 --project Website
solidtime add --date 2026-01-15 --start 09:00 --duration 1h30m --project Website --no-billable
solidtime add --from "2026-01-15 13:00" --to "2026-01-15 17:30" --description "Checkout flow"
solidtime add --from 2026-01-15T09:00:00+01:00 --duration 45m --dry-run
```

Times are RFC3339, or local `2026-01-15 09:00` in your timezone (`--timezone`, the `timezone`
setting, else this machine's). A local time that daylight saving time skips or repeats is refused
with the two offsets to choose from, rather than guessed.

Running the same `add` twice is safe: if you already have an entry with the same start, end and
project, it is reported and nothing is created. Overlaps with your other entries print a warning;
solidtime itself rejects them only when your organization prevents overlapping time entries.

### Listing, editing and deleting entries

```sh
solidtime entries                                         # today
solidtime entries --from 2026-01-01 --to 2026-01-31 --project Website --no-billable
solidtime edit 9f1c2a7e-0000-0000-0000-000000000000 --set-description "Checkout flow" --set-billable
solidtime delete 9f1c2a7e-0000-0000-0000-000000000000
```

`entries`, `edit` and `delete` work on your own entries. `--from`/`--to` take dates (whole days,
`--to` inclusive) or times; entries are selected by when they start. Changes in `edit` are `--set-*`
flags, so `--project` always means the same thing: a filter.

**Bulk changes are previews until you say `--yes`.** Without an id, `edit` and `delete` act on every
entry matching the filters, need an explicit `--from` and `--to`, and only show what they would do:

```sh
solidtime edit --from 2026-01-01 --to 2026-01-31 --project Website --set-billable          # preview
solidtime edit --from 2026-01-01 --to 2026-01-31 --project Website --set-billable --yes    # apply
solidtime delete --from 2026-01-15 --to 2026-01-15 --description-contains "test" --yes
```

A filter that matches nothing exits 3 and changes nothing. If solidtime rejects some of the entries,
the command exits 1 and lists which were changed and which were not. Start and end times can only
be edited one entry at a time; solidtime's bulk endpoint cannot change them.

Export individual entries (including dates and descriptions) without a paid plan:

```sh
solidtime entries --from 2026-01-01 --to 2026-01-31 --project Website --format html > timesheet.html
solidtime entries --from 2026-01-01 --to 2026-01-31 --project Website --format csv > timesheet.csv
```

Open the HTML file in a browser and print to PDF. Each row represents one entry, and running
timers are excluded from the completed total. Exports use the selected timezone, are scoped to
your own entries, and can be filtered with `--billable`.

### Reports and invoices

```sh
solidtime                                       # today's hours by project
solidtime report --last-month --billable
solidtime report --this-week --group day
solidtime report --from 2026-01-01 --to 2026-01-31 --group client --sub-group project
solidtime invoice --period last-month --format html
```

`report` groups by `project`, `client`, `task`, `user`, `tag`, `description`, `day`, `week`,
`month`, `year` or `billable`, and prints `table`, `plain`, `csv`, `markdown` or `json`. Owners,
admins and managers see the whole organization; employees see their own time, which is all
solidtime lets them read. Amounts come from `--rate`, then `[rates]` in the config, then solidtime's
own billable rates.

`invoice` writes a time report shaped like an invoice. `pdf`, `xlsx` and `ods` are rendered by
solidtime (PDF needs a paid plan); `html`, `markdown` and `csv` are rendered locally. Solidtime has
no invoicing API, so nothing is stored there. Run bare in a terminal, it opens a picker.

## Scripts and agents

Every command can run without a terminal and without prompts.

- **`--json`** prints JSON on stdout and nothing else. Field names are stable, ids are always
  included, timestamps are RFC3339 in UTC, and absent values are `null`. Table output is for humans
  and may change; parse `--json`.
- **stdout is the result, stderr is everything else:** warnings, hints, dry-run notes and errors.
  With `--json`, errors are JSON on stderr:
  `{"error": {"code": "validation", "message": "…", "status": 422, "details": {"end": ["…"]}}}`.
- **Prompts never open** when stdin or stdout is not a terminal, with `--json`, with `--no-input`, or
  when `CI` is set.
- **Exit codes:**

  | Code | Meaning |
  | --- | --- |
  | 0 | Success, including an empty list |
  | 1 | API or runtime failure, including a partially failed bulk change |
  | 2 | Invalid usage: unknown flag, bad value, ambiguous name, missing token |
  | 3 | A required target was not found, or a bulk filter matched nothing |

```sh
solidtime entries --from 2026-01-01 --to 2026-01-31 --json | jq -r '.[] | select(.billable | not) | .id'
solidtime add --date 2026-01-15 --start 09:00 --duration 2h --project Website --json | jq -r .entry.id
solidtime status --json | jq -r 'select(.running) | .description'
```

## Configuration

`~/.config/solidtime/config.toml` (or `$XDG_CONFIG_HOME/solidtime/config.toml`; `%AppData%` on
Windows), created with mode `0600` and refused if other users can read it. Edit it by hand, or with
`solidtime config set`, which keeps your comments. `solidtime config list` shows every effective
value and where it came from.

```toml
token       = "..."
default_org = "00000000-0000-0000-0000-000000000000"   # optional with a single organization
api_url     = "https://solidtime.example.com/api"      # optional, for self-hosted
timezone    = "Europe/Berlin"                          # optional, defaults to this machine's
currency    = "€"                                      # optional, display only

[rates]                     # optional hourly rates by lowercased project name
default = 95.0
website = 120.0

[rounding]                  # optional, premium-gated server-side
type    = "nearest"         # up, down or nearest
minutes = 15

[profiles.freelance]        # any of the above, selected with --profile freelance
token       = "..."
default_org = "00000000-0000-0000-0000-000000000001"
```

**Precedence**, highest first: command-line flag, environment variable, the selected profile, the top
of the file, the built-in default. Profile `[rates]` add to the base ones.

| Environment variable | Setting |
| --- | --- |
| `SOLIDTIME_TOKEN` | `token` |
| `SOLIDTIME_API_URL` | `api_url` |
| `SOLIDTIME_ORG` | `default_org` |
| `SOLIDTIME_TIMEZONE` | `timezone` |
| `SOLIDTIME_CURRENCY` | `currency` |
| `SOLIDTIME_PROFILE` | which profile to use, like `--profile` |

`SOLIDTIME_API_TOKEN` and `SOLIDTIME_ORGANIZATION_ID` from earlier versions still work with a
warning and will be removed before 1.0.

## Versioning

The CLI follows [Semantic Versioning](https://semver.org). Before 1.0, minor versions may still change
command names, flags, configuration keys and JSON fields; every such change is called out in
[CHANGELOG.md](CHANGELOG.md). From 1.0 on, those are a compatibility promise.

## Contributing

Issues and PRs welcome. `PLAN.md` records the solidtime API behavior this tool depends on, verified
against the server source; read it before changing `client.go`. Before opening a PR:

```sh
gofmt -l . && go vet ./... && go test -race ./...
```

Tests run against fake solidtime servers (`httptest`) and never touch a real instance. Report security
issues privately, as described in [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE) © zeriaxdev
