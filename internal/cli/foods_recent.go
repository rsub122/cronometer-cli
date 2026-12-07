package cli

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
	"github.com/spf13/cobra"
)

// foods recent / foods frequent (v0.4.14): "log my usual X" for agents,
// built from the web diary RPC only: getDayInfo once per day in the window
// plus food lookup once per distinct food for its name and measures. No CSV
// export is used and no nutrients are read or stored.
//
// The output mirrors rwestergren/cronometer-api-mcp #98 get_recent_foods /
// get_frequent_foods (food_id, name, recent_count, reference_serving with
// measure_id/measure/grams, diary group) but is computed from the diary
// itself, so it has a real date window and true counts, and its field names
// line up with diary add (--food food_id --unit measure_id --amount amount
// --meal meal).

const (
	recentDefaultDays  = 30
	recentDefaultLimit = 25
	recentMaxLimit     = 500
	recentSourceNote   = "web diary RPC: getDayInfo per day + food lookup per distinct food (name and measures only); 0 CSV exports; counts are servings logged in the window"
)

// recentUse is one logged serving as foods recent sees it.
type recentUse struct {
	Date      string
	Time      string // HH:MM or ""
	Seq       int    // global order: later day, later entry -> larger
	FoodID    int64
	MeasureID int64
	Grams     float64
	Group     int64
}

// recentFood is what the food lookup gives the command (nothing nutritional).
type recentFood struct {
	Name     string
	Measures []cronometer.Measure
	Known    bool
}

type recentRow struct {
	FoodID      int64          `json:"food_id"`
	Name        string         `json:"name"`
	Count       int            `json:"count"`
	RecentCount int            `json:"recent_count"`
	DaysLogged  int            `json:"days_logged"`
	FirstUsed   string         `json:"first_used"`
	LastUsed    string         `json:"last_used"`
	LastTime    string         `json:"last_time,omitempty"`
	MeasureID   int64          `json:"measure_id"`
	Measure     *string        `json:"measure"`
	Amount      *float64       `json:"amount"`
	Grams       float64        `json:"grams"`
	Meal        string         `json:"meal"`
	DiaryGroup  int64          `json:"diary_group"`
	UsualCount  int            `json:"usual_serving_count"`
	Reference   map[string]any `json:"reference_serving"`
	DiaryAdd    string         `json:"diary_add"`
	seq         int
}

type servingKey struct {
	measure int64
	grams   string
}

