package cli

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
	"github.com/spf13/cobra"
)

// wrapped / year-review (v0.6.4): a year-in-review ("Cronometer Wrapped")
// built only from read RPCs and the REST food lookup, so it spends no CSV
// export:
//   - getCalendarInfo once: days with food, completed days, exercise and
//     biometric days, logging streaks;
//   - getTotalNutrients once per calendar month (<= 31 days): its range
//     values are averages over every calendar day of the range (live
//     2026-12-14), so month total = average x days in the range; the months
//     add up to the year's totals and give the monthly trend;
//   - getDayInfo once per day that has food (top foods by servings and by
//     days logged, total grams) and, with --day-extremes, once per day with
//     food or exercise for the highest/lowest calorie days;
//   - REST GET /api/v3/food/{id} once per distinct food (name, measures,
//     per-100 g nutrients) for the share of calories and of each macro;
//   - getUserFastsForRange once for fasts; getMetrics once plus getDayInfo
//     on biometric days for the first and last weight.
// Nothing is written to Cronometer and nothing read is cached on disk.

const (
	wrappedWaterFoodID = 27536487 // Cronometer's Water food

	wrappedDefaultTop      = 5
	wrappedMaxTop          = 50
	wrappedDefaultMaxCalls = 1500
	wrappedSourceNote      = "read RPCs only: getCalendarInfo, getTotalNutrients per month, getDayInfo per logged day, getUserFastsForRange, getMetrics; REST food lookup per distinct food; 0 CSV exports; nothing cached"
)

type wrappedStreak struct {
	Days  int    `json:"days"`
	Start string `json:"start,omitempty"`
	End   string `json:"end,omitempty"`
}

type wrappedDayValue struct {
	Date       string  `json:"date"`
	EnergyKcal float64 `json:"energy_kcal"`
}

type wrappedFood struct {
	FoodID       int64    `json:"food_id"`
	Name         string   `json:"name"`
	Count        int      `json:"count"`
	DaysLogged   int      `json:"days_logged"`
	TotalGrams   float64  `json:"total_grams"`
	UsualMeasure string   `json:"usual_measure,omitempty"`
	UsualAmount  *float64 `json:"total_in_usual_measure,omitempty"`
	Liters       *float64 `json:"liters,omitempty"`
	FirstDay     string   `json:"first_day"`
	LastDay      string   `json:"last_day"`
	EnergyKcal   *float64 `json:"energy_kcal"`
	ProteinG     *float64 `json:"protein_g"`
	CarbsG       *float64 `json:"carbs_g"`
	FatG         *float64 `json:"fat_g"`
	days         map[string]bool
	measures     map[int64]int
}

type wrappedShare struct {
	FoodID  int64   `json:"food_id"`
	Name    string  `json:"name"`
	Amount  float64 `json:"amount"`
	Percent float64 `json:"percent_of_total"`
}

type wrappedWeight struct {
	Date  string  `json:"date"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit,omitempty"`
	Kg    float64 `json:"kg"`
}

type wrappedMonth struct {
	Month      string   `json:"month"`
	DaysLogged int      `json:"days_logged"`
	EnergyKcal *float64 `json:"avg_energy_kcal_per_logged_day"`
	ProteinG   *float64 `json:"avg_protein_g_per_logged_day"`
	TotalKcal  float64  `json:"total_energy_kcal"`
}

type wrappedBudget struct {
	max, used int
	byKind    map[string]int
}

func (b *wrappedBudget) take(kind string) bool {
	if b.used >= b.max {
		return false
	}
	b.used++
	b.byKind[kind]++
	return true
}

