package cronometer

// Nutrient ids Cronometer uses in a Food's NutrientMap (USDA numbering).
const (
	NutrientEnergyKcal = 208
	NutrientWaterG     = 255
)

// FoodNutrientPer100g returns a decoded Food's amount of one nutrient per
// 100 g (the basis of the NutrientMap; live CRDB "Calorie" Quick Add food:
// 1 kcal per 100 g, so 110 kcal is logged as 11000 g). The NutrientMap is
// found by type, not index. ok is false when the food has no entry for it.
func FoodNutrientPer100g(food Obj, nutrientID int64) (float64, bool) {
	for _, v := range food.F {
		nm, is := v.(Obj)
		if !is || nm.Type != "com.cronometer.shared.foods.models.NutrientMap" {
			continue
		}
		entries, _ := nm.Field(1).([]MapEntry)
		for _, e := range entries {
			n, ok := e.V.(Obj)
			if !ok || n.Int(1) != nutrientID {
				continue
			}
			return n.Float(0), true
		}
		return 0, false
	}
	return 0, false
}

// ServingNutrient is the amount of a nutrient in grams g of a food.
func ServingNutrient(food Obj, nutrientID int64, grams float64) (float64, bool) {
	per100, ok := FoodNutrientPer100g(food, nutrientID)
	if !ok {
		return 0, false
	}
	return per100 * grams / 100, true
}

// FoodHasNutrientMap reports whether a decoded Food carries a NutrientMap.
// The map is sparse: a food that has one but no entry for a nutrient has
// none of it (live 2026-11-16: supplements have no energy entry), so callers
// can read a missing entry as 0 only when this is true.
func FoodHasNutrientMap(food Obj) bool {
	for _, v := range food.F {
		if nm, is := v.(Obj); is && nm.Type == "com.cronometer.shared.foods.models.NutrientMap" {
			return true
		}
	}
	return false
}
