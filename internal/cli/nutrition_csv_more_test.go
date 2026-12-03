package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
)

// More offline coverage for nutrition daily --format cronometer-csv and
// --exclude-group. All data is invented (fake server, 2030 dates).

func TestCronometerCSVHeaderIsExactly66Columns(t *testing.T) {
	if len(dailySummaryCSVHeader) != 66 {
		t.Fatalf("header has %d columns, want 66", len(dailySummaryCSVHeader))
	}
	// Spot-check the order and the unit text at both ends and in the middle.
	for i, want := range map[int]string{
		0: "Date", 1: "Energy (kcal)", 2: "Alcohol (g)", 6: "Water (g)", 7: "B1 (Thiamine) (mg)",
		12: "B12 (Cobalamin) (µg)", 19: "Vitamin D (IU)", 32: "Net Carbs (g)", 33: "Carbs (g)",
		40: "Fat (g)", 60: "Protein (g)", 64: "Valine (g)", 65: "Completed",
	} {
		if dailySummaryCSVHeader[i] != want {
			t.Errorf("column %d = %q, want %q", i, dailySummaryCSVHeader[i], want)
		}
	}
}

func TestFormatCSVCell(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want string
	}{
		{nil, ""}, {1234.5, "1234.5"}, {50.0, "50"}, {0.0, "0"}, {0.07, "0.07"}, {1e-7, "0.0000001"},
		{7, "7"}, {int64(-3), "-3"}, {true, "true"}, {false, "false"}, {"2030-01-02", "2030-01-02"},
		{[]string{"a"}, "[a]"},
	} {
		if got := formatCSVCell(tc.in); got != tc.want {
			t.Errorf("formatCSVCell(%#v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWriteCronometerCSVRows(t *testing.T) {
	var b bytes.Buffer
	rows := []map[string]any{
		{"date": "2030-03-01", "energy_kcal": 2000.5, "protein_g": 80.0, "completed": true, "supplements_included": true, "excluded_groups": []string{"x"}},
		{"day": "2030-03-02"}, // the date may come from "day"
		{"date": "2030-03-03", "completed": false, "sodium_mg": nil},
	}
	if err := writeCronometerCSV(&b, rows); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "\r") || strings.Contains(b.String(), "supplements_included") || strings.Contains(b.String(), "excluded") {
		t.Fatalf("unexpected content: %q", b.String())
	}
	recs := readCSV(t, b.String())
	if len(recs) != 4 {
		t.Fatalf("records: %v", recs)
	}
	for i, r := range recs {
		if len(r) != 66 {
			t.Fatalf("record %d has %d fields", i, len(r))
		}
	}
	if col(t, recs, 1, "Energy (kcal)") != "2000.5" || col(t, recs, 1, "Protein (g)") != "80" || col(t, recs, 1, "Completed") != "true" ||
		col(t, recs, 2, "Date") != "2030-03-02" || col(t, recs, 2, "Energy (kcal)") != "" ||
		col(t, recs, 3, "Sodium (mg)") != "" || col(t, recs, 3, "Completed") != "false" {
		t.Fatalf("cells: %v", recs)
	}
	// no rows: header only
	b.Reset()
	if err := writeCronometerCSV(&b, nil); err != nil || strings.Count(b.String(), "\n") != 1 {
		t.Fatalf("empty: %v %q", err, b.String())
	}
}

func TestNutritionDailyCronometerCSVGolden(t *testing.T) {
	seedTotalsFake(t)
	out, errOut, code := runCLIStreams(t, "nutrition", "daily", "--start", "2030-08-19", "--end", "2030-08-23", "--format", "cronometer-csv")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	const golden = "testdata/daily_cronometer_csv.golden"
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if out != string(want) {
		t.Fatalf("output differs from %s (UPDATE_GOLDEN=1 regenerates it).\n got: %q\nwant: %q", golden, out, want)
	}
	if lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); len(lines) != 3 {
		t.Fatalf("want header + 2 day rows, got %d lines", len(lines))
	}
}

func TestNutritionDailyCronometerCSVEmptyRange(t *testing.T) {
	f := seedTotalsFake(t)
	out, errOut, code := runCLIStreams(t, "nutrition", "daily", "--start", "2030-01-01", "--end", "2030-01-03", "--format", "cronometer-csv")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if strings.TrimSuffix(out, "\n") != strings.Join(dailySummaryCSVHeader, ",") {
		t.Fatalf("an empty range must print just the header, got %q", out)
	}
	if len(f.Exports) != 0 || len(f.Writes) != 0 {
		t.Fatalf("exports %v writes %v", f.Exports, f.Writes)
	}
}

