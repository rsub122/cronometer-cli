package cli

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"

	"github.com/spf13/cobra"
)

// Duplicate-entry check (v0.4.6). Driven by r/cronometer reports of
// integrations (e.g. Google Health) double-importing calories: a read-only
// pass over getDayInfo that flags entries logged twice on the same day.
//
// Cronometer exposes no import-source / origin field for diary entries: the
// servings export is Day,Group,Food Name,Amount,Category and the GWT Serving
// carries day, order/group, time, user, grams, food id, entry id, measure id
// and two unlabelled ints (checked live 2026-11-02, web build 462A37A7). So
// findings report what is there (ids, group, time, grams, kcal) and say so.

const dupesSourceNote = "not exposed: Cronometer's servings export and getDayInfo entries carry no import-source/origin field (checked 2026-11-02)"

// dupesMaxDays caps one run (one getDayInfo per day plus one getFood per food).
const dupesMaxDays = 93

// dupeEntry is one diary entry as the checker sees it.
type dupeEntry struct {
	ID        string
	Kind      string // "serving" or "exercise"
	Group     int64
	GroupName string
	Time      string
	FoodID    int64
	Name      string
	Grams     float64
	Minutes   float64
	Kcal      float64
	HasKcal   bool
}

// dupeFinding is one set of entries that look like the same thing logged twice.
type dupeFinding struct {
	Date      string      `json:"date"`
	Match     string      `json:"match"` // same_food | same_exercise | same_exercise_other_name | same_calories
	Kind      string      `json:"entry_kind"`
	Name      string      `json:"name"`
	Count     int         `json:"count"`
	KcalEach  *float64    `json:"kcal_each"`
	KcalExtra *float64    `json:"kcal_extra"`
	Entries   []dupeEntry `json:"-"`
	IDs       []string    `json:"ids"`
}

func round0(f float64) float64 { return math.Round(f) }

// findDupes flags, for one day's entries:
//   - same_food: servings of the same food id with the same grams (any group);
//   - same_exercise: exercises with the same name, minutes and kcal burned;
//   - same_exercise_other_name (v0.4.7): exercises with different names but
//     the same minutes and whole-number kcal, e.g. Health Connect logging one
//     walk as both "Walk" and "Other". Needs minutes > 0; ignores --min-kcal.
//     When a set has two or more names it replaces same_exercise for those
//     entries, so one walk logged three times is reported once;
//   - same_calories: entries of one kind with different foods/names whose kcal
//     round to the same whole number, when that is at least minKcal.
//
// Entries already in a same_food / same_exercise / same_exercise_other_name
// set are not re-reported as same_calories unless a different food (or a
// different exercise) also shares the kcal.
func findDupes(date string, es []dupeEntry, minKcal float64) []dupeFinding {
	var out []dupeFinding
	// Cross-name exercise sets first: minutes + whole kcal, >= 2 names.
	cross := map[string][]dupeEntry{}
	var crossKeys []string
	for _, e := range es {
		if e.Kind != "exercise" || e.Minutes <= 0 || !e.HasKcal {
			continue
		}
		key := crossExerciseKey(e)
		if _, ok := cross[key]; !ok {
			crossKeys = append(crossKeys, key)
		}
		cross[key] = append(cross[key], e)
	}
	// crossOf maps an entry id to its cross-name set key (only sets with >= 2 names).
	crossOf := map[string]string{}
	for _, k := range crossKeys {
		g := cross[k]
		names := map[string]bool{}
		for _, e := range g {
			names[normName(e.Name)] = true
		}
		if len(names) < 2 {
			delete(cross, k)
			continue
		}
		for _, e := range g {
			crossOf[e.ID] = k
		}
	}
	exact := map[string][]dupeEntry{}
	var exactKeys []string
	for _, e := range es {
		var key string
		switch e.Kind {
		case "serving":
			key = fmt.Sprintf("s|%d|%.2f", e.FoodID, e.Grams)
		case "exercise":
			key = fmt.Sprintf("e|%s|%.2f|%.1f", normName(e.Name), e.Minutes, e.Kcal)
		default:
			continue
		}
		if _, ok := exact[key]; !ok {
			exactKeys = append(exactKeys, key)
		}
		exact[key] = append(exact[key], e)
	}
	for _, k := range exactKeys {
		g := exact[k]
		if len(g) < 2 {
			continue
		}
		match := "same_food"
		if g[0].Kind == "exercise" {
			if _, inCross := crossOf[g[0].ID]; inCross {
				continue // reported below as one same_exercise_other_name set
			}
			match = "same_exercise"
		}
		out = append(out, newFinding(date, match, g[0].Name, g))
	}
	crossName := map[string]string{} // set key -> "Walk/Other"
	for _, k := range crossKeys {
		g, ok := cross[k]
		if !ok {
			continue
		}
		var names []string
		seen := map[string]bool{}
		for _, e := range g {
			if n := normName(e.Name); !seen[n] {
				seen[n] = true
				names = append(names, strings.TrimSpace(e.Name))
			}
		}
		crossName[k] = strings.Join(names, "/")
		out = append(out, newFinding(date, "same_exercise_other_name", strings.Join(names, " | "), g))
	}
	// same_calories: bucket by kind + whole kcal; needs >= 2 distinct foods/names.
	buckets := map[string][]dupeEntry{}
	var bucketKeys []string
	for _, e := range es {
		if !e.HasKcal || e.Kcal < minKcal || e.Kcal <= 0 {
			continue
		}
		key := fmt.Sprintf("%s|%.0f", e.Kind, round0(e.Kcal))
		if _, ok := buckets[key]; !ok {
			bucketKeys = append(bucketKeys, key)
		}
		buckets[key] = append(buckets[key], e)
	}
	for _, k := range bucketKeys {
		g := buckets[k]
		distinct := map[string]bool{}
		var names []string
		for _, e := range g {
			id, name := identity(e), e.Name
			if ck, ok := crossOf[e.ID]; ok {
				id, name = "x"+ck, crossName[ck] // a cross-name set counts as one exercise
			}
			if !distinct[id] {
				distinct[id] = true
				names = append(names, name)
			}
		}
		if len(distinct) < 2 {
			continue
		}
		out = append(out, newFinding(date, "same_calories", strings.Join(names, " | "), g))
	}
	return out
}