func newWrappedCmd(flags *rootFlags, use string) *cobra.Command {
	var year, top, maxCalls int
	var noFoods, noDayExtremes, noWeight, noFasts bool
	short := "Year in review: days logged, streaks, totals and averages, highest/lowest days, top foods, fasts, weight (read-only, 0 exports)"
	if use == "year-review" {
		short = "Same as `wrapped`: a year in review (read-only, 0 exports)"
	}
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Long: `Summarizes one calendar year of your Cronometer diary, like a "Wrapped":

- days with food logged, days marked complete, exercise days, the longest
  logging streak and the streak still running at the end of the period;
- year totals and averages per logged day for energy, protein, carbs, net
  carbs, fat and fiber, plus servings logged;
- the highest- and lowest-calorie logged days (on by
  default; a logged day with no energy recorded, such as supplements only, is
  not ranked);
- top foods by servings logged ("you had X 214 times") and by days logged
  ("logged on 356 days"), with the total grams (and liters when the food has
  a volume measure), and top foods by share of calories, protein, carbs and
  fat (grams x per-100 g nutrients from the food lookup);
- completed fasts that started in the period: count, total and longest;
- first and last weight logged in the period, and the change;
- a month-by-month trend.

The period is Jan 1 to Dec 31 of --year, cut at today for the current year.
Default output is a markdown card; --json gives the full data, --plain the
same card as text, --csv is not supported.

Only reads: getCalendarInfo once, getTotalNutrients once per month,
getDayInfo once per day with food (and per day with food or exercise for
the extremes, per biometric day for weight), one REST food lookup per
distinct food, getUserFastsForRange and getMetrics once. No CSV export is
used and nothing read is cached on disk. --max-calls caps the calls; when
the cap is hit the remaining sections are left out and listed in
calls.skipped_sections (the result is still printed).`,
		Example: `  cronometer-cli wrapped --year 2026
  cronometer-cli wrapped --year 2026 --json
  cronometer-cli wrapped --year 2025 --top 10 --plain
  cronometer-cli wrapped --year 2026 --no-weight --max-calls 300`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if flags.csv {
				return usageErr(fmt.Errorf("--csv is not supported for %s; use --json or --plain", use))
			}
			if top < 1 || top > wrappedMaxTop {
				return usageErr(fmt.Errorf("--top must be between 1 and %d", wrappedMaxTop))
			}
			if maxCalls < 2 {
				return usageErr(fmt.Errorf("--max-calls must be at least 2"))
			}
			now, err := accountNow()
			if err != nil {
				return err
			}
			if year == 0 {
				year = now.Year()
			}
			if year < 2000 || year > now.Year() {
				return usageErr(fmt.Errorf("--year must be between 2000 and %d (got %d)", now.Year(), year))
			}
			start := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
			end := time.Date(year, 12, 31, 0, 0, 0, 0, time.UTC)
			today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
			partial := false
			// The current year is partial through Dec 31 too: today's diary
			// can still change.
			if !end.Before(today) {
				end, partial = today, true
			}
			opts := wrappedOpts{year: year, start: start, end: end, partial: partial, top: top, maxCalls: maxCalls,
				foods: !noFoods, extremes: !noDayExtremes, weight: !noWeight, fasts: !noFasts}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, fmt.Sprintf("read-only year review %s..%s: getCalendarInfo + getTotalNutrients per month + getDayInfo per logged day + food lookup per distinct food + fasts + weight; 0 exports; at most %d calls", start.Format("2006-01-02"), end.Format("2006-01-02"), maxCalls))
			}
			return runWrapped(cmd, flags, opts)
		},
	}
	cmd.Flags().IntVar(&year, "year", 0, "Calendar year to summarize (default: the current year)")
	cmd.Flags().IntVar(&top, "top", wrappedDefaultTop, "How many foods to list in each top-foods ranking (1-50)")
	cmd.Flags().IntVar(&maxCalls, "max-calls", wrappedDefaultMaxCalls, "Stop making Cronometer calls after this many (minimum 2); sections not reached are listed as skipped")
	cmd.Flags().BoolVar(&noFoods, "no-foods", false, "Skip top foods (no getDayInfo per food day, no food lookups)")
	cmd.Flags().BoolVar(&noDayExtremes, "no-day-extremes", false, "Skip the highest/lowest calorie days (no per-day getTotalNutrients)")
	cmd.Flags().BoolVar(&noWeight, "no-weight", false, "Skip first/last weight (no getDayInfo on biometric days)")
	cmd.Flags().BoolVar(&noFasts, "no-fasts", false, "Skip fasting stats")
	annotateRead(cmd)
	if use == "wrapped" {
		// One MCP tool for the feature: year_review (from year-review).
		cmd.Annotations["mcp:hidden"] = "true"
	}
	return cmd
}

type wrappedOpts struct {
	year            int
	start, end      time.Time
	partial         bool
	top, maxCalls   int
	foods, extremes bool
	weight, fasts   bool
}

func wrappedDate(t time.Time) cronometer.Date {
	return cronometer.Date{Y: t.Year(), M: int(t.Month()), D: t.Day()}
}

