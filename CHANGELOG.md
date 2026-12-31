# Changelog

Newest first.

## v0.6.7 (2026-12-31)

Changed
- Removing a custom food or recipe now retires it the way Cronometer's web
  app does, with `retireFood(nonce, foodId, 0)` (no replacement food). The
  web app's build no longer references `deleteFood` (drift issue #2); the
  server still answered it, but the CLI no longer sends it. A retired food
  leaves `foods mine`; diary entries, recipes and repeat items that already
  use it are kept.
- New commands `foods retire`, `foods custom retire` and `recipes retire`
  (needs `--yes`). `delete` is kept as an alias of each and also retires.
  The output reports `action` (`food.retire` / `recipe.retire`),
  `retired`, `name`, `type` and `verified_gone` (the food was re-read
  from `foods mine` after the call); `deleted` is no longer reported.
- The ownership check (your own food, of the right kind) now reads the web
  `findMyFoods` list behind `foods mine`, so `foods custom retire` and
  `recipes retire` need only the `auth login` web session, not the mobile
  session.
- MCP tools renamed with the commands: `foods_delete` -> `foods_retire`,
  `foods_custom_delete` -> `foods_custom_retire`, `recipes_delete` ->
  `recipes_retire`. The tool count is unchanged (82 tools, 39 read-only).
- Drift check: `deleteFood` is recorded under `removed_rpcs` with a note
  (dropped from the web build, server still answered it) and left the write
  list; `retireFood` is checked against the web build instead.

Fixed
- `diary find-food`: an empty `--trend=` or `--compare=` exits 2 like
  other invalid values, instead of silently showing the plain ranking.
- `wrapped` for the current year is reported as partial on Dec 31 too.

## v0.6.6 (2026-12-21)

Added
- `diary find-food` food-history views, all from the same single servings
  export: `--by-day` (each matching logged entry: day, meal group, food,
  amount, grams when the amount is a weight), `--group <meal>` (breakfast,
  lunch, dinner, snacks, supplements, uncategorized, or any diary group name;
  supplements also matches the Supplements food category), `--variants`
  (matches by food name and brand with share of matches), `--trend week|month`
  (counts per period, empty periods kept) and `--compare previous` (the window
  compared with the same-length window right before it).
- One view alone prints its rows; `--group` alone, `--compare` alone or
  several views print one report (`summary` plus the requested parts). Use
  `--json` for reports. `--limit` applies to the ranking and `--variants`.
- The MCP tool `diary_find_food` takes the same options (`by-day`, `group`,
  `variants`, `trend`, `compare`) and stays read-only.
- Invalid values (`--trend` other than week/month, `--compare` other than
  previous, empty values) exit 2. The new views cannot be combined with
  `--rebuild-nutrients` (exit 2).

## v0.6.5 (2026-12-17)

