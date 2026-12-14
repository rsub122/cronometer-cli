package mcp

import "testing"

// The documented tool surface: 82 tools in total, 39 of them served in
// --read-only mode. A change to either number should be deliberate (update
// the README and SKILL.md too).
const (
	wantTotalTools    = 82
	wantReadOnlyTools = 39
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

// year_review is the one MCP tool for the year-in-review (the `wrapped`
// command is an alias hidden from MCP); it is read-only, so it is served in
// --read-only mode.
func TestYearReviewToolIsReadOnly(t *testing.T) {
	s, kept, _ := readOnlyServer(t)
	st := s.GetTool("year_review")
	if st == nil || !IsReadOnlyTool(st.Tool) {
		t.Fatalf("year_review missing or not read-only in read-only mode (kept %d)", len(kept))
	}
	if s.GetTool("wrapped") != nil {
		t.Errorf("wrapped should not be a separate MCP tool")
	}
}