func TestNutritionDailyCronometerCSVFormatCaseAndDefault(t *testing.T) {
	seedTotalsFake(t)
	for _, format := range []string{"CRONOMETER-CSV", " cronometer-csv "} {
		out, _, code := runCLIStreams(t, "nutrition", "daily", "--start", "2030-08-20", "--end", "2030-08-20", "--format", format)
		if code != 0 || !strings.HasPrefix(out, "Date,Energy (kcal),") {
			t.Fatalf("%q: exit %d %q", format, code, out)
		}
	}
	// --format default is the normal output
	out, _, code := runCLIStreams(t, "nutrition", "daily", "--start", "2030-08-20", "--end", "2030-08-20", "--format", "default", "--json")
	if code != 0 || !strings.HasPrefix(strings.TrimSpace(out), "[") {
		t.Fatalf("--format default: exit %d %q", code, out)
	}
}

func TestNutritionDailyCronometerCSVConflictsExit2(t *testing.T) {
	f := seedTotalsFake(t)
	base := []string{"nutrition", "daily", "--days", "3", "--format", "cronometer-csv"}
	for _, extra := range [][]string{
		{"--water"}, {"--raw-keys"}, {"--json"}, {"--csv"}, {"--plain"}, {"--select", "date"},
		{"--csv", "--plain"}, {"--json", "--water"},
	} {
		out, _, code := runCLIStreams(t, append(append([]string{}, base...), extra...)...)
		if code != 2 || out != "" {
			t.Errorf("%v: exit %d stdout %q, want exit 2 and empty stdout", extra, code, out)
		}
	}
	if len(f.Calls) != 0 {
		t.Fatalf("a usage error must not call Cronometer: %v", f.Calls)
	}
}

func TestExcludeGroupSpellings(t *testing.T) {
	f := seedSupplementsFake(t)
	args := func(extra ...string) []string {
		return append([]string{"nutrition", "daily", "--start", "2030-08-20", "--end", "2030-08-20", "--json"}, extra...)
	}
	check := func(label string, r map[string]any, wantGroups ...string) {
		t.Helper()
		g, _ := r["excluded_groups"].([]any)
		if len(g) != len(wantGroups) {
			t.Fatalf("%s: excluded_groups %v, want %v", label, g, wantGroups)
		}
		for i, w := range wantGroups {
			if g[i] != w {
				t.Fatalf("%s: excluded_groups %v, want %v", label, g, wantGroups)
			}
		}
		if r["zinc_mg"] != 10.0 || r["supplements_included"] != false || r["excluded_servings"].(float64) != 1 {
			t.Fatalf("%s: row %v", label, r)
		}
	}
	for label, extra := range map[string][]string{
		"lowercase": {"--exclude-group", "supplements"},
		"uppercase": {"--exclude-group", "SUPPLEMENTS"},
		"mixed":     {"--exclude-group", "sUpPlEmEnTs"},
		"padded":    {"--exclude-group", "  Supplements  "},
		"commas":    {"--exclude-group", "Supplements,,"},
		"repeated":  {"--exclude-group", "Supplements", "--exclude-group", "supplements"},
		"comma+rep": {"--exclude-group", "Supplements, supplements"},
		"equals":    {"--exclude-group=Supplements"},
	} {
		rows, _ := dailyJSON(t, args(extra...)...)
		check(label, rows[0], "Supplements")
	}
	// two different groups, comma-separated and repeated, give the same sorted list
	for label, extra := range map[string][]string{
		"comma":    {"--exclude-group", "supplements,lunch"},
		"repeated": {"--exclude-group", "Supplements", "--exclude-group", "Lunch"},
	} {
		rows, _ := dailyJSON(t, args(extra...)...)
		check(label, rows[0], "Lunch", "Supplements")
	}
	// an empty value excludes nothing and makes no getDayInfo/getFood calls
	before := len(f.Calls)
	rows, _ := dailyJSON(t, args("--exclude-group", ",")...)
	if _, ok := rows[0]["excluded_groups"]; ok || rows[0]["supplements_included"] != true || rows[0]["zinc_mg"] != 40.0 {
		t.Fatalf("empty --exclude-group: %v", rows[0])
	}
	for _, c := range f.Calls[before:] {
		if c == "getFood" || c == "getDayInfo" {
			t.Fatalf("an empty --exclude-group must not read the diary: %v", f.Calls[before:])
		}
	}
}

func TestExcludeGroupUnknownNameExits2BeforeAnyCall(t *testing.T) {
	f := seedSupplementsFake(t)
	for _, extra := range [][]string{
		{"--exclude-group", "Brunch"},
		{"--exclude-group", "Supplements,Brunch"},
		{"--exclude-group", "Supplements", "--exclude-group", "nope"},
	} {
		before := len(f.Calls)
		out := wantExit(t, 2, append([]string{"nutrition", "daily", "--days", "3"}, extra...)...)
		if !strings.Contains(out, "no diary group by that name") {
			t.Errorf("%v: message %q", extra, out)
		}
		for _, c := range f.Calls[before:] {
			if c == "getFood" || c == "getDayInfo" || c == "getTotalNutrients" {
				t.Errorf("%v: unknown group still read nutrition: %v", extra, f.Calls[before:])
			}
		}
	}
	// the same with --format cronometer-csv: no output, exit 2
	out, _, code := runCLIStreams(t, "nutrition", "daily", "--days", "3", "--exclude-group", "Brunch", "--format", "cronometer-csv")
	if code != 2 || out != "" {
		t.Fatalf("csv + unknown group: exit %d stdout %q", code, out)
	}
}

