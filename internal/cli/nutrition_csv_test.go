package cli

import (
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
	"github.com/rsub122/cronometer-cli/internal/cronometer/crontest"
)

// All data here is invented (fake server, 2030 dates).

func TestDailySummaryCSVHeaderMatchesDailyKeys(t *testing.T) {
	if len(dailySummaryCSVHeader) != len(cronometer.DailySummaryColumns)+2 {
		t.Fatalf("header has %d columns, want %d", len(dailySummaryCSVHeader), len(cronometer.DailySummaryColumns)+2)
	}
	want := map[string]bool{"date": true, "completed": true}
	for _, k := range cronometer.DailySummaryColumns {
		want[k] = true
	}
	seen := map[string]bool{}
	for _, h := range dailySummaryCSVHeader {
		k := cronometer.NormalizeKey(h)
		if !want[k] || seen[k] {
			t.Fatalf("header %q -> %q: unknown or duplicate", h, k)
		}
		seen[k] = true
	}
	if dailySummaryCSVHeader[0] != "Date" || dailySummaryCSVHeader[len(dailySummaryCSVHeader)-1] != "Completed" {
		t.Fatalf("Date first, Completed last: %v", dailySummaryCSVHeader)
	}
}

func readCSV(t *testing.T, text string) [][]string {
	t.Helper()
	recs, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	if err != nil {
		t.Fatalf("csv: %v\n%s", err, text)
	}
	return recs
}

func col(t *testing.T, recs [][]string, row int, header string) string {
	t.Helper()
	for i, h := range recs[0] {
		if h == header {
			return recs[row][i]
		}
	}
	t.Fatalf("no column %q", header)
	return ""
}

func TestNutritionDailyCronometerCSV(t *testing.T) {
	f := seedTotalsFake(t)
	out, errOut, code := runCLIStreams(t, "nutrition", "daily", "--start", "2030-08-19", "--end", "2030-08-23", "--format", "cronometer-csv")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if !strings.HasPrefix(out, "Date,Energy (kcal),Alcohol (g),") || strings.HasPrefix(out, "\ufeff") || strings.Contains(out, "\r\n") {
		t.Fatalf("header/line endings: %q", out[:60])
	}
	recs := readCSV(t, out)
	if len(recs) != 3 || strings.Join(recs[0], "|") != strings.Join(dailySummaryCSVHeader, "|") {
		t.Fatalf("want header + 2 rows with the exact header: %v", recs)
	}
	if col(t, recs, 1, "Date") != "2030-08-20" || col(t, recs, 1, "Energy (kcal)") != "1234.57" || col(t, recs, 1, "Protein (g)") != "50" ||
		col(t, recs, 1, "Net Carbs (g)") != "100" || col(t, recs, 1, "Fiber (g)") != "20" || col(t, recs, 1, "Vitamin C (mg)") != "" || col(t, recs, 1, "Completed") != "true" {
		t.Fatalf("food day: %v", recs[1])
	}
	if col(t, recs, 2, "Date") != "2030-08-21" || col(t, recs, 2, "Energy (kcal)") != "" || col(t, recs, 2, "Completed") != "false" {
		t.Fatalf("exercise-only day: %v", recs[2])
	}
	if strings.Contains(out, "supplements_included") {
		t.Fatalf("provenance must not be a CSV column: %s", out)
	}
	// The file reads back like a real export, to the same values as --json.
	parsed, _, err := cronometer.ParseExportCSV(out, false)
	if err != nil || len(parsed) != 2 || parsed[0]["energy_kcal"] != 1234.57 || parsed[0]["sodium_mg"] != 1500.0 {
		t.Fatalf("round trip: %v %v", err, parsed)
	}
	if len(f.Exports) != 0 || len(f.Writes) != 0 {
		t.Fatalf("exports %v writes %v", f.Exports, f.Writes)
	}
	// usage errors
	for _, bad := range [][]string{
		{"--format", "cronometer-csv", "--json"},
		{"--format", "cronometer-csv", "--water"},
		{"--format", "cronometer-csv", "--select", "date"},
		{"--format", "cronometer-csv", "--raw-keys"},
		{"--format", "xml"},
	} {
		wantExit(t, 2, append([]string{"nutrition", "daily", "--days", "3"}, bad...)...)
	}
	// --agent implies --json, but an explicit --format wins
	if ao, _, ac := runCLIStreams(t, "nutrition", "daily", "--start", "2030-08-20", "--end", "2030-08-20", "--format", "cronometer-csv", "--agent"); ac != 0 || !strings.HasPrefix(ao, "Date,Energy (kcal),") {
		t.Fatalf("--agent + --format: exit %d %q", ac, ao)
	}
	// dry run says what it would call
	dr := wantExit(t, 0, "nutrition", "daily", "--days", "3", "--format", "cronometer-csv", "--dry-run")
	if !strings.Contains(dr, "dailysummary.csv columns") || !strings.Contains(dr, "0 exports") {
		t.Fatalf("dry-run: %s", dr)
	}
}

