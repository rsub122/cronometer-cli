package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rsub122/cronometer-cli/internal/cronometer/crontest"
)

// All data here is synthetic (2030 dates, Fake foods).

// fakeFindFoodCSV: previous window 2030-03-01..03-07 and current window
// 2030-03-08..03-14, plus one row outside both.
const fakeFindFoodCSV = "Day,Group,Food Name,Amount,Category\n" +
	"2030-02-20,Lunch,Fake Chicken Breast,100.00 g,Poultry\n" +
	"2030-03-02,Lunch,Fake Chicken Breast,150.00 g,Poultry\n" +
	"2030-03-05,Dinner,Fake Chicken Thigh,2.00 x 4.0 oz,Poultry\n" +
	"2030-03-08,Breakfast,Fake Chicken Sausage,2.00 link,Sausages\n" +
	"2030-03-09,Lunch,Fake Chicken Breast,200.00 g,Poultry\n" +
	"2030-03-09,Dinner,Fake Chicken Breast,0.50 lb,Poultry\n" +
	"2030-03-12,Snacks,Fake Chicken Salad,1.00 cup,Salads\n" +
	"2030-03-14,Uncategorized,Fake Chicken Soup,1.00 bowl,Soups\n" +
	"2030-03-10,Breakfast,Fake Oats,1.00 cup,Grains\n"

func setupFindFoodFake(t *testing.T) *crontest.Fake {
	f := setupFake(t)
	f.ExportCSV = map[string]string{"servings": fakeFindFoodCSV}
	return f
}

func ffJSONRows(t *testing.T, out string) []map[string]any {
	t.Helper()
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("json rows: %v\n%s", err, out)
	}
	return rows
}

func ffJSONObj(t *testing.T, out string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("json object: %v\n%s", err, out)
	}
	return m
}

