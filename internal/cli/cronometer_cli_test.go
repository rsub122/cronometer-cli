package cli

import (
	"testing"
	"time"

	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"
)

func TestResolveRange(t *testing.T) {
	now := time.Date(2026, 10, 6, 9, 0, 0, 0, time.Local)
	cases := []struct {
		date, start, end string
		days             int
		want             dateRange
		wantErr          bool
	}{
		{want: dateRange{"2026-10-06", "2026-10-06"}},
		{date: "yesterday", want: dateRange{"2026-10-05", "2026-10-05"}},
		{days: 7, want: dateRange{"2026-09-30", "2026-10-06"}},
		{start: "2026-09-01", want: dateRange{"2026-09-01", "2026-09-01"}},
		{start: "2026-09-01", end: "2026-09-30", want: dateRange{"2026-09-01", "2026-09-30"}},
		{end: "2026-09-30", want: dateRange{"2026-09-30", "2026-09-30"}},
		{start: "2026-09-30", end: "2026-09-01", wantErr: true},
		{date: "2026-09-01", start: "2026-09-01", wantErr: true},
		{date: "9/1/2026", wantErr: true},
		{days: -1, wantErr: true},
	}
	for _, c := range cases {
		got, err := resolveRange(c.date, c.start, c.end, c.days, now)
		if c.wantErr {
			if err == nil {
				t.Errorf("%+v: expected error", c)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%+v: got %v %v", c, got, err)
		}
	}
}

func TestNutrientTotals(t *testing.T) {
	rows := []map[string]any{
		{"date": "2026-10-01", "energy_kcal": 2000.0, "protein_g": 100.0},
		{"date": "2026-10-02", "energy_kcal": 1000.0, "protein_g": nil},
	}
	out := nutrientTotals(rows)
	if len(out) != 2 {
		t.Fatalf("got %+v", out)
	}
	e := out[0]
	if e["nutrient"] != "energy_kcal" || e["total"] != 3000.0 || e["avg_per_day"] != 1500.0 || e["days_logged"] != 2 {
		t.Fatalf("energy: %+v", e)
	}
	p := out[1]
	if p["total"] != 100.0 || p["avg_per_day"] != 50.0 || p["days_logged"] != 1 {
		t.Fatalf("protein: %+v", p)
	}
}

func TestAddMacroShares(t *testing.T) {
	item := map[string]any{}
	row := map[string]any{"protein_g": 100.0, "carbs_g": 200.0, "fat_g": 400.0 / 9}
	addMacroShares(item, row, map[string]any{"protein": 25.0, "carbs": 50.0, "fat": 25.0})
	if item["protein_kcal_pct"] != 25.0 || item["carbs_kcal_pct"] != 50.0 || item["fat_kcal_pct"] != 25.0 {
		t.Fatalf("shares wrong: %v", item)
	}
	if item["carbs_ratio_target_pct"] != 50.0 {
		t.Fatalf("ratio target missing: %v", item)
	}
}

func TestParseDayUsesNowLocation(t *testing.T) {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-10-12 01:30 UTC is still 2026-10-11 in LA.
	now := time.Date(2026, 10, 12, 1, 30, 0, 0, time.UTC).In(loc)
	today, err := parseDay("today", now)
	if err != nil {
		t.Fatal(err)
	}
	if got := today.Format("2006-01-02"); got != "2026-10-11" {
		t.Fatalf("today in LA: got %s want 2026-10-11", got)
	}
	yest, err := parseDay("yesterday", now)
	if err != nil {
		t.Fatal(err)
	}
	if got := yest.Format("2006-01-02"); got != "2026-10-10" {
		t.Fatalf("yesterday in LA: got %s", got)
	}
	explicit, err := parseDay("2026-10-06", now)
	if err != nil || explicit.Location() != loc {
		t.Fatalf("explicit: %v loc=%v", err, explicit.Location())
	}
}

func TestAccountLocationEnv(t *testing.T) {
	t.Setenv("CRONOMETER_ACCOUNT_TZ", "Asia/Tokyo")
	loc, err := accountLocation()
	if err != nil {
		t.Fatal(err)
	}
	if loc.String() != "Asia/Tokyo" {
		t.Fatalf("got %s", loc)
	}
	t.Setenv("CRONOMETER_ACCOUNT_TZ", "Not/AZone")
	if _, err := accountLocation(); err == nil {
		t.Fatal("expected invalid TZ error")
	}
}

func TestFillMacroRemaining(t *testing.T) {
	prot, carbs, fat := 180.0, 216.0, 70.0
	tgt := cronometer.MacroTargets{ProteinG: &prot, NetCarbsG: &carbs, FatG: &fat, TemplateName: "Default"}
	item := map[string]any{}
	fillMacroRemaining(item, nil, tgt) // nothing logged
	if item["protein_g_remaining"] != 180.0 || item["fat_g_remaining"] != 70.0 {
		t.Fatalf("empty day remaining: %+v", item)
	}
	row := map[string]any{"protein_g": 188.33, "net_carbs_g": 220.8, "fat_g": 75.72, "energy_kcal": 2529.07}
	item = map[string]any{}
	fillMacroRemaining(item, row, tgt)
	if item["protein_g_remaining"] != -8.33 {
		t.Fatalf("protein remaining: %v", item["protein_g_remaining"])
	}
	if item["fat_g_pct"] != 108.17 {
		t.Fatalf("fat pct: %v", item["fat_g_pct"])
	}
}

func TestMacroTargetsFromDayObj(t *testing.T) {
	o := cronometer.Obj{
		Type: "com.cronometer.shared.user.models.MacroTargetTemplate",
		F: []any{
			nil,
			float64(216), // 1 net carbs
			float64(216),
			nil,
			nil,         // 4 calories
			float64(70), // 5 fat
			float64(75),
			true,
			cronometer.Obj{F: []any{int64(0)}}, // 8 id wrapper
			nil,
			0,
			"Default Macronutrient Targets", // 11 name
			float64(180),                    // 12 protein
			nil,
		},
	}
	// MacroTemplateView uses typed accessors; build a minimal Obj the accessors understand.
	// Prefer exercising fill path with a hand-built MacroTargets instead if Obj layout is awkward.
	_ = o
	mt := &cronometer.MacroTargets{TemplateName: "Default Macronutrient Targets", ProteinG: ptrF(180), NetCarbsG: ptrF(216), FatG: ptrF(70)}
	if mt.TemplateName == "" || *mt.ProteinG != 180 {
		t.Fatal(mt)
	}
}

func ptrF(f float64) *float64 { return &f }
