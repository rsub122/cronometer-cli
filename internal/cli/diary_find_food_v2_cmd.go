package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// findFoodV2 holds the v0.6.6 food-history options of diary find-food.
type findFoodV2 struct {
	byDay    bool
	group    string
	variants bool
	trend    string
	compare  string
}

// active reports whether a v0.6.6 option was given. An explicitly empty
// --trend= or --compare= counts, so the v2 validation rejects it (exit 2)
// instead of silently falling back to the v1 ranking.
func (o *findFoodV2) active(cmd *cobra.Command) bool {
	return o.byDay || strings.TrimSpace(o.group) != "" || o.variants || o.trend != "" || o.compare != "" ||
		cmd.Flags().Changed("trend") || cmd.Flags().Changed("compare")
}

// views counts the row views requested (the default ranking counts as one
// when none is given).
func (o *findFoodV2) views() int {
	n := 0
	for _, b := range []bool{o.byDay, o.variants, o.trend != ""} {
		if b {
			n++
		}
	}
	return n
}

func (o *findFoodV2) addFlags(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&o.byDay, "by-day", false, "List each matching logged entry: day, meal group, food, amount, grams (grams only when the amount is a weight)")
	cmd.Flags().StringVar(&o.group, "group", "", "Only entries in this meal: breakfast, lunch, dinner, snacks (or snack), supplements, uncategorized; any diary group name, case-insensitive. Supplements also matches foods whose category is Supplements")
	cmd.Flags().BoolVar(&o.variants, "variants", false, "Break the matches down by food name and brand: count, days, share of matches, first/last day, grams")
	cmd.Flags().StringVar(&o.trend, "trend", "", "Frequency over time per week (ISO weeks, Monday start) or month: count, days, grams; empty periods are kept")
	cmd.Flags().StringVar(&o.compare, "compare", "", "Compare with another window: previous (the window of the same length right before this one)")
}