// aggregateRecentFoods groups servings by food and picks each food's usual
// serving (most common measure + grams) and usual meal (most common group);
// ties go to the most recent use. sortBy is "recent" (last use first) or
// "frequent" (count first, ties in recent order). total is the number of
// distinct foods in the window that match query, before limit is applied.
func aggregateRecentFoods(uses []recentUse, foods map[int64]recentFood, groups []cronometer.DiaryGroup, sortBy, query string, limit int) (rows []recentRow, total int) {
	type acc struct {
		uses []recentUse
	}
	by := map[int64]*acc{}
	var order []int64
	for _, u := range uses {
		a, ok := by[u.FoodID]
		if !ok {
			a = &acc{}
			by[u.FoodID] = a
			order = append(order, u.FoodID)
		}
		a.uses = append(a.uses, u)
	}
	q := strings.ToLower(strings.TrimSpace(query))
	for _, id := range order {
		a := by[id]
		fi := foods[id]
		name := fi.Name
		if name == "" {
			name = fmt.Sprintf("food %d", id)
		}
		if q != "" && !strings.Contains(strings.ToLower(name), q) {
			continue
		}
		days := map[string]bool{}
		sCount := map[servingKey]int{}
		sLast := map[servingKey]int{}
		gCount := map[int64]int{}
		gLast := map[int64]int{}
		last, first := a.uses[0], a.uses[0]
		for _, u := range a.uses {
			days[u.Date] = true
			k := servingKey{u.MeasureID, strconv.FormatFloat(round2(u.Grams), 'f', -1, 64)}
			sCount[k]++
			if u.Seq >= sLast[k] {
				sLast[k] = u.Seq
			}
			gCount[u.Group]++
			if u.Seq >= gLast[u.Group] {
				gLast[u.Group] = u.Seq
			}
			if u.Seq > last.Seq {
				last = u
			}
			if u.Seq < first.Seq {
				first = u
			}
		}
		var best servingKey
		bestN, bestSeq := -1, -1
		for k, n := range sCount {
			if n > bestN || (n == bestN && sLast[k] > bestSeq) {
				best, bestN, bestSeq = k, n, sLast[k]
			}
		}
		var grp int64
		gN, gSeq := -1, -1
		for g, n := range gCount {
			if n > gN || (n == gN && gLast[g] > gSeq) {
				grp, gN, gSeq = g, n, gLast[g]
			}
		}
		grams, _ := strconv.ParseFloat(best.grams, 64)
		r := recentRow{FoodID: id, Name: name, Count: len(a.uses), RecentCount: len(a.uses), DaysLogged: len(days),
			FirstUsed: first.Date, LastUsed: last.Date, LastTime: last.Time, MeasureID: best.measure, Grams: grams,
			Meal: groupName(groups, grp), DiaryGroup: grp, UsualCount: bestN, seq: last.Seq}
		for _, m := range fi.Measures {
			if m.ID == best.measure {
				mn := m.Name
				r.Measure = &mn
				if m.GramsPerOne > 0 {
					amt := round3(grams / m.GramsPerOne)
					r.Amount = &amt
				}
				break
			}
		}
		r.Reference = map[string]any{"measure_id": r.MeasureID, "measure": r.Measure, "amount": r.Amount, "grams": r.Grams}
		r.DiaryAdd = recentDiaryAddHint(r)
		rows = append(rows, r)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].seq > rows[j].seq })
	if sortBy == "frequent" {
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Count > rows[j].Count })
	}
	total = len(rows)
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, total
}

// orderRecentUses sorts servings oldest first: by date, then logged time
// (untimed entries first within a day), then diary order; Seq is renumbered
// so a larger Seq is a more recent use.
func orderRecentUses(uses []recentUse) {
	sort.SliceStable(uses, func(i, j int) bool {
		if uses[i].Date != uses[j].Date {
			return uses[i].Date < uses[j].Date
		}
		if uses[i].Time != uses[j].Time {
			return uses[i].Time < uses[j].Time
		}
		return uses[i].Seq < uses[j].Seq
	})
	for i := range uses {
		uses[i].Seq = i + 1
	}
}

func round3(f float64) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(f, 'f', 3, 64), 64)
	return v
}

// recentDiaryAddHint is the diary add line that logs the usual serving again
// (--date and, for --meal, the account's group name).
func recentDiaryAddHint(r recentRow) string {
	meal := r.Meal
	if strings.ContainsAny(meal, " '\"") {
		meal = strconv.Quote(meal)
	}
	if r.Amount != nil && r.MeasureID != 0 {
		return fmt.Sprintf("cronometer-cli diary add --date today --food %d --unit %d --amount %g --meal %s", r.FoodID, r.MeasureID, *r.Amount, meal)
	}
	return fmt.Sprintf("cronometer-cli diary add --date today --food %d --grams %g --meal %s", r.FoodID, r.Grams, meal)
}

