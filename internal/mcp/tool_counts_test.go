package mcp

import "testing"

// The documented tool surface: 81 tools in total, 38 of them served in
// --read-only mode. A change to either number should be deliberate (update
// the README and SKILL.md too).
const (
	wantTotalTools    = 81
	wantReadOnlyTools = 38
)

func TestToolCountsMatchDocumentedSurface(t *testing.T) {
	_, kept, removed := readOnlyServer(t)
	if total := len(kept) + len(removed); total != wantTotalTools {
		t.Errorf("registered tools = %d, want %d", total, wantTotalTools)
	}
	if len(kept) != wantReadOnlyTools {
		t.Errorf("read-only tools = %d, want %d", len(kept), wantReadOnlyTools)
	}
}