func TestFindFoodV1UnchangedWithoutNewFlags(t *testing.T) {
	f := setupFindFoodFake(t)
	out, errOut, code := runCLIStreams(t, "diary", "find-food", "chicken", "--start", "2030-03-08", "--end", "2030-03-14", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	rows := ffJSONRows(t, out)
	if len(rows) == 0 || rows[0]["food_name"] != "Fake Chicken Breast" {
		t.Fatalf("ranking: %s", out)
	}
	for _, k := range []string{"food_name", "count", "days", "first_day", "last_day", "energy_kcal_total", "protein_g_total"} {
		if _, ok := rows[0][k]; !ok {
			t.Errorf("v1 row missing %s: %v", k, rows[0])
		}
	}
	if _, ok := rows[0]["summary"]; ok {
		t.Errorf("v1 output must stay a plain ranking: %s", out)
	}
	if len(f.Exports) != 1 || len(f.Calls) == 0 {
		t.Errorf("exports %v calls %v", f.Exports, f.Calls)
	}
}

func TestFindFoodByDay(t *testing.T) {
	setupFindFoodFake(t)
	out, errOut, code := runCLIStreams(t, "diary", "find-food", "chicken", "--start", "2030-03-08", "--end", "2030-03-14", "--by-day", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	rows := ffJSONRows(t, out)
	if len(rows) != 5 {
		t.Fatalf("want 5 entries, got %d: %s", len(rows), out)
	}
	if rows[0]["day"] != "2030-03-08" || rows[4]["day"] != "2030-03-14" {
		t.Errorf("not sorted by day: %s", out)
	}
	for _, r := range rows {
		switch r["food_name"] {
		case "Fake Chicken Breast":
			if r["grams"] == nil {
				t.Errorf("weight amount should give grams: %v", r)
			}
		case "Fake Chicken Sausage", "Fake Chicken Salad", "Fake Chicken Soup":
			if g, ok := r["grams"]; !ok || g != nil {
				t.Errorf("count/volume amount must give null grams: %v", r)
			}
		}
	}
}

func TestFindFoodGroupFilter(t *testing.T) {
	setupFindFoodFake(t)
	out, errOut, code := runCLIStreams(t, "diary", "find-food", "chicken", "--start", "2030-03-01", "--end", "2030-03-14", "--group", "supper", "--by-day", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	rows := ffJSONRows(t, out)
	if len(rows) != 2 {
		t.Fatalf("supper = Dinner, want 2 entries: %s", out)
	}
	for _, r := range rows {
		if r["group"] != "Dinner" {
			t.Errorf("group: %v", r)
		}
	}
	// --group alone: report with the ranking for that meal
	out, errOut, code = runCLIStreams(t, "diary", "find-food", "chicken", "--start", "2030-03-01", "--end", "2030-03-14", "--group", "Lunch", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	rep := ffJSONObj(t, out)
	if rep["group"] != "Lunch" {
		t.Errorf("report group: %v", rep["group"])
	}
	foods, _ := rep["foods"].([]any)
	if len(foods) != 1 || foods[0].(map[string]any)["count"].(float64) != 2 {
		t.Errorf("lunch foods: %v", rep["foods"])
	}
	s, _ := rep["summary"].(map[string]any)
	if s["count"].(float64) != 2 || s["total_grams"].(float64) != 350 {
		t.Errorf("lunch summary: %v", s)
	}
}

func TestFindFoodVariants(t *testing.T) {
	setupFindFoodFake(t)
	out, errOut, code := runCLIStreams(t, "diary", "find-food", "chicken", "--start", "2030-03-08", "--end", "2030-03-14", "--variants", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	rows := ffJSONRows(t, out)
	if len(rows) != 4 || rows[0]["food_name"] != "Fake Chicken Breast" || rows[0]["count"].(float64) != 2 {
		t.Fatalf("variants: %s", out)
	}
	if rows[0]["brand"] != nil || rows[0]["share_pct"].(float64) != 40 {
		t.Errorf("variant brand/share: %v", rows[0])
	}
	if rows[0]["total_grams"].(float64) != 426.8 {
		t.Errorf("200 g + 0.5 lb = 426.8 g, got %v", rows[0]["total_grams"])
	}
}

func TestFindFoodTrend(t *testing.T) {
	setupFindFoodFake(t)
	// 2030-03-01 is a Friday; ISO weeks start Monday.
	out, errOut, code := runCLIStreams(t, "diary", "find-food", "chicken", "--start", "2030-03-01", "--end", "2030-03-14", "--trend", "week", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	rows := ffJSONRows(t, out)
	if len(rows) != 3 {
		t.Fatalf("want 3 ISO weeks (incl. partial), got %d: %s", len(rows), out)
	}
	if rows[0]["period"] != "2030-W09" || rows[0]["start"] != "2030-03-01" || rows[0]["end"] != "2030-03-03" {
		t.Errorf("first partial week: %v", rows[0])
	}
	total := 0.0
	for _, r := range rows {
		total += r["count"].(float64)
	}
	if total != 7 {
		t.Errorf("trend total %v, want 7: %s", total, out)
	}
	out, errOut, code = runCLIStreams(t, "diary", "find-food", "chicken", "--start", "2030-03-01", "--end", "2030-03-14", "--trend", "month", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	rows = ffJSONRows(t, out)
	if len(rows) != 1 || rows[0]["period"] != "2030-03" || rows[0]["count"].(float64) != 7 {
		t.Errorf("month trend: %s", out)
	}
}

func TestFindFoodComparePrevious(t *testing.T) {
	f := setupFindFoodFake(t)
	out, errOut, code := runCLIStreams(t, "diary", "find-food", "chicken", "--start", "2030-03-08", "--end", "2030-03-14", "--compare", "previous", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if len(f.Exports) != 1 {
		t.Errorf("compare must use one export, got %v", f.Exports)
	}
	rep := ffJSONObj(t, out)
	c, _ := rep["compare"].(map[string]any)
	cur, prev, ch := c["current"].(map[string]any), c["previous"].(map[string]any), c["change"].(map[string]any)
	if prev["start"] != "2030-03-01" || prev["end"] != "2030-03-07" {
		t.Errorf("previous window: %v", prev)
	}
	if cur["count"].(float64) != 5 || prev["count"].(float64) != 2 {
		t.Errorf("counts: cur %v prev %v", cur, prev)
	}
	if ch["count"].(float64) != 3 || ch["count_pct"].(float64) != 150 {
		t.Errorf("change: %v", ch)
	}
	if _, ok := rep["foods"]; !ok {
		t.Errorf("compare report should include the ranking: %s", out)
	}
	// CSV form of --compare alone
	out, _, code = runCLIStreams(t, "diary", "find-food", "chicken", "--start", "2030-03-08", "--end", "2030-03-14", "--compare", "previous", "--csv")
	if code != 0 || !strings.Contains(strings.SplitN(out, "\n", 2)[0], "window") || !strings.Contains(out, "previous") {
		t.Errorf("compare csv: exit %d\n%s", code, out)
	}
}

func TestFindFoodCombinedViews(t *testing.T) {
	setupFindFoodFake(t)
	out, errOut, code := runCLIStreams(t, "diary", "find-food", "chicken", "--start", "2030-03-08", "--end", "2030-03-14", "--by-day", "--variants", "--trend", "week", "--compare", "previous", "--group", "lunch", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	rep := ffJSONObj(t, out)
	for _, k := range []string{"summary", "entries", "variants", "trend", "compare", "group"} {
		if _, ok := rep[k]; !ok {
			t.Errorf("combined report missing %s: %s", k, out)
		}
	}
	if e, _ := rep["entries"].([]any); len(e) != 1 {
		t.Errorf("lunch entries in window: %v", rep["entries"])
	}
}

func TestFindFoodV2UsageErrors(t *testing.T) {
	f := setupFindFoodFake(t)
	cases := [][]string{
		{"diary", "find-food", "x", "--trend", "day", "--dry-run"},
		{"diary", "find-food", "x", "--compare", "last-year", "--dry-run"},
		{"diary", "find-food", "x", "--by-day", "--rebuild-nutrients", "--dry-run"},
		{"diary", "find-food", "x", "--group", "lunch", "--rebuild-nutrients", "--dry-run"},
	}
	for _, c := range cases {
		if _, _, code := runCLIStreams(t, c...); code != 2 {
			t.Errorf("%v: exit %d, want 2", c, code)
		}
	}
	if len(f.Exports) != 0 {
		t.Errorf("usage errors must not export: %v", f.Exports)
	}
}

func TestFindFoodAmountGrams(t *testing.T) {
	cases := map[string]*float64{
		"150.00 g": fptr(150), "2.00 x 4.0 oz": fptr(226.8), "1.5 kg": fptr(1500),
		"0.50 lb": fptr(226.8), "1.00 cup": nil, "8.00 fl oz": nil, "2.00 Tablet": nil, "": nil,
	}
	for in, want := range cases {
		got := amountGrams(in)
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Errorf("amountGrams(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestFindFoodSupplementsGroupMatchesCategory(t *testing.T) {
	m, _ := parseMealFilter("supplements")
	if !m.match(findFoodEntry{Group: "Uncategorized", Category: "Supplements"}) || m.match(findFoodEntry{Group: "Lunch", Category: "Poultry"}) {
		t.Errorf("supplements filter")
	}
	if !m.match(findFoodEntry{Group: "Supplements"}) {
		t.Errorf("supplements group")
	}
}

func TestFindFoodV2EmptyFlagValuesAreUsageErrors(t *testing.T) {
	f := setupFindFoodFake(t)
	for _, c := range [][]string{
		{"diary", "find-food", "x", "--trend", " ", "--dry-run"},
		{"diary", "find-food", "x", "--compare", " ", "--dry-run"},
		{"diary", "find-food", "x", "--trend=", "--dry-run"},
		{"diary", "find-food", "x", "--compare=", "--dry-run"},
		{"diary", "find-food", "x", "--trend", "", "--dry-run"},
		{"diary", "find-food", "x", "--compare", ""},
		{"diary", "find-food", "x", "--trend="},
	} {
		if _, errOut, code := runCLIStreams(t, c...); code != 2 {
			t.Errorf("%v: exit %d, want 2 (%s)", c, code, errOut)
		}
	}
	if len(f.Exports) != 0 {
		t.Errorf("usage errors must not export: %v", f.Exports)
	}
	// An explicit --by-day=false is not a v2 view: v1 output.
	out, _, code := runCLIStreams(t, "diary", "find-food", "chicken", "--start", "2030-03-08", "--end", "2030-03-14", "--by-day=false", "--json")
	rows := ffJSONRows(t, out)
	if code != 0 || len(rows) == 0 {
		t.Fatalf("--by-day=false should keep v1 ranking: exit %d\n%s", code, out)
	}
	if _, ok := rows[0]["energy_kcal_total"]; !ok {
		t.Errorf("--by-day=false should keep v1 ranking: %s", out)
	}
}

func TestFindFoodV2EmptyResults(t *testing.T) {
	for _, extra := range [][]string{{"--by-day"}, {"--variants"}} {
		setupFindFoodFake(t)
		args := append([]string{"diary", "find-food", "zzznomatch", "--start", "2030-03-08", "--end", "2030-03-14", "--json"}, extra...)
		out, errOut, code := runCLIStreams(t, args...)
		if code != 0 || strings.TrimSpace(out) != "[]" {
			t.Errorf("%v: exit %d, want []: %s %s", extra, code, out, errOut)
		}
	}
	setupFindFoodFake(t)
	out, _, code := runCLIStreams(t, "diary", "find-food", "zzznomatch", "--start", "2030-03-08", "--end", "2030-03-14", "--trend", "week", "--json")
	if code != 0 || len(ffJSONRows(t, out)) != 2 {
		t.Errorf("empty trend keeps periods: exit %d\n%s", code, out)
	}
	setupFindFoodFake(t)
	out, _, code = runCLIStreams(t, "diary", "find-food", "chicken", "--start", "2030-03-08", "--end", "2030-03-14", "--group", "nosuchmeal", "--json")
	rep := ffJSONObj(t, out)
	foods, _ := rep["foods"].([]any)
	summary, _ := rep["summary"].(map[string]any)
	if code != 0 || len(foods) != 0 || summary["count"].(float64) != 0 {
		t.Errorf("unknown group: exit %d\n%s", code, out)
	}
}

func TestFindFoodV2NutrientWarningWhenRankingShown(t *testing.T) {
	cases := []struct {
		extra []string
		want  bool
	}{
		{[]string{"--group", "lunch"}, true},
		{[]string{"--compare", "previous"}, true},
		{[]string{"--by-day", "--variants"}, true},
		{[]string{"--by-day"}, false},
		{[]string{"--trend", "week"}, false},
	}
	for _, c := range cases {
		setupFindFoodFake(t)
		args := append([]string{"diary", "find-food", "chicken", "--start", "2030-03-08", "--end", "2030-03-14", "--json"}, c.extra...)
		_, errOut, code := runCLIStreams(t, args...)
		got := strings.Contains(errOut, "no per-food nutrient columns")
		if code != 0 || got != c.want {
			t.Errorf("%v: exit %d, warning=%v want %v\n%s", c.extra, code, got, c.want, errOut)
		}
	}
}

func TestFindFoodPluralLabels(t *testing.T) {
	for _, c := range []struct {
		got, want string
	}{
		{ffPlural(1, "day"), "1 day"}, {ffPlural(4, "day"), "4 days"}, {ffPlural(0, "day"), "0 days"},
		{ffPlural(1, "entry"), "1 entry"}, {ffPlural(3, "entry"), "3 entries"},
		{ffMatchLabel(1), "1 matching entry"}, {ffMatchLabel(5), "5 matching entries"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}
