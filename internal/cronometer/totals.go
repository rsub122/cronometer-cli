package cronometer

import (
	"context"
	"fmt"
	"sort"
)

// Day totals without an export (v0.4.11). getTotalNutrients is the read RPC
// the web app uses for a day's nutrient panel; it returns a
// NutritionReportContext whose field 6 is a HashMap<Integer, Double> of
// nutrient id -> amount for the range. Live 2026-11-19: for one day its
// values match the daily-summary export to the export's 2 decimals on all
// 64 numeric columns. It spends no export.

// DailySummaryColumns maps getTotalNutrients nutrient ids to the snake_case
// keys `nutrition daily` emits for the daily-summary export, so the RPC and
// export paths produce the same rows. Matched by value against the export
// for the same day (live 2026-11-19); ties (several nutrients at 0, or two
// ids with the same value) resolved with the USDA numbering.
var DailySummaryColumns = map[int64]string{
	208: "energy_kcal", 203: "protein_g", 205: "carbs_g", -1205: "net_carbs_g", 204: "fat_g", 291: "fiber_g",
	297: "insoluble_fiber_g", 295: "soluble_fiber_g", 209: "starch_g", 269: "sugars_g", 10009: "added_sugars_g",
	221: "alcohol_g", 262: "caffeine_mg", 10012: "oxalate_mg", 246: "phytate_mg", 255: "water_g",
	404: "b1_thiamine_mg", 405: "b2_riboflavin_mg", 406: "b3_niacin_mg", 410: "b5_pantothenic_acid_mg",
	415: "b6_pyridoxine_mg", 418: "b12_cobalamin_ug", 10004: "biotin_ug", 421: "choline_mg", 417: "folate_ug",
	320: "vitamin_a_ug", 321: "beta_carotene_ug", 401: "vitamin_c_mg", 324: "vitamin_d_iu", 323: "vitamin_e_mg",
	430: "vitamin_k_ug", 301: "calcium_mg", 312: "copper_mg", 303: "iron_mg", 304: "magnesium_mg",
	315: "manganese_mg", 305: "phosphorus_mg", 306: "potassium_mg", 317: "selenium_ug", 307: "sodium_mg",
	309: "zinc_mg", 601: "cholesterol_mg", 645: "monounsaturated_g", 646: "polyunsaturated_g", 606: "saturated_g",
	605: "trans_fats_g", 10001: "omega_3_g", 851: "ala_g", 621: "dha_g", 629: "epa_g", 10002: "omega_6_g",
	853: "aa_g", 675: "la_g", 507: "cystine_g", 512: "histidine_g", 503: "isoleucine_g", 504: "leucine_g",
	505: "lysine_g", 506: "methionine_g", 508: "phenylalanine_g", 502: "threonine_g", 501: "tryptophan_g",
	509: "tyrosine_g", 510: "valine_g",
}

// DayTotals is one day's getTotalNutrients answer.
type DayTotals struct {
	Day       string
	Servings  int64             // servings counted in the range (0 = nothing logged)
	Nutrients map[int64]float64 // nutrient id -> amount
}

const typeNutritionReport = "com.cronometer.shared.foods.models.NutritionReportContext"

// ParseTotalNutrients reads a decoded getTotalNutrients value. Any other
// shape is an error (so callers can fall back to the export), never zeros.
func ParseTotalNutrients(v any) (*DayTotals, error) {
	root, ok := v.(Obj)
	if !ok || root.Type != typeNutritionReport || len(root.F) < 7 {
		return nil, fmt.Errorf("getTotalNutrients: unexpected root %T", v)
	}
	count, ok := root.F[1].(int64)
	if !ok {
		return nil, fmt.Errorf("getTotalNutrients: serving count missing")
	}
	entries, ok := root.F[6].([]MapEntry)
	if !ok {
		return nil, fmt.Errorf("getTotalNutrients: totals map missing")
	}
	out := &DayTotals{Day: DayString(root.F[4]), Servings: count, Nutrients: map[int64]float64{}}
	for _, e := range entries {
		k, kok := e.K.(Obj)
		val, vok := e.V.(Obj)
		if !kok || !vok || k.Type != "java.lang.Integer" || len(k.F) != 1 || len(val.F) != 1 {
			return nil, fmt.Errorf("getTotalNutrients: unexpected totals entry")
		}
		id, iok := k.F[0].(int64)
		f, fok := val.F[0].(float64)
		if !iok || !fok {
			return nil, fmt.Errorf("getTotalNutrients: unexpected totals entry")
		}
		out.Nutrients[id] = f
	}
	return out, nil
}

