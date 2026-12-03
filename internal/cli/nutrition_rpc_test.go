package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
	"github.com/rsub122/cronometer-cli/internal/cronometer/crontest"
)

// All data here is invented (fake server, 2030 dates).

func seedTotalsFake(t *testing.T) *crontest.Fake {
	t.Helper()
	t.Setenv(cronometer.ExportLimitEnv, "")
	f := setupFake(t)
	d1, _ := cronometer.ParseDate("2030-08-20")
	d2, _ := cronometer.ParseDate("2030-08-21")
	d3, _ := cronometer.ParseDate("2030-08-22")
	f.Days["2030-08-20"] = []cronometer.Obj{
		fakeServing(t, "2030-08-20", 1, crontest.BananaID, 41, 118, "FAKET1"),
		fakeServing(t, "2030-08-20", 2, crontest.OatsID, 11, 80, "FAKET2"),
	}
	f.Days["2030-08-21"] = []cronometer.Obj{cronometer.NewExercise(d2, "Fake walk", 30, 120, 0, 1)} // exercise only
	f.Days["2030-08-22"] = []cronometer.Obj{cronometer.NewBiometric(d3, 1, 2, 70, 0)}               // biometrics only
	f.Complete["2030-08-20"] = true
	f.Totals = map[string]map[int64]float64{
		d1.String(): {208: 1234.567, 203: 50, -1205: 100.004, 205: 120, 204: 40, 291: 19.996, 307: 1500, -208: -500},
		d2.String(): {-208: -120, -2208: 61},
	}
	return f
}

func countCalls(f *crontest.Fake, method string) int {
	n := 0
	for _, c := range f.Calls {
		if c == method {
			n++
		}
	}
	return n
}

