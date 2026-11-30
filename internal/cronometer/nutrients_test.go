package cronometer

import "testing"

// Fake values; the shape mirrors a live getFood NutrientMap
// ({k: Integer id, v: Nutrient[amount, id, Nutrient$Type]}).
func fakeNutrientFood(pairs ...float64) Obj {
	var es []MapEntry
	for i := 0; i+1 < len(pairs); i += 2 {
		id := int64(pairs[i])
		es = append(es, MapEntry{K: IntegerValue(id), V: Obj{Type: "com.cronometer.shared.foods.models.Nutrient",
			F: []any{pairs[i+1], id, Obj{Type: "com.cronometer.shared.foods.models.Nutrient$Type", F: []any{int64(0)}}}}})
	}
	nm := Obj{Type: "com.cronometer.shared.foods.models.NutrientMap", F: []any{Obj{Type: "com.cronometer.shared.foods.models.NutrientMap$NutrientFilter", F: []any{int64(0)}}, es}}
	return Obj{Type: "com.cronometer.shared.foods.models.Food", F: []any{int64(0), false, nm}}
}

func TestFoodNutrientPer100g(t *testing.T) {
	f := fakeNutrientFood(NutrientEnergyKcal, 89, NutrientWaterG, 74.9)
	if v, ok := FoodNutrientPer100g(f, NutrientEnergyKcal); !ok || v != 89 {
		t.Fatalf("energy = %v %v", v, ok)
	}
	if v, ok := ServingNutrient(f, NutrientEnergyKcal, 118); !ok || v < 105 || v > 105.1 {
		t.Fatalf("118 g energy = %v", v)
	}
	if _, ok := FoodNutrientPer100g(f, 301); ok {
		t.Fatal("missing nutrient must report !ok")
	}
	if _, ok := FoodNutrientPer100g(Obj{Type: "x", F: []any{1}}, NutrientEnergyKcal); ok {
		t.Fatal("no NutrientMap must report !ok")
	}
}

func TestLayoutDrift(t *testing.T) {
	pol := map[string]string{}
	for _, typ := range DecodedTypes {
		if crc, ok := typeCRCs[typ]; ok {
			pol[typ] = typ + "/" + crc
		}
	}
	if d := LayoutDrift(pol); len(d) != 0 {
		t.Fatalf("matching policy reported drift: %v", d)
	}
	pol[tServing] = tServing + "/1"
	d := LayoutDrift(pol)
	if len(d) != 1 || d[0] != tServing+": "+typeCRCs[tServing]+" -> 1" {
		t.Fatalf("drift = %v", d)
	}
	if typeCRCs[tServing] != "2895043750" || Layout(tServing) != "ozzoioidijii" {
		t.Fatalf("Serving layout not regenerated for web build 462A37A7: %s %s", typeCRCs[tServing], Layout(tServing))
	}
}