func TestExcludeGroupNetCarbsFloorAtZero(t *testing.T) {
	f := seedSupplementsFake(t)
	// 2 g of this "supplement" holds 1000 g carbs and 10 g fiber per 100 g:
	// far more than the day total, so every adjusted value floors at 0.
	f.Foods[fakeZincID] = fakeFoodNutrients("Fake Huge Carbs", map[int64]float64{205: 100000, 291: 500, 309: 500000})
	rows, _ := dailyJSON(t, "nutrition", "daily", "--start", "2030-08-20", "--end", "2030-08-20", "--exclude-group", "Supplements", "--json")
	r := rows[0]
	for _, k := range []string{"net_carbs_g", "carbs_g", "zinc_mg"} {
		if r[k] != 0.0 {
			t.Errorf("%s = %v, want 0 (floored)", k, r[k])
		}
	}
	for k, v := range r {
		if n, ok := v.(float64); ok && n < 0 {
			t.Errorf("%s = %v is negative", k, n)
		}
	}
}

func TestExcludeGroupExclusionErrorOnlyOnFailedDays(t *testing.T) {
	f := seedSupplementsFake(t)
	f.Days["2030-08-21"] = []cronometer.Obj{fakeServing(t, "2030-08-21", 4, fakeUnknownSup, 0, 1, "FAKES9")}
	f.Totals["2030-08-21"] = map[int64]float64{208: 300, 203: 5}
	rows, errOut := dailyJSON(t, "nutrition", "daily", "--start", "2030-08-20", "--end", "2030-08-21", "--exclude-group", "Supplements", "--json")
	if len(rows) != 2 {
		t.Fatalf("rows: %v", rows)
	}
	good, bad := rows[0], rows[1]
	if v, ok := good["exclusion_error"]; ok && v != nil {
		t.Errorf("a readable day must have no exclusion_error: %v", v)
	}
	if good["energy_kcal"] != 1234.57 {
		t.Errorf("good day energy: %v", good["energy_kcal"])
	}
	if bad["exclusion_error"] == nil || bad["energy_kcal"] != nil || bad["protein_g"] != nil || bad["excluded_servings"].(float64) != 1 {
		t.Errorf("failed day: %v", bad)
	}
	if bad["supplements_included"] != false {
		t.Errorf("provenance still applies on a failed day: %v", bad["supplements_included"])
	}
	if !strings.Contains(errOut, "warning: 2030-08-21") || strings.Contains(errOut, "warning: 2030-08-20") {
		t.Errorf("warnings: %q", errOut)
	}
	// In the CSV the failed day's nutrient cells are blank, never guessed.
	out, _, code := runCLIStreams(t, "nutrition", "daily", "--start", "2030-08-21", "--end", "2030-08-21", "--exclude-group", "Supplements", "--format", "cronometer-csv")
	if code != 0 {
		t.Fatalf("csv exit %d", code)
	}
	recs := readCSV(t, out)
	if col(t, recs, 1, "Energy (kcal)") != "" || col(t, recs, 1, "Protein (g)") != "" || col(t, recs, 1, "Date") != "2030-08-21" {
		t.Fatalf("csv of failed day: %v", recs[1])
	}
}

func TestExcludeGroupSupplementsNameMatching(t *testing.T) {
	for name, want := range map[string]bool{"Supplements": true, "supplement": true, "My SUPPLEMENTS stack": true, "Lunch": false, "": false, "Suppl": false} {
		if got := isSupplementsGroup(name); got != want {
			t.Errorf("isSupplementsGroup(%q) = %v, want %v", name, got, want)
		}
	}
	if !supplementsIncluded(nil) || !supplementsIncluded([]string{"Lunch", "Dinner"}) || supplementsIncluded([]string{"Lunch", "Supplements"}) {
		t.Error("supplementsIncluded")
	}
	got := excludedGroupNames(map[int64]string{4: "Supplements", 2: "Lunch", 7: "Brunch"})
	if strings.Join(got, ",") != "Brunch,Lunch,Supplements" {
		t.Errorf("excludedGroupNames = %v", got)
	}
}

func TestResolveExcludedGroupsDirect(t *testing.T) {
	groups := cronometer.DefaultDiaryGroups()
	groups[4].Name = "Supplements"
	ex, err := resolveExcludedGroups([]string{"supplements, LUNCH", "  "}, groups)
	if err != nil || len(ex) != 2 {
		t.Fatalf("%v %v", ex, err)
	}
	if ex[int64(groups[4].WireIndex)] != "Supplements" {
		t.Fatalf("wire index map: %v", ex)
	}
	if _, err := resolveExcludedGroups([]string{"zzz"}, groups); err == nil || ExitCode(err) != 2 || !strings.Contains(err.Error(), "Supplements") {
		t.Fatalf("unknown: %v", err)
	}
	if ex, err := resolveExcludedGroups(nil, groups); err != nil || len(ex) != 0 {
		t.Fatalf("nil names: %v %v", ex, err)
	}
}
