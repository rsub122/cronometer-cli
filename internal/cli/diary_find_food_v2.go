package cli

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// diary find-food v2 (v0.6.6): food-history search over the same servings
// export the default ranking reads. --by-day lists each matching entry,
// --group filters by meal, --variants breaks the matches down by food name
// and brand, --trend week|month shows how often the food was logged over
// time, and --compare previous compares the window with the one right
// before it. All of them read the servings export once: with --compare
// previous the single export covers the previous window too.

// findFoodEntry is one logged serving from the servings export.
type findFoodEntry struct {
	Day      string
	Group    string
	Name     string
	Amount   string
	Category string
}

func cellText(v any) string {
	if v == nil {
		return ""
	}
	s := strings.TrimSpace(fmt.Sprint(v))
	if s == "<nil>" {
		return ""
	}
	return s
}

// exportFindFoodEntries keeps the export's group, amount and category, which
// the default ranking does not need.
func exportFindFoodEntries(rows []map[string]any) []findFoodEntry {
	out := make([]findFoodEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, findFoodEntry{
			Day:      cellText(firstOf(row, "day", "Day", "date", "Date")),
			Group:    cellText(firstOf(row, "group", "Group")),
			Name:     cellText(firstOf(row, "food_name", "Food Name")),
			Amount:   cellText(firstOf(row, "amount", "Amount")),
			Category: cellText(firstOf(row, "category", "Category")),
		})
	}
	return out
}

var (
	amountSimpleRe = regexp.MustCompile(`^([0-9]*\.?[0-9]+)\s+(.+)$`)
	amountTimesRe  = regexp.MustCompile(`^([0-9]*\.?[0-9]+)\s+x\s+([0-9]*\.?[0-9]+)\s+(.+)$`)
)

const gramsPerOunce = 28.349523125

// amountGrams reads the grams of a servings-export amount when the unit is a
// weight: "150.00 g", "2.00 x 4.0 oz", "1.5 kg". Volume and count units
// ("1.00 cup", "8.00 fl oz", "2.00 Tablet") give nil: the export has no grams
// column, and a serving's weight would need the food's measures.
func amountGrams(amount string) *float64 {
	a := strings.TrimSpace(amount)
	qty, unit := 0.0, ""
	if m := amountTimesRe.FindStringSubmatch(a); m != nil {
		x, err1 := strconv.ParseFloat(m[1], 64)
		y, err2 := strconv.ParseFloat(m[2], 64)
		if err1 != nil || err2 != nil {
			return nil
		}
		qty, unit = x*y, m[3]
	} else if m := amountSimpleRe.FindStringSubmatch(a); m != nil {
		x, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return nil
		}
		qty, unit = x, m[2]
	} else {
		return nil
	}
	var factor float64
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "g", "gram", "grams":
		factor = 1
	case "kg":
		factor = 1000
	case "oz", "ounce", "ounces":
		factor = gramsPerOunce
	case "lb", "lbs", "pound", "pounds":
		factor = 453.59237
	default:
		return nil
	}
	v := round2(qty * factor)
	return &v
}

// mealGroupAliases maps --group input (lowercase) to the export's group name.
var mealGroupAliases = map[string]string{
	"breakfast": "Breakfast", "break fast": "Breakfast",
	"lunch":  "Lunch",
	"dinner": "Dinner", "supper": "Dinner",
	"snack": "Snacks", "snacks": "Snacks",
	"supplement": "Supplements", "supplements": "Supplements", "supps": "Supplements",
	"uncategorized": "Uncategorized", "other": "Uncategorized",
}

// mealFilter matches entries for --group. It matches the diary group name
// (case-insensitive, aliases allowed). Supplements are often logged in the
// Uncategorized group, so --group supplements also matches entries whose
// food category is Supplements.
type mealFilter struct {
	input string
	name  string
}

func parseMealFilter(s string) (*mealFilter, error) {
	in := strings.ToLower(strings.TrimSpace(s))
	if in == "" {
		return nil, nil
	}
	name := in
	if a, ok := mealGroupAliases[in]; ok {
		name = a
	}
	return &mealFilter{input: s, name: name}, nil
}

func (m *mealFilter) match(e findFoodEntry) bool {
	if m == nil {
		return true
	}
	if strings.EqualFold(e.Group, m.name) || strings.EqualFold(e.Group, strings.TrimSpace(m.input)) {
		return true
	}
	return strings.EqualFold(m.name, "Supplements") && strings.EqualFold(e.Category, "Supplements")
}

