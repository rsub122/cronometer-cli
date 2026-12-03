package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// v0.4.12 regression: scripts/install-local.sh hardcoded the dev
// module path in its -X flag, so in the published tree (a different module
// path) script builds reported 0.0.0-dev. The -X path must come from go.mod
// (go list -m) or match the module exactly. `make check-version` (also a CI
// step) builds with the script and checks the printed version end to end.
func TestInstallScriptsLdflagsUseModulePath(t *testing.T) {
	root := filepath.Join("..", "..")
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^module\s+(\S+)`).FindSubmatch(gomod)
	if m == nil {
		t.Fatal("no module line in go.mod")
	}
	module := string(m[1])
	xRe := regexp.MustCompile(`-X\s+(\S+)/internal/cli\.version=`)
	for _, f := range []string{"scripts/install-local.sh", "Makefile"} {
		raw, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		hits := xRe.FindAllStringSubmatch(string(raw), -1)
		if len(hits) == 0 {
			t.Fatalf("%s: no -X .../internal/cli.version flag", f)
		}
		for _, h := range hits {
			p := h[1]
			if p != module && p != "${MODULE}" && p != "$(MODULE)" {
				t.Errorf("%s: -X path %q is neither the module (%s) nor derived from go list -m", f, p, module)
			}
		}
		if strings.Contains(f, "install-local") && !strings.Contains(string(raw), "go list -m") {
			t.Errorf("%s: module path not derived with go list -m", f)
		}
	}
}

// v0.4.13 fix: make install-local hardcoded $(HOME)/.local/bin.
// It must take BIN_DIR and SKILL_DIR (same defaults as the script), and its
// recipe must not write to a fixed home path.
func TestMakeInstallLocalHonorsBinAndSkillDir(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	mk := string(raw)
	for _, want := range []string{"BIN_DIR ?= $(HOME)/.local/bin", "SKILL_DIR ?= $(HOME)/.agents/skills/pp-cronometer"} {
		if !strings.Contains(mk, want) {
			t.Errorf("Makefile: missing %q", want)
		}
	}
	i := strings.Index(mk, "\ninstall-local:")
	if i < 0 {
		t.Fatal("no install-local target")
	}
	recipe := mk[i+1:]
	if j := strings.Index(recipe, "\n\n"); j > 0 {
		recipe = recipe[:j]
	}
	for _, bad := range []string{"$(HOME)/.local/bin", "$(HOME)/.agents"} {
		if strings.Contains(recipe, bad) {
			t.Errorf("install-local recipe still hardcodes %s:\n%s", bad, recipe)
		}
	}
	for _, want := range []string{
		`-o "$(BIN_DIR)/cronometer-cli"`,
		`-o "$(BIN_DIR)/cronometer-pp-cli"`,
		`-o "$(BIN_DIR)/cronometer-mcp"`,
		`-o "$(BIN_DIR)/cronometer-pp-mcp"`,
		`"$(SKILL_DIR)/SKILL.md"`,
	} {
		if !strings.Contains(recipe, want) {
			t.Errorf("install-local recipe: missing %s", want)
		}
	}
}

// Release builds inject the version with GoReleaser; its -X path must be the
// module path from go.mod, or release binaries report 0.0.0-dev.
func TestGoreleaserLdflagsUseModulePath(t *testing.T) {
	root := filepath.Join("..", "..")
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^module\s+(\S+)`).FindSubmatch(gomod)
	if m == nil {
		t.Fatal("no module line in go.mod")
	}
	raw, err := os.ReadFile(filepath.Join(root, ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := "-X " + string(m[1]) + "/internal/cli.version={{ .Version }}"
	if !strings.Contains(string(raw), want) {
		t.Errorf(".goreleaser.yaml: missing %q", want)
	}
	mcpWant := "-X " + string(m[1]) + "/internal/mcp/mcpapp.version={{ .Version }}"
	if !strings.Contains(string(raw), mcpWant) {
		t.Errorf(".goreleaser.yaml: missing %q", mcpWant)
	}
	if strings.Contains(string(raw), "-X main.version=") {
		t.Errorf(".goreleaser.yaml: MCP version still stamped on main.version; it belongs on internal/mcp/mcpapp.version")
	}
}
