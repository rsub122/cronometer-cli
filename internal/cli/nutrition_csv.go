package cli

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
)

// nutrition daily --format cronometer-csv and --exclude-group (v0.6.0).
//
// Importers and coaches take Cronometer's own dailysummary.csv (get-based
// #1736 settled on a minimal dailysummary.csv importer with a "does this
// include supplements?" provenance question). --format cronometer-csv writes
// the same header, column order and units from the getTotalNutrients rows,
// so it costs 0 of the ~10 daily exports for ranges of 90 days or less.
//
// --exclude-group drops a diary group (for example a group renamed
// "Supplements") from the day totals: each excluded serving's nutrients are
// computed from getFood's per-100 g NutrientMap and subtracted. A day whose
// excluded servings cannot all be read gets null nutrients and a warning,
// never a guess.

// dailySummaryCSVHeader is Cronometer's dailysummary.csv header, in order
// (taken from a real export header; no BOM, LF line endings). Every header
// normalizes to a nutrition daily key (NormalizeKey), which a test checks.
var dailySummaryCSVHeader = []string{
	"Date", "Energy (kcal)", "Alcohol (g)", "Caffeine (mg)", "Oxalate (mg)", "Phytate (mg)", "Water (g)",
	"B1 (Thiamine) (mg)", "B2 (Riboflavin) (mg)", "B3 (Niacin) (mg)", "B5 (Pantothenic Acid) (mg)",
	"B6 (Pyridoxine) (mg)", "B12 (Cobalamin) (µg)", "Beta-carotene (µg)", "Biotin (µg)", "Choline (mg)",
	"Folate (µg)", "Vitamin A (µg)", "Vitamin C (mg)", "Vitamin D (IU)", "Vitamin E (mg)", "Vitamin K (µg)",
	"Calcium (mg)", "Copper (mg)", "Iron (mg)", "Magnesium (mg)", "Manganese (mg)", "Phosphorus (mg)",
	"Potassium (mg)", "Selenium (µg)", "Sodium (mg)", "Zinc (mg)", "Net Carbs (g)", "Carbs (g)", "Fiber (g)",
	"Insoluble Fiber (g)", "Soluble Fiber (g)", "Starch (g)", "Sugars (g)", "Added Sugars (g)", "Fat (g)",
	"Cholesterol (mg)", "Monounsaturated (g)", "Polyunsaturated (g)", "Saturated (g)", "Trans-Fats (g)",
	"Omega-3 (g)", "ALA (g)", "DHA (g)", "EPA (g)", "Omega-6 (g)", "AA (g)", "LA (g)", "Cystine (g)",
	"Histidine (g)", "Isoleucine (g)", "Leucine (g)", "Lysine (g)", "Methionine (g)", "Phenylalanine (g)",
	"Protein (g)", "Threonine (g)", "Tryptophan (g)", "Tyrosine (g)", "Valine (g)", "Completed",
}

const formatCronometerCSV = "cronometer-csv"

// formatCSVCell renders one value the way the export does: blank for no
// value, numbers without trailing zeros (values are already rounded to the
// export's 2 decimals), booleans as true/false.
func formatCSVCell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		return strconv.FormatBool(x)
	case string:
		return x
	}
	return fmt.Sprint(v)
}