func nameMatches(name, q string) bool {
	name = strings.TrimSpace(name)
	if name == "" || name == "<nil>" {
		return false
	}
	return q == "" || strings.Contains(strings.ToLower(name), q)
}

// filterEntries keeps entries whose food name contains q and that pass the
// meal filter, within [start, end] (YYYY-MM-DD compares lexically).
func filterEntries(all []findFoodEntry, q string, meal *mealFilter, start, end string) []findFoodEntry {
	var out []findFoodEntry
	for _, e := range all {
		if e.Day < start || e.Day > end {
			continue
		}
		if !nameMatches(e.Name, q) || !meal.match(e) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// entryStats summarizes a set of entries.
type entryStats struct {
	Count        int
	Days         int
	Grams        float64
	GramsKnown   int
	GramsUnknown int
	FirstDay     string
	LastDay      string
}

func statsOf(es []findFoodEntry) entryStats {
	var s entryStats
	days := map[string]struct{}{}
	for _, e := range es {
		s.Count++
		if e.Day != "" {
			days[e.Day] = struct{}{}
			if s.FirstDay == "" || e.Day < s.FirstDay {
				s.FirstDay = e.Day
			}
			if e.Day > s.LastDay {
				s.LastDay = e.Day
			}
		}
		if g := amountGrams(e.Amount); g != nil {
			s.Grams += *g
			s.GramsKnown++
		} else {
			s.GramsUnknown++
		}
	}
	s.Days = len(days)
	return s
}

// gramsValue is the total grams when every entry's amount was a weight (or
// there were no entries), else nil: a partial sum would look complete.
func (s entryStats) gramsValue() any {
	if s.GramsUnknown > 0 {
		return nil
	}
	return round2(s.Grams)
}

func byDayRows(es []findFoodEntry) []map[string]any {
	sorted := append([]findFoodEntry(nil), es...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Day != sorted[j].Day {
			return sorted[i].Day < sorted[j].Day
		}
		return false
	})
	out := make([]map[string]any, 0, len(sorted))
	for _, e := range sorted {
		var g any
		if v := amountGrams(e.Amount); v != nil {
			g = *v
		}
		out = append(out, map[string]any{
			"day": e.Day, "group": e.Group, "food_name": e.Name, "amount": e.Amount,
			"grams": g, "category": e.Category,
		})
	}
	return out
}

// brandOf returns the brand part of a Cronometer food name ("Brand, Product"
// or "Brand - Product"), or "" when the name has none.
func brandOf(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.Index(name, ", "); i > 0 {
		return strings.TrimSpace(name[:i])
	}
	if i := strings.Index(name, " - "); i > 0 {
		return strings.TrimSpace(name[:i])
	}
	return ""
}

func variantRows(es []findFoodEntry, limit int) []map[string]any {
	groups := map[string][]findFoodEntry{}
	display := map[string]string{}
	for _, e := range es {
		key := strings.ToLower(strings.TrimSpace(e.Name))
		groups[key] = append(groups[key], e)
		if _, ok := display[key]; !ok {
			display[key] = strings.TrimSpace(e.Name)
		}
	}
	total := len(es)
	out := make([]map[string]any, 0, len(groups))
	for key, g := range groups {
		s := statsOf(g)
		var brand any
		if b := brandOf(display[key]); b != "" {
			brand = b
		}
		share := 0.0
		if total > 0 {
			share = round1(100 * float64(s.Count) / float64(total))
		}
		out = append(out, map[string]any{
			"food_name": display[key], "brand": brand, "count": s.Count, "days": s.Days,
			"share_pct": share, "first_day": s.FirstDay, "last_day": s.LastDay,
			"total_grams": s.gramsValue(), "grams_known_total": round2(s.Grams),
			"entries_without_grams": s.GramsUnknown,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		ci, cj := out[i]["count"].(int), out[j]["count"].(int)
		if ci != cj {
			return ci > cj
		}
		return out[i]["food_name"].(string) < out[j]["food_name"].(string)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func parseYMD(s string) (time.Time, error) { return time.Parse("2006-01-02", s) }

func daysInclusive(start, end string) (int, error) {
	s, err := parseYMD(start)
	if err != nil {
		return 0, err
	}
	e, err := parseYMD(end)
	if err != nil {
		return 0, err
	}
	return int(e.Sub(s).Hours()/24+0.5) + 1, nil
}

// previousWindow is the window of the same length ending the day before start.
func previousWindow(r dateRange) (dateRange, error) {
	n, err := daysInclusive(r.Start, r.End)
	if err != nil {
		return dateRange{}, err
	}
	s, _ := parseYMD(r.Start)
	pe := s.AddDate(0, 0, -1)
	ps := pe.AddDate(0, 0, -(n - 1))
	return dateRange{ps.Format("2006-01-02"), pe.Format("2006-01-02")}, nil
}

func statsMap(r dateRange, s entryStats) map[string]any {
	n, _ := daysInclusive(r.Start, r.End)
	perWeek := 0.0
	if n > 0 {
		perWeek = round2(float64(s.Count) * 7 / float64(n))
	}
	return map[string]any{
		"start": r.Start, "end": r.End, "window_days": n,
		"count": s.Count, "days": s.Days, "per_week": perWeek,
		"total_grams": s.gramsValue(), "grams_known_total": round2(s.Grams),
		"entries_without_grams": s.GramsUnknown,
		"first_day":             s.FirstDay, "last_day": s.LastDay,
	}
}

func pctChange(cur, prev float64) any {
	if prev == 0 {
		return nil
	}
	return round1((cur - prev) * 100 / prev)
}

func comparePrevious(cur dateRange, curEntries []findFoodEntry, prev dateRange, prevEntries []findFoodEntry) map[string]any {
	c, p := statsOf(curEntries), statsOf(prevEntries)
	change := map[string]any{
		"count": c.Count - p.Count, "count_pct": pctChange(float64(c.Count), float64(p.Count)),
		"days": c.Days - p.Days, "days_pct": pctChange(float64(c.Days), float64(p.Days)),
		"total_grams": nil, "total_grams_pct": nil,
	}
	if c.GramsUnknown == 0 && p.GramsUnknown == 0 {
		change["total_grams"] = round2(c.Grams - p.Grams)
		change["total_grams_pct"] = pctChange(c.Grams, p.Grams)
	} else if c.GramsKnown+p.GramsKnown > 0 {
		change["grams_known_total"] = round2(c.Grams - p.Grams)
	}
	return map[string]any{
		"current": statsMap(cur, c), "previous": statsMap(prev, p), "change": change,
	}
}

// trendRows buckets entries by ISO week (Monday start) or calendar month.
// Buckets are clipped to the window, and buckets with no match are kept
// (count 0) so a gap or a stopped habit shows.
func trendRows(es []findFoodEntry, r dateRange, bucket string) ([]map[string]any, error) {
	start, err := parseYMD(r.Start)
	if err != nil {
		return nil, err
	}
	end, err := parseYMD(r.End)
	if err != nil {
		return nil, err
	}
	bucketStart := func(t time.Time) time.Time {
		if bucket == "month" {
			return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
		}
		wd := (int(t.Weekday()) + 6) % 7 // Monday = 0
		return t.AddDate(0, 0, -wd)
	}
	nextBucket := func(t time.Time) time.Time {
		if bucket == "month" {
			return t.AddDate(0, 1, 0)
		}
		return t.AddDate(0, 0, 7)
	}
	label := func(t time.Time) string {
		if bucket == "month" {
			return t.Format("2006-01")
		}
		y, w := t.ISOWeek()
		return fmt.Sprintf("%d-W%02d", y, w)
	}
	byBucket := map[string][]findFoodEntry{}
	for _, e := range es {
		t, err := parseYMD(e.Day)
		if err != nil {
			continue
		}
		k := bucketStart(t).Format("2006-01-02")
		byBucket[k] = append(byBucket[k], e)
	}
	out := []map[string]any{}
	for b := bucketStart(start); !b.After(end); b = nextBucket(b) {
		bs, be := b, nextBucket(b).AddDate(0, 0, -1)
		if bs.Before(start) {
			bs = start
		}
		if be.After(end) {
			be = end
		}
		s := statsOf(byBucket[b.Format("2006-01-02")])
		out = append(out, map[string]any{
			"period": label(b), "start": bs.Format("2006-01-02"), "end": be.Format("2006-01-02"),
			"count": s.Count, "days": s.Days,
			"total_grams": s.gramsValue(), "grams_known_total": round2(s.Grams),
			"entries_without_grams": s.GramsUnknown,
		})
	}
	return out, nil
}