func TestNutritionDailyDefaultProvenance(t *testing.T) {
	seedTotalsFake(t)
	out, _, code := runCLIStreams(t, "nutrition", "daily", "--start", "2030-08-19", "--end", "2030-08-23", "--json")
	if code != 0 {
		t.Fatal(out)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r["supplements_included"] != true {
			t.Fatalf("default rows must say supplements_included=true: %v", r)
		}
		if _, ok := r["excluded_groups"]; ok {
			t.Fatalf("excluded_groups only with --exclude-group: %v", r)
		}
	}
}

// fakeFoodNutrients is a getFood Food with a sparse per-100 g NutrientMap.
func fakeFoodNutrients(name string, per100 map[int64]float64) cronometer.Obj {
	var es []cronometer.MapEntry
	for id, v := range per100 {
		es = append(es, cronometer.MapEntry{K: cronometer.IntegerValue(id), V: cronometer.Obj{Type: "com.cronometer.shared.foods.models.Nutrient",
			F: []any{v, id, cronometer.Obj{Type: "com.cronometer.shared.foods.models.Nutrient$Type", F: []any{int64(0)}}}}})
	}
	nm := cronometer.Obj{Type: "com.cronometer.shared.foods.models.NutrientMap", F: []any{cronometer.Obj{Type: "com.cronometer.shared.foods.models.NutrientMap$NutrientFilter", F: []any{int64(0)}}, es}}
	// A layout-shaped Food so the fake can encode it (the decoder finds the
	// NutrientMap by type, not position).
	f := cronometer.NewObj("com.cronometer.shared.foods.models.Food")
	f.F[2], f.F[4] = nm, name
	return f
}

const (
	fakeZincID     = 7007 // a supplement with a nutrient map
	fakeUnknownSup = 7008 // getFood cannot read it
)

// seedSupplementsFake: the account renamed slot 4 to "Supplements"; day 1
// has a banana at Breakfast and 2 g of a zinc supplement in Supplements.
func seedSupplementsFake(t *testing.T) *crontest.Fake {
	t.Helper()
	f := seedTotalsFake(t)
	path, err := cronoSessionPath()
	if err != nil {
		t.Fatal(err)
	}
	sess, err := cronometer.LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	groups := cronometer.DefaultDiaryGroups()
	groups[4].Name, groups[4].Source = "Supplements", "settings"
	sess.DiaryGroups = groups
	if err := cronometer.SaveSession(path, sess); err != nil {
		t.Fatal(err)
	}
	f.Days["2030-08-20"] = []cronometer.Obj{
		fakeServing(t, "2030-08-20", 1, crontest.BananaID, 41, 118, "FAKES1"),
		fakeServing(t, "2030-08-20", 4, fakeZincID, 0, 2, "FAKES2"),
	}
	f.Foods = map[int64]crontest.Obj{
		// per 100 g: 1500 mg zinc, 50 g carbs, 10 g fiber, no energy entry
		fakeZincID: fakeFoodNutrients("Fake Zinc Capsule", map[int64]float64{309: 1500, 205: 50, 291: 10}),
	}
	f.Totals["2030-08-20"] = map[int64]float64{208: 1234.567, 203: 50, -1205: 100.004, 205: 120, 204: 40, 291: 19.996, 307: 1500, 309: 40}
	return f
}

