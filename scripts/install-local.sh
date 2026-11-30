#!/usr/bin/env bash
# Local install from a checkout: builds both binaries into BIN_DIR and copies
# SKILL.md into SKILL_DIR.
# The -X ldflags path is derived from go.mod (go list -m), so it is right in
# any tree whatever the module path is, and the build is checked: the
# installed binary must report $VERSION, or the script fails.
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-0.5.0}"
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"
MODULE="$(go list -m)"
LDFLAGS="-X ${MODULE}/internal/cli.version=${VERSION} -X main.version=${VERSION}"
BIN="${BIN_DIR:-$HOME/.local/bin}"
SKILL_DIR="${SKILL_DIR:-$HOME/.agents/skills/pp-cronometer}"
mkdir -p "$BIN" "$SKILL_DIR"
go build -trimpath -ldflags "$LDFLAGS" -o "$BIN/cronometer-pp-cli" ./cmd/cronometer-pp-cli
go build -trimpath -ldflags "$LDFLAGS" -o "$BIN/cronometer-pp-mcp" ./cmd/cronometer-pp-mcp
got="$("$BIN/cronometer-pp-cli" --version)"
if [ "$got" != "cronometer-pp-cli ${VERSION}" ]; then
  echo "error: $BIN/cronometer-pp-cli --version printed '$got', want 'cronometer-pp-cli ${VERSION}' (check the -X path: ${MODULE}/internal/cli.version)" >&2
  exit 1
fi
cp SKILL.md "$SKILL_DIR/SKILL.md"
echo "installed $BIN/cronometer-pp-cli $BIN/cronometer-pp-mcp ($got) and $SKILL_DIR/SKILL.md"
