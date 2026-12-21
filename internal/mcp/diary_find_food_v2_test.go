package mcp

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/server"
)

// diary_find_food (v0.6.6) exposes the food-history options of
// "diary find-food" and stays a read-only tool served under --read-only.
func TestDiaryFindFoodToolExposesHistoryOptions(t *testing.T) {
	s, kept, _ := readOnlyServer(t)
	st := s.GetTool("diary_find_food")
	if st == nil || !IsReadOnlyTool(st.Tool) {
		t.Fatalf("diary_find_food missing or not read-only (kept %d)", len(kept))
	}
	props := st.Tool.InputSchema.Properties
	for name, typ := range map[string]string{"by-day": "boolean", "variants": "boolean", "group": "string", "trend": "string", "compare": "string"} {
		p, ok := props[name].(map[string]any)
		if !ok {
			t.Errorf("diary_find_food schema missing %q", name)
			continue
		}
		if p["type"] != typ {
			t.Errorf("diary_find_food %q type %v, want %s", name, p["type"], typ)
		}
	}
}

func mcpText(t *testing.T, call map[string]any) (string, bool) {
	t.Helper()
	res, _ := call["result"].(map[string]any)
	if res == nil {
		t.Fatalf("no result: %v", call)
	}
	isErr, _ := res["isError"].(bool)
	var sb strings.Builder
	content, _ := res["content"].([]any)
	for _, c := range content {
		if m, ok := c.(map[string]any); ok {
			if s, ok := m["text"].(string); ok {
				sb.WriteString(s)
			}
		}
	}
	return sb.String(), isErr
}

// Offline: the tool shells out to the CLI with --dry-run, so nothing is sent
// and no session is needed. Stdout is piped, so the CLI answers in JSON.
func TestDiaryFindFoodToolDryRunOffline(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the CLI")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "cronometer-cli")
	build := exec.Command("go", "build", "-o", bin, "github.com/rsub122/cronometer-cli/cmd/cronometer-cli")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	t.Setenv("CRONOMETER_CLI_PATH", bin)
	t.Setenv("CRONOMETER_HOME", filepath.Join(dir, "home"))
	t.Setenv("HOME", filepath.Join(dir, "home"))

	s := server.NewMCPServer("cronometer", "test", server.WithToolCapabilities(false))
	RegisterTools(s)
	ApplyReadOnly(s)
	rpc(t, s, 1, "initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	call := rpc(t, s, 2, "tools/call", map[string]any{"name": "diary_find_food", "arguments": map[string]any{
		"query": "chicken", "start": "2030-03-08", "end": "2030-03-14",
		"by-day": true, "variants": true, "group": "lunch", "trend": "week", "compare": "previous",
		"dry-run": true, "json": true,
	}})
	text, isErr := mcpText(t, call)
	if isErr {
		t.Fatalf("dry-run call failed: %s", text)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatalf("MCP output is not JSON: %v\n%s", err, text)
	}
	action, _ := m["action"].(string)
	// --compare previous extends the single export back to the previous window.
	if m["dry_run"] != true || !strings.Contains(action, "generate=servings start=2030-03-01 end=2030-03-14") || !strings.Contains(action, "food history search") {
		t.Errorf("unexpected dry-run result: %s", text)
	}

	bad := rpc(t, s, 3, "tools/call", map[string]any{"name": "diary_find_food", "arguments": map[string]any{
		"query": "chicken", "trend": "day", "dry-run": true,
	}})
	text, isErr = mcpText(t, bad)
	if !isErr || !strings.Contains(text, "--trend must be week or month") {
		t.Errorf("bad trend should be a tool error: isError=%v %s", isErr, text)
	}
	if _, err := os.Stat(filepath.Join(dir, "home", "export-ledger.json")); err == nil {
		t.Errorf("dry-run must not record an export")
	}
}
