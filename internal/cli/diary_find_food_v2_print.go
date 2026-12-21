package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

// Human-readable output for diary find-food v2 (only on a terminal; piped
// output and MCP get JSON).

func ffStr(v any) string {
	if v == nil {
		return "-"
	}
	switch x := v.(type) {
	case string:
		if x == "" {
			return "-"
		}
		return x
	case float64:
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", x), "0"), ".")
	}
	return fmt.Sprint(v)
}

func ffInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	}
	return 0
}

func ffFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	}
	return 0, false
}

func ffRows(v any) []map[string]any {
	r, _ := v.([]map[string]any)
	return r
}

func ffMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// ffPlural returns "1 entry" / "3 entries".
func ffPlural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	if word == "entry" {
		return fmt.Sprintf("%d entries", n)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func ffQueryLabel(q string) string {
	if q == "" {
		return "all foods"
	}
	return fmt.Sprintf("%q", q)
}

func ffGroupLabel(meal *mealFilter, name string) string {
	if meal == nil && name == "" {
		return ""
	}
	if name == "" && meal != nil {
		name = meal.name
	}
	return ", group " + name
}

// ffMatchLabel returns "1 matching entry" / "5 matching entries".
func ffMatchLabel(n int) string {
	if n == 1 {
		return "1 matching entry"
	}
	return fmt.Sprintf("%d matching entries", n)
}

// printFindFoodHeader prints one line above a single row view.
func printFindFoodHeader(cmd *cobra.Command, q string, r dateRange, meal *mealFilter, matches int) {
	fmt.Fprintf(cmd.OutOrStdout(), "Food history %s, %s to %s%s: %s\n", ffQueryLabel(q), r.Start, r.End, ffGroupLabel(meal, ""), ffMatchLabel(matches))
}

func ffTable(w io.Writer, cols []string, rows []map[string]any) {
	tw := newTabWriter(w)
	up := make([]string, len(cols))
	for i, c := range cols {
		up[i] = strings.ToUpper(strings.ReplaceAll(c, "_", " "))
	}
	fmt.Fprintln(tw, "  "+strings.Join(up, "\t"))
	for _, row := range rows {
		vals := make([]string, len(cols))
		for i, c := range cols {
			vals[i] = ffStr(row[c])
		}
		fmt.Fprintln(tw, "  "+strings.Join(vals, "\t"))
	}
	_ = tw.Flush()
	if len(rows) == 0 {
		fmt.Fprintln(w, "  (none)")
	}
}

func ffSummaryLine(s map[string]any) string {
	line := fmt.Sprintf("%s on %s, %s per week", ffPlural(ffInt(s["count"]), "entry"), ffPlural(ffInt(s["days"]), "day"), ffStr(s["per_week"]))
	if g, ok := ffFloat(s["total_grams"]); ok {
		line += fmt.Sprintf(", %s g total", ffStr(g))
	} else if k := ffInt(s["entries_without_grams"]); k > 0 {
		line += fmt.Sprintf(", grams known for some entries only (%s g from %d; %d without a weight unit)", ffStr(s["grams_known_total"]), ffInt(s["count"])-k, k)
	}
	if ffStr(s["first_day"]) != "-" {
		line += fmt.Sprintf(", first %s, last %s", ffStr(s["first_day"]), ffStr(s["last_day"]))
	}
	return line
}

func ffSigned(v any, suffix string) string {
	f, ok := ffFloat(v)
	if !ok {
		return "n/a"
	}
	return fmt.Sprintf("%+g%s", f, suffix)
}

// printFindFoodReport prints the combined report (--group alone, --compare,
// or more than one view).
func printFindFoodReport(cmd *cobra.Command, report map[string]any, _ *findFoodV2) {
	w := cmd.OutOrStdout()
	q, _ := report["query"].(string)
	group, _ := report["group"].(string)
	fmt.Fprintf(w, "Food history %s, %s to %s%s\n", ffQueryLabel(q), ffStr(report["start"]), ffStr(report["end"]), ffGroupLabel(nil, group))
	if s := ffMap(report["summary"]); s != nil {
		fmt.Fprintf(w, "  %s\n", ffSummaryLine(s))
	}
	if c := ffMap(report["compare"]); c != nil {
		cur, prev, ch := ffMap(c["current"]), ffMap(c["previous"]), ffMap(c["change"])
		fmt.Fprintf(w, "\nCompared with the previous window (%s to %s):\n", ffStr(prev["start"]), ffStr(prev["end"]))
		fmt.Fprintf(w, "  current   %s to %s: %s\n", ffStr(cur["start"]), ffStr(cur["end"]), ffSummaryLine(cur))
		fmt.Fprintf(w, "  previous  %s to %s: %s\n", ffStr(prev["start"]), ffStr(prev["end"]), ffSummaryLine(prev))
		change := fmt.Sprintf("  change    entries %s (%s), days %s (%s)", ffSigned(ch["count"], ""), ffSigned(ch["count_pct"], "%"), ffSigned(ch["days"], ""), ffSigned(ch["days_pct"], "%"))
		if _, ok := ffFloat(ch["total_grams"]); ok {
			change += fmt.Sprintf(", grams %s (%s)", ffSigned(ch["total_grams"], " g"), ffSigned(ch["total_grams_pct"], "%"))
		}
		fmt.Fprintln(w, change)
	}
	if foods, ok := report["foods"]; ok {
		fmt.Fprintln(w, "\nFoods (most logged first):")
		ffTable(w, []string{"food_name", "count", "days", "first_day", "last_day"}, ffRows(foods))
	}
	if _, ok := report["entries"]; ok {
		fmt.Fprintln(w, "\nEntries by day:")
		ffTable(w, []string{"day", "group", "food_name", "amount", "grams", "category"}, ffRows(report["entries"]))
	}
	if _, ok := report["variants"]; ok {
		fmt.Fprintln(w, "\nVariants (by food name):")
		ffTable(w, []string{"food_name", "brand", "count", "days", "share_pct", "first_day", "last_day", "total_grams"}, ffRows(report["variants"]))
	}
	if t := ffMap(report["trend"]); t != nil {
		fmt.Fprintf(w, "\nTrend per %s:\n", ffStr(t["bucket"]))
		rows := ffRows(t["periods"])
		ffTable(w, []string{"period", "start", "end", "count", "days", "total_grams"}, rows)
		maxc := 0
		for _, p := range rows {
			if c := ffInt(p["count"]); c > maxc {
				maxc = c
			}
		}
		if maxc > 0 {
			for _, p := range rows {
				c := ffInt(p["count"])
				n := 0
				if c > 0 {
					n = (c*30 + maxc - 1) / maxc
				}
				fmt.Fprintf(w, "  %-9s %s %d\n", ffStr(p["period"]), strings.Repeat("#", n), c)
			}
		}
	}
}
