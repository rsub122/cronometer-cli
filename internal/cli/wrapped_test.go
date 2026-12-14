package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
	"github.com/rsub122/cronometer-cli/internal/cronometer/crontest"
)

// All data here is invented (crontest fake, 2024 dates).

const (
	wrappedFakeMilkID = 6006
	wrappedFakeNutID  = 6007
)

func wrappedFakeFood(id int64, name string, per100 map[int64]float64, ms ...cronometer.Obj) cronometer.Obj {
	f := crontest.Food(id, name, 0, ms...)
	n := fakeFoodNutrients(name, per100)
	f.F[2] = n.F[2]
	return f
}

// seedWrappedFake: 2024 has food on Jan 2, 3, 4 and 6 (streak of 3), a
// biometrics-only day on Jan 10 and Feb 1 (weight), and an exercise... none.
func seedWrappedFake(t *testing.T) *crontest.Fake {
	t.Helper()
	t.Setenv(envAccountTZ, "UTC")
	f := setupFake(t)
	f.RangeAverages = true
	f.Totals = map[string]map[int64]float64{}
	f.Foods = map[int64]cronometer.Obj{}
	f.Foods[crontest.OatsID] = wrappedFakeFood(crontest.OatsID, "Fake Oats",
		map[int64]float64{cronometer.NutEnergy: 380, cronometer.NutProtein: 13, cronometer.NutCarbs: 67, cronometer.NutFat: 7},
		crontest.Measure(crontest.OatsID, 11, "cup", 1, 80), crontest.Measure(crontest.OatsID, 12, "g", 1, 1))
	f.Foods[crontest.BananaID] = wrappedFakeFood(crontest.BananaID, "Fake Banana",
		map[int64]float64{cronometer.NutEnergy: 89, cronometer.NutProtein: 1.1, cronometer.NutCarbs: 22.8, cronometer.NutFat: 0.3},
		crontest.Measure(crontest.BananaID, 41, "medium", 1, 118))
	f.Foods[wrappedFakeMilkID] = wrappedFakeFood(wrappedFakeMilkID, "Fake Oat Milk",
		map[int64]float64{cronometer.NutEnergy: 50, cronometer.NutProtein: 1, cronometer.NutCarbs: 7, cronometer.NutFat: 1.5},
		crontest.Measure(wrappedFakeMilkID, 61, "mL", 1, 1.03), crontest.Measure(wrappedFakeMilkID, 62, "cup", 1, 247))
	f.Foods[wrappedFakeNutID] = wrappedFakeFood(wrappedFakeNutID, "Fake Nuts",
		map[int64]float64{cronometer.NutEnergy: 600, cronometer.NutProtein: 20, cronometer.NutCarbs: 20, cronometer.NutFat: 50},
		crontest.Measure(wrappedFakeNutID, 71, "oz", 1, 28.35))

	f.Days["2024-01-02"] = []cronometer.Obj{
		fakeServing(t, "2024-01-02", 1, crontest.OatsID, 11, 80, "FAKEW1"),
		fakeServing(t, "2024-01-02", 1, wrappedFakeMilkID, 61, 257.5, "FAKEW2"), // 250 mL
		fakeServing(t, "2024-01-02", 1, crontest.BananaID, 41, 118, "FAKEW3"),
	}
	f.Days["2024-01-03"] = []cronometer.Obj{
		fakeServing(t, "2024-01-03", 1, crontest.OatsID, 11, 40, "FAKEW4"),
		fakeServing(t, "2024-01-03", 3, wrappedFakeNutID, 71, 28.35, "FAKEW5"),
	}
	f.Days["2024-01-04"] = []cronometer.Obj{
		fakeServing(t, "2024-01-04", 1, crontest.BananaID, 41, 236, "FAKEW6"),
		fakeServing(t, "2024-01-04", 1, crontest.BananaID, 41, 118, "FAKEW7"),
	}
	f.Days["2024-01-06"] = []cronometer.Obj{
		fakeServing(t, "2024-01-06", 1, wrappedFakeMilkID, 61, 515, "FAKEW8"), // 500 mL
		fakeServing(t, "2024-01-06", 1, crontest.OatsID, 11, 80, "FAKEW9"),
	}
	d10, _ := cronometer.ParseDate("2024-01-10")
	dFeb, _ := cronometer.ParseDate("2024-02-01")
	f.Days["2024-01-10"] = []cronometer.Obj{cronometer.NewBiometric(d10, 1, 1, 80, 0)}   // 80 kg
	f.Days["2024-02-01"] = []cronometer.Obj{cronometer.NewBiometric(dFeb, 1, 2, 170, 0)} // 170 lbs
	f.Complete["2024-01-03"] = true

	// Day totals chosen to equal the rebuilt servings (kcal, protein).
	f.Totals["2024-01-02"] = map[int64]float64{208: 304 + 128.75 + 105.02, 203: 10.4 + 2.575 + 1.298, 205: 53.6 + 18.025 + 26.904, 204: 5.6 + 3.8625 + 0.354}
	f.Totals["2024-01-03"] = map[int64]float64{208: 152 + 170.1, 203: 5.2 + 5.67, 205: 26.8 + 5.67, 204: 2.8 + 14.175}
	f.Totals["2024-01-04"] = map[int64]float64{208: 210.04 + 105.02, 203: 2.596 + 1.298, 205: 53.808 + 26.904, 204: 0.708 + 0.354}
	f.Totals["2024-01-06"] = map[int64]float64{208: 257.5 + 304, 203: 5.15 + 10.4, 205: 36.05 + 53.6, 204: 7.725 + 5.6}

	// Two completed fasts in 2024 (16 h and 18 h) and the seed fast in 2030.
	mk := func(id int64, name string, start time.Time, hours int) {
		o := cronometer.NewCompletedFast(name, start.UnixMilli(), start.Add(time.Duration(hours)*time.Hour).UnixMilli())
		o.F[3] = id
		f.FastObjs[id] = o
	}
	mk(201, "Fake fast A", time.Date(2024, 1, 3, 20, 0, 0, 0, time.UTC), 16)
	mk(202, "Fake fast B", time.Date(2024, 3, 5, 19, 0, 0, 0, time.UTC), 18)
	return f
}

