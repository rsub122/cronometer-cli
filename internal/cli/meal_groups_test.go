package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"
	"github.com/rsub122/cronometer-pp-cli/internal/cronometer/crontest"
)

// All data here is fake.

// breakfastFirst is the layout reported in rwestergren/cronometer-api-mcp
// #90: DG01 = Breakfast ... DG05 = Uncategorized (Breakfast at wire 0).
func breakfastFirst() mealLayout {
	var gs []cronometer.DiaryGroup
	for i, n := range []string{"Breakfast", "Lunch", "Dinner", "Snacks", "Uncategorized"} {
		gs = append(gs, cronometer.DiaryGroup{WireIndex: i, Name: n, Enabled: true, Source: "settings"})
	}
	gs = append(gs, cronometer.DiaryGroup{WireIndex: 5, Name: "Pre Workout", Enabled: false, Source: "settings"})
	return mealLayout{groups: gs, fromSettings: true}
}

func wantMeal(t *testing.T, l mealLayout, meal string, o mealOpts, want int) {
	t.Helper()
	g, err := resolveMeal(l, meal, o)
	if err != nil || g != want {
		t.Fatalf("meal %q %+v: got %d %v, want %d", meal, o, g, err, want)
	}
}

func wantMealErr(t *testing.T, l mealLayout, meal string, o mealOpts, code int, msg string) {
	t.Helper()
	_, err := resolveMeal(l, meal, o)
	if err == nil || ExitCode(err) != code || !strings.Contains(err.Error(), msg) {
		t.Fatalf("meal %q: want exit %d containing %q, got %v (exit %d)", meal, code, msg, err, ExitCode(err))
	}
}

func TestResolveMealDefaultLayout(t *testing.T) {
	t.Setenv(envDefaultMeal, "")
	l := mealLayout{groups: cronometer.DefaultDiaryGroups()}
	wantMeal(t, l, "Breakfast", mealOpts{}, 1)
	wantMeal(t, l, "  sNaCkS ", mealOpts{}, 4)
	wantMeal(t, l, "uncategorized", mealOpts{}, 0)
	wantMeal(t, l, "none", mealOpts{}, 0)
	wantMeal(t, l, "0", mealOpts{}, 0)
	wantMeal(t, l, "3", mealOpts{}, 3)
	wantMealErr(t, l, "5", mealOpts{}, 2, "not one of your diary groups")
	wantMealErr(t, l, "9", mealOpts{}, 2, "0-7")
	wantMealErr(t, l, "brunch", mealOpts{}, 2, "Uncategorized=0, Breakfast=1")
	// no bare default any more
	wantMealErr(t, l, "", mealOpts{}, 2, "--meal is required")
	t.Setenv(envDefaultMeal, "Lunch")
	wantMeal(t, l, "", mealOpts{}, 2)
	t.Setenv(envDefaultMeal, "")
	// auto from --time
	wantMeal(t, l, "auto", mealOpts{at: "07:30"}, 1)
	wantMeal(t, l, "AUTO", mealOpts{at: "12:00"}, 2)
	wantMeal(t, l, "auto", mealOpts{at: "18:45"}, 3)
	wantMeal(t, l, "auto", mealOpts{at: "23:10"}, 4)
	wantMeal(t, l, "auto", mealOpts{at: "02:00"}, 4)
	wantMealErr(t, l, "auto", mealOpts{at: "7pm"}, 2, "HH:MM")
	// exercise / notes: device group, else Uncategorized
	wantMeal(t, l, "", mealOpts{deviceDefault: true}, 0)
	four := 4
	l.device = &four
	wantMeal(t, l, "", mealOpts{deviceDefault: true}, 4)
}