func newFoodsRecentCmd(flags *rootFlags) *cobra.Command {
	var days, limit int
	var sortBy, query, end string
	cmd := &cobra.Command{
		Use:     "recent",
		Aliases: []string{"frequent"},
		Short:   "Foods you logged recently or most often, with their usual serving and meal; use before foods search for \"my usual X\" (web diary RPC, 0 exports)",
		Long: `Lists the foods in your diary over the last --days days (default 30,
at most 93; --end moves the window's last day back), one row per food, so an agent can "log my usual X" with diary add.

Per food: food_id, name, count (servings logged in the window; recent_count is
the same number, named as in rwestergren/cronometer-api-mcp get_recent_foods),
days_logged, first_used, last_used (and last_time when the entry has a time),
the usual serving (the most common measure + grams; ties go to the most recent
use): measure_id, measure, amount (in that measure), grams, also nested as
reference_serving; the usual meal (most common diary group): meal, diary_group;
and a ready diary_add command line for that serving.

Top level (JSON): foods_count is the number of rows returned; total_foods is
the number of distinct foods in the window that match --query, before --limit;
truncated is true when --limit cut the list (total_foods > foods_count).

--sort recent (default) puts the most recently logged food first; --sort
frequent ranks by count, ties in recent order. "foods frequent" is the same
command with --sort frequent as its default.

Source: getDayInfo once per day plus one REST food lookup (GET
/api/v3/food/{id}) per distinct food (name and measures only). It uses no CSV export and reads or stores no nutrients, and
it never writes. Unlike Cronometer's own remembered-foods list (about 50 items,
no date range), counts are true diary counts for the window. Foods the lookup
cannot read show as "food <id>" with measure and amount null. Meal names come
from the account's saved diary-group layout (Cronometer's default layout when
none was read).`,
		Example: `  cronometer-cli foods recent
  cronometer-cli foods recent --days 30 --json
  cronometer-cli foods recent --sort frequent --limit 10
  cronometer-cli foods frequent --query yogurt --json
  cronometer-cli foods recent --end 2026-07-31 --days 31`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("sort") && cmd.CalledAs() == "frequent" {
				sortBy = "frequent"
			}
			sortBy = strings.ToLower(strings.TrimSpace(sortBy))
			if sortBy != "recent" && sortBy != "frequent" {
				return usageErr(fmt.Errorf("--sort must be recent or frequent"))
			}
			if days < 1 || days > dupesMaxDays {
				return usageErr(fmt.Errorf("--days must be between 1 and %d", dupesMaxDays))
			}
			if limit < 1 || limit > recentMaxLimit {
				return usageErr(fmt.Errorf("--limit must be between 1 and %d", recentMaxLimit))
			}
			now, err := accountNow()
			if err != nil {
				return err
			}
			r, err := resolveRange("", "", "", days, now)
			if err != nil {
				return err
			}
			if strings.TrimSpace(end) != "" {
				// --end anchors the window on an earlier day (same N days).
				e, err := parseDay(end, now)
				if err != nil {
					return err
				}
				r = dateRange{Start: e.AddDate(0, 0, -(days - 1)).Format("2006-01-02"), End: e.Format("2006-01-02")}
			}
			ds, err := dupesDays(r)
			if err != nil {
				return err
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, fmt.Sprintf("getDayInfo x%d (%s..%s) + food lookup per distinct food (name/measures); read-only, 0 exports (sort=%s query=%q)", len(ds), r.Start, r.End, sortBy, query))
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			groups := cronometer.DefaultDiaryGroups()
			if len(s.c.Session.DiaryGroups) > 0 {
				groups = s.c.Session.DiaryGroups
			}
			var uses []recentUse
			seq := 0
			for _, d := range ds {
				objs, err := dayEntriesOrEmpty(ctx, s, d, flags)
				if err != nil {
					return err
				}
				for _, o := range objs {
					if cronometer.KindOf(o) != "serving" {
						continue
					}
					seq++
					u := recentUse{Date: d.String(), Seq: seq, FoodID: o.Int(8), MeasureID: o.Int(10), Grams: o.Float(7), Group: cronometer.EntryGroup(o)}
					if t, ok := o.ObjAt(5); ok {
						u.Time = fmt.Sprintf("%02d:%02d", t.Int(0), t.Int(1))
					}
					if u.FoodID == 0 {
						continue
					}
					uses = append(uses, u)
				}
			}
			orderRecentUses(uses)
			foods := map[int64]recentFood{}
			for _, u := range uses {
				if _, ok := foods[u.FoodID]; ok {
					continue
				}
				fi := recentFood{}
				if f, ferr := s.c.Food(ctx, u.FoodID); ferr == nil {
					fi.Known = true
					if names := f.EnglishNames(); len(names) > 0 {
						fi.Name = names[0]
					}
					fi.Measures = f.Measures
				} else if ExitCode(mapCronoErr(ferr)) == 4 {
					return mapCronoErr(ferr)
				}
				foods[u.FoodID] = fi
			}
			rows, total := aggregateRecentFoods(uses, foods, groups, sortBy, query, limit)
			if flags.asJSON || flags.agent || flags.selectFields != "" {
				return emitCrono(cmd, flags, map[string]any{
					"start": r.Start, "end": r.End, "days": len(ds), "sort": sortBy, "query": query,
					"servings_checked": len(uses), "foods_count": len(rows), "total_foods": total,
					"truncated": total > len(rows), "foods": nonNil(rows), "source": recentSourceNote,
				}, nil)
			}
			flat := make([]map[string]any, 0, len(rows))
			for _, x := range rows {
				flat = append(flat, map[string]any{"name": x.Name, "count": x.Count, "last_used": x.LastUsed, "meal": x.Meal,
					"amount": x.Amount, "measure": x.Measure, "grams": x.Grams, "food_id": x.FoodID, "measure_id": x.MeasureID})
			}
			if flags.csv || flags.plain {
				return emitCrono(cmd, flags, flat, recentColumns)
			}
			w := cmd.OutOrStdout()
			if len(rows) == 0 {
				fmt.Fprintf(w, "No foods logged on %s..%s (%d days).\n", r.Start, r.End, len(ds))
				return nil
			}
			if total > len(rows) {
				fmt.Fprintf(w, "%d of %d food(s) on %s..%s, sorted by %s (%d servings; raise --limit for more):\n", len(rows), total, r.Start, r.End, sortBy, len(uses))
			} else {
				fmt.Fprintf(w, "%d food(s) on %s..%s, sorted by %s (%d servings):\n", len(rows), r.Start, r.End, sortBy, len(uses))
			}
			for _, x := range rows {
				serving := fmt.Sprintf("%g g", x.Grams)
				if x.Amount != nil && x.Measure != nil {
					serving = fmt.Sprintf("%g x %s (%g g)", *x.Amount, *x.Measure, x.Grams)
				}
				fmt.Fprintf(w, "  %3dx  last %s  %-11s %-28s %s  [food %d, unit %d]\n", x.Count, x.LastUsed, x.Meal, serving, x.Name, x.FoodID, x.MeasureID)
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&days, "days", recentDefaultDays, "Window: the last N days ending today, or ending --end (1-93)")
	cmd.Flags().StringVar(&end, "end", "", "Last day of the window YYYY-MM-DD|today|yesterday (default today)")
	cmd.Flags().StringVar(&sortBy, "sort", "recent", "recent (last logged first) or frequent (most servings first; ties in recent order)")
	cmd.Flags().StringVar(&query, "query", "", "Only foods whose name contains this (case-insensitive)")
	cmd.Flags().IntVar(&limit, "limit", recentDefaultLimit, "Max foods to return (1-500)")
	// "foods frequent --help" should show "foods frequent" in its usage line,
	// not the primary name. Cobra builds the usage line from Use, so swap it
	// for the duration of the help call.
	cmd.SetHelpFunc(func(c *cobra.Command, a []string) {
		help := (&cobra.Command{}).HelpFunc()
		if p := c.Parent(); p != nil {
			help = p.HelpFunc()
		}
		if c.CalledAs() == "frequent" {
			savedUse, savedAliases := c.Use, c.Aliases
			c.Use, c.Aliases = "frequent", []string{"recent"}
			defer func() { c.Use, c.Aliases = savedUse, savedAliases }()
		}
		help(c, a)
	})
	return annotateRead(cmd)
}

var recentColumns = []string{"name", "count", "last_used", "meal", "amount", "measure", "grams", "food_id", "measure_id"}
