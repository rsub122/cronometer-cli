package cli

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
)

// Per-food nutrients (v0.4.10). Since about July 2026 Cronometer's servings
// export carries only Day, Group, Food Name, Amount, Category: the per-food
// nutrient columns are gone (Cronometer support cites "updated data-sharing
// requirements from our nutrition data providers"; checked live 2026-11-16).
// Anything that summed those columns silently got 0. These helpers detect the
// missing columns (so totals become null plus a warning, never 0) and rebuild
// energy/protein per serving from getDayInfo + food lookup (grams x per-100 g).

// servingsNutrientWarning is printed (stderr, "warning:" so MCP passes it on)
// when a servings export has no nutrient columns.
const servingsNutrientWarning = "warning: Cronometer's servings export has no per-food nutrient columns (only Day, Group, Food Name, Amount, Category since July 2026); per-food kcal/protein are null, not 0. Use 'diary find-food --rebuild-nutrients' (getDayInfo + food lookup) for per-food totals, or 'nutrition daily' for day totals."

// servingsNutrientKeys are header keys (snake_case or raw) that mean the
// export still carries per-food nutrients.
var servingsNutrientKeys = []string{"energy_kcal", "Energy (kcal)", "protein_g", "Protein (g)"}

// servingsHasNutrients reports whether a servings export header has nutrient
// columns. An empty header (empty export) counts as "unknown" -> false, ok=false.
func servingsHasNutrients(header []string) (has bool, known bool) {
	if len(header) == 0 {
		return false, false
	}
	for _, h := range header {
		for _, k := range servingsNutrientKeys {
			if strings.EqualFold(strings.TrimSpace(h), k) {
				return true, true
			}
		}
	}
	return false, true
}

// foodFreq is one food in the find-food ranking.
type foodFreq struct {
	FoodName   string
	Count      int
	FirstDay   string
	LastDay    string
	EnergyKcal float64
	ProteinG   float64
	// missing counts servings whose nutrients were unknown; any > 0 makes
	// the totals null (a partial sum would look like a real number).
	missingKcal    int
	missingProtein int
	daySet         map[string]struct{}
}

// foodServing is one logged serving as find-food sees it, from either source.
type foodServing struct {
	Day     string
	Name    string
	FoodID  int64
	Grams   float64
	Kcal    *float64
	Protein *float64
}

