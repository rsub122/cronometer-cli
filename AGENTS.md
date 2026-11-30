# Agent and contributor guide

`cronometer-pp-cli` is a Go CLI plus an MCP server (`cronometer-pp-mcp`) for
Cronometer's undocumented web endpoints. The skeleton was generated with
[CLI Printing Press](https://github.com/mvanhorn/cli-printing-press); the
Cronometer transport in `internal/cronometer` and the commands in
`internal/cli/cronometer_*.go` are hand-written.

## Runtime discovery

```bash
cronometer-pp-cli doctor --json
cronometer-pp-cli agent-context --pretty
cronometer-pp-cli which "<capability>" --json
cronometer-pp-cli <command> --help
```

Add `--agent` for JSON, compact output, no prompts and no color. Before a
command that changes the account, read its help and run it with `--dry-run`
first. `--agent` does not imply `--yes`.

## Development

```bash
gofmt -l .
go vet ./...
go test ./...          # all tests use local fakes; no network, no account
make check-version     # build via scripts/install-local.sh and check --version
```

- Tests must not reach the network or read a real session. Use the fake server
  in `internal/cronometer/crontest`.
- Never commit sessions, cookies, export ledgers, HAR files or real API
  responses (see `.gitignore`). Test fixtures use synthetic values only.
- Write tests against live Cronometer only on throwaway future dates on a test
  account, and never in CI.

## Data source annotations

Each hand-written command declares its data source in a Go line comment,
`// pp:data-source auto|local|live|computed`, and keeps
`cmd.Annotations["pp:data-source"]` in sync; `--agent` output reads it for
`meta.source`.