func runWrapped(cmd *cobra.Command, flags *rootFlags, o wrappedOpts) error {
	s, err := openWriteSession(flags) // a plain session; the name is historical (test base URL)
	if err != nil {
		return err
	}
	defer s.save()
	daysTotal := int(o.end.Sub(o.start).Hours()/24) + 1
	ctx, cancel := rpcCtx(cmd.Context(), flags, daysTotal*2+40)
	defer cancel()

	b := &wrappedBudget{max: o.maxCalls, byKind: map[string]int{}}
	var skipped []string
	warnings := []string{}
	skip := func(section string) {
		for _, x := range skipped {
			if x == section {
				return
			}
		}
		skipped = append(skipped, section)
	}

	// 1. calendar
	b.take("getCalendarInfo")
	cal, err := s.c.CalendarDays(ctx, wrappedDate(o.start), wrappedDate(o.end))
	if err != nil {
		return mapCronoErr(err)
	}
	var allDays, foodDays, summaryDays, bioDays []string
	completed, exercise := 0, 0
	for d := o.start; !d.After(o.end); d = d.AddDate(0, 0, 1) {
		ds := d.Format("2006-01-02")
		allDays = append(allDays, ds)
		c := cal[ds]
		if c.Food {
			foodDays = append(foodDays, ds)
		}
		if c.Food || c.Exercise {
			summaryDays = append(summaryDays, ds)
		}
		if c.Biometrics {
			bioDays = append(bioDays, ds)
		}
		if c.Completed {
			completed++
		}
		if c.Exercise {
			exercise++
		}
	}

	// 2. monthly getTotalNutrients ranges
	nutIDs := []struct {
		id  int64
		key string
	}{{cronometer.NutEnergy, "energy_kcal"}, {cronometer.NutProtein, "protein_g"}, {cronometer.NutCarbs, "carbs_g"},
		{cronometer.NutNetCarbs, "net_carbs_g"}, {cronometer.NutFat, "fat_g"}, {291, "fiber_g"}}
	totals := map[string]float64{}
	present := map[string]bool{}
	var servings int64
	months := []wrappedMonth{}
	monthlyDone := true
	for m := time.Date(o.start.Year(), o.start.Month(), 1, 0, 0, 0, 0, time.UTC); !m.After(o.end); m = m.AddDate(0, 1, 0) {
		ms, me := m, m.AddDate(0, 1, -1)
		if ms.Before(o.start) {
			ms = o.start
		}
		if me.After(o.end) {
			me = o.end
		}
		n := int(me.Sub(ms).Hours()/24) + 1
		if !b.take("getTotalNutrients") {
			monthlyDone = false
			skip("totals and monthly trend")
			break
		}
		t, err := s.c.TotalNutrientsRange(ctx, wrappedDate(ms), wrappedDate(me))
		if err != nil {
			return mapCronoErr(fmt.Errorf("%s: %w", m.Format("2006-01"), err))
		}
		servings += t.Servings
		logged := 0
		for _, ds := range foodDays {
			if ds >= ms.Format("2006-01-02") && ds <= me.Format("2006-01-02") {
				logged++
			}
		}
		mm := wrappedMonth{Month: m.Format("2006-01"), DaysLogged: logged}
		for _, nk := range nutIDs {
			if v, ok := t.Nutrients[nk.id]; ok {
				totals[nk.key] += v * float64(n)
				present[nk.key] = true
			}
		}
		if v, ok := t.Nutrients[cronometer.NutEnergy]; ok {
			mm.TotalKcal = round2(v * float64(n))
			if logged > 0 {
				a := round2(v * float64(n) / float64(logged))
				mm.EnergyKcal = &a
			}
		}
		if v, ok := t.Nutrients[cronometer.NutProtein]; ok && logged > 0 {
			a := round2(v * float64(n) / float64(logged))
			mm.ProteinG = &a
		}
		months = append(months, mm)
	}

	out := map[string]any{
		"year": o.year, "start": o.start.Format("2006-01-02"), "end": o.end.Format("2006-01-02"),
		"partial_year": o.partial, "days_in_period": daysTotal,
	}
	logging := map[string]any{
		"days_logged": len(foodDays), "days_completed": completed, "days_with_exercise": exercise,
		"days_with_biometrics": len(bioDays),
		"logged_pct":           round2(100 * float64(len(foodDays)) / float64(daysTotal)),
		"longest_streak":       wrappedLongestStreak(foodDays),
		"current_streak":       wrappedCurrentStreak(foodDays, o.end),
	}
	if len(foodDays) > 0 {
		logging["first_day_logged"] = foodDays[0]
		logging["last_day_logged"] = foodDays[len(foodDays)-1]
	}
	out["logging"] = logging

	if monthlyDone {
		nuts := map[string]any{}
		for _, nk := range nutIDs {
			if !present[nk.key] {
				continue
			}
			item := map[string]any{"total": round2(totals[nk.key]), "avg_per_calendar_day": round2(totals[nk.key] / float64(daysTotal))}
			if len(foodDays) > 0 {
				item["avg_per_logged_day"] = round2(totals[nk.key] / float64(len(foodDays)))
			} else {
				item["avg_per_logged_day"] = nil
			}
			nuts[nk.key] = item
		}
		nuts["servings"] = servings
		out["nutrients"] = nuts
		out["monthly"] = months
	}

	// 3. highest / lowest calorie days
	if o.extremes {
		dayKcal := map[string]float64{}
		done := true
		for _, ds := range summaryDays {
			if !b.take("getTotalNutrients") {
				done = false
				skip("highest/lowest days")
				break
			}
			d, _ := cronometer.ParseDate(ds)
			t, err := s.c.TotalNutrients(ctx, d)
			if err != nil {
				return mapCronoErr(fmt.Errorf("%s: %w", ds, err))
			}
			if t.Servings == 0 && !cal[ds].Food {
				continue // exercise-only day
			}
			if v, ok := t.Nutrients[cronometer.NutEnergy]; ok {
				dayKcal[ds] = v
			}
		}
		if done {
			foodSet := map[string]bool{}
			for _, ds := range foodDays {
				foodSet[ds] = true
			}
			var hi, lo *wrappedDayValue
			for _, ds := range foodDays {
				v, ok := dayKcal[ds]
				if !ok {
					continue
				}
				if hi == nil || v > hi.EnergyKcal || (v == hi.EnergyKcal && ds < hi.Date) {
					hi = &wrappedDayValue{Date: ds, EnergyKcal: round2(v)}
				}
				if lo == nil || v < lo.EnergyKcal || (v == lo.EnergyKcal && ds < lo.Date) {
					lo = &wrappedDayValue{Date: ds, EnergyKcal: round2(v)}
				}
			}
			out["highest_day"] = hi
			out["lowest_day"] = lo
		}
	}

	// 4. top foods
	if o.foods {
		foods, quickAdds, servingsSeen, done, err := wrappedCollectFoods(ctx, s, b, foodDays, flags)
		if err != nil {
			return err
		}
		if !done {
			skip("top foods")
		} else {
			tf, warns := wrappedTopFoods(ctx, s, b, foods, o.top, &skipped)
			if tf != nil {
				tf["servings_seen"] = servingsSeen
				if len(quickAdds) > 0 {
					tf["macro_quick_adds"] = quickAdds
				}
				if monthlyDone {
					if sh, ok := tf["by_share"].(map[string]any); ok {
						if cal, ok := sh["calories"].(map[string]any); ok {
							rebuilt, _ := cal["total_from_foods"].(float64)
							year := round2(totals["energy_kcal"])
							diff := round1(rebuilt - year)
							check := map[string]any{"rebuilt_kcal": rebuilt, "year_total_kcal": year, "diff_kcal": diff,
								"match": math.Abs(diff) <= math.Max(5*float64(len(foodDays)), math.Abs(year)*0.02)}
							tf["calorie_check"] = check
							if check["match"] == false {
								warnings = append(warnings, fmt.Sprintf("per-food calories rebuilt from the food lookup add up to %s kcal, but the year's day totals are %s kcal (diff %s); top-food shares may be off (e.g. recipes or foods whose saved nutrients changed)", wrappedNum(rebuilt), wrappedNum(year), wrappedNum(diff)))
							}
						}
					}
				}
				out["top_foods"] = tf
			}
			warnings = append(warnings, warns...)
		}
	}

	// 5. fasts
	if o.fasts {
		if !b.take("getUserFastsForRange") {
			skip("fasts")
		} else {
			rpc, err := s.c.ReadRPC("getUserFastsForRange", map[string]string{"start": o.start.Format("2006-01-02"), "end": o.end.Format("2006-01-02")})
			if err != nil {
				return usageErr(err)
			}
			resp, err := s.c.CallRPC(ctx, rpc)
			if err != nil {
				return mapCronoErr(err)
			}
			loc, lerr := accountLocation()
			if lerr != nil {
				loc = time.Local
			}
			fasts, err := cronometer.ParseFasts(resp, loc, time.Now())
			if err != nil {
				warnings = append(warnings, "fasts: "+err.Error())
			} else {
				out["fasts"] = wrappedFastStats(fasts, o.start, o.end)
			}
		}
	}

	// 6. weight
	if o.weight {
		w, done, err := wrappedWeights(ctx, s, b, bioDays, flags)
		if err != nil {
			return err
		}
		if !done {
			skip("weight")
		} else {
			out["weight"] = w
		}
	}

	if skipped == nil {
		skipped = []string{}
	}
	out["calls"] = map[string]any{"total": b.used, "max_calls": b.max, "by_kind": b.byKind, "skipped_sections": skipped, "exports_used": 0}
	out["source"] = wrappedSourceNote
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	for _, w := range warnings {
		fmt.Fprintln(cmd.ErrOrStderr(), "warning: "+w)
	}
	if len(skipped) > 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: --max-calls %d reached; skipped: %s\n", b.max, strings.Join(skipped, ", "))
	}
	if flags.asJSON || flags.agent || flags.selectFields != "" {
		return emitCrono(cmd, flags, out, nil)
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), wrappedCard(out))
	return err
}