Fixed
- Drift check: Cronometer removed the GWT-RPC method `getRecentExercises`
  from the server by 2026-12-15, so the scheduled unauthenticated drift check
  failed on it (issue #1). It is now recorded as removed under `removed_rpcs`
  and is no longer probed, so `gwt check` and `gwt check --unauthenticated`
  no longer report drift for it (it left `web_build.known_absent`, which is
  now `{}`).
- `gwt read getRecentExercises` now says the method is no longer a Cronometer
  RPC (removed by Cronometer by 2026-12-15) and exits 2, instead of the
  removed-or-changed message.
- `exercises` is unaffected: it reads the exercises export and never used
  `getRecentExercises`.

## v0.6.4 (2026-12-14)

Added
- `wrapped --year YYYY` (alias `year-review`): a year in review ("Cronometer
  Wrapped") from read calls only, with 0 CSV exports and nothing cached on
  disk. It reports days with food logged, completed and exercise days, the
  longest and the current logging streak, year totals and averages (energy,
  protein, carbs, net carbs, fat, fiber, servings), the highest and lowest
  calorie days, top foods by servings and by days logged with total grams
  (liters for drinks), top sources of calories, protein, carbs and fat by
  share, completed fasts, first and last weight, and a month-by-month trend.
  Output is a markdown card by default (`--plain` prints the same text),
  `--json` gives the full data, `--csv` is refused. `--top N`, `--no-foods`,
  `--no-day-extremes`, `--no-weight` and `--no-fasts` trim it, and
  `--max-calls N` (default 1500) caps the reads: sections not reached are
  listed in `calls.skipped_sections`. `top_foods.calorie_check` compares the
  per-food calories rebuilt from the food lookup with the year's day totals.
- MCP tool `year_review` (the `wrapped` alias is hidden from MCP). It is
  read-only, so `--read-only` serves it: 82 tools in total, 39 read-only.
- crontest fake: `RangeAverages` makes a multi-day `getTotalNutrients` answer
  the per-calendar-day average, as the live service does.

Fixed
- `recipes create --help` no longer shows the removed `--cooked-weight-g`
  flag in its example.

Security
- Go toolchain `go1.27.4` -> `go1.27.5` (standard library advisories
  GO-2026-7052, GO-2026-7051, GO-2026-7049, GO-2026-7038, which made the CI
  govulncheck step fail) and `golang.org/x/net` v0.62.0 -> v0.64.0 (with
  x/sys, x/text and x/crypto updated by `go mod tidy`).

## v0.6.3 (2026-12-10)

Added
- Daily drift-check workflow (`.github/workflows/drift.yml`, cron 11:41 UTC
  plus manual dispatch). It runs `gwt check --unauthenticated` with no
  secrets and no Cronometer account, retries twice before reporting, writes a
  job summary and a `drift-check` artifact, fails loudly on drift, and opens
  or comments on one issue labelled `drift-check` (GITHUB_TOKEN with
  `issues: write` only; manual runs open issues only with `open_issue`). The
  issue is closed with a comment when the check passes again.
- `gwt check` now catches removed or changed RPC methods and REST routes,
  which the type-signature check could not (the policy file lists no method
  names):
  - `web_build`: every CronometerService method the CLI sends (reads,
    writes and auth, 47 today) must still be in the web app's compiled RPC
    proxy (permutation cache.js plus its deferred fragments); `missing` lists
    the ones that are not.
  - `rpc_probes`: each read method is sent once without cookies, with a
    placeholder nonce and user id 0. `NotLoggedInException` means the method
    exists; `IncompatibleRemoteServiceException` means Cronometer removed it
    or changed its signature. Writes and logout are never sent.
  - `rest_probes`: the food detail, food search and export routes must
    answer 401/403 (exists, needs a session) rather than 404 (gone), the
    login form must still carry its anticsrf field, and a control route must
    404 so the two cases can be told apart.
  - `drift.status` (`ok`, `drift`, `indeterminate` for network, rate limit
    or 5xx only) and a one-line `drift.summary`; anything but `ok` exits 5.
- `gwt check --unauthenticated`: never reads the saved session (no
  `session_pinned`, no `food_lookup`), for CI and shared machines.

Changed
- `gwt read getNutrientInfo` explains that Cronometer removed the method
  (IncompatibleRemoteServiceException on the current build); it is listed
  under `removed_rpcs`. No command used it.

## v0.6.2 (2026-12-07)

Fixed
- Food lookups work again. Cronometer removed the `getFood` GWT-RPC around
  2026-12-05 (calls answer `IncompatibleRemoteServiceException`), which
  broke `foods get`, `foods measures`, `diary add --food`, `diary edit`
  with `--amount`/`--unit`/`--grams`, `diary quick-add`, `repeat-items add`,
  `foods recent` names and measures (rows showed `food <id>`),
  `nutrition daily --exclude-group` (null totals), `diary find-food
  --rebuild-nutrients` and `diary dupes` calorie matching. Every food lookup
  now reads `GET /api/v3/food/{id}` with the saved web session, the route
  the web app itself uses (and the one `foods search` already used). The
  answer carries per-100 g nutrients, so `--exclude-group`,
  `--rebuild-nutrients` and `diary dupes` compute from it as before.
- A method Cronometer removed or changed is no longer reported as a stale
  build with an `auth login to re-pin` hint. When an RPC still fails with
  `IncompatibleRemoteServiceException` after the CLI has refreshed its pin
  to the live build, the error names the method and says to upgrade
  cronometer-cli (exit 5; the session is left alone). The generic
  "policy mismatch" hint no longer suggests re-login either.

Changed
- `foods get` now also returns `source`, `default_measure_id` and
  `nutrients_per_100g` (energy, protein, carbs, fiber, net carbs, fat,
  sugar, sodium; null when the food has no nutrient list), and `--raw`
  prints the upstream JSON. `measures` keeps its fields (`measure_id`,
  `amount`, `description`, `weight_grams`). Derived measures are left out.
- `gwt check` now reads one public database food (Water) through the food
  lookup route when a saved web session exists, reported as `food_lookup`;
  a failed lookup exits non-zero, so a removed food route is caught even
  though the GWT policy file does not list method names. `--no-live` skips
  it. `removed_rpcs` lists methods Cronometer has dropped; `getFood` is no
  longer in the type check list or the `gwt read` allow-list (asking for it
  explains the replacement).
- Writes refuse a measure id that does not fit the serving's 32-bit measure
  field: `diary add`/`edit`/`quick-add` and `water add` log the same grams
  with the food's `g` measure instead, and refuse (nothing logged) when there
  is none; `repeat-items add` asks for another `--unit`. Measure id 0 is
  never used as a fallback (Cronometer drops such servings). REST measure
  ids seen so far are 7-8 digits and are written as is.

Added
- Offline tests for the REST food parser and client (404, 401/403, login
  page, malformed JSON, one retry on 5xx), the removed-RPC error, the
  measure-id guard, `foods get`, the `gwt check` food lookup, and a fake
  server whose `getFood` answers like the live service, so any remaining
  caller fails the tests.

## v0.6.1 (2026-12-03)

Changed
- `--json`, `--csv` and `--plain` are now mutually exclusive on every command:
  giving two or more exits 2 with `--csv and --plain cannot be used together`
  (flags named in the order given) before any network call. Previously
  `--csv` silently won over `--plain` and `--json`, and `--plain` over
  `--json`. `export --format json` with `--csv`/`--plain`, and `export
  --format csv` with `--json`, also exit 2. `--select` and `--agent` are
  unaffected.

Added
- Offline tests for `internal/config`, `internal/cache`, the
  `nutrition daily --format cronometer-csv` output (with a golden file),
  `--exclude-group` edge cases, `--csv`/`--plain`/`--json` conflicts, the
  `--version`/`--help` entry points of all four binaries, and the MCP tool
  counts (81 total, 38 read-only). No behavior change.

## v0.6.0 (2026-12-03)

Added
- `nutrition daily --format cronometer-csv` writes a file with the same
  header text, column order and units as Cronometer's own `dailysummary.csv`
  export (`Date`, `Energy (kcal)` ... `Valine (g)`, `Completed`; blank cells
  for no value; values at the export's 2 decimals), so importers and coaches
  that read that file can take it. Ranges of 90 days or less still use no
  CSV export. An explicit `--format` wins over the `--json` that `--agent`
  implies; `--water`, `--raw-keys`, `--json`, `--csv`, `--plain` and
  `--select` are refused with it (exit 2).
- `nutrition daily --exclude-group NAME` (repeatable or comma-separated,
  case-insensitive) takes a diary group, for example one renamed to
  `Supplements`, out of each day's totals. Each excluded serving's nutrients
  are computed from the food's per-100 g values (`getFood`) and subtracted;
  net carbs drop by the excluded carbs minus fiber; results are floored at 0.
  A day whose excluded foods can't all be read gets null nutrients and an
  `exclusion_error`, never a guess. An unknown group name exits 2 before any
  Cronometer call. Cost: one `getDayInfo` per logged day plus one `getFood`
  per distinct excluded food.
- Provenance on `nutrition daily` JSON/CSV rows: `supplements_included`
  (true unless a group whose name contains "supplement" was excluded), plus
  `excluded_groups` and `excluded_servings` with `--exclude-group`. The
  `cronometer-csv` format leaves these out to keep Cronometer's columns
  exact and notes the exclusion on stderr. The MCP `nutrition_daily` tool
  gains the `format` and `exclude-group` parameters.
- `foods recent` / `foods frequent` JSON has `total_foods` (distinct foods in
  the window that match `--query`, before `--limit`) and `truncated` next to
  `foods_count`; the text output says "N of M food(s)" when `--limit` cut the
  list.
- README: a Codex (`~/.codex/config.toml`) MCP snippet and a "daily totals
  for a coach or an importer" recipe.

Fixed
- `foods frequent --help` printed `foods recent` in its usage line; it now
  shows `foods frequent` (aliases `frequent, recent`).

Changed
- CI and release workflows use `actions/checkout@v5` and
  `actions/setup-go@v6` (Node 20 deprecation).
- The primary commands are now `cronometer-cli` and `cronometer-mcp`.
  Install with `go install github.com/rsub122/cronometer-cli/cmd/cronometer-cli@latest`
  (and `.../cmd/cronometer-mcp@latest`). The previous names, `cronometer-pp-cli`
  and `cronometer-pp-mcp`, remain as aliases that run the same code. Help text,
  `--version`, and the HTTP user agent use the new names. Config, session, and
  the local store stay under `~/.config/cronometer-pp-cli` and
  `~/.local/share/cronometer-pp-cli`; those directories are not renamed or
  moved. The MCP initialize server name is still `Cronometer`, so existing
  client configs that launch the old binary name keep working.
- Release archive names now use the `cronometer-cli` project name
  (`cronometer-cli_<version>_<os>_<arch>`). Archives through v0.5.1 were named
  `cronometer-pp-cli_<version>_<os>_<arch>`. Each archive includes the two
  primary binaries and the two aliases.

## v0.5.1 (2026-11-30)

Changed
- The repository moved from `rsub122/cronometer-pp-cli` to
  `rsub122/cronometer-cli`, and the Go module path is now
  `github.com/rsub122/cronometer-cli`. Install with
  `go install github.com/rsub122/cronometer-cli/cmd/cronometer-pp-cli@latest`
  (and `.../cmd/cronometer-pp-mcp@latest`). The old
  `github.com/rsub122/cronometer-pp-cli` path is retired and gets no further
  releases. Binary names and archive names are unchanged.

## v0.5.0 (2026-11-30)

First public release.

Changed
- The Go module path is now `github.com/rsub122/cronometer-pp-cli`. Install
  with `go install github.com/rsub122/cronometer-pp-cli/cmd/cronometer-pp-cli@latest`
  (and `.../cmd/cronometer-pp-mcp@latest` for the MCP server). Code importing
  the old private path must update its imports.
- `--version` on both binaries falls back to the module version recorded by
  `go install`, so installs without ldflags report the release version instead
  of `0.0.0-dev`. `cronometer-pp-mcp` gained a `--version` flag.

Added
- Release binaries for macOS, Linux and Windows (amd64, arm64) with
  `checksums.txt`, built by GoReleaser on each `v*` tag.
- CI: gofmt, go vet, offline `go test ./...` with an empty `HOME`,
  govulncheck, and cross-platform builds.

## v0.4.14 (2026-11-30)

Added
- `foods recent [--days 30] [--end D] [--sort recent|frequent] [--query Q] [--limit 25]`,
  plus `foods frequent` (same command, `--sort frequent` by default): one row
  per food logged in the window with `food_id`, `name`, `count`
  (= `recent_count`), `days_logged`, `first_used`, `last_used`, `last_time`,
  the usual serving (`measure_id`, `measure`, `amount`, `grams`,
  `usual_serving_count`, and `reference_serving`), the usual `meal` /
  `diary_group`, and a `diary_add` command line. Built from the web diary RPC
  (`getDayInfo` per day, `getFood` per distinct food for name and measures):
  0 CSV exports, no nutrients read or stored, read-only. Output shape follows
  rwestergren/cronometer-api-mcp #98 (`get_recent_foods` /
  `get_frequent_foods`) where it fits, with a real date window and true counts.
- MCP tool `foods_recent` (readOnlyHint, kept by `cronometer-pp-mcp --read-only`).

Changed
- `make install-local` honors `BIN_DIR` and `SKILL_DIR` (defaults
  `~/.local/bin`, `~/.agents/skills/pp-cronometer`), like
  `scripts/install-local.sh`; `make check-version` now exercises both paths
  in a temp dir.

## Earlier versions

v0.1 through v0.4.13 were developed privately and are not tagged in this
repository.
