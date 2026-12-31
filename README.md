# cronometer-cli

[![CI](https://github.com/rsub122/cronometer-cli/actions/workflows/ci.yml/badge.svg)](https://github.com/rsub122/cronometer-cli/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/rsub122/cronometer-cli.svg)](https://pkg.go.dev/github.com/rsub122/cronometer-cli)

A command-line client and MCP server for your own [Cronometer](https://cronometer.com) account: food diary, daily nutrient totals, targets, biometrics, exercises, notes, fasts and CSV exports. It installs two binaries, `cronometer-cli` and `cronometer-mcp`.

This is not [jonathancruzate/cronometer-cli](https://github.com/jonathancruzate/cronometer-cli), which is a separate Python project.

> **Unofficial.** This project is not affiliated with, endorsed by, or supported by Cronometer Software Inc. Cronometer has no public API for individuals; this tool uses the same undocumented endpoints the cronometer.com web app calls, so it can stop working when Cronometer changes its app. `cronometer-cli gwt check` reports, without logging in, whether the live web app still matches what the CLI expects.

## Install

With Go 1.26.11 or newer:

```sh
go install github.com/rsub122/cronometer-cli/cmd/cronometer-cli@latest
go install github.com/rsub122/cronometer-cli/cmd/cronometer-mcp@latest   # optional MCP server
```

The previous command names, `cronometer-pp-cli` and `cronometer-pp-mcp`, remain as aliases (`go install .../cmd/cronometer-pp-cli@latest` still works). They run the same code and keep using `~/.config/cronometer-pp-cli` for the session and config, so existing setups do not need to move files.

Or download a prebuilt archive for macOS, Linux or Windows (amd64 and arm64) from the [releases page](https://github.com/rsub122/cronometer-cli/releases). Each archive contains the CLI, the MCP server, and the two alias binaries; verify it against `checksums.txt`:

```sh
sha256sum --check --ignore-missing checksums.txt
```

From a checkout, `make install-local` builds all four binaries into `~/.local/bin` (override with `BIN_DIR=...`).

## Quick start

Log in once. Credentials are read from the environment, used for a single login request, and never stored:

```sh
export CRONOMETER_USERNAME=you@example.com
read -rs CRONOMETER_PASSWORD && export CRONOMETER_PASSWORD
cronometer-cli auth login
cronometer-cli auth status
```

`--password-stdin` reads the password from standard input instead. The session is saved to `~/.config/cronometer-pp-cli/session.json` with mode 0600; treat that file like a password. `auth logout` ends the session and deletes it. When a session expires, commands exit with code 4 and ask you to log in again; the CLI never logs in on its own.

Some everyday commands:

```sh
cronometer-cli diary day --date 2026-11-02          # every entry on one day, with entry ids
cronometer-cli nutrition daily --days 7             # one row of nutrient totals per day
cronometer-cli nutrition remaining                  # macros left today against your target
cronometer-cli foods recent --sort frequent --limit 10
cronometer-cli foods search "greek yogurt"
cronometer-cli export budget                        # exports left in the rolling 24 hours
```

Example output (illustrative values, not real data):

```console
$ cronometer-cli nutrition daily --days 2 --json --select date,energy_kcal,protein_g
[
  {"date": "2026-11-01", "energy_kcal": 2105.4, "protein_g": 131.2},
  {"date": "2026-11-02", "energy_kcal": 1980.0, "protein_g": 118.6}
]
```

### Daily totals for a coach or an importer

`nutrition daily --format cronometer-csv` writes the same columns as Cronometer's own `dailysummary.csv` export (header text, column order and units, from `Date` and `Energy (kcal)` through `Valine (g)` and `Completed`), so tools that import that file can read it. For 90 days or less it is built from the web app's day totals and uses none of the roughly ten daily exports.

```sh
cronometer-cli nutrition daily --days 7 --format cronometer-csv > week.csv
cronometer-cli nutrition daily --days 30 --exclude-group Supplements --format cronometer-csv > food-only.csv
```

`--exclude-group NAME` takes one diary group out of each day's totals, for example a group you renamed to Supplements. It is matched against your account's groups, which `diary-groups` lists; an unknown name exits 2. Each excluded serving's nutrients come from the food's per-100 g values and are subtracted. If a food can't be read, that day's nutrients are null instead of guessed. JSON rows carry `supplements_included`, which is `false` only when a group whose name contains "supplement" was excluded, plus `excluded_groups` and `excluded_servings` when you exclude anything.

Every command accepts `--json`, `--csv`, `--plain` and `--select field,...`. Pick one of `--json`, `--csv` or `--plain`; combining two exits 2. `--agent` sets JSON output and disables prompts for scripts and agents. Commands that change your account ask for confirmation, accept `--dry-run`, and need `--yes` when not run interactively.

Set `CRONOMETER_ACCOUNT_TZ` (an IANA zone such as `America/New_York`) if the machine's time zone differs from your Cronometer account's, so `today` and `yesterday` resolve to the right day.

## MCP server

`cronometer-mcp` exposes the CLI's commands as MCP tools. It uses the session saved by `cronometer-cli auth login`, so log in with the CLI first, and it needs `cronometer-cli` next to it or on `PATH` (or set `CRONOMETER_CLI_PATH`). Pass `--read-only` to serve only read tools; the CLI it runs then refuses writes as well.

Claude Desktop (`claude_desktop_config.json`; use the full path from `command -v cronometer-mcp`, since Claude Desktop does not read your shell's `PATH`):

```json
{
  "mcpServers": {
    "cronometer": {
      "command": "/full/path/to/cronometer-mcp",
      "args": ["--read-only"]
    }
  }
}
```

Claude Code:

```sh
claude mcp add cronometer -- cronometer-mcp --read-only
```

Cursor (`~/.cursor/mcp.json`, or `.cursor/mcp.json` in a project):

```json
{
  "mcpServers": {
    "cronometer": {
      "command": "cronometer-mcp",
      "args": ["--read-only"]
    }
  }
}
```

Codex (`~/.codex/config.toml`; use the full path if `cronometer-mcp` is not on the `PATH` Codex sees):

```toml
[mcp_servers.cronometer]
command = "cronometer-mcp"
args = ["--read-only"]
```

Drop `--read-only` to allow write tools. The server also speaks streamable HTTP (`--transport http`); it refuses to start without `CRONOMETER_MCP_HTTP_TOKEN`, requires `Authorization: Bearer <token>` on every request, and requires `--tls-cert`/`--tls-key` for a non-loopback address. Existing MCP client configs that still launch `cronometer-pp-mcp` keep working via the alias; the server still identifies itself as `Cronometer` during initialize.

## Commands

| Command | What it does |
|---|---|
| `auth` | `login`, `status`, `logout`, `keepalive`; `mobile-login` for custom food and recipe writes |
| `diary` | Read the food log (`day`, `find-food`, `dupes`) and write it (`add`, `quick-add`, `edit`, `delete`, `copy-day`, `copy-meal`, `clear`, `complete`) |
| `nutrition` | `daily` (also as a `dailysummary.csv`-compatible file with `--format cronometer-csv`, and without a diary group via `--exclude-group`), `totals`, `remaining`, `vs-targets` |
| `foods` | `search`, `get`, `measures`, `recent`/`frequent`, `mine`, `custom`, `retire` (alias `delete`) |
| `wrapped` (alias `year-review`) | Year in review (`wrapped --year 2026`): days logged and streaks, totals and averages, highest and lowest days, top foods by count, days logged and share of calories and macros, fasts, first and last weight, monthly trend. Read-only, 0 exports; `--json` for the data, `--max-calls` caps the reads. MCP tool `year_review` |
| `recipes` | `list`, `show`, `create`, `retire` (alias `delete`) |
| `water` | Show and log water |
| `biometrics` | `list`, `recent`, `metrics`, `add`, `edit`, `delete` |
| `exercises`, `notes` | Read and write logged exercises and diary notes |
| `fasts` | `list`, `stats`, `add`, `edit`, `delete` |
| `targets` | Macro targets for a day, the weekly schedule, and saved templates |
| `repeat-items` | Recurring foods that log automatically on chosen weekdays |
| `diary-groups` | Your diary group names and slots |
| `export` | Cronometer's CSV exports (`servings`, `daily-summary`, `exercises`, `biometrics`, `notes`, `all`) and `budget` |
| `gwt check` | Compare the live web-app build against the CLI's expectations: type signatures, RPC method names, unauthenticated RPC and REST route probes (`--unauthenticated` never touches your session) |
| `doctor`, `which`, `agent-context` | Health check, capability lookup, and a JSON description for agents |

Run `cronometer-cli <command> --help` for flags and examples.

### Year in review

```sh
cronometer-cli wrapped --year 2026            # markdown card
cronometer-cli wrapped --year 2026 --json     # all the numbers
cronometer-cli wrapped --year 2026 --top 10 --no-weight --max-calls 600
```

`wrapped` uses only read calls (`getCalendarInfo` once, `getTotalNutrients` once per month and once per logged day for the highest and lowest days, `getDayInfo` once per logged day, one REST lookup per distinct food, plus fasts and weight), so it spends none of Cronometer's daily exports and caches nothing on disk. A full year of daily logging is about 365 days x 2 + 60 calls, paced at about 4 requests a second, so it takes a few minutes; `--max-calls` (default 1500) stops early and lists the sections it skipped. Top-food shares are rebuilt from each food's per-100 g nutrients, and the `top_foods.calorie_check` field compares them with the year's day totals.

### Food history: diary find-food

`diary find-food [query]` ranks the foods whose names contain the query by how
often they were logged in a date range (one servings export). Since v0.6.6 it
also has food-history views, all from the same single servings export:

- `--by-day`: each matching logged entry, with day, meal group, food, amount,
  and grams (only when the amount is a weight).
- `--group <meal>`: keep only one meal: `breakfast`, `lunch`, `dinner`,
  `snacks` (or `snack`), `supplements`, `uncategorized`, or any diary group
  name (case-insensitive). `supplements` also matches foods whose category is
  Supplements. On its own, `--group` shows the usual ranking for that meal.
- `--variants`: the matches broken down by food name and brand, with count,
  days, share of matches, first and last day, and grams.
- `--trend week|month`: how often it was logged per ISO week (Monday start) or
  per month; periods with no matches are kept.
- `--compare previous`: the window compared with the window of the same length
  right before it (the one export covers both).

```sh
cronometer-cli diary find-food chicken --days 30 --by-day
cronometer-cli diary find-food eggs --days 60 --group breakfast --trend week
cronometer-cli diary find-food oats --days 90 --variants
cronometer-cli diary find-food yogurt --days 30 --compare previous --json
```

`--limit` caps the ranking and `--variants`; `--by-day` entries and `--trend`
periods are not limited. A single view (`--by-day`, `--variants` or `--trend`
alone) prints its rows. `--group` alone, `--compare` alone, or any combination
of views prints one report with a `summary` plus `foods`, `entries`,
`variants`, `trend` and `compare` for the parts requested. Use `--json` for
these reports (piped output and the MCP tool `diary_find_food` already return
JSON); `--csv` and `--plain` work for single views, and for `--compare` alone.
The new views cannot be combined with `--rebuild-nutrients`. The MCP tool
`diary_find_food` takes the same options as `by-day`, `group`, `variants`,
`trend` and `compare`, and stays read-only.

### Drift check

Cronometer changes its web app without notice (it removed `getFood` in
December 2026). `.github/workflows/drift.yml` runs
`cronometer-cli gwt check --unauthenticated` every day with no secrets and no
Cronometer account: it reads the public web-app build, checks that every RPC
method the CLI sends is still in the app's compiled RPC proxy, sends each read
method once without a session (a removed method answers
`IncompatibleRemoteServiceException` instead of `NotLoggedInException`), and
checks that the REST routes answer 401/403 rather than 404. A drift fails the
run and opens or updates an issue labelled `drift-check`. Run the same check
yourself with `cronometer-cli gwt check --unauthenticated --json`.

Exit codes: 0 success, 1 other error, 2 usage error, 3 not found, 4 not logged in or session expired, 5 Cronometer error or outage, 7 export limit or rate limit reached, 10 configuration error.

Since v0.6.7, removing a custom food or recipe (`foods retire`, `foods custom retire`, `recipes retire`; `delete` still works as an alias) retires it like Cronometer's web app does (`retireFood`): it leaves `foods mine`, while diary entries, recipes and repeat items that already use it are kept. It needs only the `auth login` web session. The MCP tools are `foods_retire`, `foods_custom_retire` and `recipes_retire` (formerly `*_delete`).

Known limits: recipes cannot be edited and their cooked weight cannot be set (Cronometer computes the batch weight); micronutrient targets are not supported; the calorie target is computed by Cronometer and cannot be set directly. Free Cronometer accounts have not been tested.

## Cronometer's Terms

Use this tool only with your own account and for personal use, under [Cronometer's Terms of Service](https://cronometer.com/terms/). Do not use it to scrape or republish Cronometer's food and nutrition database. Cronometer allows roughly ten data exports per day; the CLI counts the exports it makes, refuses at the limit (`export budget` shows what is left), and prefers export-free endpoints where they exist. Keep request volume modest.

## Similar tools

- [rwestergren/cronometer-api-mcp](https://github.com/rwestergren/cronometer-api-mcp): Python MCP server using Cronometer's mobile REST API.
- [atticoos/cronometer-mcp](https://github.com/atticoos/cronometer-mcp): TypeScript MCP server and client for Cronometer data.
- [jonathancruzate/cronometer-cli](https://github.com/jonathancruzate/cronometer-cli): Python command-line client using the mobile API.
- [cphoskins/cronometer-mcp](https://github.com/cphoskins/cronometer-mcp): Python MCP server using the web app's GWT-RPC endpoints.
- [jrmycanady/gocronometer](https://github.com/jrmycanady/gocronometer): Go module for Cronometer's data exports.

Parts of this project are ported from some of these; see [NOTICE](NOTICE) and [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES).

## License

Apache License 2.0. See [LICENSE](LICENSE). The CLI skeleton was generated with [CLI Printing Press](https://github.com/mvanhorn/cli-printing-press). Cronometer is a trademark of Cronometer Software Inc.
