package cli

import (
	"fmt"
	"math"

	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"
)

// Cronometer's protein/carbs/fat Quick Add foods carry their own energy.
const (
	kcalPerGramProtein = 4.0
	kcalPerGramCarbs   = 4.0
	kcalPerGramFat     = 9.0
)

type quickAddSpec struct {
	Macro  string
	FoodID int64
	Amount float64
	Unit   string // "g" for macros, "kcal" for the calorie item
}

type quickAddPlan struct {
	Specs                []quickAddSpec
	Protein, Carbs, Fat  float64
	MacroKcal, ExtraKcal float64
	Warning              string
}

func (p quickAddPlan) Totals() map[string]any {
	return map[string]any{
		"protein_g": p.Protein, "carbs_g": p.Carbs, "fat_g": p.Fat,
		"macro_kcal": p.MacroKcal, "extra_kcal": p.ExtraKcal,
		"total_kcal": round2(p.MacroKcal + p.ExtraKcal),
	}
}

// quickAddMacroKcal is the energy Cronometer attributes to macro Quick Adds.
func quickAddMacroKcal(protein, carbs, fat float64) float64 {
	return round2(kcalPerGramProtein*protein + kcalPerGramCarbs*carbs + kcalPerGramFat*fat)
}

// planQuickAdd turns quick-add flags into the servings to log. calories is
// extra kcal on top of the macros; totalCalories (when set) is the desired
// total, so only the remainder after the macro kcal is logged.
func planQuickAdd(protein, carbs, fat, calories, totalCalories float64, caloriesSet, totalSet bool) (quickAddPlan, error) {
	var p quickAddPlan
	for _, v := range []float64{protein, carbs, fat, calories, totalCalories} {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return p, fmt.Errorf("quick-add amounts must be finite and >= 0")
		}
	}
	if caloriesSet && totalSet {
		return p, fmt.Errorf("pass --calories (extra kcal on top of macros) or --total-calories (total kcal), not both")
	}
	p.Protein, p.Carbs, p.Fat = protein, carbs, fat
	p.MacroKcal = quickAddMacroKcal(protein, carbs, fat)
	hasMacros := protein > 0 || carbs > 0 || fat > 0
	extra := calories
	if totalSet {
		if totalCalories <= 0 {
			return p, fmt.Errorf("--total-calories must be > 0")
		}
		extra = round2(totalCalories - p.MacroKcal)
		if extra < 0 {
			return p, fmt.Errorf("--total-calories %g is less than the %g kcal already implied by the macros (4*protein + 4*carbs + 9*fat); raise it or drop it", totalCalories, p.MacroKcal)
		}
	}
	p.ExtraKcal = extra
	if protein > 0 {
		p.Specs = append(p.Specs, quickAddSpec{"protein", quickAddProteinFoodID, protein, "g"})
	}
	if carbs > 0 {
		p.Specs = append(p.Specs, quickAddSpec{"carbs", quickAddCarbsFoodID, carbs, "g"})
	}
	if fat > 0 {
		p.Specs = append(p.Specs, quickAddSpec{"fat", quickAddFatFoodID, fat, "g"})
	}
	if extra > 0 {
		p.Specs = append(p.Specs, quickAddSpec{"calories", quickAddCalorieFoodID, extra, "kcal"})
	}
	if len(p.Specs) == 0 {
		return p, fmt.Errorf("pass at least one of --protein, --carbs/--carbohydrate, --fat, --calories, --total-calories (> 0)")
	}
	if !totalSet && calories > 0 && hasMacros {
		p.Warning = fmt.Sprintf("warning: --calories %g is logged ON TOP of the %g kcal implied by the macros (4/4/9 per g), so this logs %g kcal total; use --total-calories %g if %g was meant as the total",
			calories, p.MacroKcal, round2(p.MacroKcal+calories), calories, calories)
	}
	return p, nil
}

// quickAddEntryView reports a quick-add serving in its real unit: grams for
// protein/carbs/fat, kcal for the calorie item. wire_grams is the raw serving
// weight sent to Cronometer (the Calorie food's measure is not 1 g/kcal).
func quickAddEntryView(sp quickAddSpec, m cronometer.Measure, wireGrams float64, id string) map[string]any {
	v := map[string]any{
		"macro": sp.Macro, "food_id": sp.FoodID, "amount": sp.Amount, "unit": sp.Unit,
		"id": id, "measure": m.Name, "measure_id": m.ID, "wire_grams": wireGrams,
	}
	switch sp.Unit {
	case "kcal":
		v["kcal"] = sp.Amount
	default:
		v["grams"] = sp.Amount
		var k float64
		switch sp.Macro {
		case "protein":
			k = kcalPerGramProtein
		case "carbs":
			k = kcalPerGramCarbs
		case "fat":
			k = kcalPerGramFat
		}
		v["kcal"] = round2(k * sp.Amount)
	}
	return v
}