func TestWrappedStreaks(t *testing.T) {
	days := []string{"2024-01-02", "2024-01-03", "2024-01-04", "2024-01-06", "2024-02-01", "2024-02-02"}
	if s := wrappedLongestStreak(days); s.Days != 3 || s.Start != "2024-01-02" || s.End != "2024-01-04" {
		t.Fatalf("longest: %+v", s)
	}
	end := time.Date(2024, 2, 3, 0, 0, 0, 0, time.UTC)
	if s := wrappedCurrentStreak(days, end); s.Days != 2 || s.Start != "2024-02-01" || s.End != "2024-02-02" {
		t.Fatalf("current (ends day before end): %+v", s)
	}
	if s := wrappedCurrentStreak(days, time.Date(2024, 2, 10, 0, 0, 0, 0, time.UTC)); s.Days != 0 {
		t.Fatalf("current none: %+v", s)
	}
	if s := wrappedLongestStreak(nil); s.Days != 0 {
		t.Fatalf("empty: %+v", s)
	}
	// month boundary counts as consecutive
	if s := wrappedLongestStreak([]string{"2024-01-31", "2024-02-01"}); s.Days != 2 {
		t.Fatalf("month boundary: %+v", s)
	}
}

func wrappedGet(t *testing.T, m map[string]any, path ...string) any {
	t.Helper()
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			t.Fatalf("%v: not an object at %s", path, p)
		}
		cur = mm[p]
	}
	return cur
}

