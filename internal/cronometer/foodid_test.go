package cronometer

import "testing"

// liveWaterShape mirrors the getDrinkingWater Food decoded live on
// 2026-10-26 (Food CRC 3482863798): id at field 6, null at 7, FoodMeasures
// at 10, every Measure carrying the food id at field 2. Values are copied
// from Cronometer's public CRDB Water food, not user data.
func liveWaterShape(id int64, measureBackRef int64) Obj {
	f := NewObj("com.cronometer.shared.foods.models.Food")
	f.F[0], f.F[1], f.F[2], f.F[3], f.F[4], f.F[5], f.F[6], f.F[7] = int64(0), false, []any{}, int64(4), "", int64(0), id, nil
	m := NewObj("com.cronometer.shared.foods.models.Measure")
	m.F[0], m.F[1], m.F[2], m.F[3], m.F[4], m.F[6], m.F[7], m.F[9] = float64(1), false, measureBackRef, false, int64(75114654), "mL", []any{}, float64(1)
	f.F[10] = Obj{Type: "com.cronometer.shared.foods.models.FoodMeasures", F: []any{int64(75114654), []any{m}}}
	return f
}

func TestFoodIDLiveLayout(t *testing.T) {
	w := liveWaterShape(27536487, 27536487)
	if got := FoodID(w); got != 27536487 {
		t.Fatalf("FoodID = %d, want 27536487", got)
	}
	// Regression (v0.4.3 water add): the pre-2026-10 index 7 is now null.
	if w.Int(7) != 0 {
		t.Fatalf("field 7 should be empty in the new layout, got %d", w.Int(7))
	}
}

func TestFoodIDFallbacks(t *testing.T) {
	// Measure back-reference wins even if Food's own layout moves again.
	if got := FoodID(liveWaterShape(0, 555)); got != 555 {
		t.Fatalf("measure back-ref: got %d", got)
	}
	// No back-reference: fall back to field 6.
	if got := FoodID(liveWaterShape(777, 0)); got != 777 {
		t.Fatalf("field fallback: got %d", got)
	}
	// Nothing decodable: 0, which callers must reject.
	if got := FoodID(liveWaterShape(0, 0)); got != 0 {
		t.Fatalf("undecodable: got %d", got)
	}
	if got := FoodID(Obj{}); got != 0 {
		t.Fatalf("empty: got %d", got)
	}
}

func TestFoodEnglishNamesAndGramMeasure(t *testing.T) {
	lang := func(c string) Obj {
		return Obj{Type: "com.cronometer.shared.user.models.Language", F: []any{c, c, "", c}}
	}
	tr := func(c, n string) Obj {
		return Obj{Type: "com.cronometer.shared.foods.models.Translation", F: []any{lang(c), n, int64(1)}}
	}
	f := NewObj("com.cronometer.shared.foods.models.Food")
	f.F[4] = "fruit, banana, fresh or ripe"
	f.F[16] = []any{tr("fr", "Banane, Crue"), tr("en", "Banana, Fresh"), tr("en", "Bananas, Raw"), tr("en", "Banana, Fresh")}
	got := FoodEnglishNames(f)
	if len(got) != 2 || got[0] != "Banana, Fresh" || got[1] != "Bananas, Raw" {
		t.Fatalf("FoodEnglishNames = %v", got)
	}
	if !IsGramMeasure(Measure{Name: "g", GramsPerOne: 1}) || IsGramMeasure(Measure{Name: "medium", GramsPerOne: 118}) || IsGramMeasure(Measure{Name: "g", GramsPerOne: 100}) {
		t.Fatal("IsGramMeasure")
	}
}
