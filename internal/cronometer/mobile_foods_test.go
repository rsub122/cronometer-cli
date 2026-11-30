package cronometer

import (
	"context"
	"errors"
	"math"
	"testing"
)

func TestCustomFoodNutrientsPer100g(t *testing.T) {
	in := CustomFoodInput{Name: "x", ServingGrams: 50, Calories: 200, ProteinG: 10, FatG: 5, CarbsG: 20, FiberG: 4}
	if err := in.Validate(); err != nil {
		t.Fatal(err)
	}
	got := map[int64]float64{}
	for _, r := range CustomFoodNutrients(in) {
		got[r["id"].(int64)] = r["amount"].(float64)
	}
	want := map[int64]float64{NutEnergy: 400, NutProtein: 20, NutFat: 10, NutCarbs: 40, NutFiber: 8, NutNetCarbs: 32, -203: 20, -204: 10, -205: 40, -221: 0}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("nutrient %d = %v want %v", id, got[id], w)
		}
	}
	bad := in
	bad.FiberG = 30
	if bad.Validate() == nil {
		t.Error("fiber > carbs accepted")
	}
	bad = in
	bad.Extra = map[int64]float64{NutProtein: 1}
	if bad.Validate() == nil {
		t.Error("reserved extra nutrient accepted")
	}
}

func TestBuildRecipeCookedWeight(t *testing.T) {
	foods := []map[string]any{
		{"id": 1.0, "measures": []any{map[string]any{"id": 9.0, "name": "g", "value": 1.0}}, "translations": []any{map[string]any{"translationId": 5.0}},
			"nutrients": []any{map[string]any{"id": 208.0, "amount": 100.0}, map[string]any{"id": 203.0, "amount": 20.0}}},
		{"id": 2.0, "defaultMeasureId": 4.0, "measures": []any{map[string]any{"id": 4.0, "name": "cup", "value": 158.0}, map[string]any{"id": 3.0, "name": "g", "value": 1.0}}, "nutrients": []any{map[string]any{"id": 208.0, "amount": 50.0}}},
	}
	in := RecipeInput{Name: "r", Ingredients: []RecipeIngredient{{FoodID: 1, Grams: 600}, {FoodID: 2, Grams: 400}}, ServingGrams: 250}
	p, err := BuildRecipe(in, foods, 0)
	if err != nil {
		t.Fatal(err)
	}
	// batch kcal = 600 + 200 = 800 over 1000 g → 80 kcal/100 g; 250 g serving = 200 kcal
	if p.RawGrams != 1000 || p.BatchGrams != 1000 || p.PerServing["kcal"] != 200 || p.PerServing["protein_g"] != 30 {
		t.Fatalf("plan %+v", p)
	}
	ns := p.Doc["nutrients"].([]any)
	for _, n := range ns {
		r := n.(map[string]any)
		if r["id"].(int64) == 208 && math.Abs(r["amount"].(float64)-80) > 1e-9 {
			t.Fatalf("kcal/100g %v", r["amount"])
		}
	}
	ms := p.Doc["measures"].([]any)
	if ms[3].(map[string]any)["value"].(float64) != 1000 || ms[0].(map[string]any)["value"].(float64) != 250 {
		t.Fatalf("measures %v", ms)
	}
	rows := p.Doc["ingredients"].([]any)
	if r := rows[0].(map[string]any); r["measureId"].(int64) != 9 || r["translationId"].(int64) != 5 {
		t.Fatalf("row %v", r)
	}
	if r := rows[1].(map[string]any); r["measureId"].(int64) != 3 {
		t.Fatalf("row %v", r)
	}
	noG := []map[string]any{{"id": 8.0, "measures": []any{map[string]any{"id": 1.0, "name": "serving", "type": "Atomic", "value": 50.0}}}}
	if _, err := BuildRecipe(RecipeInput{Name: "r", Ingredients: []RecipeIngredient{{FoodID: 8, Grams: 1}}}, noG, 0); err == nil {
		t.Fatal("ingredient without a g measure accepted")
	}
	if _, err := BuildRecipe(RecipeInput{Name: "r", Ingredients: []RecipeIngredient{{FoodID: 7, Grams: 1}}}, foods, 0); err == nil {
		t.Fatal("missing ingredient accepted")
	}
}

func TestMobileWritesRefusedReadOnly(t *testing.T) {
	t.Setenv(ReadOnlyEnv, "1")
	called := false
	m := mobileServer(t, func(b map[string]any) map[string]any {
		called = true
		return map[string]any{"result": "SUCCESS", "id": 1.0}
	})
	_, err := m.AddFood(context.Background(), &MobileSession{UserID: 1, SessionKey: "k"}, map[string]any{"name": "x"})
	if !errors.Is(err, ErrReadOnly) || called {
		t.Fatalf("err=%v called=%v", err, called)
	}
	if _, _, err := m.MyFoods(context.Background(), &MobileSession{UserID: 1, SessionKey: "k"}); err != nil {
		t.Fatalf("read refused: %v", err)
	}
}

func TestAddFoodFailSurfaces(t *testing.T) {
	m := mobileServer(t, func(b map[string]any) map[string]any { return map[string]any{"result": "FAIL", "error": "bad food"} })
	_, err := m.AddFood(context.Background(), &MobileSession{UserID: 1, SessionKey: "k"}, map[string]any{})
	var ae *MobileAPIError
	if !errors.As(err, &ae) {
		t.Fatalf("got %v", err)
	}
}
