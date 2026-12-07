package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
	"github.com/rsub122/cronometer-cli/internal/cronometer/crontest"
)

// All data here is fake.

func fptr(f float64) *float64 { return &f }

func TestServingsHasNutrients(t *testing.T) {
	cases := []struct {
		header      []string
		has, known  bool
		description string
	}{
		{[]string{"day", "group", "food_name", "amount", "category"}, false, true, "five-column export (since Jul 2026)"},
		{[]string{"Day", "Group", "Food Name", "Amount", "Category"}, false, true, "raw keys, five columns"},
		{[]string{"day", "food_name", "amount", "energy_kcal", "protein_g"}, true, true, "old export, snake keys"},
		{[]string{"Day", "Food Name", "Energy (kcal)"}, true, true, "old export, raw keys"},
		{nil, false, false, "empty export"},
	}
	for _, c := range cases {
		has, known := servingsHasNutrients(c.header)
		if has != c.has || known != c.known {
			t.Errorf("%s: got has=%v known=%v", c.description, has, known)
		}
	}
}

func TestFindFoodNoNutrientColumnsIsNullNotZero(t *testing.T) {
	text := "Day,Group,Food Name,Amount,Category\n2030-01-02,Breakfast,Fake Oats,1.00 cup,Grains\n2030-01-03,Breakfast,Fake Oats,1.00 cup,Grains\n2030-01-03,Lunch,Fake Soup,1.00 bowl,Soups\n"
	rows, header, err := cronometer.ParseExportCSV(text, false)
	if err != nil {
		t.Fatal(err)
	}
	has, known := servingsHasNutrients(header)
	if has || !known {
		t.Fatalf("detection: has=%v known=%v header=%v", has, known, header)
	}
	out := aggregateFoodServings(exportFoodServings(rows, has), "", 25, "export")
	if len(out) != 2 {
		t.Fatalf("rows: %v", out)
	}
	oats := out[0]
	if oats["food_name"] != "Fake Oats" || oats["count"] != 2 || oats["days"] != 2 || oats["first_day"] != "2030-01-02" || oats["last_day"] != "2030-01-03" {
		t.Fatalf("oats: %v", oats)
	}
	for _, k := range []string{"energy_kcal_total", "protein_g_total", "nutrients_source"} {
		if v, ok := oats[k]; !ok || v != nil {
			t.Fatalf("%s must be present and null, got %v (ok=%v)", k, v, ok)
		}
	}
	b, _ := json.Marshal(oats)
	if !strings.Contains(string(b), `"energy_kcal_total":null`) {
		t.Fatalf("json: %s", b)
	}
}

func TestFindFoodOldExportStillSums(t *testing.T) {
	text := "Day,Food Name,Amount,Energy (kcal),Protein (g)\n2030-01-02,Fake Oats,1 cup,300.4,10.5\n2030-01-03,Fake Oats,1 cup,300.4,10.5\n2030-01-03,Fake Soup,1 bowl,,\n"
	rows, header, _ := cronometer.ParseExportCSV(text, false)
	has, _ := servingsHasNutrients(header)
	out := aggregateFoodServings(exportFoodServings(rows, has), "", 25, "export")
	if out[0]["energy_kcal_total"] != 600.8 || out[0]["protein_g_total"] != 21.0 || out[0]["nutrients_source"] != "export" {
		t.Fatalf("oats: %v", out[0])
	}
	// a blank cell is unknown, not 0
	if out[1]["food_name"] != "Fake Soup" || out[1]["energy_kcal_total"] != nil {
		t.Fatalf("soup: %v", out[1])
	}
	// query + limit
	q := aggregateFoodServings(exportFoodServings(rows, has), "soup", 1, "export")
	if len(q) != 1 || q[0]["food_name"] != "Fake Soup" {
		t.Fatalf("query: %v", q)
	}
}

