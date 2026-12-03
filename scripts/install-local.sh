#!/usr/bin/env bash
# Local install from a checkout: builds the primary binaries and the legacy
# alias names into BIN_DIR and copies SKILL.md into SKILL_DIR.
# The -X ldflags path is derived from go.mod (go list -m), so it is right in
# any tree whatever the module path is, and the build is checked: the
# installed binary must report $VERSION, or the script fails.
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-0.5.1}"
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"
MODULE="$(go list -m)"
LDFLAGS="-X ${MODULE}/internal/cli.version=${VERSION} -X ${MODULE}/internal/mcp/mcpapp.version=${VERSION}"
BIN="${BIN_DIR:-$HOME/.local/bin}"
SKILL_DIR="${SKILL_DIR:-$HOME/.agents/skills/pp-cronometer}"
mkdir -p "$BIN" "$SKILL_DIR"
go build -trimpath -ldflags "$LDFLAGS" -o "$BIN/cronometer-cli" ./cmd/cronometer-cli
go build -trimpath -ldflags "$LDFLAGS" -o "$BIN/cronometer-pp-cli" ./cmd/cronometer-pp-cli
go build -trimpath -ldflags "$LDFLAGS" -o "$BIN/cronometer-mcp" ./cmd/cronometer-mcp
go build -trimpath -ldflags "$LDFLAGS" -o "$BIN/cronometer-pp-mcp" ./cmd/cronometer-pp-mcp
got="$("$BIN/cronometer-cli" --version)"
if [ "$got" != "cronometer-cli ${VERSION}" ]; then
  echo "error: $BIN/cronometer-cli --version printed '$got', want 'cronometer-cli ${VERSION}' (check the -X path: ${MODULE}/internal/cli.version)" >&2
  exit 1
fi
alias_got="$("$BIN/cronometer-pp-cli" --version)"
if [ "$alias_got" != "cronometer-cli ${VERSION}" ]; then
  echo "error: $BIN/cronometer-pp-cli --version printed '$alias_got', want 'cronometer-cli ${VERSION}'" >&2
  exit 1
fi
mcp_got="$("$BIN/cronometer-mcp" --version)"
if [ "$mcp_got" != "cronometer-mcp ${VERSION}" ]; then
  echo "error: $BIN/cronometer-mcp --version printed '$mcp_got', want 'cronometer-mcp ${VERSION}' (check the -X path: ${MODULE}/internal/mcp/mcpapp.version)" >&2
  exit 1
fi
mcp_alias_got="$("$BIN/cronometer-pp-mcp" --version)"
if [ "$mcp_alias_got" != "cronometer-mcp ${VERSION}" ]; then
  echo "error: $BIN/cronometer-pp-mcp --version printed '$mcp_alias_got', want 'cronometer-mcp ${VERSION}'" >&2
  exit 1
fi
cp SKILL.md "$SKILL_DIR/SKILL.md"
echo "installed $BIN/cronometer-cli $BIN/cronometer-pp-cli $BIN/cronometer-mcp $BIN/cronometer-pp-mcp ($got) and $SKILL_DIR/SKILL.md"
