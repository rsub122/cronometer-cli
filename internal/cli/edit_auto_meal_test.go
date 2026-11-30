package cli

import (
	"strings"
	"testing"

	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"
)

// All data here is fake (2030 dates on the local fake server).

func TestEditAutoMealTime(t *testing.T) {
	t.Setenv(envDefaultMeal, "")
	timed := cronometer.Obj{F: make([]any, 12)}
	timed.F[5] = cronometer.TimeValue(19, 10)
	untimed := cronometer.Obj{F: make([]any, 12)}

	cases := []struct {
		meal, at  string
		e         cronometer.Obj
		wantAt    string
		wantSrc   string
		wantUsage bool
	}{
		{"Lunch", "", untimed, "", "", false}, // not auto: unchanged
		{"auto", "08:30", untimed, "08:30", "--time", false},
		{" AUTO ", "", timed, "19:10", "entry", false},
		{"auto", "", untimed, "", "", true}, // no time anywhere: refuse
	}
	for _, c := range cases {
		at, src, err := editAutoMealTime(c.meal, c.at, c.e)
		if c.wantUsage {
			if err == nil || ExitCode(err) != 2 || !strings.Contains(err.Error(), "--time") {
				t.Fatalf("%q: want exit 2 asking for --time, got %v", c.meal, err)
			}
			continue
		}
		if err != nil || at != c.wantAt || src != c.wantSrc {
			t.Fatalf("%q %q: got %q %q %v, want %q %q", c.meal, c.at, at, src, err, c.wantAt, c.wantSrc)
		}
	}
	t.Setenv(envDefaultMeal, "auto")
	if _, _, err := editAutoMealTime("", "", untimed); err == nil || ExitCode(err) != 2 {
		t.Fatalf("CRONOMETER_DEFAULT_MEAL=auto with no time: want exit 2, got %v", err)
	}
}

func TestDiaryEditMealAutoUsesEntryTime(t *testing.T) {
	f := setupFake(t)
	t.Setenv(envDefaultMeal, "")
	const d = "2030-02-13"
	// default layout: 0 Uncategorized, 1 Breakfast, 2 Lunch, 3 Dinner, 4 Snacks
	timed := ids(t, runJSON(t, "diary", "add", "--date", d, "--food", "1001", "--grams", "40", "--meal", "Breakfast", "--time", "19:10"))[0]
	untimed := ids(t, runJSON(t, "diary", "add", "--date", d, "--food", "1001", "--grams", "41", "--meal", "Lunch"))[0]
	find := func(id string) cronometer.Obj {
		for _, e := range f.Days[d] {
			if cronometer.EntryID(e) == id {
				return e
			}
		}
		t.Fatalf("entry %s not found", id)
		return cronometer.Obj{}
	}
	if g := cronometer.EntryGroup(find(timed)); g != 1 {
		t.Fatalf("setup: timed entry in group %d", g)
	}

	// no --time: the entry's own 19:10 picks Dinner (3), not the clock
	m := runJSON(t, "diary", "edit", timed, "--date", d, "--meal", "auto", "--yes")
	if m["meal_auto_time_from"] != "entry" || cronometer.EntryGroup(find(timed)) != 3 {
		t.Fatalf("auto from entry time: %v group %d", m, cronometer.EntryGroup(find(timed)))
	}
	if tm, ok := find(timed).ObjAt(5); !ok || tm.Int(0) != 19 || tm.Int(1) != 10 {
		t.Fatalf("entry time changed: %+v", find(timed))
	}

	// no logged time and no --time: refused, nothing sent
	writes := len(f.Writes)
	out := wantExit(t, 2, "diary", "edit", untimed, "--date", d, "--meal", "auto", "--yes")
	if !strings.Contains(out, "no logged time") || len(f.Writes) != writes || cronometer.EntryGroup(find(untimed)) != 2 {
		t.Fatalf("refusal: %s (writes %d -> %d)", out, writes, len(f.Writes))
	}

	// --time wins and is also written to the entry
	m = runJSON(t, "diary", "edit", untimed, "--date", d, "--meal", "auto", "--time", "08:00", "--yes")
	if m["meal_auto_time_from"] != "--time" || cronometer.EntryGroup(find(untimed)) != 1 {
		t.Fatalf("auto from --time: %v group %d", m, cronometer.EntryGroup(find(untimed)))
	}
	runJSON(t, "diary", "clear", "--date", d, "--yes")
}
