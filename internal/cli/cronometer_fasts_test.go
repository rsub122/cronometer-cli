package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// Fake data only (crontest). Covers the v0.4.1 fasts decode fix: list shows
// decoded times + names, stats count completed fasts, add/edit round-trip.
func TestFastsListStatsAgainstFakeServer(t *testing.T) {
	setupFake(t)
	t.Setenv("CRONOMETER_ACCOUNT_TZ", "America/New_York")

	list := func() []map[string]any {
		t.Helper()
		out, code := runCLI(t, "fasts", "list", "--json")
		if code != 0 {
			t.Fatalf("fasts list: exit %d: %s", code, out)
		}
		var v []map[string]any
		if err := json.Unmarshal([]byte(out), &v); err != nil {
			t.Fatalf("fasts list not a JSON array: %s", out)
		}
		return v
	}

	// Seed fast 77: 2030-01-01 00:00Z..16:00Z, upcoming relative to today.
	got := list()
	if len(got) != 1 || got[0]["name"] != "Seed fast" || got[0]["start"] != "2029-12-31T19:00:00-05:00" ||
		got[0]["end"] != "2030-01-01T11:00:00-05:00" || got[0]["status"] != "upcoming" || got[0]["duration_hours"] != 16.0 {
		t.Fatalf("seed fast: %#v", got)
	}

	add := runJSON(t, "fasts", "add", "--start", "2030-07-14 20:00", "--end", "2030-07-15 12:00", "--name", "pp test")
	fast := add["fast"].(map[string]any)
	if fast["name"] != "pp test" || fast["start"] != "2030-07-14T20:00:00-04:00" || fast["end"] != "2030-07-15T12:00:00-04:00" {
		t.Fatalf("add view: %#v", add)
	}
	id := int64(fast["fast_id"].(float64))

	got = list()
	if len(got) != 2 || got[1]["name"] != "pp test" || got[1]["start"] != "2030-07-14T20:00:00-04:00" {
		t.Fatalf("list after add: %#v", got)
	}
	for _, f := range got {
		for _, k := range []string{"start", "end"} {
			if s, _ := f[k].(string); !strings.HasPrefix(s, "20") {
				t.Fatalf("%s not a decoded date: %#v", k, f)
			}
		}
	}

	stats := runJSON(t, "fasts", "stats")
	listed := stats["listed"].(map[string]any)
	if stats["completed_count"] != 0.0 || listed["upcoming"] != 2.0 || stats["note"] == nil {
		t.Fatalf("stats: %#v", stats)
	}

	// Edit: rename + goal-hours keep the server id and start.
	sid := jsonNum(id)
	wantExit(t, 2, "fasts", "edit", sid, "--name", "renamed")
	ed := runJSON(t, "fasts", "edit", sid, "--name", "renamed", "--goal-hours", "18", "--yes")
	ef := ed["fast"].(map[string]any)
	if ef["name"] != "renamed" || ef["end"] != "2030-07-15T14:00:00-04:00" || ef["fast_id"] != float64(id) {
		t.Fatalf("edit: %#v", ed)
	}
	if got = list(); got[1]["name"] != "renamed" || got[1]["duration_hours"] != 18.0 {
		t.Fatalf("list after edit: %#v", got)
	}
	// Open-ended fast: only in the full list; edit finds it and sets a goal end.
	op := runJSON(t, "fasts", "add", "--start", "2030-07-28 20:00", "--name", "open")
	oid := jsonNum(int64(op["fast"].(map[string]any)["fast_id"].(float64)))
	if _, ok := op["fast"].(map[string]any)["end"]; ok {
		t.Fatalf("open fast has an end: %#v", op)
	}
	out, _ := runCLI(t, "fasts", "list", "--start", "2030-07-01", "--end", "2030-07-31", "--json")
	if strings.Contains(out, `"open"`) {
		t.Fatalf("range list should omit open-ended fasts like the live server: %s", out)
	}
	og := runJSON(t, "fasts", "edit", oid, "--goal-hours", "14", "--yes")
	if og["fast"].(map[string]any)["end"] != "2030-07-29T10:00:00-04:00" {
		t.Fatalf("goal edit on open fast: %#v", og)
	}
	runJSON(t, "fasts", "delete", oid, "--yes")
	runJSON(t, "fasts", "delete", sid, "--yes")
	runJSON(t, "fasts", "delete", "77", "--yes")
	if got = list(); len(got) != 0 {
		t.Fatalf("list after delete: %#v", got)
	}
}

func jsonNum(n int64) string { b, _ := json.Marshal(n); return string(b) }
