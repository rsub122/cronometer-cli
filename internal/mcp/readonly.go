package mcp

import (
	"context"
	"fmt"
	"sort"

	mcplib "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Read-only mode (v0.4.7): `cronometer-pp-mcp --read-only` (or
// CRONOMETER_READ_ONLY=1) serves only tools annotated readOnlyHint=true.
// Three layers:
//  1. ApplyReadOnly deletes every other tool after registration, so
//     tools/list never shows a write and tools/call on one is "not found".
//  2. A middleware refuses any call to a tool that is not read-only, in case
//     something registers a tool later.
//  3. main sets CRONOMETER_READ_ONLY=1 in the server's environment; the
//     companion CLI processes that mirrored tools spawn inherit it, and the
//     Cronometer client then refuses any non-read RPC (add*/edit*/remove*/...).

// IsReadOnlyTool reports whether a tool is annotated readOnlyHint=true.
func IsReadOnlyTool(t mcplib.Tool) bool {
	return t.Annotations.ReadOnlyHint != nil && *t.Annotations.ReadOnlyHint
}

// ApplyReadOnly removes every registered tool that is not read-only and
// installs a middleware that refuses calls to non-read-only tools. It
// returns the kept and removed tool names, sorted.
func ApplyReadOnly(s *server.MCPServer) (kept, removed []string) {
	for name, st := range s.ListTools() {
		if st != nil && IsReadOnlyTool(st.Tool) {
			kept = append(kept, name)
		} else {
			removed = append(removed, name)
		}
	}
	sort.Strings(kept)
	sort.Strings(removed)
	if len(removed) > 0 {
		s.DeleteTools(removed...)
	}
	s.Use(func(next server.ToolHandlerFunc) server.ToolHandlerFunc {
		return func(ctx context.Context, req mcplib.CallToolRequest) (*mcplib.CallToolResult, error) {
			st := s.GetTool(req.Params.Name)
			if st == nil || !IsReadOnlyTool(st.Tool) {
				return mcplib.NewToolResultError(fmt.Sprintf("read-only mode: tool %q is not a read tool and is disabled (restart cronometer-pp-mcp without --read-only to allow writes)", req.Params.Name)), nil
			}
			return next(ctx, req)
		}
	})
	return kept, removed
}