// writeCronometerCSV writes rows (snake_case nutrition daily rows) as a
// dailysummary.csv-compatible file. Extra keys (provenance, water split)
// are not written, so the column set is exactly Cronometer's.
func writeCronometerCSV(w io.Writer, rows []map[string]any) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(dailySummaryCSVHeader); err != nil {
		return err
	}
	keys := make([]string, len(dailySummaryCSVHeader))
	for i, h := range dailySummaryCSVHeader {
		keys[i] = cronometer.NormalizeKey(h)
	}
	for _, row := range rows {
		rec := make([]string, len(keys))
		for i, k := range keys {
			v := row[k]
			if k == "date" && v == nil {
				v = row["day"]
			}
			rec[i] = formatCSVCell(v)
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// resolveExcludedGroups maps --exclude-group names (case-insensitive) to
// the account's diary group wire indexes. An unknown name is a usage error
// that lists the account's groups, so a typo never silently excludes nothing.
func resolveExcludedGroups(names []string, groups []cronometer.DiaryGroup) (map[int64]string, error) {
	out := map[int64]string{}
	for _, raw := range names {
		for _, n := range strings.Split(raw, ",") {
			n = strings.TrimSpace(n)
			if n == "" {
				continue
			}
			found := false
			for _, g := range groups {
				if strings.EqualFold(g.Name, n) {
					out[int64(g.WireIndex)] = g.Name
					found = true
					break
				}
			}
			if !found {
				var have []string
				for _, g := range groups {
					have = append(have, g.Name)
				}
				return nil, usageErr(fmt.Errorf("--exclude-group %q: no diary group by that name (this account's groups: %s; see 'diary-groups')", n, strings.Join(have, ", ")))
			}
		}
	}
	return out, nil
}

// excludedGroupNames returns the resolved names, sorted.
func excludedGroupNames(ex map[int64]string) []string {
	out := make([]string, 0, len(ex))
	for _, n := range ex {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// isSupplementsGroup: provenance treats a group whose name contains
// "supplement" as the supplements group.
func isSupplementsGroup(name string) bool {
	return strings.Contains(strings.ToLower(name), "supplement")
}

// supplementsIncluded is the supplements_included provenance value: false
// only when a supplements group was excluded from the totals.
func supplementsIncluded(excluded []string) bool {
	for _, n := range excluded {
		if isSupplementsGroup(n) {
			return false
		}
	}
	return true
}

// excludedServing is one serving to take out of a day's totals.
type excludedServing struct {
	FoodID int64
	Grams  float64
}

// subtractServings removes servings' nutrients from one daily row. foods
// holds each food's decoded getFood answer (nil = unreadable). It returns
// false (and leaves the row alone) when a serving's food cannot be read or
// has no NutrientMap, so the caller can null the day instead of guessing.
// The NutrientMap is sparse: a food with a map but no entry for a nutrient
// has none of it. net_carbs_g is not in food maps; it is reduced by the
// excluded carbs minus fiber (the day totals' own net carbs rule). Results
// are rounded to 2 decimals and floored at 0 (per-100 g rounding can push a
// fully excluded day a hair below zero).
func subtractServings(row map[string]any, servings []excludedServing, foods map[int64]*cronometer.Obj) bool {
	minus := map[string]float64{}
	for _, s := range servings {
		f := foods[s.FoodID]
		if f == nil || !cronometer.FoodHasNutrientMap(*f) {
			return false
		}
		for id, key := range cronometer.DailySummaryColumns {
			if id < 0 {
				continue
			}
			if v, ok := cronometer.ServingNutrient(*f, id, s.Grams); ok {
				minus[key] += v
			}
		}
		carbs, _ := cronometer.ServingNutrient(*f, cronometer.NutCarbs, s.Grams)
		fiber, _ := cronometer.ServingNutrient(*f, cronometer.NutFiber, s.Grams)
		minus["net_carbs_g"] += carbs - fiber
	}
	for key, m := range minus {
		cur, ok := row[key]
		if !ok || cur == nil {
			continue
		}
		row[key] = math.Max(0, round2(toFloat(cur)-m))
	}
	return true
}

// nullNutrients sets every nutrient column of a row to null.
func nullNutrients(row map[string]any) {
	for _, key := range cronometer.DailySummaryColumns {
		row[key] = nil
	}
}

// applyGroupExclusion subtracts the excluded groups' servings from each
// row and adds provenance (excluded_groups, excluded_servings,
// supplements_included, and exclusion_error on a day it could not adjust).
// One getDayInfo per row day plus one getFood per distinct excluded food.
func applyGroupExclusion(ctx context.Context, s *cronoSession, flags *rootFlags, warn io.Writer, rows []map[string]any, ex map[int64]string) error {
	names := excludedGroupNames(ex)
	foods := map[int64]*cronometer.Obj{}
	for _, row := range rows {
		day := fmt.Sprint(firstOf(row, "date", "day"))
		d, err := cronometer.ParseDate(day)
		if err != nil {
			return apiErr(fmt.Errorf("daily row has no usable date %q", day))
		}
		objs, err := dayEntriesOrEmpty(ctx, s, d, flags)
		if err != nil {
			return err
		}
		var drop []excludedServing
		for _, o := range objs {
			if cronometer.KindOf(o) != "serving" {
				continue
			}
			if _, ok := ex[cronometer.EntryGroup(o)]; !ok {
				continue
			}
			drop = append(drop, excludedServing{FoodID: o.Int(8), Grams: o.Float(7)})
		}
		for _, sv := range drop {
			if _, ok := foods[sv.FoodID]; ok {
				continue
			}
			f, ferr := s.c.Food(ctx, sv.FoodID)
			if ferr != nil {
				if ExitCode(mapCronoErr(ferr)) == 4 {
					return mapCronoErr(ferr)
				}
				foods[sv.FoodID] = nil
				continue
			}
			ff := f
			foods[sv.FoodID] = &ff
		}
		row["excluded_groups"] = names
		row["excluded_servings"] = len(drop)
		row["supplements_included"] = supplementsIncluded(names)
		if len(drop) == 0 {
			continue
		}
		if !subtractServings(row, drop, foods) {
			nullNutrients(row)
			row["exclusion_error"] = "an excluded serving's food could not be read from getFood (or has no nutrient map); nutrients are null rather than a guess"
			fmt.Fprintf(warn, "warning: %s: could not read every food in the excluded group(s) %s; that day's nutrients are null\n", day, strings.Join(names, ", "))
		}
	}
	return nil
}