func TestNutritionDailyRPCPathSpendsNoExport(t *testing.T) {
	f := seedTotalsFake(t)
	out, errOut, code := runCLIStreams(t, "nutrition", "daily", "--start", "2030-08-19", "--end", "2030-08-23", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(rows) != 2 || rows[0]["date"] != "2030-08-20" || rows[1]["date"] != "2030-08-21" {
		t.Fatalf("want rows for the food day and the exercise-only day (not biometrics-only/empty): %v", rows)
	}
	r := rows[0]
	if r["energy_kcal"] != 1234.57 || r["protein_g"] != 50.0 || r["net_carbs_g"] != 100.0 || r["fiber_g"] != 20.0 || r["sodium_mg"] != 1500.0 || r["completed"] != true {
		t.Fatalf("food day: %v", r)
	}
	if v, ok := r["vitamin_c_mg"]; !ok || v != nil {
		t.Fatalf("a nutrient the RPC did not return must be null (key present), got %v %v", v, ok)
	}
	if len(r) != len(cronometer.DailySummaryColumns)+3 || r["supplements_included"] != true {
		t.Fatalf("row has %d keys, want %d (every export column + date + completed + supplements_included)", len(r), len(cronometer.DailySummaryColumns)+3)
	}
	if rows[1]["energy_kcal"] != nil || rows[1]["completed"] != false {
		t.Fatalf("exercise-only day must have null nutrients like the export: %v", rows[1])
	}
	if len(f.Exports) != 0 {
		t.Fatalf("rpc path spent an export: %v", f.Exports)
	}
	if n := countCalls(f, "getTotalNutrients"); n != 2 {
		t.Fatalf("getTotalNutrients calls = %d, want 2 (only days the calendar marks as food/exercise)", n)
	}
	if !strings.Contains(errOut, "0 exports used") {
		t.Fatalf("missing source hint: %q", errOut)
	}
	if len(f.Writes) != 0 || len(f.Errors) != 0 {
		t.Fatalf("writes %v errors %v", f.Writes, f.Errors)
	}
}

func TestNutritionTotalsAndRemainingUseRPC(t *testing.T) {
	f := seedTotalsFake(t)
	out, errOut, code := runCLIStreams(t, "nutrition", "totals", "--start", "2030-08-19", "--end", "2030-08-23", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	var tot []map[string]any
	if err := json.Unmarshal([]byte(out), &tot); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range tot {
		if r["nutrient"] == "energy_kcal" {
			found = true
			if r["total"] != 1234.57 || r["days"] != 2.0 || r["days_logged"] != 1.0 {
				t.Fatalf("energy totals: %v", r)
			}
		}
	}
	if !found {
		t.Fatalf("no energy_kcal in %v", tot)
	}
	m := runJSON(t, "nutrition", "remaining", "--date", "2030-08-20")
	if m["logged"] != true || m["calories"] != 1234.57 || m["protein_g"] != 50.0 {
		t.Fatalf("remaining: %v", m)
	}
	if len(f.Exports) != 0 {
		t.Fatalf("totals/remaining spent exports: %v", f.Exports)
	}
}

func TestNutritionDailyEmptyCalendarShortcut(t *testing.T) {
	f := seedTotalsFake(t)
	out, errOut, code := runCLIStreams(t, "nutrition", "daily", "--start", "2030-06-01", "--end", "2030-06-30", "--json")
	if code != 0 || strings.TrimSpace(out) != "[]" {
		t.Fatalf("exit %d: %q %s", code, out, errOut)
	}
	if n := countCalls(f, "getTotalNutrients"); n != 1 {
		t.Fatalf("empty calendar: %d getTotalNutrients calls, want 1 range check", n)
	}
}

func TestNutritionSourceFlag(t *testing.T) {
	f := seedTotalsFake(t)
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"nutrition", "daily", "--days", "90", "--dry-run"}, 0, "getTotalNutrients x90 (0 exports)"},
		{[]string{"nutrition", "daily", "--days", "91", "--dry-run"}, 0, "generate=dailySummary"},
		{[]string{"nutrition", "daily", "--days", "7", "--source", "export", "--dry-run"}, 0, "(1 export)"},
		{[]string{"nutrition", "daily", "--days", "7", "--raw-keys", "--dry-run"}, 0, "generate=dailySummary"},
		{[]string{"nutrition", "daily", "--days", "91", "--source", "rpc", "--dry-run"}, 2, "at most 90 days"},
		{[]string{"nutrition", "daily", "--days", "7", "--source", "rpc", "--raw-keys", "--dry-run"}, 2, "--raw-keys"},
		{[]string{"nutrition", "daily", "--days", "7", "--source", "csv", "--dry-run"}, 2, "--source must be"},
		{[]string{"nutrition", "totals", "--days", "30", "--dry-run"}, 0, "getTotalNutrients x30"},
		{[]string{"nutrition", "vs-targets", "--days", "7", "--dry-run"}, 0, "getTotalNutrients x7"},
		{[]string{"nutrition", "remaining", "--date", "2030-08-20", "--dry-run"}, 0, "getTotalNutrients x1"},
		{[]string{"nutrition", "daily", "--days", "7", "--water", "--dry-run"}, 0, "getDayInfo x7"},
	} {
		out, errOut, code := runCLIStreams(t, c.args...)
		if code != c.code || !strings.Contains(out+errOut, c.want) {
			t.Errorf("%v: exit %d (want %d), output %q (want %q)", c.args, code, c.code, out+errOut, c.want)
		}
	}
	if len(f.Calls) != 0 {
		t.Fatalf("dry runs called the server: %v", f.Calls)
	}
}