// wrappedLongestStreak finds the longest run of consecutive dates.
func wrappedLongestStreak(days []string) wrappedStreak {
	best := wrappedStreak{}
	run := 0
	var prev time.Time
	for i, ds := range days {
		d, _ := time.Parse("2006-01-02", ds)
		if i > 0 && d.Sub(prev) == 24*time.Hour {
			run++
		} else {
			run = 1
		}
		if run > best.Days {
			best = wrappedStreak{Days: run, End: ds, Start: d.AddDate(0, 0, -(run - 1)).Format("2006-01-02")}
		}
		prev = d
	}
	return best
}

// wrappedCurrentStreak is the run of consecutive logged days that ends on
// the period's last day or the day before it (today may not be logged yet).
func wrappedCurrentStreak(days []string, end time.Time) wrappedStreak {
	set := map[string]bool{}
	for _, d := range days {
		set[d] = true
	}
	last := end
	if !set[last.Format("2006-01-02")] {
		last = end.AddDate(0, 0, -1)
		if !set[last.Format("2006-01-02")] {
			return wrappedStreak{}
		}
	}
	st := wrappedStreak{End: last.Format("2006-01-02")}
	for d := last; set[d.Format("2006-01-02")]; d = d.AddDate(0, 0, -1) {
		st.Days++
		st.Start = d.Format("2006-01-02")
	}
	return st
}

type wrappedServing struct {
	day     string
	foodID  int64
	measure int64
	grams   float64
}