func normName(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// crossExerciseKey is minutes (2 dp) + whole kcal: Cronometer stores burned
// kcal as a float, and importers round differently.
func crossExerciseKey(e dupeEntry) string {
	return fmt.Sprintf("%.2f|%.0f", e.Minutes, round0(e.Kcal))
}

func identity(e dupeEntry) string {
	if e.Kind == "serving" {
		return fmt.Sprintf("f%d", e.FoodID)
	}
	return "n" + normName(e.Name)
}

func newFinding(date, match, name string, g []dupeEntry) dupeFinding {
	f := dupeFinding{Date: date, Match: match, Kind: g[0].Kind, Name: name, Count: len(g), Entries: g}
	total := 0.0
	have := true
	for _, e := range g {
		f.IDs = append(f.IDs, e.ID)
		total += e.Kcal
		have = have && e.HasKcal
	}
	if have {
		each := round1(g[0].Kcal)
		extra := round1(total - g[0].Kcal)
		f.KcalEach, f.KcalExtra = &each, &extra
	}
	return f
}

func (f dupeFinding) deleteHint() string {
	if len(f.IDs) < 2 {
		return ""
	}
	parent := "diary"
	if f.Kind == "exercise" {
		parent = "exercises"
	}
	return fmt.Sprintf("cronometer-pp-cli %s delete %s --date %s --yes", parent, strings.Join(f.IDs[1:], " "), f.Date)
}

func (f dupeFinding) view() map[string]any {
	entries := make([]map[string]any, 0, len(f.Entries))
	for _, e := range f.Entries {
		m := map[string]any{"id": e.ID, "group": e.Group, "group_name": e.GroupName, "name": e.Name, "source": nil}
		if e.Time != "" {
			m["time"] = e.Time
		}
		if e.Kind == "serving" {
			m["food_id"], m["grams"] = e.FoodID, round2(e.Grams)
		} else {
			m["minutes"] = round2(e.Minutes)
		}
		if e.HasKcal {
			m["kcal"] = round1(e.Kcal)
		} else {
			m["kcal"] = nil
		}
		entries = append(entries, m)
	}
	out := map[string]any{"date": f.Date, "match": f.Match, "entry_kind": f.Kind, "name": f.Name, "count": f.Count,
		"kcal_each": f.KcalEach, "kcal_extra": f.KcalExtra, "ids": f.IDs, "entries": entries}
	if f.Match != "same_calories" {
		out["delete_hint"] = f.deleteHint()
	} else {
		out["delete_hint"] = nil // different foods: check before deleting either
	}
	return out
}

// parseDupesRange turns --range A..B into start/end.
func parseDupesRange(s string) (string, string, error) {
	a, b, ok := strings.Cut(strings.TrimSpace(s), "..")
	if !ok || strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return "", "", usageErr(fmt.Errorf("--range wants START..END (e.g. 2026-10-01..2026-10-07), got %q", s))
	}
	return strings.TrimSpace(a), strings.TrimSpace(b), nil
}