func fakeFoodWithNutrients(name string, kcal, protein float64) cronometer.Obj {
	var es []cronometer.MapEntry
	for _, p := range [][2]float64{{cronometer.NutEnergy, kcal}, {cronometer.NutProtein, protein}} {
		id := int64(p[0])
		es = append(es, cronometer.MapEntry{K: cronometer.IntegerValue(id), V: cronometer.Obj{Type: "com.cronometer.shared.foods.models.Nutrient",
			F: []any{p[1], id, cronometer.Obj{Type: "com.cronometer.shared.foods.models.Nutrient$Type", F: []any{int64(0)}}}}})
	}
	nm := cronometer.Obj{Type: "com.cronometer.shared.foods.models.NutrientMap", F: []any{cronometer.Obj{Type: "com.cronometer.shared.foods.models.NutrientMap$NutrientFilter", F: []any{int64(0)}}, es}}
	en := cronometer.Obj{Type: "com.cronometer.shared.foods.models.Translation", F: []any{
		cronometer.Obj{Type: "com.cronometer.shared.user.models.Language", F: []any{"en", "English", "", "English"}}, name}}
	return cronometer.Obj{Type: "com.cronometer.shared.foods.models.Food", F: []any{int64(0), false, nm, []any{en}}}
}

// restFoodOf turns a fake GWT Food into the parsed REST food the CLI reads.
func restFoodOf(t *testing.T, id int64, o cronometer.Obj) *cronometer.Food {
	t.Helper()
	b, err := json.Marshal(crontest.RESTFood(id, o))
	if err != nil {
		t.Fatal(err)
	}
	f, err := cronometer.ParseFood(b)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRebuildServingsFromFood(t *testing.T) {
	fi := foodInfoFromFood(7, restFoodOf(t, 7, fakeFoodWithNutrients("Fake Oats", 380, 13)))
	if fi.KcalPer100 == nil || *fi.KcalPer100 != 380 || fi.ProtPer100 == nil || *fi.ProtPer100 != 13 {
		t.Fatalf("food info: %+v", fi)
	}
	s := rpcServing("2030-01-02", 7, 80, fi)
	if s.Kcal == nil || *s.Kcal != 304 || s.Protein == nil || round1(*s.Protein) != 10.4 {
		t.Fatalf("serving: %+v", s)
	}
	// no NutrientMap -> nil, never 0
	none := rpcServing("2030-01-02", 8, 50, foodInfoFromFood(8, &cronometer.Food{ID: 8}))
	if none.Kcal != nil || none.Protein != nil || none.Name != "food 8" {
		t.Fatalf("no nutrients: %+v", none)
	}
	out := aggregateFoodServings([]foodServing{s, s, none}, "", 25, "rpc")
	if out[0]["energy_kcal_total"] != 608.0 || out[0]["nutrients_source"] != "rpc" || out[1]["energy_kcal_total"] != nil {
		t.Fatalf("agg: %v", out)
	}
}

func TestVerifyRebuiltAgainstDayTotals(t *testing.T) {
	all := []foodServing{
		{Day: "2030-01-02", Name: "a", Kcal: fptr(300), Protein: fptr(10)},
		{Day: "2030-01-02", Name: "b", Kcal: fptr(200.4), Protein: fptr(5)},
		{Day: "2030-01-03", Name: "a", Kcal: fptr(300)},
		{Day: "2030-01-04", Name: "c"}, // getFood gave no kcal
	}
	totals := map[string]*float64{"2030-01-02": fptr(503), "2030-01-03": fptr(450), "2030-01-04": fptr(100), "2030-01-05": fptr(0)}
	checks := verifyRebuilt(all, totals, []string{"2030-01-02", "2030-01-03", "2030-01-04", "2030-01-05"})
	if len(checks) != 3 {
		t.Fatalf("checks (empty day must be skipped): %+v", checks)
	}
	if !checks[0].Match || *checks[0].DiffKcal != -2.6 {
		t.Fatalf("day 1 within tolerance: %+v", checks[0])
	}
	if checks[1].Match || *checks[1].DiffKcal != -150 {
		t.Fatalf("day 2 mismatch: %+v", checks[1])
	}
	if checks[2].Match || checks[2].RebuiltKcal != nil || !strings.Contains(checks[2].Reason, "no kcal") {
		t.Fatalf("day 3 unknown: %+v", checks[2])
	}
	sum := verifySummary(checks)
	if !strings.HasPrefix(sum, "warning:") || !strings.Contains(sum, "1/3") || !strings.Contains(sum, "2030-01-03") {
		t.Fatalf("summary: %s", sum)
	}
	ok := verifySummary(checks[:1])
	if !strings.HasPrefix(ok, "hint:") || !strings.Contains(ok, "1/1") {
		t.Fatalf("ok summary: %s", ok)
	}
}

func TestDiaryFindFoodRebuildCLIAgainstFake(t *testing.T) {
	f := setupFake(t)
	const d = "2030-08-14"
	f.Days[d] = []cronometer.Obj{
		fakeServing(t, d, 1, crontest.BananaID, 41, 118, "FAKEB1"),
		fakeServing(t, d, 2, crontest.BananaID, 41, 118, "FAKEB2"),
		fakeServing(t, d, 2, crontest.OatsID, 11, 80, "FAKEB3"),
	}
	out, errOut, code := runCLIStreams(t, "diary", "find-food", "--date", d, "--rebuild-nutrients", "--no-verify", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(rows) != 2 || rows[0]["food_name"] != "Banana, Fresh" || rows[0]["count"].(float64) != 2 || rows[0]["days"].(float64) != 1 {
		t.Fatalf("rows: %v", rows)
	}
	// the fake's foods carry no NutrientMap: totals are null, never 0
	if v, ok := rows[0]["energy_kcal_total"]; !ok || v != nil {
		t.Fatalf("energy must be null: %v", rows[0])
	}
	if len(f.Writes) != 0 {
		t.Fatalf("find-food wrote: %v", f.Writes)
	}
	// flag validation and dry run
	if _, _, code := runCLIStreams(t, "diary", "find-food", "--date", d, "--no-verify"); code != 2 {
		t.Fatalf("--no-verify without --rebuild-nutrients: exit %d", code)
	}
	dry, _, code := runCLIStreams(t, "diary", "find-food", "x", "--days", "7", "--rebuild-nutrients", "--dry-run")
	if code != 0 || !strings.Contains(dry, "getDayInfo x7") || !strings.Contains(dry, "getTotalNutrients x7") {
		t.Fatalf("dry run: exit %d %s", code, dry)
	}
	if _, _, code := runCLIStreams(t, "diary", "find-food", "--days", "120", "--rebuild-nutrients", "--dry-run"); code != 2 {
		t.Fatalf(">93 days must be a usage error, got %d", code)
	}
}

func TestDiaryHelpNoLongerPromisesNutrients(t *testing.T) {
	out, _, _ := runCLIStreams(t, "diary", "--help")
	if strings.Contains(out, "full macro and micronutrient columns") {
		t.Fatalf("help still promises nutrient columns:\n%s", out)
	}
	if !strings.Contains(out, "no per-food nutrients") {
		t.Fatalf("help: %s", out)
	}
	ff, _, _ := runCLIStreams(t, "diary", "find-food", "--help")
	if !strings.Contains(ff, "--rebuild-nutrients") || !strings.Contains(ff, "never a silent 0") {
		t.Fatalf("find-food help: %s", ff)
	}
}

func TestRebuildSparseNutrientMapMeansZero(t *testing.T) {
	// A food with a NutrientMap but no energy entry (e.g. a supplement) has 0 kcal.
	f := fakeFoodWithNutrients("Fake Supplement", 0, 0)
	nm := f.F[2].(cronometer.Obj)
	nm.F[1] = []cronometer.MapEntry{}
	f.F[2] = nm
	fi := foodInfoFromFood(9, restFoodOf(t, 9, f))
	if fi.KcalPer100 == nil || *fi.KcalPer100 != 0 || fi.ProtPer100 == nil || *fi.ProtPer100 != 0 {
		t.Fatalf("sparse map: %+v", fi)
	}
	if !cronometer.FoodHasNutrientMap(f) || cronometer.FoodHasNutrientMap(cronometer.Obj{Type: "x", F: []any{int64(1)}}) {
		t.Fatal("FoodHasNutrientMap")
	}
}
