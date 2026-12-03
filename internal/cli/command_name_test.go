package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rsub122/cronometer-cli/internal/cliutil"
)

func TestVersionUsesPrimaryCommandName(t *testing.T) {
	flags := &rootFlags{}
	root := newRootCmd(flags)
	if root.Name() != cliutil.CommandName {
		t.Fatalf("root name = %q, want %q", root.Name(), cliutil.CommandName)
	}
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs([]string{"--version"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	got := strings.TrimSpace(buf.String())
	if !strings.HasPrefix(got, cliutil.CommandName+" ") {
		t.Fatalf("--version = %q, want prefix %q", got, cliutil.CommandName+" ")
	}
	if strings.Contains(got, cliutil.LegacyCommandName) {
		t.Fatalf("--version still mentions legacy name: %q", got)
	}
}

func TestConfigDirKeepsHistoricalAppName(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CRONOMETER_HOME", "")
	t.Setenv("CRONOMETER_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	dir, err := cliutil.ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(dir, cliutil.LegacyCommandName) {
		t.Fatalf("ConfigDir() = %q, want suffix %q (existing sessions live there)", dir, cliutil.LegacyCommandName)
	}
}
