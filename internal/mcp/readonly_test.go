package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	mcplib "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Writes that must never be served in read-only mode.
var readOnlyMustDrop = []string{
	"diary_add", "diary_quick_add", "diary_edit", "diary_delete", "diary_clear",
	"diary_copy_day", "diary_copy_meal", "diary_complete", "diary_incomplete",
	"water_add", "water_remove", "exercises_add", "exercises_edit", "exercises_delete",
	"notes_add", "notes_edit", "notes_delete", "biometrics_add", "biometrics_edit", "biometrics_delete",
	"fasts_add", "fasts_edit", "fasts_delete", "foods_delete", "repeat_items_add", "repeat_items_delete",
	"targets_set_fixed", "targets_set_ratio", "targets_set_template",
	"foods_custom_create", "foods_custom_edit", "foods_custom_delete", "recipes_create", "recipes_delete",
}

// Reads that must stay.
var readOnlyMustKeep = []string{
	"context", "sql", "diary", "diary_day", "diary_dupes", "diary_find_food", "nutrition_daily",
	"nutrition_remaining", "nutrition_vs_targets", "water_show", "foods_search", "foods_get",
	"fasts_list", "fasts_stats", "targets_show", "exercises", "notes", "biometrics_list",
	"foods_custom_list", "foods_custom_show", "recipes_list", "recipes_show", "foods_recent",
}

func readOnlyServer(t *testing.T) (*server.MCPServer, []string, []string) {
	t.Helper()
	s := server.NewMCPServer("cronometer", "test", server.WithToolCapabilities(false))
	RegisterTools(s)
	before := len(s.ListTools())
	kept, removed := ApplyReadOnly(s)
	if len(kept)+len(removed) != before || len(kept) == 0 || len(removed) == 0 {
		t.Fatalf("kept %d + removed %d != %d registered", len(kept), len(removed), before)
	}
	return s, kept, removed
}

func TestReadOnlyModeServesOnlyReadTools(t *testing.T) {
	s, kept, _ := readOnlyServer(t)
	tools := s.ListTools()
	if len(tools) != len(kept) {
		t.Fatalf("ListTools %d != kept %d", len(tools), len(kept))
	}
	for name, st := range tools {
		if !IsReadOnlyTool(st.Tool) {
			t.Errorf("read-only mode still serves %q without readOnlyHint=true", name)
		}
	}
	for _, name := range readOnlyMustDrop {
		if _, ok := tools[name]; ok {
			t.Errorf("write tool %q still served", name)
		}
	}
	for _, name := range readOnlyMustKeep {
		if _, ok := tools[name]; !ok {
			t.Errorf("read tool %q missing in read-only mode", name)
		}
	}
}

func TestReadOnlyModeDefaultKeepsWrites(t *testing.T) {
	s := server.NewMCPServer("cronometer", "test")
	RegisterTools(s)
	tools := s.ListTools()
	for _, name := range []string{"diary_add", "water_add", "diary_dupes", "foods_custom_create", "foods_custom_edit", "foods_custom_delete", "recipes_create", "recipes_delete"} {
		if _, ok := tools[name]; !ok {
			t.Fatalf("default mode must still register %q", name)
		}
	}
}

func rpc(t *testing.T, s *server.MCPServer, id int, method string, params any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	resp := s.HandleMessage(context.Background(), b)
	out, _ := json.Marshal(resp)
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestReadOnlyModeOverJSONRPC(t *testing.T) {
	s, kept, _ := readOnlyServer(t)
	rpc(t, s, 1, "initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})
	list := rpc(t, s, 2, "tools/list", map[string]any{})
	res, _ := list["result"].(map[string]any)
	arr, _ := res["tools"].([]any)
	if len(arr) != len(kept) {
		t.Fatalf("tools/list returned %d tools, want %d: %v", len(arr), len(kept), list)
	}
	for _, it := range arr {
		name := it.(map[string]any)["name"].(string)
		if strings.Contains(name, "_add") || strings.Contains(name, "_delete") || strings.HasPrefix(name, "targets_set") {
			t.Errorf("tools/list leaks write tool %q", name)
		}
	}
	call := rpc(t, s, 3, "tools/call", map[string]any{"name": "diary_add", "arguments": map[string]any{"date": "2030-08-20", "food": "450856"}})
	if call["error"] == nil {
		if r, _ := call["result"].(map[string]any); r == nil || r["isError"] != true {
			t.Fatalf("calling a write tool in read-only mode must fail: %v", call)
		}
	}
}

func TestReadOnlyMiddlewareRefusesLateWriteTool(t *testing.T) {
	s, _, _ := readOnlyServer(t)
	ran := false
	s.AddTool(mcplib.NewTool("late_write", mcplib.WithDestructiveHintAnnotation(true)), func(context.Context, mcplib.CallToolRequest) (*mcplib.CallToolResult, error) {
		ran = true
		return mcplib.NewToolResultText("wrote"), nil
	})
	rpc(t, s, 1, "initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})
	call := rpc(t, s, 2, "tools/call", map[string]any{"name": "late_write", "arguments": map[string]any{}})
	r, _ := call["result"].(map[string]any)
	if ran || r == nil || r["isError"] != true || !strings.Contains(string(mustJSON(r)), "read-only mode") {
		t.Fatalf("late write tool must be refused: ran=%v %v", ran, call)
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }
