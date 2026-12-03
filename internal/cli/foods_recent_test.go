package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
	"github.com/rsub122/cronometer-cli/internal/cronometer/crontest"
)

// All data here is fake (crontest foods, fake days relative to today).

func TestAggregateRecentFoodsUsualServingAndSort(t *testing.T) {
	groups := cronometer.DefaultDiaryGroups()
	ms := []cronometer.Measure{{ID: 41, Name: "medium", Amount: 1, Grams: 118, GramsPerOne: 118}, {ID: 45, Name: "g", Amount: 1, Grams: 1, GramsPerOne: 1}}
	foods := map[int64]recentFood{
		1: {Name: "Banana, Fresh", Measures: ms, Known: true},
		2: {Name: "Fake Oats", Measures: []cronometer.Measure{{ID: 11, Name: "cup", Amount: 1, Grams: 80, GramsPerOne: 80}}, Known: true},
		// 3: getFood could not read it
	}
	uses := []recentUse{
		{Date: "2030-01-01", Seq: 1, FoodID: 1, MeasureID: 41, Grams: 118, Group: 1},
		{Date: "2030-01-02", Seq: 2, FoodID: 1, MeasureID: 41, Grams: 118, Group: 1},
		{Date: "2030-01-02", Seq: 3, FoodID: 2, MeasureID: 11, Grams: 40, Group: 1},
		{Date: "2030-01-03", Seq: 4, FoodID: 1, MeasureID: 41, Grams: 236, Group: 4, Time: "15:30"},
		{Date: "2030-01-04", Seq: 5, FoodID: 3, MeasureID: 0, Grams: 50, Group: 3},
	}
	rec, total := aggregateRecentFoods(uses, foods, groups, "recent", "", 25)
	if total != 3 {
		t.Fatalf("total: %d", total)
	}
	if len(rec) != 3 || rec[0].FoodID != 3 || rec[1].FoodID != 1 || rec[2].FoodID != 2 {
		t.Fatalf("recent order: %+v", rec)
	}
	b := rec[1]
	if b.Count != 3 || b.RecentCount != 3 || b.DaysLogged != 3 || b.FirstUsed != "2030-01-01" || b.LastUsed != "2030-01-03" || b.LastTime != "15:30" {
		t.Fatalf("banana counts: %+v", b)
	}
	// usual serving: 118 g x2 beats the more recent 236 g x1; usual meal Breakfast (2 of 3)
	if b.MeasureID != 41 || b.Grams != 118 || b.Amount == nil || *b.Amount != 1 || b.Measure == nil || *b.Measure != "medium" || b.UsualCount != 2 {
		t.Fatalf("banana usual serving: %+v", b)
	}
	if b.Meal != "Breakfast" || b.DiaryGroup != 1 {
		t.Fatalf("banana usual meal: %+v", b)
	}
	if b.DiaryAdd != "cronometer-cli diary add --date today --food 1 --unit 41 --amount 1 --meal Breakfast" {
		t.Fatalf("diary add hint: %q", b.DiaryAdd)
	}
	if rec[2].Amount == nil || *rec[2].Amount != 0.5 {
		t.Fatalf("oats half cup: %+v", rec[2])
	}
	// unreadable food: name fallback, measure/amount null, grams hint
	u := rec[0]
	if u.Name != "food 3" || u.Measure != nil || u.Amount != nil || u.Meal != "Dinner" || !strings.Contains(u.DiaryAdd, "--grams 50") {
		t.Fatalf("unknown food: %+v", u)
	}
	if u.Reference["grams"] != 50.0 || u.Reference["measure_id"] != int64(0) {
		t.Fatalf("reference_serving: %v", u.Reference)
	}
	// frequent: count first, ties keep recent order (3 before 2)
	fr, _ := aggregateRecentFoods(uses, foods, groups, "frequent", "", 25)
	if fr[0].FoodID != 1 || fr[1].FoodID != 3 || fr[2].FoodID != 2 {
		t.Fatalf("frequent order: %+v", fr)
	}
	// query + limit
	if q, qt := aggregateRecentFoods(uses, foods, groups, "recent", "BANANA", 25); len(q) != 1 || q[0].FoodID != 1 || qt != 1 {
		t.Fatalf("query: %+v", q)
	}
	if l, lt := aggregateRecentFoods(uses, foods, groups, "frequent", "", 1); len(l) != 1 || l[0].FoodID != 1 || lt != 3 {
		t.Fatalf("limit: %+v", l)
	}
	// a tie on usual meal goes to the most recent use
	tie, _ := aggregateRecentFoods([]recentUse{
		{Date: "2030-01-01", Seq: 1, FoodID: 2, MeasureID: 11, Grams: 80, Group: 1},
		{Date: "2030-01-02", Seq: 2, FoodID: 2, MeasureID: 11, Grams: 40, Group: 4},
	}, foods, groups, "recent", "", 25)
	if tie[0].Meal != "Snacks" || tie[0].Grams != 40 {
		t.Fatalf("tie -> most recent: %+v", tie[0])
	}
}