func TestExportGuardCountsRefusesAndPauses(t *testing.T) {
	f := seedTotalsFake(t)
	t.Setenv(cronometer.ExportLimitEnv, "2")
	for i := 0; i < 2; i++ {
		if _, errOut, code := runCLIStreams(t, "nutrition", "daily", "--date", "2030-08-20", "--source", "export", "--json"); code != 0 {
			t.Fatalf("export %d: exit %d %s", i, code, errOut)
		}
	}
	if len(f.Exports) != 2 {
		t.Fatalf("exports = %v", f.Exports)
	}
	b := runJSON(t, "export", "budget")
	if b["used_last_24h"] != 2.0 || b["remaining"] != 0.0 || b["limit"] != 2.0 || b["next_free_at"] == nil {
		t.Fatalf("budget: %v", b)
	}
	// at the limit: refused before any network call, exit 7
	_, errOut, code := runCLIStreams(t, "export", "daily-summary", "--date", "2030-08-20")
	if code != 7 || !strings.Contains(errOut, "export allowance used") || len(f.Exports) != 2 {
		t.Fatalf("over the limit: exit %d, %d exports, %s", code, len(f.Exports), errOut)
	}
	// the RPC path still answers
	if _, errOut, code := runCLIStreams(t, "nutrition", "daily", "--date", "2030-08-20", "--json"); code != 0 {
		t.Fatalf("rpc path blocked by the export guard: %d %s", code, errOut)
	}
	// export all checks the whole cost up front
	t.Setenv(cronometer.ExportLimitEnv, "6")
	_, errOut, code = runCLIStreams(t, "export", "all", "--date", "2030-08-20", "--output", t.TempDir())
	if code != 7 || !strings.Contains(errOut, "needs 5 exports") || len(f.Exports) != 2 {
		t.Fatalf("export all: exit %d, %d exports, %s", code, len(f.Exports), errOut)
	}
	// guard off: goes through (and is still counted)
	t.Setenv(cronometer.ExportLimitEnv, "off")
	if _, errOut, code := runCLIStreams(t, "export", "notes", "--date", "2030-08-20"); code != 0 {
		t.Fatalf("guard off: %d %s", code, errOut)
	}
	if b := runJSON(t, "export", "budget"); b["used_last_24h"] != 3.0 || b["guard"] != false {
		t.Fatalf("budget after guard-off export: %v", b)
	}
	// the ledger is private and lives next to the session file
	path, _ := cronoSessionPath()
	st, err := os.Stat(filepath.Join(filepath.Dir(path), cronometer.LedgerFile))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("ledger: %v %v", st, err)
	}
}

func TestExportGuardPausesAfter429(t *testing.T) {
	f := seedTotalsFake(t)
	f.ExportStatus = 429
	_, errOut, code := runCLIStreams(t, "export", "servings", "--date", "2030-08-20")
	if code != 7 {
		t.Fatalf("429: exit %d %s", code, errOut)
	}
	f.ExportStatus = 0
	_, errOut, code = runCLIStreams(t, "export", "servings", "--date", "2030-08-20")
	if code != 7 || !strings.Contains(errOut, "exports paused until") || len(f.Exports) != 1 {
		t.Fatalf("after 429: exit %d, exports %v, %s", code, f.Exports, errOut)
	}
	b := runJSON(t, "export", "budget")
	if b["paused_until"] == nil || b["remaining"] != 0.0 || b["used_last_24h"] != 0.0 {
		t.Fatalf("budget while paused (the 429'd export is not counted): %v", b)
	}
	// day totals still work while exports are paused
	if _, errOut, code := runCLIStreams(t, "nutrition", "totals", "--date", "2030-08-20", "--json"); code != 0 {
		t.Fatalf("totals while paused: %d %s", code, errOut)
	}
}

func TestExportGuardReleasesSlotWhenSessionDead(t *testing.T) {
	f := seedTotalsFake(t)
	t.Setenv(cronometer.ExportLimitEnv, "1")
	path, _ := cronoSessionPath()
	led := cronometer.NewExportLedger(filepath.Dir(path))
	// A 403 from /export means a dead session: nothing was exported.
	f.ExportStatus = 403
	if _, _, code := runCLIStreams(t, "export", "notes", "--date", "2030-08-20"); code != 4 {
		t.Fatalf("403 should be exit 4 (session), got %d", code)
	}
	if b := led.Status(); b.UsedLast24h != 0 {
		t.Fatalf("a refused (403) export must give its slot back: %+v", b)
	}
}