func dailyJSON(t *testing.T, args ...string) ([]map[string]any, string) {
	t.Helper()
	out, errOut, code := runCLIStreams(t, args...)
	if code != 0 {
		t.Fatalf("%v: exit %d: %s %s", args, code, out, errOut)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	return rows, errOut
}

func TestNutritionDailyExcludeSupplementsGroup(t *testing.T) {
	f := seedSupplementsFake(t)
	rows, _ := dailyJSON(t, "nutrition", "daily", "--start", "2030-08-19", "--end", "2030-08-23", "--exclude-group", "supplements", "--json")
	if len(rows) != 2 {
		t.Fatalf("rows: %v", rows)
	}
	r := rows[0]
	// 2 g of the supplement: 30 mg zinc, 1 g carbs, 0.2 g fiber, 0 kcal
	if r["zinc_mg"] != 10.0 || r["carbs_g"] != 119.0 || r["fiber_g"] != 19.8 || r["net_carbs_g"] != 99.2 || r["energy_kcal"] != 1234.57 || r["protein_g"] != 50.0 {
		t.Fatalf("adjusted totals: %v", r)
	}
	if r["supplements_included"] != false || r["excluded_servings"].(float64) != 1 {
		t.Fatalf("provenance: %v", r)
	}
	if g := r["excluded_groups"].([]any); len(g) != 1 || g[0] != "Supplements" {
		t.Fatalf("excluded_groups: %v", r["excluded_groups"])
	}
	if rows[1]["excluded_servings"].(float64) != 0 || rows[1]["supplements_included"] != false || rows[1]["energy_kcal"] != nil {
		t.Fatalf("exercise-only day: %v", rows[1])
	}
	if n := countCalls(f, "food"); n != 1 {
		t.Fatalf("food calls = %d, want 1 (only the excluded food)", n)
	}
	if len(f.Exports) != 0 || len(f.Writes) != 0 {
		t.Fatalf("exports %v writes %v", f.Exports, f.Writes)
	}

	// excluding a non-supplements group keeps supplements_included=true
	br, _ := dailyJSON(t, "nutrition", "daily", "--start", "2030-08-20", "--end", "2030-08-20", "--exclude-group", "Lunch", "--json")
	if br[0]["supplements_included"] != true || br[0]["excluded_servings"].(float64) != 0 || br[0]["zinc_mg"] != 40.0 {
		t.Fatalf("exclude Lunch: %v", br[0])
	}

	// the CSV carries the adjusted totals and Cronometer's columns only
	out, errOut, code := runCLIStreams(t, "nutrition", "daily", "--start", "2030-08-20", "--end", "2030-08-20", "--exclude-group", "Supplements", "--format", "cronometer-csv")
	if code != 0 {
		t.Fatalf("csv exit %d: %s", code, errOut)
	}
	recs := readCSV(t, out)
	if len(recs[0]) != len(dailySummaryCSVHeader) || col(t, recs, 1, "Zinc (mg)") != "10" || col(t, recs, 1, "Net Carbs (g)") != "99.2" {
		t.Fatalf("csv: %v", recs)
	}
	if !strings.Contains(errOut, "exclude diary group(s) Supplements (supplements_included=false)") {
		t.Fatalf("stderr note: %q", errOut)
	}
}

func TestNutritionDailyExcludeGroupErrors(t *testing.T) {
	f := seedSupplementsFake(t)
	// unknown group: exit 2 before any Cronometer call, naming the groups
	out := wantExit(t, 2, "nutrition", "daily", "--days", "3", "--exclude-group", "Brunch")
	if !strings.Contains(out, "Supplements") || !strings.Contains(out, "Brunch") {
		t.Fatalf("unknown group message: %s", out)
	}
	if len(f.Calls) != 0 {
		t.Fatalf("unknown group made calls: %v", f.Calls)
	}
	wantExit(t, 2, "nutrition", "daily", "--days", "3", "--exclude-group", "Supplements", "--raw-keys")

	// an excluded food getFood cannot read: null nutrients + error, not a guess
	f.Days["2030-08-20"] = append(f.Days["2030-08-20"], fakeServing(t, "2030-08-20", 4, fakeUnknownSup, 0, 1, "FAKES3"))
	rows, errOut := dailyJSON(t, "nutrition", "daily", "--start", "2030-08-20", "--end", "2030-08-20", "--exclude-group", "Supplements", "--json")
	r := rows[0]
	if r["energy_kcal"] != nil || r["zinc_mg"] != nil || r["exclusion_error"] == nil || r["excluded_servings"].(float64) != 2 {
		t.Fatalf("unreadable excluded food: %v", r)
	}
	if !strings.Contains(errOut, "warning: 2030-08-20") {
		t.Fatalf("warning: %q", errOut)
	}
}

func TestSubtractServingsFloorsAndSkipsNulls(t *testing.T) {
	food := fakeFoodNutrients("Fake", map[int64]float64{208: 100, 203: 10})
	row := map[string]any{"energy_kcal": 49.99, "protein_g": nil, "carbs_g": 5.0}
	if !subtractServings(row, []excludedServing{{FoodID: 1, Grams: 50}}, map[int64]*cronometer.Food{1: restFoodOf(t, 1, food)}) {
		t.Fatal("subtract failed")
	}
	if row["energy_kcal"] != 0.0 || row["protein_g"] != nil || row["carbs_g"] != 5.0 {
		t.Fatalf("row: %v", row)
	}
	if subtractServings(row, []excludedServing{{FoodID: 2, Grams: 1}}, map[int64]*cronometer.Food{2: nil}) {
		t.Fatal("unreadable food must report false")
	}
	if supplementsIncluded([]string{"Breakfast"}) != true || supplementsIncluded([]string{"My Supplements"}) != false {
		t.Fatal("supplementsIncluded")
	}
}
