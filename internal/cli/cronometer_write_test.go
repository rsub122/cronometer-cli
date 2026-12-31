package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
	"github.com/rsub122/cronometer-cli/internal/cronometer/crontest"
)

// All data in these tests is fake; the server is crontest's in-memory fake.

func setupFake(t *testing.T) *crontest.Fake {
	t.Helper()
	f := crontest.New(t)
	t.Setenv("CRONOMETER_HOME", t.TempDir())
	path, err := cronoSessionPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := cronometer.SaveSession(path, f.Session()); err != nil {
		t.Fatal(err)
	}
	testBaseURL = f.URL
	t.Cleanup(func() { testBaseURL = "" })
	return f
}

func runCLI(t *testing.T, args ...string) (string, int) {
	t.Helper()
	stdout, stderr, code := runCLIStreams(t, args...)
	return stdout + stderr, code
}

func runCLIStreams(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var flags rootFlags
	root := newRootCmd(&flags)
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(args)
	err := root.Execute()
	code := 0
	if err != nil {
		code = ExitCode(err)
	}
	return out.String(), errb.String(), code
}

func runJSON(t *testing.T, args ...string) map[string]any {
	t.Helper()
	out, errOut, code := runCLIStreams(t, append(args, "--json")...)
	if code != 0 {
		t.Fatalf("%v: exit %d: %s%s", args, code, out, errOut)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("%v: not JSON: %s", args, out)
	}
	return m
}

func ids(t *testing.T, m map[string]any) []string {
	t.Helper()
	l, _ := m["ids"].([]any)
	var out []string
	for _, v := range l {
		out = append(out, v.(string))
	}
	if len(out) == 0 {
		t.Fatalf("no ids in %v", m)
	}
	return out
}

func wantExit(t *testing.T, want int, args ...string) string {
	t.Helper()
	out, code := runCLI(t, args...)
	if code != want {
		t.Fatalf("%v: exit %d, want %d: %s", args, code, want, out)
	}
	return out
}

