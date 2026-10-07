# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses
[Semantic Versioning](https://semver.org/). Before 1.0, minor releases may change the public interface:
commands, flags, configuration keys, environment variables, exit codes and `--json` output.

## [Unreleased]

### Added

- `add` creates finished entries from `--from`/`--to`, `--from`/`--duration`, or `--date`/`--start`
  with `--end` or `--duration`. Re-running an identical add reports the existing entry instead of
  creating a duplicate; overlaps are warned about. `--dry-run` prints the request.
- `entries` lists your entries with ids, filtered by `--from`/`--to`, `--project`,
  `--billable`/`--no-billable` and `--description-contains`.
- `edit` changes one entry by id, or every matching entry with a preview by default and `--yes` to apply.
- `delete` deletes one entry by id, or every matching entry with the same preview and `--yes`.
- `doctor` checks configuration, connectivity, organization, member id and permissions.
- `config get`, `config set` and `config list`. `config set token` reads the token from stdin or a
  hidden prompt, never from an argument.
- Profiles: `[profiles.<name>]` tables selected with `--profile` or `SOLIDTIME_PROFILE`.
- `timezone` setting and `--timezone` flag; friendly local times are refused when daylight saving
  time skips or repeats them.
- Global `--json`, `--no-input` and `--no-color` flags; `--json` on every command, with errors as
  JSON on stderr.
- `start` takes `--description`, `--task` and `--tag`.
- `version` command; release builds report their commit and build date.
- Documented exit codes: 0 success, 1 failure, 2 usage, 3 not found or nothing matched.

### Changed

- **Breaking:** environment variables are now `SOLIDTIME_TOKEN` and `SOLIDTIME_ORG`.
  `SOLIDTIME_API_TOKEN` and `SOLIDTIME_ORGANIZATION_ID` still work with a deprecation warning.
- **Breaking:** exit codes other than 1 are now used, as listed above.
- **Breaking:** `report` uses your timezone for day boundaries instead of UTC.
- Ambiguous project names are a usage error that lists every candidate with its id.
- Messages that are not the requested result, such as "No time entries", go to stderr.
- The organization id is no longer written back into the config file automatically.

### Fixed

- Only the first 15 projects, clients, tasks and tags were read, because solidtime paginates those
  lists and ignores `limit`; name resolution and reports missed the rest.
- `start`, `report`, `snapshot` and `invoice` failed for members with the Employee role, which may
  not list members or read everyone's time.
- API errors kept neither the HTTP status nor solidtime's per-field validation messages.
- `report --format json` printed plain text when there were no entries.
- The config file was rejected on Windows by a Unix-only permission check.
- A compiled binary was tracked in the repository.

## [0.5.0] - 2026-08-01

### Added

- `invoice` downloads pdf, xlsx and ods from solidtime's own export endpoint.

## [0.4.0] - 2026-08-01

### Added

- `invoice` command with a guided picker and local markdown, html and csv output.

## [0.3.0] - 2026-07-31

### Added

- `snapshot` prints timer state, projects and today/week totals as one JSON document.

### Changed

- Fewer redundant API round trips per command.

## [0.2.3] - 2026-07-31

### Fixed

- A 404 from the active-timer endpoint is read as "no timer running".

## [0.2.2] - 2026-07-31

### Fixed

- The Homebrew cask no longer generates shell completions during install.

## [0.2.1] - 2026-07-31

### Fixed

- The macOS universal binary is named `solidtime`.

## [0.2.0] - 2026-07-31

### Added

- `--json` on `status` and `projects`.

[Unreleased]: https://github.com/zeriaxdev/solidtime-cli/compare/v0.5.0...HEAD
[0.5.0]: https://github.com/zeriaxdev/solidtime-cli/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/zeriaxdev/solidtime-cli/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/zeriaxdev/solidtime-cli/compare/v0.2.3...v0.3.0
[0.2.3]: https://github.com/zeriaxdev/solidtime-cli/compare/v0.2.2...v0.2.3
[0.2.2]: https://github.com/zeriaxdev/solidtime-cli/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/zeriaxdev/solidtime-cli/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/zeriaxdev/solidtime-cli/releases/tag/v0.2.0
