package cronometer

import (
	"strings"
	"testing"
)

// Response shapes captured from the live service on 2026-10-06, with every
// personal value (user id, entry ids, measurements, dates) replaced by
// synthetic ones. Only the structure is real.

// gwtOK builds a //OK response from tokens given in reading order (the
// order the GWT client consumes them, i.e. last token first).
func gwtOK(t *testing.T, reading []string, strs []string) *Response {
	t.Helper()
	fwd := make([]string, len(reading))
	for i, tok := range reading {
		fwd[len(reading)-1-i] = tok
	}
	quoted := make([]string, len(strs))
	for i, s := range strs {
		quoted[i] = `"` + s + `"`
	}
	raw := "//OK[" + strings.Join(fwd, ",") + ",[" + strings.Join(quoted, ",") + "],0,7]"
	r, err := DecodeResponse(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return r
}

func TestParseDailyMacroTargetsNull(t *testing.T) {
	r, err := DecodeResponse("//OK[0,[],0,7]")
	if err != nil {
		t.Fatal(err)
	}
	tp, err := ParseDailyMacroTargets(r)
	if err != nil || tp != nil {
		t.Fatalf("want nil,nil for no template; got %+v, %v", tp, err)
	}
}

func TestParseRecentBiometricsLiveShape(t *testing.T) {
	strs := []string{
		"java.util.ArrayList/4159755760",
		"com.cronometer.shared.biometrics.Biometric/2989635787",
		"com.cronometer.shared.entries.models.Day/782579793",
		"{}",
		"java.lang.Integer/3438268394",
	}
	reading := []string{
		"1", "2", // ArrayList, size 2
		// entry 1: value, Day(d,m,y), null obj, long id, composite, ints..., new Integer(0), ..., metric, user
		"2", "180.5", "3", "9", "3", "2026", "0", `"AAAAAB"`, "4", "1", "0", "5", "0", "0", "5", "0", "0", "0", "2", "1000001",
		// entry 2: same, but the Integer is a back-reference (-4) to entry 1's
		"2", "15.5", "3", "1", "6", "2025", "0", `"AAAAAC"`, "4", "8", "0", "65546", "0", "0", "-4", "0", "0", "13", "1000001",
	}
	r := gwtOK(t, reading, strs)
	got, err := ParseRecentBiometrics(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 entries, got %d: %+v", len(got), got)
	}
	if got[0].Value != 180.5 || got[0].Date != "2026-03-09" || got[0].BiometricID != "AAAAAB" || got[0].MetricID != 1 || got[0].UnitID != 2 || got[0].Flags != 5 || got[0].Composite != "" {
		t.Errorf("entry 1 wrong: %+v", got[0])
	}
	if got[1].Value != 15.5 || got[1].Date != "2025-06-01" || got[1].BiometricID != "AAAAAC" || got[1].MetricID != 8 || got[1].UnitID != 13 || got[1].Flags != 65546 {
		t.Errorf("entry 2 wrong: %+v", got[1])
	}
}

func TestParseRecentBiometricsEmpty(t *testing.T) {
	r := gwtOK(t, []string{"1", "0"}, []string{"java.util.ArrayList/4159755760"})
	got, err := ParseRecentBiometrics(r)
	if err != nil || len(got) != 0 {
		t.Fatalf("want empty, got %+v %v", got, err)
	}
}

func TestParseSettingsLiveShape(t *testing.T) {
	strs := []string{
		"java.util.HashMap/1797211028", // 1
		"java.lang.String/2004016611",  // 2
		"macroProtein",                 // 3
		"30",                           // 4
		"macroCarbs",                   // 5
		"40",                           // 6
		"macroLipids",                  // 7
		"macro.keto.level",             // 8
		"Moderate",                     // 9
		"weightUnit",                   // 10
		"Pounds",                       // 11
	}
	// HashMap of 5 entries; each entry is String-type key-ref String-type value-ref.
	reading := []string{"1", "5",
		"2", "3", "2", "4",
		"2", "5", "2", "6",
		"2", "7", "2", "4", // value shares the "30" string
		"2", "8", "2", "9",
		"2", "10", "2", "11",
	}
	r := gwtOK(t, reading, strs)
	got := ParseSettings(r, MacroRatioKeys...)
	want := map[string]string{"macroProtein": "30", "macroCarbs": "40", "macroLipids": "30", "macro.keto.level": "Moderate"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
	if _, ok := got["weightUnit"]; ok {
		t.Errorf("unrequested key returned")
	}
}

func TestParseDiaryGroupsNoCustomKeys(t *testing.T) {
	r := gwtOK(t, []string{"1", "0"}, []string{"java.util.HashMap/1797211028"})
	if g := ParseDiaryGroups(r); len(g) != 0 {
		t.Fatalf("want no groups from settings, got %+v", g)
	}
	d := DefaultDiaryGroups()
	// Verified live 2026-11-23 on an account with no DGnn keys: groups 0-4
	// export as Uncategorized, Breakfast, Lunch, Dinner, Snacks.
	if len(d) != 5 || d[0].Name != "Uncategorized" || d[0].WireIndex != 0 || d[1].Name != "Breakfast" || d[1].WireIndex != 1 || d[4].Name != "Snacks" || d[4].WireIndex != 4 || d[0].Source != "default" {
		t.Fatalf("defaults wrong: %+v", d)
	}
}

func TestParseFoodMeasuresLiveShape(t *testing.T) {
	strs := []string{
		"com.cronometer.shared.foods.models.Food/1",         // 1
		"java.util.ArrayList/4159755760",                    // 2
		"com.cronometer.shared.foods.models.FoodMeasures/2", // 3
		"com.cronometer.shared.foods.models.Measure/3",      // 4
		"cup",                          // 5
		"java.util.HashMap/1797211028", // 6
		"com.cronometer.shared.foods.models.Measure$Type/4", // 7
		"oz",                                                           // 8
		"en", "English", "https://example.invalid/us.png", "Test Food", // 9-12
	}
	reading := []string{
		"1", "4", "3", "0", "0", "900001", // Food header with a stray 4 (== Measure type ref) that must be ignored
		"3", "500002", "2", "2", // FoodMeasures, default measure, ArrayList size 2
		"4", "1.0", "0", "900001", "0", "500002", "0", "5", "6", "0", "7", "0", "240.5", // cup: new HashMap, new Measure$Type
		"4", "1.0", "0", "900001", "0", "500003", "0", "8", "6", "0", "-4", "28.35", // oz: Measure$Type back-ref
	}
	r := gwtOK(t, reading, strs)
	got := ParseFoodMeasures(r, 900001)
	if len(got) != 2 {
		t.Fatalf("want 2 measures, got %+v", got)
	}
	if got[0].MeasureID != 500002 || got[0].Description != "cup" || got[0].WeightGrams != 240.5 || got[0].Amount != 1 {
		t.Errorf("cup wrong: %+v", got[0])
	}
	if got[1].MeasureID != 500003 || got[1].Description != "oz" || got[1].WeightGrams != 28.35 {
		t.Errorf("oz wrong: %+v", got[1])
	}
	if n := FoodDisplayName(r); n != "Test Food" {
		t.Errorf("name = %q", n)
	}
}

func TestParseExportCSVLiveTypes(t *testing.T) {
	daily := "Date,Energy (kcal),Completed\n2026-01-01,2000.5,false\n2026-01-02,1800,true\n"
	rows, _, err := ParseExportCSV(daily, false)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0]["completed"] != false || rows[1]["completed"] != true {
		t.Errorf("completed not bool: %#v %#v", rows[0]["completed"], rows[1]["completed"])
	}
	bio := "Day,Group,Metric,Unit,Amount\n2026-01-01,,Weight,lbs,170.2\n"
	rows, _, _ = ParseExportCSV(bio, false)
	if rows[0]["amount"] != 170.2 {
		t.Errorf("biometric amount not numeric: %#v", rows[0]["amount"])
	}
	serv := "Day,Group,Food Name,Amount,Category\n2026-01-01,Breakfast,Oats,1.00 cup,Cereal\n"
	rows, _, _ = ParseExportCSV(serv, false)
	if rows[0]["amount"] != "1.00 cup" {
		t.Errorf("serving amount should stay text: %#v", rows[0]["amount"])
	}
}

// getFood(8272053) "Quick Add, Calorie" (a public CRDB system food, no
// personal data) captured live 2026-10-22 from web build
// 49EC9EA56557AB0E7F0BB7B18425243D, where Food's CRC changed to 3482863798 and
// it lost an int field. v0.4.2 failed with "GWT decode: expected int".
const liveGetFoodQuickAddCalorie2026_10_22 = `//OK[0,0,43,89058940,42,41,40,39,38,18,17,71583061,37,36,35,34,33,18,17,62841454,32,31,30,29,28,18,17,49911976,27,26,25,24,23,18,17,8688384,22,20,21,20,19,18,17,5,2,0,16,15,0,0,8,-14,-1205,0.0,13,-1205,12,-14,-221,0.0,13,-221,12,-14,-205,0.0,13,-205,12,-14,-204,0.0,13,-204,12,-14,-203,0.0,13,-203,12,0,14,208,1.0,13,208,12,6,8,0,11,10,100.0,2,9,0,8,7,0,21137918,0,8272053,0,1.0,6,1,2,21137918,5,"aEhn0sQ",0,4,0,8272053,0,3,0,0,2,0,0,1,["com.cronometer.shared.foods.models.Food/3482863798","java.util.ArrayList/4159755760","","com.cronometer.shared.foods.NutritionLabelType/1598919019","com.cronometer.shared.foods.models.FoodMeasures/2106205728","com.cronometer.shared.foods.models.Measure/1979099908","kcal","java.util.HashMap/1797211028","com.cronometer.shared.foods.models.Measure$Type/2365167904","com.cronometer.shared.foods.models.NutrientMap/168231382","com.cronometer.shared.foods.models.NutrientMap$NutrientFilter/1990310964","java.lang.Integer/3438268394","com.cronometer.shared.foods.models.Nutrient/331784102","com.cronometer.shared.foods.models.Nutrient$Type/4187872513","CRDB","java.util.HashSet/3273092938","com.cronometer.shared.foods.models.Translation/4034452093","com.cronometer.shared.user.models.Language/1257207975","en","English","https://cdn1.cronometer.com/media/flags/us.png","Quick Add, Calorie","fr","French","https://cdn1.cronometer.com/media/flags/fr.png","Français","Ajout rapide, Calorie","de","German","https://cdn1.cronometer.com/media/flags/de.png","Deutsch","Schneller Eintrag, Kalorie","es","Spanish","https://cdn1.cronometer.com/media/flags/es.png","Español","Añadido rápido, calorías","pt","Portuguese","https://cdn1.cronometer.com/media/flags/pt.png","Português","Adição rápida, caloria","com.cronometer.shared.foods.FoodType/2323555378"],0,7]`

func TestDecodeLiveFoodAfterOct2026Build(t *testing.T) {
	r, err := DecodeResponse(liveGetFoodQuickAddCalorie2026_10_22)
	if err != nil {
		t.Fatal(err)
	}
	v, err := DecodeValue(r)
	if err != nil {
		t.Fatalf("decode Food: %v", err)
	}
	f, ok := v.(Obj)
	if !ok || f.Int(6) != 8272053 {
		t.Fatalf("food: %#v", v)
	}
	ms := FoodMeasures(f)
	if len(ms) != 1 || ms[0].Name != "kcal" || ms[0].ID != 21137918 || ms[0].GramsPerOne != 100 || !ms[0].Default {
		t.Fatalf("measures: %+v", ms)
	}
}