func TestWriteCommandsAgainstFakeServer(t *testing.T) {
	f := setupFake(t)
	const d1, d2 = "2030-01-01", "2030-01-02"
	writes := func() int { return len(f.Writes) }

	// diary add / dry-run / edit / delete
	wantExit(t, 2, "diary", "add", "--food", "1001", "--amount", "1")
	n := writes()
	out := wantExit(t, 0, "diary", "add", "--date", d1, "--food", "1001", "--amount", "2", "--unit", "cup", "--meal", "Lunch", "--dry-run")
	if !strings.Contains(out, "|updateDiary|") || !strings.Contains(out, "<nonce>") || writes() != n {
		t.Fatalf("dry-run sent or wrong: %s", out)
	}
	m := runJSON(t, "diary", "add", "--date", d1, "--food", "1001", "--amount", "2", "--unit", "cup", "--meal", "Lunch")
	sid := ids(t, m)[0]
	if m["grams"].(float64) != 160 || len(f.Days[d1]) != 1 || cronometer.EntryGroup(f.Days[d1][0]) != 2 {
		t.Fatalf("add: %v %+v", m, f.Days[d1])
	}
	n = writes()
	wantExit(t, 2, "diary", "edit", sid, "--date", d1, "--grams", "50")
	if writes() != n {
		t.Fatal("edit without --yes must not send")
	}
	runJSON(t, "diary", "edit", sid, "--date", d1, "--grams", "50", "--yes")
	if f.Days[d1][0].Float(7) != 50 {
		t.Fatalf("edit not applied: %+v", f.Days[d1][0])
	}
	day := runJSON(t, "diary", "day", "--date", d1)
	if len(day["entries"].([]any)) != 1 || day["complete"] != false {
		t.Fatalf("day: %v", day)
	}
	wantExit(t, 2, "diary", "delete", sid, "--date", d1)
	wantExit(t, 3, "diary", "delete", "AAAAAZ", "--date", d1, "--yes")
	runJSON(t, "diary", "delete", sid, "--date", d1, "--yes")
	if len(f.Days[d1]) != 0 {
		t.Fatal("delete not applied")
	}

	// water
	m = runJSON(t, "water", "add", "--date", d1, "--amount", "500", "--unit", "mL")
	wid := ids(t, m)[0]
	if w := runJSON(t, "water", "show", "--date", d1); w["total_ml"].(float64) != 500 {
		t.Fatalf("water show: %v", w)
	}
	wantExit(t, 2, "water", "remove", wid, "--date", d1)
	runJSON(t, "water", "remove", wid, "--date", d1, "--yes")

	// biometrics (add returns void upstream; ids come from the day diff)
	m = runJSON(t, "biometrics", "add", "--date", d1, "--metric", "weight", "--value", "180", "--unit", "lbs")
	bid := ids(t, m)[0]
	b := f.Days[d1][0]
	if b.Float(0) != 180 || b.Int(5) != 1 || b.Int(13) != 2 {
		t.Fatalf("biometric: %+v", b)
	}
	wantExit(t, 2, "biometrics", "edit", bid, "--date", d1, "--value", "179")
	runJSON(t, "biometrics", "edit", bid, "--date", d1, "--value", "179", "--yes")
	if f.Days[d1][0].Float(0) != 179 {
		t.Fatal("biometric edit")
	}
	wantExit(t, 2, "diary", "delete", bid, "--date", d1, "--yes") // wrong kind
	runJSON(t, "biometrics", "delete", bid, "--date", d1, "--yes")

	// exercises
	m = runJSON(t, "exercises", "add", "--date", d1, "--minutes", "30", "--calories", "250", "--name", "Fake walk")
	eid := ids(t, m)[0]
	if e := f.Days[d1][0]; e.Float(3) != -250 || e.Float(8) != 30 {
		t.Fatalf("exercise: %+v", e)
	}
	runJSON(t, "exercises", "edit", eid, "--date", d1, "--minutes", "45", "--yes")
	if f.Days[d1][0].Float(8) != 45 {
		t.Fatal("exercise edit")
	}
	runJSON(t, "exercises", "delete", eid, "--date", d1, "--yes")

	// notes (text with GWT separators survives)
	text := `fake | note \ test`
	m = runJSON(t, "notes", "add", "--date", d1, "--text", text)
	nid := ids(t, m)[0]
	if cronometer.NoteText(f.Days[d1][0]) != text || f.Days[d1][0].Str(2) != "{}" {
		t.Fatalf("note fields: %+v", f.Days[d1][0])
	}
	runJSON(t, "notes", "edit", nid, "--date", d1, "--text", "edited", "--yes")
	if cronometer.NoteText(f.Days[d1][0]) != "edited" {
		t.Fatal("note edit")
	}
	runJSON(t, "notes", "delete", nid, "--date", d1, "--yes")
	if len(f.Days[d1]) != 0 {
		t.Fatalf("day not empty: %+v", f.Days[d1])
	}

	// copy day / copy meal
	runJSON(t, "diary", "add", "--date", d1, "--food", "1001", "--grams", "40", "--meal", "Breakfast")
	m = runJSON(t, "diary", "copy-day", "--from", d1, "--to", d2)
	if len(ids(t, m)) != 1 || len(f.Days[d2]) != 1 {
		t.Fatalf("copy-day: %v", m)
	}
	n = writes()
	wantExit(t, 2, "diary", "copy-day", "--from", d1, "--to", d2)
	wantExit(t, 2, "diary", "copy-meal", "--from", d1, "--meal", "Breakfast", "--to", d2)
	if writes() != n {
		t.Fatal("copy onto non-empty day without --yes must not send")
	}
	m = runJSON(t, "diary", "copy-meal", "--from", d1, "--meal", "Breakfast", "--to", d2, "--to-meal", "Dinner", "--yes")
	if len(ids(t, m)) != 1 || len(f.Days[d2]) != 2 || cronometer.EntryGroup(f.Days[d2][1]) != 3 {
		t.Fatalf("copy-meal: %v %+v", m, f.Days[d2])
	}
	wantExit(t, 3, "diary", "copy-meal", "--from", d1, "--meal", "Snacks", "--to", d2, "--yes")

	// complete / incomplete / clear
	if m = runJSON(t, "diary", "complete", "--date", d1); m["complete"] != true {
		t.Fatalf("complete: %v", m)
	}
	if m = runJSON(t, "diary", "incomplete", "--date", d1); m["complete"] != false {
		t.Fatalf("incomplete: %v", m)
	}
	wantExit(t, 2, "diary", "clear", "--date", d2)
	runJSON(t, "diary", "clear", "--date", d2, "--yes")
	runJSON(t, "diary", "clear", "--date", d1, "--yes")
	if len(f.Days[d1])+len(f.Days[d2]) != 0 {
		t.Fatal("clear")
	}

	// fasts, repeat items, custom foods
	wantExit(t, 2, "fasts", "delete", "77")
	runJSON(t, "fasts", "delete", "77", "--yes")
	if f.Fasts[77] {
		t.Fatal("fast delete")
	}
	wantExit(t, 2, "repeat-items", "add", "--food", "1001", "--unit", "cup", "--days", "mon,wed")
	wantExit(t, 2, "repeat-items", "add", "--food", "1001", "--days", "funday", "--meal", "Breakfast", "--yes")
	runJSON(t, "repeat-items", "add", "--food", "1001", "--unit", "cup", "--days", "mon,wed", "--meal", "Breakfast", "--yes")
	if len(f.Repeats) != 1 {
		t.Fatal("repeat add")
	}
	runJSON(t, "repeat-items", "delete", "42", "--yes")
	out, _ = runCLI(t, "foods", "mine", "--json")
	if !strings.Contains(out, "Fake Bar") {
		t.Fatalf("foods mine: %s", out)
	}
	wantExit(t, 3, "foods", "retire", "9999", "--yes")
	wantExit(t, 2, "foods", "retire", "3003")
	if m := runJSON(t, "foods", "retire", "3003", "--yes"); m["verified_gone"] != true || m["action"] != "food.retire" {
		t.Fatalf("foods retire: %v", m)
	}
	if len(f.MyFoods) != 0 || len(f.Retired) != 1 || f.Retired[0] != 3003 {
		t.Fatalf("food retire: %v %v", f.MyFoods, f.Retired)
	}
	// 'foods delete' is an alias that retires; the ids are gone now.
	wantExit(t, 3, "foods", "delete", "3003", "--yes")

	// targets
	wantExit(t, 2, "targets", "set-ratio", "--protein", "30", "--carbs", "40", "--fat", "30")
	wantExit(t, 2, "targets", "set-ratio", "--protein", "30", "--carbs", "40", "--fat", "31", "--yes")
	runJSON(t, "targets", "set-ratio", "--protein", "30", "--carbs", "40", "--fat", "30", "--yes")
	if f.Prefs["macroProtein"] != "30" || f.Prefs["macroCarbs"] != "40" || f.Prefs["macroLipids"] != "30" {
		t.Fatalf("prefs: %v", f.Prefs)
	}
	f.Prefs["targets.fixed.protein"], f.Prefs["targets.fixed.protein.max"] = "150", "170"
	wantExit(t, 2, "targets", "set-fixed", "--protein", "151")
	runJSON(t, "targets", "set-fixed", "--protein", "151", "--yes")
	if f.Prefs["targets.fixed.protein"] != "151" || f.Prefs["targets.fixed.protein.max"] != "151" {
		t.Fatalf("set-fixed: %v", f.Prefs)
	}
	runJSON(t, "targets", "set-fixed", "--protein", "150", "--protein-max", "170", "--yes")
	if f.Prefs["targets.fixed.protein"] != "150" || f.Prefs["targets.fixed.protein.max"] != "170" {
		t.Fatalf("restore: %v", f.Prefs)
	}
	before := append([]any(nil), f.Template.F...)
	wantExit(t, 2, "targets", "set-template", "0", "--protein", "155")
	runJSON(t, "targets", "set-template", "0", "--protein", "155", "--yes")
	for i := range before {
		if i == 12 {
			continue
		}
		if !jsonEqual(before[i], f.Template.F[i]) {
			t.Fatalf("template field %d changed: %v -> %v", i, before[i], f.Template.F[i])
		}
	}
	if p, _ := f.Template.ObjAt(12); p.Float(0) != 155 {
		t.Fatalf("protein not set: %+v", f.Template.F[12])
	}
	td := runJSON(t, "targets", "day", "--date", d1)
	if td["template"].(map[string]any)["protein_g"].(float64) != 155 {
		t.Fatalf("targets day: %v", td)
	}

	if len(f.Errors) != 0 {
		t.Fatalf("fake server rejected requests: %v", f.Errors)
	}
	// The session nonce rotated on every authenticate (targets set-ratio);
	// the saved session must still work.
	runJSON(t, "diary", "day", "--date", d1)
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func TestWeekdaysAndMeals(t *testing.T) {
	wd, err := parseWeekdays("Fri,mon,monday")
	if err != nil || len(wd) != 2 || wd[0] != 1 || wd[1] != 5 {
		t.Fatalf("%v %v", wd, err)
	}
	if g, err := mealGroup(nil, nil, nil, "snacks", mealOpts{}); err != nil || g != 4 {
		t.Fatalf("%d %v", g, err)
	}
	if _, err := mealGroup(nil, nil, nil, "brunch", mealOpts{}); err == nil {
		t.Fatal("unknown meal must error")
	}
}

func TestDiaryQuickAdd(t *testing.T) {
	f := setupFake(t)
	const d = "2030-07-19"

	wantExit(t, 2, "diary", "quick-add", "--date", d) // no macros
	wantExit(t, 2, "diary", "quick-add", "--date", d, "--protein", "0")
	wantExit(t, 2, "diary", "quick-add", "--protein", "10") // no date

	n := len(f.Writes)
	out := wantExit(t, 0, "diary", "quick-add", "--date", d, "--protein", "10", "--meal", "Breakfast", "--dry-run", "--json")
	if !strings.Contains(out, "diary.quick-add") || !strings.Contains(out, "updateDiary") || !strings.Contains(out, "dry_run") || !strings.Contains(out, "nonce") || len(f.Writes) != n {
		t.Fatalf("dry-run: %s writes=%d", out, len(f.Writes)-n)
	}

	m := runJSON(t, "diary", "quick-add", "--date", d, "--protein", "20", "--carbs", "5", "--fat", "3", "--calories", "150", "--meal", "Snacks")
	if m["action"] != "diary.quick-add" || m["date"] != d {
		t.Fatalf("action/date: %v", m)
	}
	gotIDs := ids(t, m)
	if len(gotIDs) != 4 {
		t.Fatalf("want 4 ids, got %v", gotIDs)
	}
	entries, _ := m["entries"].([]any)
	if len(entries) != 4 {
		t.Fatalf("entries: %v", m["entries"])
	}
	byMacro := map[string]map[string]any{}
	for _, e := range entries {
		em := e.(map[string]any)
		byMacro[em["macro"].(string)] = em
	}
	for _, want := range []struct {
		macro  string
		foodID float64
		grams  float64
	}{
		{"protein", 8272035, 20},
		{"carbs", 8272039, 5},
		{"fat", 8272040, 3},
		{"calories", 8272053, 150},
	} {
		em, ok := byMacro[want.macro]
		if !ok || em["food_id"].(float64) != want.foodID || em["amount"].(float64) != want.grams {
			t.Fatalf("%s: %v", want.macro, em)
		}
		// macros report grams; the calorie item reports kcal, never the
		// scaled wire weight (v0.4.2 printed "grams": 15000 for 150 kcal).
		if want.macro == "calories" {
			if _, has := em["grams"]; has || em["kcal"].(float64) != 150 || em["unit"] != "kcal" || em["wire_grams"].(float64) != 15000 {
				t.Fatalf("calories entry: %v", em)
			}
		} else if em["grams"].(float64) != want.grams {
			t.Fatalf("%s grams: %v", want.macro, em)
		}
	}
	if len(f.Days[d]) != 4 {
		t.Fatalf("day entries: %d", len(f.Days[d]))
	}
	for _, e := range f.Days[d] {
		if cronometer.EntryGroup(e) != 4 {
			t.Fatalf("want Snacks group 4, got %d", cronometer.EntryGroup(e))
		}
	}

	// --carbohydrate alias
	t.Setenv(envDefaultMeal, "dinner") // configured default instead of --meal
	m2 := runJSON(t, "diary", "quick-add", "--date", "2030-07-20", "--carbohydrate", "7")
	if len(ids(t, m2)) != 1 {
		t.Fatalf("carbohydrate alias: %v", m2)
	}
	em := m2["entries"].([]any)[0].(map[string]any)
	if em["macro"] != "carbs" || em["grams"].(float64) != 7 {
		t.Fatalf("alias entry: %v", em)
	}

	runJSON(t, "diary", "clear", "--date", d, "--yes")
	runJSON(t, "diary", "clear", "--date", "2030-07-20", "--yes")
	if len(f.Errors) != 0 {
		t.Fatalf("fake errors: %v", f.Errors)
	}
}

// Regression (v0.4.3 verification, 2026-10-22): water add read
// the Water food id from a stale Food field, sent food id 0, Cronometer
// logged nothing, and the CLI still exited 0 with "ids": [].
func TestWaterAddUsesLiveFoodIDLayout(t *testing.T) {
	f := setupFake(t)
	const d = "2030-01-05"
	m := runJSON(t, "water", "add", "--date", d, "--amount", "500", "--unit", "mL")
	if m["food_id"].(float64) != crontest.WaterID {
		t.Fatalf("food_id: %v", m)
	}
	ids(t, m)
	if len(f.Days[d]) != 1 || f.Days[d][0].Int(8) != crontest.WaterID || f.Days[d][0].Float(7) != 500 {
		t.Fatalf("stored: %+v", f.Days[d])
	}
	w := runJSON(t, "water", "show", "--date", d)
	if w["water_food_id"].(float64) != crontest.WaterID || w["total_ml"].(float64) != 500 {
		t.Fatalf("water show: %v", w)
	}
}

func TestWaterAddFailsWhenFoodIDUndecodable(t *testing.T) {
	f := setupFake(t)
	// A Water food whose id cannot be decoded (no field-6 id, no measure
	// back-reference): must fail before sending anything.
	bad := crontest.Food(0, "Water", 22, crontest.Measure(0, 22, "mL", 1, 1))
	f.Water = &bad
	n := len(f.Writes)
	out := wantExit(t, 5, "water", "add", "--date", "2030-01-06", "--amount", "500", "--unit", "mL")
	if !strings.Contains(out, "Water food id") {
		t.Fatalf("want a clear error, got: %s", out)
	}
	if len(f.Writes) != n {
		t.Fatalf("water add sent a write with an undecodable food id: %v", f.Writes[n:])
	}
	wantExit(t, 5, "water", "show", "--date", "2030-01-06")
}

func TestAddsFailWhenNothingIsLogged(t *testing.T) {
	f := setupFake(t)
	f.IgnoreAdds = true
	const d = "2030-01-07"
	cases := [][]string{
		{"water", "add", "--date", d, "--amount", "500", "--unit", "mL"},
		{"diary", "add", "--date", d, "--food", "1001", "--amount", "1", "--meal", "Lunch"},
		{"diary", "quick-add", "--date", d, "--protein", "10", "--meal", "Lunch"},
		{"biometrics", "add", "--date", d, "--metric", "weight", "--value", "180", "--unit", "lbs"},
		{"exercises", "add", "--date", d, "--minutes", "30", "--calories", "250", "--name", "Fake walk"},
	}
	for _, c := range cases {
		out := wantExit(t, 5, c...)
		if !strings.Contains(out, "no new entry appeared") {
			t.Fatalf("%v: want a no-entry error, got: %s", c, out)
		}
	}
	if len(f.Days[d]) != 0 {
		t.Fatalf("fake stored entries: %+v", f.Days[d])
	}
}

func TestFoodsMeasuresIDHelp(t *testing.T) {
	setupFake(t)
	// A food id works.
	out := wantExit(t, 0, "foods", "measures", "1001", "--json")
	if !strings.Contains(out, `"measure_id"`) {
		t.Fatalf("measures: %s", out)
	}
	// A measure id (what v0.4.3 'foods search' showed as food_id) gets a
	// not-found error that names the id to pass.
	out = wantExit(t, 3, "foods", "measures", "11")
	if !strings.Contains(out, "food_source_id") || !strings.Contains(out, "default_measure_id") {
		t.Fatalf("want guidance on which id to pass, got: %s", out)
	}
}

// v0.4.5: diary add without --unit logged 1 g of NCCDB banana 450856 because
// its Food default measure is "g"; it must use the food-search default
// serving (1 medium = 118 g) instead, matching the --unit help.
func TestDiaryAddDefaultUnitIsDefaultServing(t *testing.T) {
	f := setupFake(t)
	const d = "2030-01-08"
	m := runJSON(t, "diary", "add", "--date", d, "--food", "4004", "--meal", "Breakfast")
	if m["measure_id"].(float64) != 41 || m["grams"].(float64) != 118 || m["unit_source"] != "search_default" {
		t.Fatalf("want 1 medium (118 g) from search, got %v", m)
	}
	if len(f.Searches) == 0 || f.Searches[0] != "BANANA, FRESH" {
		t.Fatalf("searched %v, want the English Translation name first", f.Searches)
	}
	if got := f.Days[d]; len(got) != 1 || got[0].Int(10) != 41 || got[0].Float(7) != 118 {
		t.Fatalf("stored: %+v", got)
	}
	m = runJSON(t, "diary", "add", "--date", d, "--food", "4004", "--amount", "2", "--meal", "Breakfast")
	if m["grams"].(float64) != 236 {
		t.Fatalf("--amount 2 without --unit: %v", m)
	}
	// An explicit unit still wins and does not search.
	n := len(f.Searches)
	m = runJSON(t, "diary", "add", "--date", d, "--food", "4004", "--unit", "g", "--amount", "5", "--meal", "Breakfast")
	if m["grams"].(float64) != 5 || m["unit_source"] != "flag" || len(f.Searches) != n {
		t.Fatalf("explicit --unit g: %v (searches %v)", m, f.Searches[n:])
	}
	// The search default wins over a non-g Food default (account state).
	f.BananaDefault = 40
	m = runJSON(t, "diary", "add", "--date", d, "--food", "4004", "--meal", "Breakfast")
	if m["measure_id"].(float64) != 41 || m["unit_source"] != "search_default" {
		t.Fatalf("search default should beat Food default 'cup, mashed': %v", m)
	}
	// No search hit for the food's name: the non-g Food default is used
	// (the REST food always carries a name, so a search is tried first).
	m = runJSON(t, "diary", "add", "--date", d, "--food", "1001", "--meal", "Breakfast")
	if m["measure"] != "cup" || m["grams"].(float64) != 80 || m["unit_source"] != "food_default" {
		t.Fatalf("oats default: %v", m)
	}
	// No serving besides g anywhere: log grams but warn on stderr.
	out, errOut, code := runCLIStreams(t, "diary", "add", "--date", d, "--food", "5005", "--meal", "Breakfast", "--json")
	if code != 0 || !strings.Contains(errOut, "no default serving other than g") || !strings.Contains(out, `"food_default_g"`) {
		t.Fatalf("grams-only fallback: exit %d out=%s err=%s", code, out, errOut)
	}
}

func TestDiaryAddUnitHelpMatchesBehavior(t *testing.T) {
	setupFake(t)
	out := wantExit(t, 0, "diary", "add", "--help")
	for _, want := range []string{"1 medium banana = 118 g", "search_default"} {
		if !strings.Contains(out, want) {
			t.Fatalf("help missing %q:\n%s", want, out)
		}
	}
}
