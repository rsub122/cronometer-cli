.PHONY: build test lint install clean install-local check-version

BIN_EXT := $(if $(filter windows,$(shell go env GOOS)),.exe,)

build:
	go build -trimpath -o bin/cronometer-cli$(BIN_EXT) ./cmd/cronometer-cli
	go build -trimpath -o bin/cronometer-pp-cli$(BIN_EXT) ./cmd/cronometer-pp-cli

test:
	go test ./...

lint:
	golangci-lint run

install:
	go install ./cmd/cronometer-cli
	go install ./cmd/cronometer-pp-cli

clean:
	rm -rf bin/

build-mcp:
	go build -trimpath -o bin/cronometer-mcp$(BIN_EXT) ./cmd/cronometer-mcp
	go build -trimpath -o bin/cronometer-pp-mcp$(BIN_EXT) ./cmd/cronometer-pp-mcp

install-mcp:
	go install ./cmd/cronometer-mcp
	go install ./cmd/cronometer-pp-mcp

build-all: build build-mcp

VERSION ?= 0.6.1
MODULE := $(shell go list -m)
LDFLAGS := -X $(MODULE)/internal/cli.version=$(VERSION) -X $(MODULE)/internal/mcp/mcpapp.version=$(VERSION)
# Same defaults and overrides as scripts/install-local.sh (env or make var).
BIN_DIR ?= $(HOME)/.local/bin
SKILL_DIR ?= $(HOME)/.agents/skills/pp-cronometer

# Local install from a checkout (binaries to BIN_DIR, SKILL.md to SKILL_DIR).
# The -X path comes from go.mod, and the installed binary must report
# $(VERSION) or the target fails. The legacy -pp- names are installed
# as aliases; --version still prints the primary command name.
install-local:
	mkdir -p "$(BIN_DIR)" "$(SKILL_DIR)"
	GOTOOLCHAIN=auto go build -trimpath -ldflags "$(LDFLAGS)" -o "$(BIN_DIR)/cronometer-cli" ./cmd/cronometer-cli
	GOTOOLCHAIN=auto go build -trimpath -ldflags "$(LDFLAGS)" -o "$(BIN_DIR)/cronometer-pp-cli" ./cmd/cronometer-pp-cli
	GOTOOLCHAIN=auto go build -trimpath -ldflags "$(LDFLAGS)" -o "$(BIN_DIR)/cronometer-mcp" ./cmd/cronometer-mcp
	GOTOOLCHAIN=auto go build -trimpath -ldflags "$(LDFLAGS)" -o "$(BIN_DIR)/cronometer-pp-mcp" ./cmd/cronometer-pp-mcp
	@test "$$("$(BIN_DIR)/cronometer-cli" --version)" = "cronometer-cli $(VERSION)" || { echo "error: $(BIN_DIR)/cronometer-cli does not report $(VERSION); check LDFLAGS"; exit 1; }
	@test "$$("$(BIN_DIR)/cronometer-pp-cli" --version)" = "cronometer-cli $(VERSION)" || { echo "error: $(BIN_DIR)/cronometer-pp-cli does not report $(VERSION); check LDFLAGS"; exit 1; }
	@test "$$("$(BIN_DIR)/cronometer-mcp" --version)" = "cronometer-mcp $(VERSION)" || { echo "error: $(BIN_DIR)/cronometer-mcp does not report $(VERSION); check LDFLAGS"; exit 1; }
	@test "$$("$(BIN_DIR)/cronometer-pp-mcp" --version)" = "cronometer-mcp $(VERSION)" || { echo "error: $(BIN_DIR)/cronometer-pp-mcp does not report $(VERSION); check LDFLAGS"; exit 1; }
	cp SKILL.md "$(SKILL_DIR)/SKILL.md"
	@echo "installed $(BIN_DIR)/cronometer-cli $(BIN_DIR)/cronometer-pp-cli $(BIN_DIR)/cronometer-mcp $(BIN_DIR)/cronometer-pp-mcp ($(VERSION)) and $(SKILL_DIR)/SKILL.md"

# Builds with scripts/install-local.sh into a temp dir and checks that the
# binary reports the version it was built with (also run in CI).
# v0.4.14: also runs make install-local with BIN_DIR/SKILL_DIR into the
# temp dir, so neither path can write to $(HOME).
check-version:
	@tmp="$$(mktemp -d)"; trap 'rm -rf "$$tmp"' EXIT; \
	BIN_DIR="$$tmp/bin" SKILL_DIR="$$tmp/skill" VERSION=0.0.0-check ./scripts/install-local.sh && \
	"$$tmp/bin/cronometer-cli" --version && \
	"$$tmp/bin/cronometer-pp-cli" --version && \
	test -x "$$tmp/bin/cronometer-mcp" && test -x "$$tmp/bin/cronometer-pp-mcp" && \
	$(MAKE) --no-print-directory install-local BIN_DIR="$$tmp/mkbin" SKILL_DIR="$$tmp/mkskill" VERSION=0.0.0-check && \
	test -x "$$tmp/mkbin/cronometer-mcp" && test -x "$$tmp/mkbin/cronometer-pp-mcp" && test -f "$$tmp/mkskill/SKILL.md" && \
	"$$tmp/mkbin/cronometer-cli" --version && \
	"$$tmp/mkbin/cronometer-pp-cli" --version