func TestResolveMealBreakfastFirstLayout(t *testing.T) {
	t.Setenv(envDefaultMeal, "")
	l := breakfastFirst()
	// the v0.4.11 bug: Breakfast resolved fine by name, but an empty --meal
	// sent 1 (Lunch here) and "uncategorized" sent 0 (Breakfast here).
	wantMeal(t, l, "breakfast", mealOpts{}, 0)
	wantMeal(t, l, "Lunch ", mealOpts{}, 1)
	wantMeal(t, l, "Uncategorized", mealOpts{}, 4)
	wantMeal(t, l, "none", mealOpts{}, 4)
	wantMealErr(t, l, "pre   workout", mealOpts{}, 5, "disabled")
	wantMealErr(t, l, "5", mealOpts{}, 5, "disabled")
	wantMeal(t, l, "6", mealOpts{}, 6) // explicit slot not in the prefs: allowed
	wantMealErr(t, l, "", mealOpts{}, 2, "Breakfast=0, Lunch=1")
	wantMeal(t, l, "auto", mealOpts{at: "08:00"}, 0)
	wantMeal(t, l, "auto", mealOpts{at: "13:00"}, 1)
	wantMeal(t, l, "auto", mealOpts{at: "19:00"}, 2)
	wantMeal(t, l, "auto", mealOpts{at: "22:00"}, 3)
	// exercise / notes default: Uncategorized by name (4), not 0
	wantMeal(t, l, "", mealOpts{deviceDefault: true}, 4)
	three := 3
	l.device = &three
	wantMeal(t, l, "", mealOpts{deviceDefault: true}, 3)

	// duplicate names are ambiguous
	dup := breakfastFirst()
	dup.groups[3].Name = "breakfast"
	wantMealErr(t, dup, "Breakfast", mealOpts{}, 2, "matches 2 diary groups")
	// auto needs the standard names; a custom layout refuses rather than guess
	custom := mealLayout{fromSettings: true, groups: []cronometer.DiaryGroup{{WireIndex: 0, Name: "Morning", Enabled: true}, {WireIndex: 1, Name: "Evening", Enabled: true}}}
	wantMealErr(t, custom, "auto", mealOpts{at: "08:00"}, 2, "auto picked Breakfast")
	wantMealErr(t, custom, "", mealOpts{deviceDefault: true}, 2, "no Uncategorized group")
}

