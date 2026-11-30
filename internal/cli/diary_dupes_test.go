package cli

import (
	"strings"
	"testing"

	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"
	"github.com/rsub122/cronometer-pp-cli/internal/cronometer/crontest"
)

// All data here is fake.

func TestFindDupesSameFood(t *testing.T) {
	es := []dupeEntry{
		{ID: "A1", Kind: "serving", FoodID: 450856, Grams: 118, Name: "Banana, Fresh", Kcal: 105.02, HasKcal: true, Group: 1},
		{ID: "A2", Kind: "serving", FoodID: 450856, Grams: 118, Name: "Banana, Fresh", Kcal: 105.02, HasKcal: true, Group: 1},
		{ID: "A3", Kind: "serving", FoodID: 450856, Grams: 236, Name: "Banana, Fresh", Kcal: 210.04, HasKcal: true, Group: 2},
	}
	got := findDupes("2030-08-14", es, 25)
	if len(got) != 1 {
		t.Fatalf("want 1 finding, got %+v", got)
	}
	f := got[0]
	if f.Match != "same_food" || f.Count != 2 || strings.Join(f.IDs, ",") != "A1,A2" {
		t.Fatalf("bad finding %+v", f)
	}
	if f.KcalEach == nil || *f.KcalEach != 105 || *f.KcalExtra != 105 {
		t.Fatalf("kcal each/extra = %v/%v", f.KcalEach, f.KcalExtra)
	}
	if h := f.deleteHint(); h != "cronometer-pp-cli diary delete A2 --date 2030-08-14 --yes" {
		t.Fatalf("hint %q", h)
	}
}

func TestFindDupesSameCaloriesDifferentFoods(t *testing.T) {
	es := []dupeEntry{
		{ID: "B1", Kind: "serving", FoodID: 1, Grams: 118, Name: "Banana", Kcal: 105.2, HasKcal: true},
		{ID: "B2", Kind: "serving", FoodID: 2, Grams: 10500, Name: "Quick Add, Calories", Kcal: 105, HasKcal: true},
		// below --min-kcal: ignored even though equal
		{ID: "B3", Kind: "serving", FoodID: 3, Grams: 1, Name: "Vitamin", Kcal: 0, HasKcal: true},
		{ID: "B4", Kind: "serving", FoodID: 4, Grams: 1, Name: "Mineral", Kcal: 0, HasKcal: true},
		// no kcal known: never in a same_calories set
		{ID: "B5", Kind: "serving", FoodID: 5, Grams: 50, Name: "Custom", HasKcal: false},
	}
	got := findDupes("2030-08-14", es, 25)
	if len(got) != 1 || got[0].Match != "same_calories" || got[0].Count != 2 {
		t.Fatalf("got %+v", got)
	}
	if v := got[0].view(); v["delete_hint"] != nil {
		t.Fatalf("same_calories must not suggest a delete: %v", v["delete_hint"])
	}
}

func TestFindDupesSameFoodNotAlsoSameCalories(t *testing.T) {
	es := []dupeEntry{
		{ID: "C1", Kind: "serving", FoodID: 7, Grams: 100, Name: "Rice", Kcal: 130, HasKcal: true},
		{ID: "C2", Kind: "serving", FoodID: 7, Grams: 100, Name: "Rice", Kcal: 130, HasKcal: true},
	}
	got := findDupes("2030-08-14", es, 25)
	if len(got) != 1 || got[0].Match != "same_food" {
		t.Fatalf("one food twice must be one same_food finding, got %+v", got)
	}
}

func TestFindDupesExercises(t *testing.T) {
	es := []dupeEntry{
		{ID: "E1", Kind: "exercise", Name: "Walk", Minutes: 30, Kcal: 210, HasKcal: true},
		{ID: "E2", Kind: "exercise", Name: "walk ", Minutes: 30, Kcal: 210, HasKcal: true},
		{ID: "E3", Kind: "exercise", Name: "Google Health activity", Minutes: 45, Kcal: 210.3, HasKcal: true},
		// a serving with the same kcal is a different kind: not grouped with exercises
		{ID: "S1", Kind: "serving", FoodID: 9, Grams: 50, Name: "Bar", Kcal: 210, HasKcal: true},
	}
	got := findDupes("2030-08-14", es, 25)
	if len(got) != 2 {
		t.Fatalf("want same_exercise + same_calories, got %+v", got)
	}
	if got[0].Match != "same_exercise" || got[0].Count != 2 || got[0].deleteHint() != "cronometer-pp-cli exercises delete E2 --date 2030-08-14 --yes" {
		t.Fatalf("exercise finding %+v (%s)", got[0], got[0].deleteHint())
	}
	if got[1].Match != "same_calories" || got[1].Count != 3 || got[1].Kind != "exercise" {
		t.Fatalf("calorie finding %+v", got[1])
	}
}