func TestWrappedCLIAgainstFake(t *testing.T) {
	f := seedWrappedFake(t)
	out := runJSON(t, "wrapped", "--year", "2024")
	if out["year"].(float64) != 2024 || out["start"] != "2024-01-01" || out["end"] != "2024-12-31" || out["partial_year"] != false || out["days_in_period"].(float64) != 366 {
		t.Fatalf("period: %v %v %v %v", out["year"], out["start"], out["end"], out["days_in_period"])
	}
	if v := wrappedGet(t, out, "logging", "days_logged").(float64); v != 4 {
		t.Fatalf("days_logged %v", v)
	}
	if v := wrappedGet(t, out, "logging", "days_completed").(float64); v != 1 {
		t.Fatalf("days_completed %v", v)
	}
	if v := wrappedGet(t, out, "logging", "longest_streak", "days").(float64); v != 3 {
		t.Fatalf("longest streak %v", v)
	}
	totalKcal := 537.77 + 322.1 + 315.06 + 561.5
	if v := wrappedGet(t, out, "nutrients", "energy_kcal", "total").(float64); v < totalKcal-0.05 || v > totalKcal+0.05 {
		t.Fatalf("energy total %v want %v", v, totalKcal)
	}
	if v := wrappedGet(t, out, "nutrients", "energy_kcal", "avg_per_logged_day").(float64); v < totalKcal/4-0.05 || v > totalKcal/4+0.05 {
		t.Fatalf("energy avg %v", v)
	}
	if v := wrappedGet(t, out, "nutrients", "servings").(float64); v != 9 {
		t.Fatalf("servings %v", v)
	}
	if d := wrappedGet(t, out, "highest_day", "date"); d != "2024-01-06" {
		t.Fatalf("highest %v", d)
	}
	if d := wrappedGet(t, out, "lowest_day", "date"); d != "2024-01-04" {
		t.Fatalf("lowest %v", d)
	}
	byCount := wrappedGet(t, out, "top_foods", "by_count").([]any)
	first := byCount[0].(map[string]any)
	if first["name"] != "Fake Banana" && first["name"] != "Fake Oats" || first["count"].(float64) != 3 {
		t.Fatalf("top by count: %v", first)
	}
	var milk map[string]any
	for _, x := range byCount {
		if m := x.(map[string]any); m["name"] == "Fake Oat Milk" {
			milk = m
		}
	}
	if milk == nil || milk["count"].(float64) != 2 || milk["days_logged"].(float64) != 2 {
		t.Fatalf("milk: %v", milk)
	}
	if l, ok := milk["liters"].(float64); !ok || l != 0.75 {
		t.Fatalf("milk liters: %v", milk["liters"])
	}
	byDays := wrappedGet(t, out, "top_foods", "by_days_logged").([]any)
	if m := byDays[0].(map[string]any); m["days_logged"].(float64) != 3 {
		t.Fatalf("top by days: %v", m)
	}
	if v := wrappedGet(t, out, "top_foods", "distinct_foods").(float64); v != 4 {
		t.Fatalf("distinct %v", v)
	}
	cal := wrappedGet(t, out, "top_foods", "by_share", "calories").(map[string]any)
	top := cal["top"].([]any)[0].(map[string]any)
	if top["name"] != "Fake Oats" { // 200 g x 3.8 = 760 kcal
		t.Fatalf("top calorie source: %v", top)
	}
	if chk := wrappedGet(t, out, "top_foods", "calorie_check").(map[string]any); chk["match"] != true {
		t.Fatalf("calorie check: %v", chk)
	}
	if v := wrappedGet(t, out, "fasts", "completed").(float64); v != 2 {
		t.Fatalf("fasts %v", v)
	}
	if v := wrappedGet(t, out, "fasts", "longest_hours").(float64); v != 18 {
		t.Fatalf("longest fast %v", v)
	}
	if v := wrappedGet(t, out, "weight", "entries").(float64); v != 2 {
		t.Fatalf("weight entries %v", v)
	}
	if v := wrappedGet(t, out, "weight", "first", "kg").(float64); v != 80 {
		t.Fatalf("first weight %v", v)
	}
	if v := wrappedGet(t, out, "weight", "last", "kg").(float64); v != 76.5 {
		t.Fatalf("last weight kg %v", v)
	}
	if v := wrappedGet(t, out, "weight", "change_kg").(float64); v != -3.5 {
		t.Fatalf("change %v", v)
	}
	months := out["monthly"].([]any)
	if len(months) != 12 || months[0].(map[string]any)["days_logged"].(float64) != 4 {
		t.Fatalf("monthly: %d %v", len(months), months[0])
	}
	if v := wrappedGet(t, out, "calls", "exports_used").(float64); v != 0 || len(f.Exports) != 0 {
		t.Fatalf("exports used: %v %v", v, f.Exports)
	}
	if len(f.Writes) != 0 {
		t.Fatalf("wrapped wrote: %v", f.Writes)
	}
	// year-review is the same command (MCP tool year_review)
	other := runJSON(t, "year-review", "--year", "2024")
	if wrappedGet(t, other, "logging", "days_logged") != wrappedGet(t, out, "logging", "days_logged") {
		t.Fatalf("year-review differs")
	}
}

