package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
	"github.com/rsub122/cronometer-cli/internal/cronometer/crontest"
)

// Synthetic servers only (crontest.DriftServer).

func setupDrift(t *testing.T) *crontest.DriftServer {
	t.Helper()
	d := crontest.NewDriftServer(t)
	t.Setenv("CRONOMETER_HOME", t.TempDir())
	// A saved session that --unauthenticated must not read or send.
	path, err := cronoSessionPath()
	if err != nil {
		t.Fatal(err)
	}
	sess := &cronometer.Session{UserID: "1", Cookies: map[string]string{"sesnonce": "SYNTHETIC"}}
	sess.GWT.Permutation = "STALE"
	if err := cronometer.SaveSession(path, sess); err != nil {
		t.Fatal(err)
	}
	testBaseURL = d.URL
	t.Cleanup(func() { testBaseURL = "" })
	return d
}

func TestGWTCheckUnauthenticatedHealthy(t *testing.T) {
	d := setupDrift(t)
	out, errOut, code := runCLIStreams(t, "gwt", "check", "--unauthenticated", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("not JSON: %s", out)
	}
	if m["session_pinned"] != nil {
		t.Fatalf("--unauthenticated read the saved session: %v", m["session_pinned"])
	}
	if fl, _ := m["food_lookup"].(map[string]any); fl["skipped"] != "--unauthenticated" {
		t.Fatalf("food_lookup: %v", m["food_lookup"])
	}
	if dr, _ := m["drift"].(map[string]any); dr["status"] != "ok" {
		t.Fatalf("drift: %v", m["drift"])
	}
	for _, k := range []string{"web_build", "rpc_probes", "rest_probes", "removed_rpcs"} {
		if m[k] == nil {
			t.Fatalf("missing %s", k)
		}
	}
	if d.CookieSeen || strings.Contains(strings.Join(d.RPCBodies, "\n"), "SYNTHETIC") {
		t.Fatal("session cookie or nonce reached the server")
	}
}

func TestGWTCheckUnauthenticatedDrift(t *testing.T) {
	d := setupDrift(t)
	d.RemovedRPCs["getRepeatedItems"] = true
	d.GoneRoutes["/export"] = true
	out, errOut, code := runCLIStreams(t, "gwt", "check", "--unauthenticated", "--json")
	if code != 5 {
		t.Fatalf("exit %d, want 5: %s%s", code, out, errOut)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("not JSON: %s", out)
	}
	dr, _ := m["drift"].(map[string]any)
	sum, _ := dr["summary"].(string)
	if dr["status"] != "drift" || !strings.Contains(sum, "getRepeatedItems") || !strings.Contains(sum, "export") {
		t.Fatalf("drift: %v", dr)
	}
	if !strings.Contains(errOut, "drift check drift") {
		t.Fatalf("stderr: %s", errOut)
	}
}

func TestGWTReadRefusesRemovedNutrientInfo(t *testing.T) {
	setupFake(t)
	out, code := runCLI(t, "gwt", "read", "getNutrientInfo")
	if code == 0 || !strings.Contains(out, "no longer a Cronometer RPC") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestGWTReadRefusesRemovedRecentExercises(t *testing.T) {
	setupFake(t)
	out, code := runCLI(t, "gwt", "read", "getRecentExercises")
	if code == 0 || !strings.Contains(out, "no longer a Cronometer RPC") || !strings.Contains(out, "exercises export") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

// The fake upstream answers getRecentExercises as removed, like Cronometer
// since 2026-12-15; the check must still pass.
func TestGWTCheckUnauthenticatedRemovedRecentExercises(t *testing.T) {
	d := setupDrift(t)
	d.RemovedRPCs["getRecentExercises"] = true
	d.NotInBuild["getRecentExercises"] = true
	out, errOut, code := runCLIStreams(t, "gwt", "check", "--unauthenticated", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("not JSON: %s", out)
	}
	if dr, _ := m["drift"].(map[string]any); dr["status"] != "ok" {
		t.Fatalf("drift: %v", m["drift"])
	}
	if rr, _ := m["removed_rpcs"].(map[string]any); rr["getRecentExercises"] == nil {
		t.Fatalf("removed_rpcs: %v", m["removed_rpcs"])
	}
	if strings.Contains(strings.Join(d.RPCBodies, "\n"), "|getRecentExercises|") {
		t.Fatal("sent getRecentExercises")
	}
}