func TestFindDupesCleanDay(t *testing.T) {
	es := []dupeEntry{
		{ID: "D1", Kind: "serving", FoodID: 1, Grams: 118, Name: "Banana", Kcal: 105, HasKcal: true},
		{ID: "D2", Kind: "serving", FoodID: 2, Grams: 80, Name: "Oats", Kcal: 307, HasKcal: true},
	}
	if got := findDupes("2030-08-15", es, 25); len(got) != 0 {
		t.Fatalf("clean day flagged: %+v", got)
	}
	if got := findDupes("2030-08-15", nil, 25); len(got) != 0 {
		t.Fatalf("empty day flagged: %+v", got)
	}
}

func TestParseDupesRange(t *testing.T) {
	if a, b, err := parseDupesRange("2030-08-14..2030-08-15"); err != nil || a != "2030-08-14" || b != "2030-08-15" {
		t.Fatalf("got %q %q %v", a, b, err)
	}
	for _, bad := range []string{"2030-08-14", "..2030-08-15", "2030-08-14.."} {
		if _, _, err := parseDupesRange(bad); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
	if _, err := dupesDays(dateRange{"2030-01-01", "2030-12-31"}); err == nil {
		t.Fatal("ranges over the cap must be rejected")
	}
	if ds, err := dupesDays(dateRange{"2030-08-14", "2030-08-15"}); err != nil || len(ds) != 2 {
		t.Fatalf("2-day range: %v %v", ds, err)
	}
}

func fakeServing(t *testing.T, d string, group int, food, measure int64, grams float64, id string) cronometer.Obj {
	t.Helper()
	dd, err := cronometer.ParseDate(d)
	if err != nil {
		t.Fatal(err)
	}
	s := cronometer.NewServing(dd, group, food, measure, grams, nil)
	s.F[9] = id
	return s
}

func TestDiaryDupesCLIAgainstFake(t *testing.T) {
	f := setupFake(t)
	const d = "2030-08-14"
	f.Days[d] = []cronometer.Obj{
		fakeServing(t, d, 1, crontest.BananaID, 41, 118, "FAKEA1"),
		fakeServing(t, d, 1, crontest.BananaID, 41, 118, "FAKEA2"),
		fakeServing(t, d, 2, crontest.OatsID, 11, 80, "FAKEA3"),
	}
	m := runJSON(t, "diary", "dupes", "--date", d)
	if m["findings_count"].(float64) != 1 || m["days_checked"].(float64) != 1 || m["entries_checked"].(float64) != 3 {
		t.Fatalf("summary: %v", m)
	}
	fs := m["findings"].([]any)
	f0 := fs[0].(map[string]any)
	if f0["match"] != "same_food" || f0["name"] != "Banana, Fresh" || f0["count"].(float64) != 2 {
		t.Fatalf("finding: %v", f0)
	}
	if f0["delete_hint"] != "cronometer-pp-cli diary delete FAKEA2 --date 2030-08-14 --yes" {
		t.Fatalf("hint: %v", f0["delete_hint"])
	}
	e0 := f0["entries"].([]any)[0].(map[string]any)
	if e0["group_name"] != "Breakfast" || e0["source"] != nil || e0["kcal"] != nil {
		t.Fatalf("entry view: %v", e0)
	}
	if !strings.Contains(m["source_field"].(string), "not exposed") {
		t.Fatalf("source_field: %v", m["source_field"])
	}
	// clean range: no false positives, text mode says so
	out, code := runCLI(t, "diary", "dupes", "--range", "2030-08-15..2030-08-16")
	if code != 0 || !strings.Contains(out, "No duplicate entries found on 2030-08-15..2030-08-16 (2 days, 0 entries checked)") {
		t.Fatalf("clean range: exit %d %s", code, out)
	}
	// read-only: no writes reached the fake
	if len(f.Writes) != 0 {
		t.Fatalf("dupes wrote: %v", f.Writes)
	}
	// flag conflicts
	wantExit(t, 2, "diary", "dupes", "--range", "2030-08-15..2030-08-16", "--date", d)
}

// v0.4.7: one exercise imported twice under different names (Health Connect
// "Walk" + "Other") is one same_exercise_other_name finding, not same_calories.
func TestFindDupesExerciseOtherName(t *testing.T) {
	es := []dupeEntry{
		{ID: "X1", Kind: "exercise", Name: "Walk", Minutes: 30, Kcal: 210, HasKcal: true},
		{ID: "X2", Kind: "exercise", Name: "Other", Minutes: 30, Kcal: 210.4, HasKcal: true},
		// same kcal, different minutes: not the same activity
		{ID: "X3", Kind: "exercise", Name: "Cycling", Minutes: 20, Kcal: 150, HasKcal: true},
		{ID: "X4", Kind: "exercise", Name: "Run", Minutes: 25, Kcal: 300, HasKcal: true},
		{ID: "X5", Kind: "exercise", Name: "Other", Minutes: 25, Kcal: 299, HasKcal: true}, // kcal differs
	}
	got := findDupes("2030-08-14", es, 25)
	if len(got) != 1 {
		t.Fatalf("want 1 finding, got %+v", got)
	}
	f := got[0]
	if f.Match != "same_exercise_other_name" || f.Count != 2 || f.Name != "Walk | Other" || strings.Join(f.IDs, ",") != "X1,X2" {
		t.Fatalf("finding %+v", f)
	}
	if h := f.deleteHint(); h != "cronometer-pp-cli exercises delete X2 --date 2030-08-14 --yes" {
		t.Fatalf("hint %q", h)
	}
	if v := f.view(); v["delete_hint"] == nil {
		t.Fatal("cross-name exercise set should carry a delete_hint")
	}
}

func TestFindDupesExerciseOtherNameAbsorbsSameName(t *testing.T) {
	// Walk twice + Other once, all 30 min / 210 kcal: one set of 3, no
	// separate same_exercise or same_calories finding.
	es := []dupeEntry{
		{ID: "Y1", Kind: "exercise", Name: "Walk", Minutes: 30, Kcal: 210, HasKcal: true},
		{ID: "Y2", Kind: "exercise", Name: "Walk", Minutes: 30, Kcal: 210, HasKcal: true},
		{ID: "Y3", Kind: "exercise", Name: "Other", Minutes: 30, Kcal: 210, HasKcal: true},
	}
	got := findDupes("2030-08-14", es, 25)
	if len(got) != 1 || got[0].Match != "same_exercise_other_name" || got[0].Count != 3 {
		t.Fatalf("got %+v", got)
	}
	// A different exercise with the same kcal still surfaces as same_calories,
	// with the cross-name set counted as one identity.
	es = append(es, dupeEntry{ID: "Y4", Kind: "exercise", Name: "Rowing", Minutes: 40, Kcal: 210, HasKcal: true})
	got = findDupes("2030-08-14", es, 25)
	if len(got) != 2 || got[1].Match != "same_calories" || got[1].Count != 4 || got[1].Name != "Walk/Other | Rowing" {
		t.Fatalf("got %+v", got)
	}
}

func TestFindDupesExerciseOtherNameNeedsMinutes(t *testing.T) {
	es := []dupeEntry{
		{ID: "Z1", Kind: "exercise", Name: "Walk", Minutes: 0, Kcal: 10, HasKcal: true},
		{ID: "Z2", Kind: "exercise", Name: "Other", Minutes: 0, Kcal: 10, HasKcal: true},
	}
	if got := findDupes("2030-08-14", es, 25); len(got) != 0 {
		t.Fatalf("0-minute entries must not match: %+v", got)
	}
}

func fakeExercise(t *testing.T, d, name string, minutes, kcal float64, id string) cronometer.Obj {
	t.Helper()
	dd, err := cronometer.ParseDate(d)
	if err != nil {
		t.Fatal(err)
	}
	e := cronometer.NewExercise(dd, name, minutes, kcal, 0, 0)
	e.F[5] = id
	return e
}

func TestDiaryDupesCLIExerciseOtherName(t *testing.T) {
	f := setupFake(t)
	const d = "2030-08-14"
	f.Days[d] = []cronometer.Obj{
		fakeExercise(t, d, "Walk", 30, 210, "FAKEX1"),
		fakeExercise(t, d, "Other", 30, 210, "FAKEX2"),
	}
	m := runJSON(t, "diary", "dupes", "--date", d)
	if m["findings_count"].(float64) != 1 {
		t.Fatalf("summary: %v", m)
	}
	f0 := m["findings"].([]any)[0].(map[string]any)
	if f0["match"] != "same_exercise_other_name" || f0["name"] != "Walk | Other" || f0["entry_kind"] != "exercise" {
		t.Fatalf("finding: %v", f0)
	}
	if f0["delete_hint"] != "cronometer-pp-cli exercises delete FAKEX2 --date 2030-08-14 --yes" {
		t.Fatalf("hint: %v", f0["delete_hint"])
	}
	if len(f.Writes) != 0 {
		t.Fatalf("dupes wrote: %v", f.Writes)
	}
}

// v0.4.7: CRONOMETER_READ_ONLY=1 (set by cronometer-pp-mcp --read-only for
// the CLI processes it spawns) refuses writes; reads still work.
func TestReadOnlyEnvRefusesCLIWrites(t *testing.T) {
	f := setupFake(t)
	t.Setenv(cronometer.ReadOnlyEnv, "1")
	out, code := runCLI(t, "diary", "quick-add", "--date", "2030-08-20", "--calories", "100", "--meal", "Breakfast", "--json")
	if code == 0 || !strings.Contains(out, "read-only mode") {
		t.Fatalf("write must fail in read-only mode: exit %d %s", code, out)
	}
	out, code = runCLI(t, "water", "add", "--date", "2030-08-20", "--amount", "250", "--unit", "mL", "--json")
	if code == 0 || !strings.Contains(out, "read-only mode") {
		t.Fatalf("water add must fail in read-only mode: exit %d %s", code, out)
	}
	if len(f.Writes) != 0 {
		t.Fatalf("writes reached the server: %v", f.Writes)
	}
	if _, code := runCLI(t, "diary", "dupes", "--date", "2030-08-20", "--json"); code != 0 {
		t.Fatalf("reads must still work in read-only mode, exit %d", code)
	}
}