func dupesDays(r dateRange) ([]cronometer.Date, error) {
	s, err := time.Parse("2006-01-02", r.Start)
	if err != nil {
		return nil, usageErr(err)
	}
	e, err := time.Parse("2006-01-02", r.End)
	if err != nil {
		return nil, usageErr(err)
	}
	var out []cronometer.Date
	for d := s; !d.After(e); d = d.AddDate(0, 0, 1) {
		out = append(out, cronometer.Date{Y: d.Year(), M: int(d.Month()), D: d.Day()})
		if len(out) > dupesMaxDays {
			return nil, usageErr(fmt.Errorf("range %s..%s is more than %d days; split it", r.Start, r.End, dupesMaxDays))
		}
	}
	return out, nil
}

func groupName(groups []cronometer.DiaryGroup, g int64) string {
	for _, dg := range groups {
		if int64(dg.WireIndex) == g {
			return dg.Name
		}
	}
	if g == 0 {
		return "Uncategorized"
	}
	return fmt.Sprintf("group %d", g)
}

func newDiaryDupesCmd(flags *rootFlags) *cobra.Command {
	var df dateFlags
	var rng string
	var minKcal float64
	cmd := &cobra.Command{
		Use:   "dupes",
		Short: "Find entries logged twice on a day: same food+amount, same exercise (any name), or same calories (read-only)",
		Long: `Read-only duplicate check over getDayInfo (one call per day) plus getFood
(once per distinct food, for its name and kcal per 100 g).

Matches, per day:
  same_food      servings of the same food id with the same grams (any meal)
  same_exercise  exercises with the same name, minutes and calories burned
  same_exercise_other_name
                 exercises with different names but the same minutes and
                 whole-number calories, e.g. Health Connect logging one walk
                 as both "Walk" and "Other" (minutes must be > 0)
  same_calories  different foods (or exercise names) whose kcal round to the
                 same whole number, at least --min-kcal (default 25), e.g. an
                 integration importing a meal a second time under another name

Each finding lists the entry ids, groups, times, grams and kcal, plus a
delete_hint (keep the first, delete the rest) for exact matches; nothing is
deleted. Cronometer exposes no import source/origin for entries, so "source"
is always null. Ranges: --date, --start/--end, --days, or --range A..B
(at most 93 days). Exit code is 0 whether or not duplicates are found; use
"findings" (JSON) to branch.`,
		Example: `  cronometer-pp-cli diary dupes
  cronometer-pp-cli diary dupes --date 2026-10-12 --json
  cronometer-pp-cli diary dupes --range 2026-10-01..2026-10-31
  cronometer-pp-cli diary dupes --days 14 --min-kcal 50`,
		Annotations: map[string]string{"pp:data-source": "live"},
		RunE: func(cmd *cobra.Command, args []string) error {
			// pp:data-source live
			if rng != "" {
				if df.date != "" || df.start != "" || df.end != "" || df.days != 0 {
					return usageErr(fmt.Errorf("use --range alone, not with --date/--start/--end/--days"))
				}
				a, b, err := parseDupesRange(rng)
				if err != nil {
					return err
				}
				df.start, df.end = a, b
			}
			if minKcal < 0 {
				return usageErr(fmt.Errorf("--min-kcal must be >= 0"))
			}
			r, err := df.resolveAccount()
			if err != nil {
				return err
			}
			days, err := dupesDays(r)
			if err != nil {
				return err
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, fmt.Sprintf("getDayInfo x%d (%s..%s) + getFood per distinct food; read-only", len(days), r.Start, r.End))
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
			type foodInfo struct {
				name    string
				per100  float64
				hasKcal bool
			}
			foods := map[int64]*foodInfo{}
			lookup := func(id int64) *foodInfo {
				if fi, ok := foods[id]; ok {
					return fi
				}
				fi := &foodInfo{name: fmt.Sprintf("food %d", id)}
				if f, err := s.c.Food(ctx, id); err == nil {
					if names := cronometer.FoodEnglishNames(f); len(names) > 0 {
						fi.name = names[0]
					}
					fi.per100, fi.hasKcal = cronometer.FoodNutrientPer100g(f, cronometer.NutrientEnergyKcal)
				}
				foods[id] = fi
				return fi
			}
			var findings []dupeFinding
			entriesSeen := 0
			for _, d := range days {
				objs, err := dayEntriesOrEmpty(ctx, s, d, flags)
				if err != nil {
					return err
				}
				var es []dupeEntry
				for _, o := range objs {
					e := dupeEntry{ID: cronometer.EntryID(o), Kind: cronometer.KindOf(o), Group: cronometer.EntryGroup(o)}
					e.GroupName = groupName(groups, e.Group)
					switch e.Kind {
					case "serving":
						e.FoodID, e.Grams = o.Int(8), o.Float(7)
						if t, ok := o.ObjAt(5); ok {
							e.Time = fmt.Sprintf("%02d:%02d", t.Int(0), t.Int(1))
						}
						fi := lookup(e.FoodID)
						e.Name = fi.name
						if fi.hasKcal {
							e.Kcal, e.HasKcal = fi.per100*e.Grams/100, true
						}
					case "exercise":
						e.Name, _ = o.Field(9).(string)
						e.Minutes = o.Float(8)
						e.Kcal, e.HasKcal = -o.Float(3), true
					default:
						continue
					}
					es = append(es, e)
				}
				entriesSeen += len(es)
				findings = append(findings, findDupes(d.String(), es, minKcal)...)
			}
			sort.SliceStable(findings, func(i, j int) bool { return findings[i].Date < findings[j].Date })
			views := make([]map[string]any, 0, len(findings))
			for _, f := range findings {
				views = append(views, f.view())
			}
			if flags.asJSON || flags.agent || flags.csv || flags.plain || flags.selectFields != "" {
				if flags.csv || flags.plain {
					return emitCrono(cmd, flags, dupesRows(findings), dupesColumns)
				}
				return emitCrono(cmd, flags, map[string]any{
					"start": r.Start, "end": r.End, "days_checked": len(days), "entries_checked": entriesSeen,
					"min_kcal": minKcal, "findings_count": len(findings), "findings": views, "source_field": dupesSourceNote,
				}, nil)
			}
			w := cmd.OutOrStdout()
			if len(findings) == 0 {
				fmt.Fprintf(w, "No duplicate entries found on %s..%s (%d days, %d entries checked).\n", r.Start, r.End, len(days), entriesSeen)
				return nil
			}
			fmt.Fprintf(w, "%d possible duplicate set(s) on %s..%s (%d days, %d entries checked):\n", len(findings), r.Start, r.End, len(days), entriesSeen)
			for _, f := range findings {
				kcal := "kcal n/a"
				if f.KcalEach != nil {
					kcal = fmt.Sprintf("%g kcal each, %g kcal extra", *f.KcalEach, *f.KcalExtra)
				}
				fmt.Fprintf(w, "\n%s  %s  %s x%d  (%s)\n", f.Date, f.Match, f.Name, f.Count, kcal)
				for _, e := range f.Entries {
					amt := fmt.Sprintf("%g g", round2(e.Grams))
					if e.Kind == "exercise" {
						amt = fmt.Sprintf("%g min", round2(e.Minutes))
					}
					tm := e.Time
					if tm == "" {
						tm = "--:--"
					}
					kc := "     n/a"
					if e.HasKcal {
						kc = fmt.Sprintf("%8.1f", e.Kcal)
					}
					fmt.Fprintf(w, "  id %-10s %-13s %s  %-10s %s kcal  %s\n", e.ID, e.GroupName, tm, amt, kc, e.Name)
				}
				if h := f.deleteHint(); h != "" && f.Match != "same_calories" {
					fmt.Fprintf(w, "  to keep one: %s\n", h)
				}
			}
			fmt.Fprintf(w, "\nsource: %s\n", dupesSourceNote)
			return nil
		},
	}
	addDateFlags(cmd, &df)
	cmd.Flags().StringVar(&rng, "range", "", "Date range START..END (inclusive), same as --start START --end END")
	cmd.Flags().Float64Var(&minKcal, "min-kcal", 25, "Smallest kcal value that counts for same_calories matches (exact food/exercise matches ignore it)")
	return annotateRead(cmd)
}

var dupesColumns = []string{"date", "match", "entry_kind", "name", "count", "kcal_each", "kcal_extra", "ids"}

// dupesRows is the flat one-row-per-finding form for --csv / --plain.
func dupesRows(fs []dupeFinding) []map[string]any {
	out := make([]map[string]any, 0, len(fs))
	for _, f := range fs {
		out = append(out, map[string]any{"date": f.Date, "match": f.Match, "entry_kind": f.Kind, "name": f.Name, "count": f.Count,
			"kcal_each": f.KcalEach, "kcal_extra": f.KcalExtra, "ids": strings.Join(f.IDs, " ")})
	}
	return out
}
