# Changelog

Newest first.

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