func wrappedCollectFoods(ctx context.Context, s *cronoSession, b *wrappedBudget, foodDays []string, flags *rootFlags) (map[int64]*wrappedFood, map[int64]int, int, bool, error) {
	foods := map[int64]*wrappedFood{}
	quickAdds := map[int64]int{}
	seen := 0
	for _, ds := range foodDays {
		if !b.take("getDayInfo") {
			return foods, quickAdds, seen, false, nil
		}
		d, _ := cronometer.ParseDate(ds)
		objs, err := dayEntriesOrEmpty(ctx, s, d, flags)
		if err != nil {
			return nil, nil, 0, false, err
		}
		for _, e := range objs {
			if cronometer.KindOf(e) != "serving" || e.Int(8) == 0 {
				continue
			}
			seen++
			id := e.Int(8)
			if wrappedQuickAdd(id, 1) != nil {
				quickAdds[id]++
			}
			f := foods[id]
			if f == nil {
				f = &wrappedFood{FoodID: id, FirstDay: ds, days: map[string]bool{}, measures: map[int64]int{}}
				foods[id] = f
			}
			f.Count++
			f.days[ds] = true
			f.TotalGrams += e.Float(7)
			f.LastDay = ds
			f.measures[e.Int(10)]++
		}
	}
	for _, f := range foods {
		f.DaysLogged = len(f.days)
	}
	return foods, quickAdds, seen, true, nil
}

