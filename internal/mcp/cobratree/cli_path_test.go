package cobratree

import (
	"path/filepath"
	"testing"

	"github.com/rsub122/cronometer-cli/internal/cliutil"
)

func TestSiblingCLICandidatesPrefersPrimaryName(t *testing.T) {
	got := siblingCLICandidates("linux", "amd64", "/opt/bin/cronometer-mcp")
	if len(got) == 0 {
		t.Fatal("no candidates")
	}
	if got[0] != "/opt/bin/"+cliutil.CommandName {
		t.Fatalf("first candidate = %q, want primary %q", got[0], "/opt/bin/"+cliutil.CommandName)
	}
	var sawLegacy bool
	for _, c := range got {
		if filepath.Base(c) == cliutil.LegacyCommandName {
			sawLegacy = true
			break
		}
	}
	if !sawLegacy {
		t.Fatalf("candidates missing legacy alias %q: %v", cliutil.LegacyCommandName, got)
	}
}

func TestSiblingCLICandidatesWindowsExeFirst(t *testing.T) {
	got := siblingCLICandidates("windows", "amd64", "/opt/bin/cronometer-mcp")
	if len(got) < 2 {
		t.Fatalf("too few candidates: %v", got)
	}
	if filepath.Base(got[0]) != cliutil.CommandName+".exe" {
		t.Fatalf("first windows candidate = %q, want %s.exe", got[0], cliutil.CommandName)
	}
	if filepath.Base(got[1]) != cliutil.CommandName {
		t.Fatalf("second windows candidate = %q, want bare %s after .exe", got[1], cliutil.CommandName)
	}
	var sawLegacyExe bool
	for _, c := range got {
		if filepath.Base(c) == cliutil.LegacyCommandName+".exe" {
			sawLegacyExe = true
			break
		}
	}
	if !sawLegacyExe {
		t.Fatalf("candidates missing legacy alias exe: %v", got)
	}
}

func TestCLIExecutableName(t *testing.T) {
	if got := cliExecutableName("linux", cliutil.CommandName); got != cliutil.CommandName {
		t.Fatalf("linux = %q", got)
	}
	if got := cliExecutableName("windows", cliutil.CommandName); got != cliutil.CommandName+".exe" {
		t.Fatalf("windows = %q", got)
	}
	if got := cliExecutableName("windows", cliutil.LegacyCommandName); got != cliutil.LegacyCommandName+".exe" {
		t.Fatalf("windows legacy = %q", got)
	}
}