func TestOrderRecentUsesByDateTimeThenDiaryOrder(t *testing.T) {
	uses := []recentUse{
		{Date: "2030-01-02", Seq: 1, FoodID: 1, Time: "18:00"},
		{Date: "2030-01-02", Seq: 2, FoodID: 2, Time: "08:00"},
		{Date: "2030-01-01", Seq: 3, FoodID: 3},
		{Date: "2030-01-02", Seq: 4, FoodID: 4},
	}
	orderRecentUses(uses)
	var got []int64
	for _, u := range uses {
		got = append(got, u.FoodID)
	}
	if want := []int64{3, 4, 2, 1}; len(got) != 4 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || got[3] != want[3] {
		t.Fatalf("order %v, want %v", got, want)
	}
	if uses[3].Seq != 4 || uses[0].Seq != 1 {
		t.Fatalf("seq not renumbered: %+v", uses)
	}
}

func TestFoodsRecentCLIAgainstFake(t *testing.T) {
	t.Setenv(envAccountTZ, "UTC")
	f := setupFake(t)
	day := func(back int) string { return time.Now().UTC().AddDate(0, 0, -back).Format("2006-01-02") }
	d0, d1, d2, old := day(0), day(1), day(2), day(4)
	at := cronometer.TimeValue(7, 45)
	late := fakeServing(t, d0, 1, crontest.BananaID, 41, 118, "FAKER1")
	late.F[5] = at
	f.Days[d2] = []cronometer.Obj{
		fakeServing(t, d2, 1, crontest.OatsID, 11, 80, "FAKER2"),
		fakeServing(t, d2, 1, crontest.BananaID, 41, 118, "FAKER3"),
	}
	f.Days[d1] = []cronometer.Obj{
		fakeServing(t, d1, 1, crontest.OatsID, 11, 80, "FAKER4"),
		fakeServing(t, d1, 4, crontest.OatsID, 11, 40, "FAKER5"),
	}
	f.Days[d0] = []cronometer.Obj{late}
	f.Days[old] = []cronometer.Obj{fakeServing(t, old, 2, crontest.GramsOnlyID, 50, 30, "FAKER6")}

	// The client paces requests at 4/s, so only one run uses the 30-day
	// default; the rest use --days 3 (days d2..d0, not old).
	if dm := runJSON(t, "foods", "recent"); dm["days"].(float64) != 30 || dm["foods_count"].(float64) != 3 {
		t.Fatalf("default 30 days: %v", dm)
	}
	m := runJSON(t, "foods", "recent", "--days", "3")
	if m["days"].(float64) != 3 || m["end"] != d0 || m["start"] != d2 || m["sort"] != "recent" || m["servings_checked"].(float64) != 5 || m["foods_count"].(float64) != 2 || m["total_foods"].(float64) != 2 || m["truncated"] != false {
		t.Fatalf("summary: %v", m)
	}
	if !strings.Contains(m["source"].(string), "0 CSV exports") {
		t.Fatalf("source: %v", m["source"])
	}
	fs := m["foods"].([]any)
	b := fs[0].(map[string]any)
	if b["name"] != "Banana, Fresh" || b["food_id"].(float64) != crontest.BananaID || b["count"].(float64) != 2 || b["last_used"] != d0 || b["last_time"] != "07:45" {
		t.Fatalf("banana: %v", b)
	}
	if b["measure_id"].(float64) != 41 || b["measure"] != "medium" || b["amount"].(float64) != 1 || b["grams"].(float64) != 118 || b["meal"] != "Breakfast" {
		t.Fatalf("banana serving: %v", b)
	}
	ref := b["reference_serving"].(map[string]any)
	if ref["measure_id"].(float64) != 41 || ref["measure"] != "medium" || ref["grams"].(float64) != 118 {
		t.Fatalf("reference_serving: %v", ref)
	}
	o := fs[1].(map[string]any)
	if o["food_id"].(float64) != crontest.OatsID || o["count"].(float64) != 3 || o["days_logged"].(float64) != 2 || o["amount"].(float64) != 1 || o["measure"] != "cup" || o["first_used"] != d2 {
		t.Fatalf("oats: %v", o)
	}
	// frequent: oats (3) before banana (2); the alias defaults to frequent
	for _, args := range [][]string{{"foods", "recent", "--days", "3", "--sort", "frequent"}, {"foods", "frequent", "--days", "3"}} {
		fm := runJSON(t, args...)
		if fm["sort"] != "frequent" || fm["foods"].([]any)[0].(map[string]any)["food_id"].(float64) != crontest.OatsID {
			t.Fatalf("%v: %v", args, fm)
		}
	}
	// --sort wins over the alias default
	if rm := runJSON(t, "foods", "frequent", "--days", "3", "--sort", "recent"); rm["sort"] != "recent" {
		t.Fatalf("alias + --sort recent: %v", rm["sort"])
	}
	// a wider window picks up the 4-day-old food; --query filters
	if wm := runJSON(t, "foods", "recent", "--days", "5"); wm["foods_count"].(float64) != 3 {
		t.Fatalf("5 days: %v", wm)
	}
	if qm := runJSON(t, "foods", "recent", "--days", "3", "--query", "banana"); qm["foods_count"].(float64) != 1 || qm["total_foods"].(float64) != 1 || qm["truncated"] != false {
		t.Fatalf("query: %v", qm)
	}
	// --limit below the distinct-food count: foods_count is what came back,
	// total_foods is every distinct food in the window, truncated says so.
	if lm := runJSON(t, "foods", "recent", "--days", "3", "--limit", "1"); lm["foods_count"].(float64) != 1 || lm["total_foods"].(float64) != 2 || lm["truncated"] != true || len(lm["foods"].([]any)) != 1 {
		t.Fatalf("limit/total_foods: %v", lm)
	}
	if lt := wantExit(t, 0, "foods", "recent", "--days", "3", "--limit", "1"); !strings.Contains(lt, "1 of 2 food(s) on ") {
		t.Fatalf("limit text: %s", lt)
	}
	// --end moves the window back: only d2 (oats 80 g + banana)
	em := runJSON(t, "foods", "recent", "--end", d2, "--days", "1")
	if em["start"] != d2 || em["end"] != d2 || em["foods_count"].(float64) != 2 || em["servings_checked"].(float64) != 2 {
		t.Fatalf("--end: %v", em)
	}
	wantExit(t, 2, "foods", "recent", "--end", "30/11/2030")
	// text and csv
	out := wantExit(t, 0, "foods", "recent", "--days", "3")
	if !strings.Contains(out, "2 food(s) on ") || !strings.Contains(out, "1 x medium (118 g)") {
		t.Fatalf("text: %s", out)
	}
	csv := wantExit(t, 0, "foods", "recent", "--days", "3", "--csv")
	if !strings.Contains(csv, "name") || !strings.Contains(csv, "Banana, Fresh") {
		t.Fatalf("csv: %s", csv)
	}
	// usage errors
	wantExit(t, 2, "foods", "recent", "--sort", "alpha")
	wantExit(t, 2, "foods", "recent", "--days", "0")
	wantExit(t, 2, "foods", "recent", "--days", "94")
	wantExit(t, 2, "foods", "recent", "--limit", "0")
	// read-only: no writes, no exports, no nutrient calls beyond getDayInfo/getFood
	if len(f.Writes) != 0 || len(f.Exports) != 0 {
		t.Fatalf("writes %v exports %v", f.Writes, f.Exports)
	}
	for _, c := range f.Calls {
		if c != "getDayInfo" && c != "getFood" && c != "authenticate" {
			t.Fatalf("unexpected call %q", c)
		}
	}
}