func TestWrappedCardPlainAndFlags(t *testing.T) {
	seedWrappedFake(t)
	out, errOut, code := runCLIStreams(t, "wrapped", "--year", "2024")
	if code != 0 || !strings.HasPrefix(out, "# Cronometer Wrapped 2024\n") || !strings.Contains(out, "Fake Oat Milk") || !strings.Contains(out, "0 exports") {
		t.Fatalf("card: exit %d\n%s\n%s", code, out, errOut)
	}
	plain, _, code := runCLIStreams(t, "wrapped", "--year", "2024", "--plain")
	if code != 0 || plain != out {
		t.Fatalf("--plain should print the card: exit %d\n%s", code, plain)
	}
	if _, code := runCLI(t, "wrapped", "--year", "2024", "--csv"); code != 2 {
		t.Fatalf("--csv exit %d, want 2", code)
	}
	if _, code := runCLI(t, "wrapped", "--year", "2024", "--json", "--plain"); code != 2 {
		t.Fatalf("--json --plain exit %d, want 2", code)
	}
	for _, args := range [][]string{{"--year", "1999"}, {"--year", "2099"}, {"--top", "0"}, {"--max-calls", "1"}} {
		if _, code := runCLI(t, append([]string{"wrapped"}, args...)...); code != 2 {
			t.Fatalf("%v exit %d, want 2", args, code)
		}
	}
	dry, code := runCLI(t, "wrapped", "--year", "2024", "--dry-run")
	if code != 0 || !strings.Contains(dry, "0 exports") {
		t.Fatalf("dry-run: %d %s", code, dry)
	}
}

func TestWrappedMaxCallsAndSkips(t *testing.T) {
	f := seedWrappedFake(t)
	out, errOut, code := runCLIStreams(t, "wrapped", "--year", "2024", "--max-calls", "20", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err)
	}
	calls := m["calls"].(map[string]any)
	if calls["total"].(float64) > 20 {
		t.Fatalf("calls over cap: %v", calls)
	}
	if sk := calls["skipped_sections"].([]any); len(sk) == 0 {
		t.Fatalf("expected skipped sections: %v", calls)
	}
	if !strings.Contains(errOut, "--max-calls 20 reached") {
		t.Fatalf("stderr: %s", errOut)
	}
	if len(f.Exports) != 0 {
		t.Fatalf("exports: %v", f.Exports)
	}
	// skipping sections by flag
	m = runJSON(t, "wrapped", "--year", "2024", "--no-foods", "--no-weight", "--no-fasts", "--no-day-extremes")
	for _, k := range []string{"top_foods", "weight", "fasts", "highest_day"} {
		if _, ok := m[k]; ok {
			t.Fatalf("%s should be skipped", k)
		}
	}
	if calls := m["calls"].(map[string]any); calls["total"].(float64) != 13 {
		t.Fatalf("calendar + 12 months = 13 calls, got %v", calls)
	}
}

func TestWrappedTopLimit(t *testing.T) {
	seedWrappedFake(t)
	m := runJSON(t, "wrapped", "--year", "2024", "--top", "2")
	if l := wrappedGet(t, m, "top_foods", "by_count").([]any); len(l) != 2 {
		t.Fatalf("--top 2: %d rows", len(l))
	}
}

func TestWrappedCurrentYearIsPartial(t *testing.T) {
	seedWrappedFake(t)
	m := runJSON(t, "wrapped")
	now := time.Now().UTC()
	if m["year"].(float64) != float64(now.Year()) || m["partial_year"] != true || m["end"] != now.Format("2006-01-02") {
		t.Fatalf("default year: %v %v %v", m["year"], m["partial_year"], m["end"])
	}
	if v := wrappedGet(t, m, "logging", "days_logged").(float64); v != 0 {
		t.Fatalf("current year has no fake food: %v", v)
	}
}