// aggregateFoodServings ranks servings by food name (case-insensitive),
// keeping only names containing q (lowercase). source is "export" or "rpc"
// and is reported per row; nil nutrients make that food's total null.
func aggregateFoodServings(servings []foodServing, q string, limit int, source string) []map[string]any {
	byName := map[string]*foodFreq{}
	for _, s := range servings {
		name := strings.TrimSpace(s.Name)
		if name == "" || name == "<nil>" {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(name), q) {
			continue
		}
		key := strings.ToLower(name)
		a := byName[key]
		if a == nil {
			a = &foodFreq{FoodName: name, daySet: map[string]struct{}{}}
			byName[key] = a
		}
		a.Count++
		if day := strings.TrimSpace(s.Day); day != "" && day != "<nil>" {
			a.daySet[day] = struct{}{}
			if a.FirstDay == "" || day < a.FirstDay {
				a.FirstDay = day
			}
			if a.LastDay == "" || day > a.LastDay {
				a.LastDay = day
			}
		}
		if s.Kcal != nil {
			a.EnergyKcal += *s.Kcal
		} else {
			a.missingKcal++
		}
		if s.Protein != nil {
			a.ProteinG += *s.Protein
		} else {
			a.missingProtein++
		}
	}
	out := make([]map[string]any, 0, len(byName))
	for _, a := range byName {
		row := map[string]any{
			"food_name": a.FoodName, "count": a.Count, "days": len(a.daySet),
			"first_day": a.FirstDay, "last_day": a.LastDay,
			"energy_kcal_total": nil, "protein_g_total": nil, "nutrients_source": nil,
		}
		if a.missingKcal == 0 {
			row["energy_kcal_total"] = round1(a.EnergyKcal)
		}
		if a.missingProtein == 0 {
			row["protein_g_total"] = round1(a.ProteinG)
		}
		if a.missingKcal == 0 || a.missingProtein == 0 {
			row["nutrients_source"] = source
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		ci, _ := out[i]["count"].(int)
		cj, _ := out[j]["count"].(int)
		if ci != cj {
			return ci > cj
		}
		ni, _ := out[i]["food_name"].(string)
		nj, _ := out[j]["food_name"].(string)
		return ni < nj
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// exportFoodServings turns servings-export rows into foodServings. When the
// export has no nutrient columns every serving's nutrients are nil (unknown),
// never 0. A blank cell in an export that has the column is also unknown.
func exportFoodServings(rows []map[string]any, hasNutrients bool) []foodServing {
	out := make([]foodServing, 0, len(rows))
	for _, row := range rows {
		s := foodServing{
			Day:  strings.TrimSpace(fmt.Sprint(firstOf(row, "day", "Day", "date", "Date"))),
			Name: strings.TrimSpace(fmt.Sprint(firstOf(row, "food_name", "Food Name"))),
		}
		if hasNutrients {
			s.Kcal = cellFloat(firstOf(row, "energy_kcal", "Energy (kcal)"))
			s.Protein = cellFloat(firstOf(row, "protein_g", "Protein (g)"))
		}
		out = append(out, s)
	}
	return out
}

// cellFloat is a CSV cell as a number, or nil when blank/unparseable.
func cellFloat(v any) *float64 {
	switch x := v.(type) {
	case nil:
		return nil
	case float64:
		return &x
	case int64:
		f := float64(x)
		return &f
	case int:
		f := float64(x)
		return &f
	}
	s := strings.TrimSpace(fmt.Sprint(v))
	if s == "" || s == "<nil>" {
		return nil
	}
	var f float64
	if _, err := fmt.Sscan(s, &f); err != nil {
		return nil
	}
	return &f
}

// rpcFoodInfo is what one food lookup gives the rebuild.
type rpcFoodInfo struct {
	Name       string
	KcalPer100 *float64
	ProtPer100 *float64
}

// foodInfoFromFood reads a food's name and kcal/protein per 100 g (REST
// food route). Nutrients stay nil (unknown, never 0) when the answer had no
// nutrient list.
func foodInfoFromFood(id int64, f *cronometer.Food) rpcFoodInfo {
	fi := rpcFoodInfo{Name: fmt.Sprintf("food %d", id)}
	if names := f.EnglishNames(); len(names) > 0 {
		fi.Name = names[0]
	}
	if f == nil || !f.HasNutrients {
		return fi // nutrients unknown (nil), never 0
	}
	// The nutrient list is sparse: no entry means none of that nutrient.
	kcal, _ := f.NutrientPer100g(cronometer.NutEnergy)
	prot, _ := f.NutrientPer100g(cronometer.NutProtein)
	fi.KcalPer100, fi.ProtPer100 = &kcal, &prot
	return fi
}

// rpcServing scales a food's per-100 g nutrients to one serving's grams.
func rpcServing(day string, foodID int64, grams float64, fi rpcFoodInfo) foodServing {
	s := foodServing{Day: day, Name: fi.Name, FoodID: foodID, Grams: grams}
	if fi.KcalPer100 != nil {
		v := *fi.KcalPer100 * grams / 100
		s.Kcal = &v
	}
	if fi.ProtPer100 != nil {
		v := *fi.ProtPer100 * grams / 100
		s.Protein = &v
	}
	return s
}

// dayCheck compares one day's rebuilt servings with Cronometer's day total.
type dayCheck struct {
	Date        string   `json:"date"`
	RebuiltKcal *float64 `json:"rebuilt_kcal"`
	TotalKcal   *float64 `json:"day_total_kcal"`
	DiffKcal    *float64 `json:"diff_kcal"`
	Match       bool     `json:"match"`
	Reason      string   `json:"reason,omitempty"`
}

// verifyTolerance: a day matches when |rebuilt - total| <= max(5 kcal, 2%).
// Rounding in Cronometer's per-100 g values and day totals stays well inside it.
func verifyTolerance(total float64) float64 {
	return math.Max(5, math.Abs(total)*0.02)
}

// verifyRebuilt checks every day's sum of rebuilt serving kcal (ALL foods,
// not just the --query matches) against the day energy_kcal (getTotalNutrients or the daily-summary export).
// totals maps date -> energy_kcal; a day absent from totals with no
// servings is skipped (nothing logged).
func verifyRebuilt(all []foodServing, totals map[string]*float64, days []string) []dayCheck {
	sum := map[string]float64{}
	unknown := map[string]int{}
	seen := map[string]bool{}
	for _, s := range all {
		seen[s.Day] = true
		if s.Kcal == nil {
			unknown[s.Day]++
			continue
		}
		sum[s.Day] += *s.Kcal
	}
	var out []dayCheck
	for _, d := range days {
		t, hasTotal := totals[d]
		if !seen[d] && (!hasTotal || t == nil || *t == 0) {
			continue
		}
		c := dayCheck{Date: d}
		if unknown[d] == 0 {
			v := round1(sum[d])
			c.RebuiltKcal = &v
		}
		if hasTotal && t != nil {
			v := round1(*t)
			c.TotalKcal = &v
		}
		switch {
		case c.RebuiltKcal == nil:
			c.Reason = fmt.Sprintf("%d serving(s) with no kcal from the food lookup", unknown[d])
		case c.TotalKcal == nil:
			c.Reason = "no day total for this day"
		default:
			diff := round1(*c.RebuiltKcal - *c.TotalKcal)
			c.DiffKcal = &diff
			c.Match = math.Abs(diff) <= verifyTolerance(*c.TotalKcal)
			if !c.Match {
				c.Reason = "rebuilt servings do not add up to the day total"
			}
		}
		out = append(out, c)
	}
	return out
}

// verifySummary is the one-line stderr summary of a verification pass.
func verifySummary(checks []dayCheck) string {
	matched, unknown, maxDiff := 0, 0, 0.0
	var bad []string
	for _, c := range checks {
		switch {
		case c.Match:
			matched++
		case c.DiffKcal == nil:
			unknown++
			bad = append(bad, c.Date)
		default:
			bad = append(bad, c.Date)
		}
		if c.DiffKcal != nil && math.Abs(*c.DiffKcal) > maxDiff {
			maxDiff = math.Abs(*c.DiffKcal)
		}
	}
	if len(checks) == 0 {
		return "hint: nutrients rebuilt from getDayInfo + food lookup; no logged days to check against the day totals"
	}
	if len(bad) == 0 {
		return fmt.Sprintf("hint: nutrients rebuilt from getDayInfo + food lookup; %d/%d day(s) match the day kcal totals (max diff %g kcal)", matched, len(checks), round1(maxDiff))
	}
	if len(bad) > 5 {
		bad = append(bad[:5], "...")
	}
	return fmt.Sprintf("warning: nutrients rebuilt from getDayInfo + food lookup; only %d/%d day(s) match the day kcal totals (%d could not be checked; max diff %g kcal; see %s). Per-food totals may be incomplete (foods the food lookup cannot read).", matched, len(checks), unknown, round1(maxDiff), strings.Join(bad, ", "))
}