func wrappedTopFoods(ctx context.Context, s *cronoSession, b *wrappedBudget, foods map[int64]*wrappedFood, top int, skipped *[]string) (map[string]any, []string) {
	var warnings []string
	ids := make([]int64, 0, len(foods))
	for id := range foods {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	details := map[int64]*cronometer.Food{}
	lookupsDone := true
	unreadable := 0
	for _, id := range ids {
		if !b.take("food lookup") {
			lookupsDone = false
			break
		}
		f, err := s.c.Food(ctx, id)
		if err != nil {
			if ExitCode(mapCronoErr(err)) == 4 {
				warnings = append(warnings, "food lookup: session error: "+err.Error())
				lookupsDone = false
				break
			}
			unreadable++
			continue
		}
		details[id] = f
	}
	for _, id := range ids {
		f := foods[id]
		f.Name = fmt.Sprintf("food %d", id)
		d := details[id]
		if d == nil {
			continue
		}
		if names := d.EnglishNames(); len(names) > 0 {
			f.Name = names[0]
		} else if d.Name != "" {
			f.Name = d.Name
		}
		// usual measure: the one most often logged
		var bestM int64
		bestN := 0
		for m, n := range f.measures {
			if n > bestN || (n == bestN && m < bestM) {
				bestM, bestN = m, n
			}
		}
		for _, m := range d.Measures {
			if m.ID == bestM && m.GramsPerOne > 0 {
				f.UsualMeasure = m.Name
				a := round2(f.TotalGrams / m.GramsPerOne)
				f.UsualAmount = &a
			}
		}
		if l, ok := wrappedLiters(id, d, f.TotalGrams); ok {
			l = round3(l)
			f.Liters = &l
		}
		if d.HasNutrients {
			set := func(nid int64, dst **float64) {
				v, _ := d.NutrientPer100g(nid)
				x := round2(v * f.TotalGrams / 100)
				*dst = &x
			}
			set(cronometer.NutEnergy, &f.EnergyKcal)
			set(cronometer.NutProtein, &f.ProteinG)
			set(cronometer.NutCarbs, &f.CarbsG)
			set(cronometer.NutFat, &f.FatG)
		}
		if qa := wrappedQuickAdd(id, f.TotalGrams); qa != nil {
			f.EnergyKcal, f.ProteinG, f.CarbsG, f.FatG = qa[0], qa[1], qa[2], qa[3]
		}
	}
	list := make([]*wrappedFood, 0, len(foods))
	for _, id := range ids {
		f := foods[id]
		f.TotalGrams = round2(f.TotalGrams)
		list = append(list, f)
	}
	byCount := append([]*wrappedFood{}, list...)
	sort.SliceStable(byCount, func(i, j int) bool {
		if byCount[i].Count != byCount[j].Count {
			return byCount[i].Count > byCount[j].Count
		}
		if byCount[i].DaysLogged != byCount[j].DaysLogged {
			return byCount[i].DaysLogged > byCount[j].DaysLogged
		}
		return byCount[i].Name < byCount[j].Name
	})
	byDays := append([]*wrappedFood{}, list...)
	sort.SliceStable(byDays, func(i, j int) bool {
		if byDays[i].DaysLogged != byDays[j].DaysLogged {
			return byDays[i].DaysLogged > byDays[j].DaysLogged
		}
		if byDays[i].Count != byDays[j].Count {
			return byDays[i].Count > byDays[j].Count
		}
		return byDays[i].Name < byDays[j].Name
	})
	clip := func(l []*wrappedFood) []*wrappedFood {
		if len(l) > top {
			l = l[:top]
		}
		if l == nil {
			return []*wrappedFood{}
		}
		return l
	}
	out := map[string]any{
		"distinct_foods": len(list),
		"by_count":       clip(byCount),
		"by_days_logged": clip(byDays),
	}
	shares := map[string]any{}
	missing := 0
	for _, nk := range []struct {
		key string
		get func(*wrappedFood) *float64
	}{{"calories", func(f *wrappedFood) *float64 { return f.EnergyKcal }}, {"protein", func(f *wrappedFood) *float64 { return f.ProteinG }},
		{"carbs", func(f *wrappedFood) *float64 { return f.CarbsG }}, {"fat", func(f *wrappedFood) *float64 { return f.FatG }}} {
		total := 0.0
		var rows []wrappedShare
		for _, f := range list {
			v := nk.get(f)
			if v == nil {
				if nk.key == "calories" {
					missing++
				}
				continue
			}
			total += *v
			if *v > 0 {
				rows = append(rows, wrappedShare{FoodID: f.FoodID, Name: f.Name, Amount: *v})
			}
		}
		sort.SliceStable(rows, func(i, j int) bool {
			if rows[i].Amount != rows[j].Amount {
				return rows[i].Amount > rows[j].Amount
			}
			return rows[i].Name < rows[j].Name
		})
		for i := range rows {
			if total > 0 {
				rows[i].Percent = round2(100 * rows[i].Amount / total)
			}
		}
		if len(rows) > top {
			rows = rows[:top]
		}
		if rows == nil {
			rows = []wrappedShare{}
		}
		shares[nk.key] = map[string]any{"top": rows, "total_from_foods": round2(total)}
	}
	out["by_share"] = shares
	out["foods_without_nutrients"] = missing
	out["foods_unreadable"] = unreadable
	out["nutrients_complete"] = lookupsDone && missing == 0
	if !lookupsDone {
		*skipped = append(*skipped, "top foods by share of calories/macros")
		out["by_share"] = nil
	}
	return out, warnings
}

// wrappedLiters estimates the total volume of a drink: total grams converted
// with the food's own mL measure (grams per mL), or 1 g = 1 mL when the food
// only has fl oz / L measures. Only Cronometer's Water food and foods whose
// name says water, milk, juice, drink or beverage get a volume, so a cup or
// fl oz measure on a solid food never turns into liters.
func wrappedLiters(id int64, d *cronometer.Food, grams float64) (float64, bool) {
	name := strings.ToLower(d.Name + " " + strings.Join(d.EnglishNames(), " "))
	drink := id == wrappedWaterFoodID
	for _, w := range []string{"water", "milk", "juice", "drink", "beverage", "kombucha", "smoothie"} {
		if strings.Contains(name, w) {
			drink = true
		}
	}
	if !drink {
		return 0, false
	}
	gramsPerML := 0.0
	volume := false
	for _, m := range d.Measures {
		n := strings.ToLower(strings.TrimSpace(m.Name))
		switch {
		case n == "ml" || n == "milliliter" || n == "millilitre" || strings.HasPrefix(n, "ml ") || strings.HasPrefix(n, "ml,"):
			if m.Amount > 0 && m.Grams > 0 && gramsPerML == 0 {
				gramsPerML = m.Grams / m.Amount
			}
			volume = true
		case n == "l" || n == "liter" || n == "litre" || n == "fl oz" || strings.HasPrefix(n, "fl oz") || n == "floz":
			volume = true
		}
	}
	if !volume {
		return 0, false
	}
	if gramsPerML <= 0 {
		gramsPerML = 1
	}
	return grams / gramsPerML / 1000, true
}

// wrappedQuickAdd gives the nutrients of Cronometer's Quick Add system foods
// from the logged grams (macro quick adds log grams of the macro; the
// calorie quick add logs 100 g per kcal), or nil for any other food.
func wrappedQuickAdd(id int64, grams float64) []*float64 {
	p := func(v float64) *float64 { x := round2(v); return &x }
	z := p(0)
	switch id {
	case quickAddProteinFoodID:
		return []*float64{p(4 * grams), p(grams), z, z}
	case quickAddCarbsFoodID:
		return []*float64{p(4 * grams), z, p(grams), z}
	case quickAddFatFoodID:
		return []*float64{p(9 * grams), z, z, p(grams)}
	case quickAddCalorieFoodID:
		return []*float64{p(grams / 100), z, z, z}
	}
	return nil
}

func wrappedFastStats(fasts []cronometer.Fast, start, end time.Time) map[string]any {
	lo, hi := start.Format("2006-01-02"), end.Format("2006-01-02")
	n := 0
	total, longest := 0.0, 0.0
	var longestName, longestStart string
	for _, f := range fasts {
		if f.Status != "completed" || f.End == "" || len(f.Start) < 10 {
			continue
		}
		sd := f.Start[:10]
		if sd < lo || sd > hi {
			continue
		}
		n++
		total += f.DurationHours
		if f.DurationHours > longest {
			longest, longestName, longestStart = f.DurationHours, f.Name, sd
		}
	}
	out := map[string]any{"completed": n, "total_hours": round2(total), "longest_hours": round2(longest)}
	if n > 0 {
		out["avg_hours"] = round2(total / float64(n))
		out["longest_start"] = longestStart
		if longestName != "" {
			out["longest_name"] = longestName
		}
	}
	return out
}

func wrappedWeights(ctx context.Context, s *cronoSession, b *wrappedBudget, bioDays []string, flags *rootFlags) (map[string]any, bool, error) {
	if len(bioDays) == 0 {
		return map[string]any{"entries": 0}, true, nil
	}
	if !b.take("getMetrics") {
		return nil, false, nil
	}
	metrics, err := s.c.Metrics(ctx)
	if err != nil {
		return nil, false, mapCronoErr(err)
	}
	units := map[int64]cronometer.MetricUnit{}
	for _, m := range metrics {
		if m.ID == 1 || strings.EqualFold(m.Name, "Weight") {
			for _, u := range m.Units {
				units[u.ID] = u
			}
		}
	}
	var ws []wrappedWeight
	for _, ds := range bioDays {
		if !b.take("getDayInfo") {
			return nil, false, nil
		}
		d, _ := cronometer.ParseDate(ds)
		objs, err := dayEntriesOrEmpty(ctx, s, d, flags)
		if err != nil {
			return nil, false, err
		}
		for _, e := range objs {
			if cronometer.KindOf(e) != "biometric" || e.Int(5) != 1 {
				continue
			}
			w := wrappedWeight{Date: ds, Value: e.Float(0), Kg: e.Float(0)}
			if u, ok := units[e.Int(13)]; ok {
				w.Unit = u.Name
				if u.Factor > 0 {
					w.Kg = e.Float(0) * u.Factor
				}
			}
			w.Value, w.Kg = round2(w.Value), round2(w.Kg)
			ws = append(ws, w)
		}
	}
	sort.SliceStable(ws, func(i, j int) bool { return ws[i].Date < ws[j].Date })
	out := map[string]any{"entries": len(ws)}
	if len(ws) > 0 {
		out["first"] = ws[0]
		out["last"] = ws[len(ws)-1]
		out["change_kg"] = round2(ws[len(ws)-1].Kg - ws[0].Kg)
	}
	return out, true, nil
}

// ------------------------------------------------------------ card output

func wrappedCard(o map[string]any) string {
	var b strings.Builder
	year := o["year"]
	fmt.Fprintf(&b, "# Cronometer Wrapped %v\n\n", year)
	fmt.Fprintf(&b, "%v to %v", o["start"], o["end"])
	if p, _ := o["partial_year"].(bool); p {
		fmt.Fprintf(&b, " (year so far)")
	}
	fmt.Fprintf(&b, ", %v days\n\n", o["days_in_period"])

	if l, ok := o["logging"].(map[string]any); ok {
		fmt.Fprintf(&b, "## Logging\n\n")
		fmt.Fprintf(&b, "- Days with food logged: **%v** of %v (%v%%)\n", l["days_logged"], o["days_in_period"], l["logged_pct"])
		fmt.Fprintf(&b, "- Days marked complete: %v; days with exercise: %v\n", l["days_completed"], l["days_with_exercise"])
		if ls, ok := l["longest_streak"].(wrappedStreak); ok && ls.Days > 0 {
			fmt.Fprintf(&b, "- Longest logging streak: **%d days** (%s to %s)\n", ls.Days, ls.Start, ls.End)
		}
		if cs, ok := l["current_streak"].(wrappedStreak); ok && cs.Days > 0 {
			fmt.Fprintf(&b, "- Streak running at the end: %d days (%s to %s)\n", cs.Days, cs.Start, cs.End)
		}
		if f, ok := l["first_day_logged"]; ok {
			fmt.Fprintf(&b, "- First day logged: %v; last day logged: %v\n", f, l["last_day_logged"])
		}
		b.WriteString("\n")
	}
	if n, ok := o["nutrients"].(map[string]any); ok {
		fmt.Fprintf(&b, "## Nutrition\n\n")
		fmt.Fprintf(&b, "| Nutrient | Total | Avg per logged day |\n|---|---:|---:|\n")
		for _, k := range []struct{ key, label string }{{"energy_kcal", "Energy (kcal)"}, {"protein_g", "Protein (g)"}, {"carbs_g", "Carbs (g)"},
			{"net_carbs_g", "Net carbs (g)"}, {"fat_g", "Fat (g)"}, {"fiber_g", "Fiber (g)"}} {
			it, ok := n[k.key].(map[string]any)
			if !ok {
				continue
			}
			avg := "-"
			if it["avg_per_logged_day"] != nil {
				avg = wrappedNum(it["avg_per_logged_day"])
			}
			fmt.Fprintf(&b, "| %s | %s | %s |\n", k.label, wrappedNum(it["total"]), avg)
		}
		fmt.Fprintf(&b, "\nServings logged: %v\n\n", n["servings"])
	}
	hi, hasHi := o["highest_day"].(*wrappedDayValue)
	lo, hasLo := o["lowest_day"].(*wrappedDayValue)
	if hasHi || hasLo {
		fmt.Fprintf(&b, "## Highest and lowest days\n\n")
		if hi != nil {
			fmt.Fprintf(&b, "- Highest-calorie day: **%s** (%s kcal)\n", hi.Date, wrappedNum(hi.EnergyKcal))
		}
		if lo != nil {
			fmt.Fprintf(&b, "- Lowest-calorie logged day: **%s** (%s kcal)\n", lo.Date, wrappedNum(lo.EnergyKcal))
		}
		b.WriteString("\n")
	}
	if tf, ok := o["top_foods"].(map[string]any); ok {
		fmt.Fprintf(&b, "## Top foods\n\n")
		fmt.Fprintf(&b, "%v distinct foods.\n\n", tf["distinct_foods"])
		if l, ok := tf["by_count"].([]*wrappedFood); ok && len(l) > 0 {
			fmt.Fprintf(&b, "By servings logged:\n\n")
			for i, f := range l {
				amt := fmt.Sprintf("%s g", wrappedNum(f.TotalGrams))
				if f.Liters != nil {
					amt += fmt.Sprintf(", about %s L", wrappedNum(*f.Liters))
				}
				fmt.Fprintf(&b, "%d. %s: **%dx** on %d day(s) (%s)\n", i+1, f.Name, f.Count, f.DaysLogged, amt)
			}
			b.WriteString("\n")
		}
		if l, ok := tf["by_days_logged"].([]*wrappedFood); ok && len(l) > 0 {
			fmt.Fprintf(&b, "By days logged:\n\n")
			for i, f := range l {
				fmt.Fprintf(&b, "%d. %s: **%d day(s)**, %dx\n", i+1, f.Name, f.DaysLogged, f.Count)
			}
			b.WriteString("\n")
		}
		if sh, ok := tf["by_share"].(map[string]any); ok {
			for _, k := range []struct{ key, label, unit string }{{"calories", "calories", "kcal"}, {"protein", "protein", "g"}, {"carbs", "carbs", "g"}, {"fat", "fat", "g"}} {
				m, ok := sh[k.key].(map[string]any)
				if !ok {
					continue
				}
				rows, _ := m["top"].([]wrappedShare)
				if len(rows) == 0 {
					continue
				}
				fmt.Fprintf(&b, "Top sources of %s:\n\n", k.label)
				for i, r := range rows {
					fmt.Fprintf(&b, "%d. %s: %s%% (%s %s)\n", i+1, r.Name, wrappedNum(r.Percent), wrappedNum(r.Amount), k.unit)
				}
				b.WriteString("\n")
			}
		}
	}
	if f, ok := o["fasts"].(map[string]any); ok {
		fmt.Fprintf(&b, "## Fasts\n\n")
		fmt.Fprintf(&b, "- Completed fasts: **%v**", f["completed"])
		if f["completed"] != 0 {
			fmt.Fprintf(&b, "; total %s h; longest %s h", wrappedNum(f["total_hours"]), wrappedNum(f["longest_hours"]))
		}
		b.WriteString("\n\n")
	}
	if w, ok := o["weight"].(map[string]any); ok {
		fmt.Fprintf(&b, "## Weight\n\n")
		first, ok1 := w["first"].(wrappedWeight)
		last, ok2 := w["last"].(wrappedWeight)
		if ok1 && ok2 {
			fmt.Fprintf(&b, "- First: %s %s on %s\n- Last: %s %s on %s\n- Change: %s kg (%v entries)\n",
				wrappedNum(first.Value), first.Unit, first.Date, wrappedNum(last.Value), last.Unit, last.Date, wrappedNum(w["change_kg"]), w["entries"])
		} else {
			fmt.Fprintf(&b, "- No weight logged in this period.\n")
		}
		b.WriteString("\n")
	}
	if ms, ok := o["monthly"].([]wrappedMonth); ok && len(ms) > 0 {
		fmt.Fprintf(&b, "## Monthly trend\n\n| Month | Days logged | Avg kcal / logged day | Avg protein (g) |\n|---|---:|---:|---:|\n")
		for _, m := range ms {
			k, p := "-", "-"
			if m.EnergyKcal != nil {
				k = wrappedNum(*m.EnergyKcal)
			}
			if m.ProteinG != nil {
				p = wrappedNum(*m.ProteinG)
			}
			fmt.Fprintf(&b, "| %s | %d | %s | %s |\n", m.Month, m.DaysLogged, k, p)
		}
		b.WriteString("\n")
	}
	if c, ok := o["calls"].(map[string]any); ok {
		fmt.Fprintf(&b, "_%v read calls, 0 exports._\n", c["total"])
		if sk, ok := c["skipped_sections"].([]string); ok && len(sk) > 0 {
			fmt.Fprintf(&b, "\n_Skipped (--max-calls reached): %s._\n", strings.Join(sk, ", "))
		}
	}
	return b.String()
}

func wrappedNum(v any) string {
	switch x := v.(type) {
	case float64:
		if math.Abs(x) >= 1000 {
			s := fmt.Sprintf("%.0f", x)
			// thousands separators
			neg := strings.HasPrefix(s, "-")
			s = strings.TrimPrefix(s, "-")
			var parts []string
			for len(s) > 3 {
				parts = append([]string{s[len(s)-3:]}, parts...)
				s = s[:len(s)-3]
			}
			parts = append([]string{s}, parts...)
			out := strings.Join(parts, ",")
			if neg {
				out = "-" + out
			}
			return out
		}
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.1f", x), "0"), ".")
	case nil:
		return "-"
	}
	return fmt.Sprint(v)
}