// runFindFoodV2 answers diary find-food when a v0.6.6 option is set. It
// reads one servings export, which also covers the previous window for
// --compare previous.
func runFindFoodV2(cmd *cobra.Command, flags *rootFlags, o *findFoodV2, q string, limit int, rebuild bool, r dateRange) error {
	if rebuild {
		return usageErr(fmt.Errorf("--by-day, --group, --variants, --trend and --compare use the servings export and cannot be combined with --rebuild-nutrients"))
	}
	o.trend = strings.ToLower(strings.TrimSpace(o.trend))
	if o.trend != "" && o.trend != "week" && o.trend != "month" {
		return usageErr(fmt.Errorf("--trend must be week or month (got %q)", o.trend))
	}
	o.compare = strings.ToLower(strings.TrimSpace(o.compare))
	if cmd.Flags().Changed("trend") && o.trend == "" {
		return usageErr(fmt.Errorf("--trend must be week or month (got an empty value)"))
	}
	if cmd.Flags().Changed("compare") && o.compare == "" {
		return usageErr(fmt.Errorf("--compare only supports 'previous' (got an empty value)"))
	}
	if o.compare != "" && o.compare != "previous" {
		return usageErr(fmt.Errorf("--compare only supports 'previous' (got %q)", o.compare))
	}
	meal, err := parseMealFilter(o.group)
	if err != nil {
		return err
	}
	fetch := r
	var prev dateRange
	if o.compare == "previous" {
		if prev, err = previousWindow(r); err != nil {
			return err
		}
		fetch.Start = prev.Start
	}
	views := o.views()
	combined := views > 1 || (views >= 1 && o.compare != "")
	if dryRunOK(flags) {
		return writeDryRun(cmd.OutOrStdout(), flags, fmt.Sprintf("GET /export generate=servings start=%s end=%s (food history search query=%q)", fetch.Start, fetch.End, q))
	}
	rows, header, err := fetchExportRowsHeader(cmd, flags, "servings", fetch, false)
	if err != nil {
		return err
	}
	has, known := servingsHasNutrients(header)
	all := exportFindFoodEntries(rows)
	cur := filterEntries(all, q, meal, r.Start, r.End)

	structured := flags.asJSON || flags.agent || flags.csv || flags.plain || flags.selectFields != "" || !isTerminal(cmd.OutOrStdout())

	// A single row view prints rows, like the default ranking. Piped output
	// (and MCP) stays JSON, as for the default ranking.
	if !combined && o.compare == "" && views == 1 {
		var out []map[string]any
		var cols []string
		switch {
		case o.byDay:
			out = byDayRows(cur)
			cols = []string{"day", "group", "food_name", "amount", "grams", "category"}
		case o.variants:
			out = variantRows(cur, limit)
			cols = []string{"food_name", "brand", "count", "days", "share_pct", "first_day", "last_day", "total_grams", "grams_known_total"}
		default:
			if out, err = trendRows(cur, r, o.trend); err != nil {
				return err
			}
			cols = []string{"period", "start", "end", "count", "days", "total_grams", "grams_known_total"}
		}
		if structured {
			return emitCrono(cmd, flags, out, cols)
		}
		printFindFoodHeader(cmd, q, r, meal, len(cur))
		// The generic table renderer reorders columns, caps them at 6 and
		// switches wide rows (> 8 fields, as --variants has) to cards, so
		// print the view's own columns in order.
		ffTable(cmd.OutOrStdout(), humanCols(cols, o), out)
		return nil
	}

	// --group alone, or --compare alone, or several views: one report.
	foods := aggregateFoodServings(exportFoodServings(filterRowsForAggregate(rows, all, cur), has), q, limit, "export")
	// The ranking (with its null nutrient columns) is part of the report
	// for --group alone, --compare alone, and combined views.
	if known && !has && (views == 0 || combined) {
		fmt.Fprintln(cmd.ErrOrStderr(), servingsNutrientWarning)
	}
	report := map[string]any{
		"query": q, "start": r.Start, "end": r.End, "source": "servings export",
		"summary": statsMap(r, statsOf(cur)),
	}
	if meal != nil {
		report["group"] = meal.name
	}
	if views == 0 || combined {
		report["foods"] = foods
	}
	if o.byDay {
		report["entries"] = byDayRows(cur)
	}
	if o.variants {
		report["variants"] = variantRows(cur, limit)
	}
	if o.trend != "" {
		t, err := trendRows(cur, r, o.trend)
		if err != nil {
			return err
		}
		report["trend"] = map[string]any{"bucket": o.trend, "periods": t}
	}
	if o.compare == "previous" {
		prevEntries := filterEntries(all, q, meal, prev.Start, prev.End)
		report["compare"] = comparePrevious(r, cur, prev, prevEntries)
	}
	if structured {
		if (flags.csv || flags.plain) && o.compare == "previous" && views == 0 {
			return emitCrono(cmd, flags, compareCSVRows(report["compare"].(map[string]any)), nil)
		}
		return emitCrono(cmd, flags, report, nil)
	}
	printFindFoodReport(cmd, report, o)
	return nil
}

// filterRowsForAggregate returns the export rows that correspond to the
// filtered entries, so the default ranking can be reused unchanged.
func filterRowsForAggregate(rows []map[string]any, all, keep []findFoodEntry) []map[string]any {
	// all is in row order, one entry per row.
	keepIdx := map[int]bool{}
	j := 0
	for i := range all {
		if j < len(keep) && all[i] == keep[j] {
			keepIdx[i] = true
			j++
		}
	}
	out := make([]map[string]any, 0, len(keep))
	for i, row := range rows {
		if keepIdx[i] {
			out = append(out, row)
		}
	}
	return out
}

func compareCSVRows(c map[string]any) []map[string]any {
	var out []map[string]any
	for _, k := range []string{"current", "previous"} {
		m := map[string]any{"window": k}
		for kk, v := range c[k].(map[string]any) {
			m[kk] = v
		}
		out = append(out, m)
	}
	ch := map[string]any{"window": "change"}
	for kk, v := range c["change"].(map[string]any) {
		ch[kk] = v
	}
	return append(out, ch)
}

// humanCols picks the terminal columns of a single row view: --variants
// leaves out the grams bookkeeping columns, which stay in JSON/CSV.
func humanCols(cols []string, o *findFoodV2) []string {
	if o.variants {
		return []string{"food_name", "brand", "count", "days", "share_pct", "first_day", "last_day", "total_grams"}
	}
	return cols
}