func TestFoodsFrequentHelpUsageLine(t *testing.T) {
	fr := wantExit(t, 0, "foods", "frequent", "--help")
	if !strings.Contains(fr, "foods frequent [flags]") || strings.Contains(fr, "foods recent [flags]") || !strings.Contains(fr, "frequent, recent") {
		t.Fatalf("frequent help: %s", fr)
	}
	rc := wantExit(t, 0, "foods", "recent", "--help")
	if !strings.Contains(rc, "foods recent [flags]") || !strings.Contains(rc, "recent, frequent") {
		t.Fatalf("recent help: %s", rc)
	}
	// the swap is undone after help
	if again := wantExit(t, 0, "foods", "recent", "--help"); !strings.Contains(again, "foods recent [flags]") {
		t.Fatalf("recent help after frequent: %s", again)
	}
}

func TestFoodsRecentDryRunNoNetwork(t *testing.T) {
	t.Setenv(envAccountTZ, "UTC")
	f := setupFake(t)
	out := wantExit(t, 0, "foods", "recent", "--days", "7", "--dry-run")
	if !strings.Contains(out, "getDayInfo x7") || !strings.Contains(out, "0 exports") {
		t.Fatalf("dry run: %s", out)
	}
	if len(f.Calls) != 0 {
		t.Fatalf("dry run called %v", f.Calls)
	}
}