// TotalNutrients reads one day's nutrient totals (no export).
func (c *Client) TotalNutrients(ctx context.Context, d Date) (*DayTotals, error) {
	return c.TotalNutrientsRange(ctx, d, d)
}

// TotalNutrientsRange reads [start, end] in one call. For a range, Servings
// is the sum over the days but the nutrient values are per-day averages
// (live 2026-11-19), so callers sum per-day calls instead.
func (c *Client) TotalNutrientsRange(ctx context.Context, start, d Date) (*DayTotals, error) {
	rpc, err := c.ReadRPC("getTotalNutrients", map[string]string{"start": start.String(), "end": d.String()})
	if err != nil {
		return nil, err
	}
	v, _, err := c.CallValue(ctx, rpc)
	if err != nil {
		return nil, err
	}
	t, err := ParseTotalNutrients(v)
	if err != nil {
		return nil, err
	}
	if t.Day == "" {
		t.Day = d.String()
	}
	return t, nil
}

// CalendarDay is one getCalendarInfo CalendarDayInfo. Field meanings
// checked live 2026-11-19 against getDayInfo for the same days: 0 =
// completed, 1 = Day, 5 = has biometrics, 6 = has exercise, 7 = has food.
type CalendarDay struct {
	Completed, Biometrics, Exercise, Food bool
}

// CalendarDays reads every day's flags in [start, end] with one
// getCalendarInfo call (it does not load the days' entries).
func (c *Client) CalendarDays(ctx context.Context, start, end Date) (map[string]CalendarDay, error) {
	v, _, err := c.CallValue(ctx, NewRPC("getCalendarInfo", tString, "I", tDay, tDay).Nonce().Int(c.uid()).Value('o', start.Obj()).Value('o', end.Obj()))
	if err != nil {
		return nil, err
	}
	ci, ok := v.(Obj)
	if !ok {
		return nil, fmt.Errorf("getCalendarInfo: unexpected answer %T", v)
	}
	out := map[string]CalendarDay{}
	for _, e := range objList(ci.Field(0)) {
		if d := DayString(e.Field(1)); d != "" {
			out[d] = CalendarDay{Completed: e.Bool(0), Biometrics: e.Bool(5), Exercise: e.Bool(6), Food: e.Bool(7)}
		}
	}
	return out, nil
}

// InDailySummary reports whether the daily-summary export would have a row
// for this day: food or exercise logged (live 2026-11-19, 31 days: the export
// had a row, with blank nutrients, for every exercise-only day and none for
// a biometrics-only day).
func InDailySummary(t *DayTotals, cal CalendarDay) bool {
	return t.Servings > 0 || cal.Food || cal.Exercise
}

// DailySummaryRow renders day totals in the daily-summary export's shape:
// date, every mapped column rounded to 2 decimals (the export's precision),
// and completed. A mapped nutrient the RPC did not return is null, as the
// export's blank cell is (an exercise-only day has blank nutrients there;
// getTotalNutrients returns only a few derived ids for it).
func DailySummaryRow(t *DayTotals, completed bool) map[string]any {
	row := map[string]any{"date": t.Day, "completed": completed}
	for id, key := range DailySummaryColumns {
		if v, ok := t.Nutrients[id]; ok {
			row[key] = round2(v)
		} else {
			row[key] = nil
		}
	}
	return row
}

// DailySummaryKeys lists the mapped column keys, sorted.
func DailySummaryKeys() []string {
	out := make([]string, 0, len(DailySummaryColumns))
	for _, k := range DailySummaryColumns {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
