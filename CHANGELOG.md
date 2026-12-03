# Changelog

Newest first.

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