func TestAutoMealName(t *testing.T) {
	cases := map[string]string{"04:00": "Breakfast", "10:59": "Breakfast", "11:00": "Lunch", "15:59": "Lunch", "16:00": "Dinner", "20:59": "Dinner", "21:00": "Snacks", "03:59": "Snacks"}
	for in, want := range cases {
		tm, _ := time.Parse("15:04", in)
		if got := autoMealName(tm); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func setBreakfastFirstPrefs(f *crontest.Fake) {
	for i, n := range []string{"Breakfast", "Lunch", "Dinner", "Snacks", "Uncategorized"} {
		k := "DG0" + string(rune('1'+i))
		f.Prefs[k] = n
		f.Prefs[k+"ON"] = "true"
	}
	f.Prefs["DG06"] = "Pre Workout"
	f.Prefs["DG06ON"] = "false"
	f.Prefs["DIDEVIMP"] = "4"
}

// End to end against the fake: a write reads the account's groups once
// (the session saved before v0.4.12 has none), files Breakfast at wire 0 on
// a DG01=Breakfast account, and refuses disabled groups and a missing --meal
// without sending anything.
func TestMealGroupsBreakfastFirstAccount(t *testing.T) {
	f := setupFake(t)
	t.Setenv(envDefaultMeal, "")
	setBreakfastFirstPrefs(f)
	const d = "2030-02-11"

	out := wantExit(t, 2, "diary", "add", "--date", d, "--food", "1001", "--grams", "40")
	if !strings.Contains(out, "--meal is required") || !strings.Contains(out, "Breakfast=0") {
		t.Fatalf("missing --meal: %s", out)
	}
	if len(f.Writes) != 0 {
		t.Fatalf("wrote without --meal: %v", f.Writes)
	}
	auths := countCalls(f, "authenticate")
	if auths != 1 {
		t.Fatalf("want one settings read, got %d authenticate calls", auths)
	}

	runJSON(t, "diary", "add", "--date", d, "--food", "1001", "--grams", "40", "--meal", "breakfast")
	runJSON(t, "diary", "add", "--date", d, "--food", "1001", "--grams", "40", "--meal", "uncategorized")
	runJSON(t, "diary", "add", "--date", d, "--food", "1001", "--grams", "40", "--meal", "auto", "--time", "13:15")
	runJSON(t, "notes", "add", "--date", d, "--text", "fake note")
	if n := countCalls(f, "authenticate"); n != auths {
		t.Fatalf("saved layout not reused: %d authenticate calls", n)
	}
	got := map[string][]int64{}
	for _, e := range f.Days[d] {
		got[cronometer.KindOf(e)] = append(got[cronometer.KindOf(e)], cronometer.EntryGroup(e))
	}
	if len(got["serving"]) != 3 || got["serving"][0] != 0 || got["serving"][1] != 4 || got["serving"][2] != 1 {
		t.Fatalf("servings groups: %v", got)
	}
	if len(got["note"]) != 1 || got["note"][0] != 4 { // DIDEVIMP = 4
		t.Fatalf("note group: %v", got)
	}

	writes := len(f.Writes)
	out = wantExit(t, 5, "diary", "add", "--date", d, "--food", "1001", "--grams", "40", "--meal", "Pre Workout")
	if !strings.Contains(out, "disabled") || len(f.Writes) != writes {
		t.Fatalf("disabled group: %s (writes %v)", out, f.Writes)
	}

	gs := runCLIGroups(t)
	if len(gs) != 6 || gs[0]["name"] != "Breakfast" || gs[0]["wire_index"].(float64) != 0 || gs[4]["device_data"] != true || gs[5]["enabled"] != false {
		t.Fatalf("diary-groups: %v", gs)
	}
	runJSON(t, "diary", "clear", "--date", d, "--yes")
}

// Accounts without DGnn prefs keep the default layout (verified live).
func TestMealGroupsDefaultAccount(t *testing.T) {
	f := setupFake(t)
	t.Setenv(envDefaultMeal, "")
	const d = "2030-02-12"
	runJSON(t, "diary", "add", "--date", d, "--food", "1001", "--grams", "40", "--meal", "Breakfast")
	runJSON(t, "exercises", "add", "--date", d, "--minutes", "30", "--calories", "250", "--name", "Fake walk")
	var groups []int64
	for _, e := range f.Days[d] {
		groups = append(groups, cronometer.EntryGroup(e))
	}
	if len(groups) != 2 || groups[0] != 1 || groups[1] != 0 {
		t.Fatalf("groups: %v", groups)
	}
	gs := runCLIGroups(t)
	if len(gs) != 5 || gs[0]["name"] != "Uncategorized" || gs[0]["source"] != "default" {
		t.Fatalf("diary-groups: %v", gs)
	}
	runJSON(t, "diary", "clear", "--date", d, "--yes")
}

// A dry run never reads the settings; it prints what it would send.
func TestMealGroupsDryRunNoNetwork(t *testing.T) {
	f := setupFake(t)
	wantExit(t, 0, "diary", "quick-add", "--date", "2030-02-13", "--protein", "10", "--meal", "Lunch", "--dry-run", "--json")
	if n := countCalls(f, "authenticate"); n != 0 {
		t.Fatalf("dry run read settings: %v", f.Calls)
	}
}

// DGnn keys that are present but unreadable refuse the write (exit 5).
func TestMealGroupsUnreadableRefuses(t *testing.T) {
	f := setupFake(t)
	path, _ := cronoSessionPath()
	sess := f.Session()
	sess.SetDiaryGroupLayout(cronometer.DiaryGroupLayout{Unreadable: []string{"DG01"}}, time.Now())
	if err := cronometer.SaveSession(path, sess); err != nil {
		t.Fatal(err)
	}
	out := wantExit(t, 5, "diary", "add", "--date", "2030-02-14", "--food", "1001", "--grams", "40", "--meal", "Breakfast")
	if !strings.Contains(out, "DG01") || !strings.Contains(out, "refusing") || len(f.Writes) != 0 {
		t.Fatalf("unreadable: %s %v", out, f.Writes)
	}
}

func runCLIGroups(t *testing.T) []map[string]any {
	t.Helper()
	out, errOut, code := runCLIStreams(t, "diary-groups", "--json")
	if code != 0 {
		t.Fatalf("diary-groups exit %d: %s", code, errOut)
	}
	var gs []map[string]any
	if err := json.Unmarshal([]byte(out), &gs); err != nil {
		t.Fatalf("diary-groups not JSON: %s", out)
	}
	return gs
}

// v0.4.12: an outage is exit 5 "unavailable", never exit 4 "session expired".
func TestUnavailableIsNotASessionError(t *testing.T) {
	err := mapCronoErr(&cronometer.UnavailableError{Status: 503})
	if ExitCode(err) != 5 || !strings.Contains(err.Error(), "Cronometer unavailable (HTTP 503)") || !strings.Contains(err.Error(), "no re-login needed") || strings.Contains(err.Error(), "auth login") {
		t.Fatalf("got exit %d: %v", ExitCode(err), err)
	}
}
