// Write commands (v0.2). Every write supports --dry-run (prints the exact
// GWT-RPC body with the session nonce redacted, sends nothing). Deletes,
// edits (overwrites), target changes, copies onto a non-empty day and bulk
// operations need --yes (or an interactive y on a TTY); without it they exit 2.

package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rsub122/cronometer-cli/internal/cronometer"

	"github.com/spf13/cobra"
)

// testBaseURL points the CLI at a fake server in tests. Not settable from
// the command line or environment.
var testBaseURL string

func openWriteSession(flags *rootFlags) (*cronoSession, error) {
	s, err := openCronoSession(flags)
	if err != nil {
		return nil, err
	}
	if testBaseURL != "" {
		s.c.BaseURL = testBaseURL
		s.c.RestoreCookies()
	}
	return s, nil
}

// requireYes gates destructive writes.
func requireYes(cmd *cobra.Command, flags *rootFlags, what string) error {
	if flags.yes || flags.dryRun {
		return nil
	}
	if !flags.noInput && isTerminal(os.Stdin) && isTerminal(cmd.ErrOrStderr()) {
		fmt.Fprintf(cmd.ErrOrStderr(), "%s. Continue? [y/N] ", what)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a == "y" || a == "yes" {
			return nil
		}
		return usageErr(fmt.Errorf("aborted: %s", what))
	}
	return usageErr(fmt.Errorf("refusing to %s without --yes", what))
}

type dryRunRequest struct {
	DryRun  bool   `json:"dry_run"`
	Method  string `json:"method"`
	Request string `json:"request"`
	Note    string `json:"note"`
}

// sendWrite renders r; under --dry-run it prints the body and returns
// sent=false. Otherwise it sends the request and returns the decoded value.
func sendWrite(cmd *cobra.Command, flags *rootFlags, s *cronoSession, ctx context.Context, r *cronometer.RPC) (any, bool, error) {
	if flags.dryRun {
		body, err := s.c.RenderRPC(r, true)
		if err != nil {
			return nil, false, usageErr(err)
		}
		out := dryRunRequest{DryRun: true, Method: r.Method, Request: "POST " + s.c.BaseURL + "/cronometer/app\n" + body,
			Note: "not sent; <nonce> is the session nonce"}
		if flags.asJSON {
			return nil, false, json.NewEncoder(cmd.OutOrStdout()).Encode(out)
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "dry-run (not sent): %s\n%s\n", out.Method, out.Request)
		return nil, false, err
	}
	v, resp, err := s.c.CallValue(ctx, r)
	if err != nil && resp == nil {
		return nil, true, mapCronoErr(err)
	}
	// add* calls return the new entry's long id as a bare string (live:
	// addNote -> //OK["CfzOj",[],0,7]).
	if err != nil && len(resp.Tokens) == 1 && resp.Tokens[0].IsStr() {
		return resp.Tokens[0].Str, true, nil
	}
	return v, true, nil
}

func writeSetup(cmd *cobra.Command, flags *rootFlags) (*cronoSession, context.Context, func(), error) {
	s, err := openWriteSession(flags)
	if err != nil {
		return nil, nil, nil, err
	}
	ctx, cancel := boundCtx(cmd.Context(), flags)
	return s, ctx, func() { cancel(); s.save() }, nil
}

func parseDate(s string) (cronometer.Date, error) {
	if strings.TrimSpace(s) == "" {
		return cronometer.Date{}, usageErr(fmt.Errorf("--date is required (YYYY-MM-DD)"))
	}
	now, err := accountNow()
	if err != nil {
		return cronometer.Date{}, err
	}
	t, err := parseDay(s, now)
	if err != nil {
		return cronometer.Date{}, err
	}
	return cronometer.Date{Y: t.Year(), M: int(t.Month()), D: t.Day()}, nil
}

func parseClock(s string) (*cronometer.Obj, error) {
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse("15:04", s)
	if err != nil {
		return nil, usageErr(fmt.Errorf("--time must be HH:MM (24h)"))
	}
	o := cronometer.TimeValue(t.Hour(), t.Minute())
	return &o, nil
}

func entryIDs(entries []cronometer.Obj) map[string]bool {
	m := map[string]bool{}
	for _, e := range entries {
		if id := cronometer.EntryID(e); id != "" {
			m[id] = true
		}
	}
	return m
}

// createdIDs returns ids from the response, or the ids that appeared on the
// day since `before`.
func createdIDs(ctx context.Context, s *cronoSession, d cronometer.Date, v any, before map[string]bool, kind string) []string {
	if id, ok := v.(string); ok && id != "" {
		return []string{id}
	}
	if ids := cronometer.ResultIDs(v); len(ids) > 0 {
		return ids
	}
	di, err := s.c.DayInfo(ctx, d)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range cronometer.DayEntries(di) {
		id := cronometer.EntryID(e)
		if id != "" && !before[id] && (kind == "" || cronometer.KindOf(e) == kind) {
			out = append(out, id)
		}
	}
	return out
}

// requireCreated turns a sent add that left no new entry into an error
// (exit 5). Cronometer answers some rejected writes (e.g. a serving with food
// id 0) with success and simply logs nothing; reporting "ids": [] with exit
// 0 hid exactly that in v0.4.3's water add.
func requireCreated(ids []string, what string, d cronometer.Date) error {
	if len(ids) > 0 {
		return nil
	}
	return apiErr(fmt.Errorf("%s: Cronometer answered but no new entry appeared on %s, so nothing is confirmed logged (check: cronometer-cli diary day --date %s)", what, d, d))
}

// foodErr maps a food lookup failure, explaining which id it expects.
func foodErr(id int64, err error) error {
	if errors.Is(err, cronometer.ErrFoodNotFound) {
		return notFoundErr(fmt.Errorf("no food with id %d: pass a food id (food_source_id/food_id from 'foods search', food_id from 'foods mine'); a measure id such as default_measure_id is not a food id (before v0.4.4, 'foods search' showed the default measure id under food_id)", id))
	}
	return mapCronoErr(err)
}

func dayEntriesOrEmpty(ctx context.Context, s *cronoSession, d cronometer.Date, flags *rootFlags) ([]cronometer.Obj, error) {
	di, err := s.c.DayInfo(ctx, d)
	if err != nil {
		return nil, mapCronoErr(err)
	}
	return cronometer.DayEntries(di), nil
}

// editAutoMealTime picks the time --meal auto uses on diary edit. Moving an
// existing entry by the current clock would file it under the meal for
// *now* (rwestergren/cronometer-api-mcp #96 refuses auto on a move for the
// same reason), so: --time if given, else the entry's own logged time, else
// refuse with exit 2. src is "--time" or "entry" ("" when the meal is not
// auto). CRONOMETER_DEFAULT_MEAL=auto counts when --meal is empty.
func editAutoMealTime(meal, at string, e cronometer.Obj) (string, string, error) {
	m := strings.TrimSpace(meal)
	if m == "" {
		m = strings.TrimSpace(os.Getenv(envDefaultMeal))
	}
	if !strings.EqualFold(m, "auto") {
		return at, "", nil
	}
	if at != "" {
		return at, "--time", nil
	}
	if t, ok := e.ObjAt(5); ok {
		return fmt.Sprintf("%02d:%02d", t.Int(0), t.Int(1)), "entry", nil
	}
	return "", "", usageErr(fmt.Errorf("--meal auto on diary edit needs a time: this entry has no logged time, so pass --time HH:MM or a group name/number (the clock is not used for moves)"))
}

// entryView is the JSON shape of one diary entry from getDayInfo.
func entryView(e cronometer.Obj) map[string]any {
	kind := cronometer.KindOf(e)
	out := map[string]any{"kind": kind, "id": cronometer.EntryID(e), "group": cronometer.EntryGroup(e)}
	switch kind {
	case "serving":
		out["food_id"] = e.Int(8)
		out["measure_id"] = e.Int(10)
		out["grams"] = e.Float(7)
		if t, ok := e.ObjAt(5); ok {
			out["time"] = fmt.Sprintf("%02d:%02d", t.Int(0), t.Int(1))
		}
	case "biometric":
		out["metric_id"] = e.Int(5)
		out["unit_id"] = e.Int(13)
		out["value"] = e.Float(0)
	case "exercise":
		out["name"] = e.Field(9)
		out["minutes"] = e.Float(8)
		out["calories_burned"] = -e.Float(3)
	case "note":
		out["text"] = cronometer.NoteText(e)
	}
	return out
}

func emitWrite(cmd *cobra.Command, flags *rootFlags, out map[string]any) error {
	return emitCrono(cmd, flags, out, nil)
}

// -------------------------------------------------------------- diary

// CRDB Quick Add system foods (confirmed live 2026-10-19). These are
// Cronometer's built-in protein/carb/fat/calorie foods used by the web
// app's Quick Add UI — not custom user foods.
const (
	quickAddProteinFoodID = int64(8272035)
	quickAddCarbsFoodID   = int64(8272039)
	quickAddFatFoodID     = int64(8272040)
	quickAddCalorieFoodID = int64(8272053)
)

func addDiaryWriteCmds(flags *rootFlags, diary *cobra.Command) {
	var date, food, unit, meal, at string
	var amount, grams float64
	add := &cobra.Command{
		Use:   "add",
		Short: "Log a food serving (updateDiary)",
		Long: `Log a food serving. Without --unit (and without --grams) the amount is in
the food's default serving: the one the web app's food search offers for that
food (default_measure_id / measure_desc in 'foods search'). So
"--food 450856" alone logs 1 medium banana (118 g). If search has no hit for
the food, the Food's own default measure is used; if that is only "g", it logs
grams and warns on stderr. JSON output reports unit_source: flag, grams,
search_default, food_default or food_default_g.`,
		Example: `  cronometer-cli diary add --date 2026-10-06 --food 24272784 --amount 1 --unit cup --meal Breakfast
  cronometer-cli diary add --date 2026-10-06 --food 450856 --amount 2 --meal Breakfast   # 2 medium bananas (236 g)
  cronometer-cli diary add --date today --food 24272784 --grams 40 --meal auto --time 12:30 --dry-run`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if food == "" {
				return cmd.Help()
			}
			d, err := parseDate(date)
			if err != nil {
				return err
			}
			foodID, err := strconv.ParseInt(food, 10, 64)
			if err != nil {
				return usageErr(fmt.Errorf("--food must be a numeric food id (see foods search / foods mine)"))
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			group, err := mealGroup(ctx, s, flags, meal, mealOpts{at: at})
			if err != nil {
				return err
			}
			tm, err := parseClock(at)
			if err != nil {
				return err
			}
			f, err := s.c.Food(ctx, foodID)
			if err != nil {
				return foodErr(foodID, err)
			}
			ms := f.Measures
			unitSource := "flag"
			if strings.TrimSpace(unit) == "" && grams <= 0 {
				dm, src := defaultServing(ctx, s, foodID, f, ms)
				unitSource = src
				if dm.ID != 0 {
					unit = strconv.FormatInt(dm.ID, 10)
				}
				if src == unitSourceGrams {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: food %d has no default serving other than g, so --amount %g means %g g; pass --unit (see: cronometer-cli foods measures %d)\n", foodID, amount, amount, foodID)
				}
			} else if grams > 0 {
				unitSource = "grams"
			}
			m, g, err := resolveAmount(ms, unit, amount, grams)
			if err != nil {
				return err
			}
			before := map[string]bool{}
			if !flags.dryRun {
				es, err := dayEntriesOrEmpty(ctx, s, d, flags)
				if err != nil {
					return err
				}
				before = entryIDs(es)
			}
			v, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.UpdateDiaryRPC(s.c.UserID64(), cronometer.NewServing(d, group, foodID, m.ID, g, tm)))
			if err != nil || !sent {
				return err
			}
			ids := createdIDs(ctx, s, d, v, before, "serving")
			if err := requireCreated(ids, "diary add", d); err != nil {
				return err
			}
			return emitWrite(cmd, flags, map[string]any{"action": "diary.add", "date": d.String(), "ids": nonNil(ids),
				"food_id": foodID, "measure": m.Name, "measure_id": m.ID, "unit_source": unitSource, "grams": g, "group": group})
		},
	}
	add.Flags().StringVar(&date, "date", "", "Day YYYY-MM-DD (required)")
	add.Flags().StringVar(&food, "food", "", "Food id (from foods search/mine)")
	add.Flags().Float64Var(&amount, "amount", 1, "Amount in --unit")
	add.Flags().StringVar(&unit, "unit", "", "Measure name or id; see foods measures (default: the food's default serving, the one 'foods search' shows in measure_desc, e.g. 1 medium banana = 118 g)")
	add.Flags().Float64Var(&grams, "grams", 0, "Log this many grams instead of --amount/--unit")
	add.Flags().StringVar(&meal, "meal", "", "Diary group (required): a name from diary-groups (case/space-insensitive), its number, or auto (from --time or the clock); default from $CRONOMETER_DEFAULT_MEAL")
	add.Flags().StringVar(&at, "time", "", "Time of day HH:MM (timestamps are a Gold feature)")

	var eDate, eUnit, eMeal, eAt string
	var eAmount, eGrams float64
	edit := &cobra.Command{
		Use:     "edit <entry-id>",
		Short:   "Change a logged serving's amount, unit, meal or time (editServing; needs --yes)",
		Example: `  cronometer-cli diary edit <entry-id> --date YYYY-MM-DD --grams 50 --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return cmd.Help()
			}
			d, err := parseDate(eDate)
			if err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			e, err := s.c.FindEntry(ctx, d, args[0])
			if err != nil {
				return entryErr(err)
			}
			if cronometer.KindOf(e) != "serving" {
				return usageErr(fmt.Errorf("%s is a %s, not a serving", args[0], cronometer.KindOf(e)))
			}
			changed := false
			if cmd.Flags().Changed("grams") || cmd.Flags().Changed("amount") || cmd.Flags().Changed("unit") {
				f, err := s.c.Food(ctx, e.Int(8))
				if err != nil {
					return foodErr(e.Int(8), err)
				}
				sel := eUnit
				if sel == "" {
					sel = strconv.FormatInt(e.Int(10), 10)
				}
				g := eGrams
				if !cmd.Flags().Changed("grams") {
					g = 0
				}
				m, grams, err := resolveAmount(f.Measures, sel, eAmount, g)
				if err != nil {
					return err
				}
				e.F[7], e.F[10] = grams, m.ID
				changed = true
			}
			var autoFrom string
			if cmd.Flags().Changed("meal") {
				at, src, err := editAutoMealTime(eMeal, eAt, e)
				if err != nil {
					return err
				}
				autoFrom = src
				g, err := mealGroup(ctx, s, flags, eMeal, mealOpts{at: at})
				if err != nil {
					return err
				}
				e.F[4] = int64(g)<<16 | (e.Int(4) & 0xFFFF)
				changed = true
			}
			if eAt != "" {
				tm, err := parseClock(eAt)
				if err != nil {
					return err
				}
				e.F[5] = *tm
				changed = true
			}
			if !changed {
				return usageErr(fmt.Errorf("nothing to change: pass --grams, --amount/--unit, --meal or --time"))
			}
			if err := requireYes(cmd, flags, "overwrite serving "+args[0]+" on "+d.String()); err != nil {
				return err
			}
			r, err := cronometer.EditEntryRPC(s.c.UserID64(), e)
			if err != nil {
				return usageErr(err)
			}
			if _, sent, err := sendWrite(cmd, flags, s, ctx, r); err != nil || !sent {
				return err
			}
			res := map[string]any{"action": "diary.edit", "date": d.String(), "ids": []string{args[0]}, "entry": entryView(e)}
			if autoFrom != "" {
				res["meal_auto_time_from"] = autoFrom
			}
			return emitWrite(cmd, flags, res)
		},
	}
	edit.Flags().StringVar(&eDate, "date", "", "Day the entry is on (required)")
	edit.Flags().Float64Var(&eAmount, "amount", 1, "New amount in --unit (or the entry's current unit)")
	edit.Flags().StringVar(&eUnit, "unit", "", "New measure name or id")
	edit.Flags().Float64Var(&eGrams, "grams", 0, "New weight in grams")
	edit.Flags().StringVar(&eMeal, "meal", "", "Move to this diary group (name from diary-groups, its number, or auto: from --time, else the entry's own logged time; refused if it has none)")
	edit.Flags().StringVar(&eAt, "time", "", "Set time of day HH:MM")

	var qaDate, qaMeal string
	var qaProtein, qaCarbs, qaCarbohydrate, qaFat, qaCalories, qaTotalCalories float64
	quickAdd := &cobra.Command{
		Use:   "quick-add",
		Short: "Log protein/carbs/fat/calories via Cronometer's built-in Quick Add foods (updateDiary)",
		Long: `Logs one serving per provided macro using Cronometer's CRDB Quick Add
system foods (not custom foods). Pass any combination of --protein, --carbs
(--carbohydrate), --fat, and --calories/--total-calories; at least one must
be > 0. Each macro is a separate updateDiary call.

Calories: Cronometer's protein/carbs/fat Quick Add foods carry their own
calories (4 kcal/g protein, 4 kcal/g carbs, 9 kcal/g fat). --calories is
EXTRA kcal logged ON TOP of those, so --protein 20 --calories 150 logs about
230 kcal (a warning is printed to stderr when --calories is combined with
macros). To make a number the day's total for this quick-add, use
--total-calories instead: it subtracts the macro kcal (4*protein + 4*carbs +
9*fat) and logs only the remainder as Calories (error if the remainder is
negative; nothing extra is logged if it is 0).

JSON output reports each entry in its real unit: "grams" for protein/carbs/fat
and "kcal" for the calorie item, plus "totals" (macro_kcal, extra_kcal,
total_kcal). "wire_grams" is the raw serving weight sent to Cronometer
(the Calorie food's measure is not grams, so it can look large).`,
		Example: `  cronometer-cli diary quick-add --date 2030-07-19 --protein 20 --carbs 5 --fat 3 --total-calories 300 --meal Snacks
  cronometer-cli diary quick-add --date 2030-07-19 --calories 150 --meal Snacks
  cronometer-cli diary quick-add --date today --protein 10 --meal auto --dry-run --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := parseDate(qaDate)
			if err != nil {
				return err
			}
			carbs := qaCarbs
			if cmd.Flags().Changed("carbohydrate") {
				if cmd.Flags().Changed("carbs") && qaCarbs != qaCarbohydrate {
					return usageErr(fmt.Errorf("pass --carbs or --carbohydrate, not both with different values"))
				}
				carbs = qaCarbohydrate
			}
			plan, err := planQuickAdd(qaProtein, carbs, qaFat, qaCalories, qaTotalCalories,
				cmd.Flags().Changed("calories"), cmd.Flags().Changed("total-calories"))
			if err != nil {
				return usageErr(err)
			}
			if plan.Warning != "" {
				fmt.Fprintln(cmd.ErrOrStderr(), plan.Warning)
			}
			specs := plan.Specs
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			group, err := mealGroup(ctx, s, flags, qaMeal, mealOpts{})
			if err != nil {
				return err
			}
			before := map[string]bool{}
			if !flags.dryRun {
				es, err := dayEntriesOrEmpty(ctx, s, d, flags)
				if err != nil {
					return err
				}
				before = entryIDs(es)
			}
			if flags.dryRun {
				var requests []map[string]any
				for _, sp := range specs {
					f, err := s.c.Food(ctx, sp.FoodID)
					if err != nil {
						return foodErr(sp.FoodID, err)
					}
					m, g, err := resolveAmount(f.Measures, sp.Unit, sp.Amount, 0)
					if err != nil {
						return err
					}
					r := cronometer.UpdateDiaryRPC(s.c.UserID64(), cronometer.NewServing(d, group, sp.FoodID, m.ID, g, nil))
					body, err := s.c.RenderRPC(r, true)
					if err != nil {
						return usageErr(err)
					}
					req := quickAddEntryView(sp, m, g, "")
					delete(req, "id")
					req["method"] = r.Method
					req["request"] = "POST " + s.c.BaseURL + "/cronometer/app\n" + body
					requests = append(requests, req)
				}
				out := map[string]any{
					"action": "diary.quick-add", "dry_run": true, "date": d.String(),
					"note": "not sent; <nonce> is the session nonce", "requests": requests,
					"totals": plan.Totals(),
				}
				if flags.asJSON {
					return json.NewEncoder(cmd.OutOrStdout()).Encode(out)
				}
				for _, req := range requests {
					fmt.Fprintf(cmd.OutOrStdout(), "dry-run (not sent): %s %s\n%s\n", req["macro"], req["method"], req["request"])
				}
				return nil
			}
			var ids []string
			var entries []map[string]any
			for _, sp := range specs {
				f, err := s.c.Food(ctx, sp.FoodID)
				if err != nil {
					return foodErr(sp.FoodID, err)
				}
				m, g, err := resolveAmount(f.Measures, sp.Unit, sp.Amount, 0)
				if err != nil {
					return err
				}
				v, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.UpdateDiaryRPC(s.c.UserID64(), cronometer.NewServing(d, group, sp.FoodID, m.ID, g, nil)))
				if err != nil {
					return err
				}
				if !sent {
					continue
				}
				newIDs := createdIDs(ctx, s, d, v, before, "serving")
				if err := requireCreated(newIDs, "diary quick-add "+sp.Macro, d); err != nil {
					if len(ids) > 0 {
						return apiErr(fmt.Errorf("%v (already logged: %s)", err, strings.Join(ids, ", ")))
					}
					return err
				}
				var id string
				if len(newIDs) > 0 {
					id = newIDs[0]
					for _, nid := range newIDs {
						before[nid] = true
						ids = append(ids, nid)
					}
				}
				entries = append(entries, quickAddEntryView(sp, m, g, id))
			}
			return emitWrite(cmd, flags, map[string]any{
				"action": "diary.quick-add", "date": d.String(), "ids": nonNil(ids),
				"entries": nonNil(entries), "group": group, "totals": plan.Totals(),
			})
		},
	}
	quickAdd.Flags().StringVar(&qaDate, "date", "", "Day YYYY-MM-DD|today|yesterday (required)")
	quickAdd.Flags().Float64Var(&qaProtein, "protein", 0, "Protein grams to log via Quick Add (Cronometer counts 4 kcal/g)")
	quickAdd.Flags().Float64Var(&qaCarbs, "carbs", 0, "Carbohydrate grams to log via Quick Add (Cronometer counts 4 kcal/g)")
	quickAdd.Flags().Float64Var(&qaCarbohydrate, "carbohydrate", 0, "Alias for --carbs")
	quickAdd.Flags().Float64Var(&qaFat, "fat", 0, "Fat grams to log via Quick Add (Cronometer counts 9 kcal/g)")
	quickAdd.Flags().Float64Var(&qaCalories, "calories", 0, "EXTRA kcal logged on top of the macros' own 4/4/9 kcal (not a total; see --total-calories)")
	quickAdd.Flags().Float64Var(&qaTotalCalories, "total-calories", 0, "Total kcal for this quick-add: logs only the remainder after 4*protein+4*carbs+9*fat (error if negative)")
	quickAdd.Flags().StringVar(&qaMeal, "meal", "", "Diary group (required): a name from diary-groups, its number, or auto (from the clock); default from $CRONOMETER_DEFAULT_MEAL")

	diary.AddCommand(add, edit, quickAdd, newEntryDeleteCmd(flags, "delete", "serving", "Delete logged servings by id (removeServing; needs --yes)"))
	diary.AddCommand(newDiaryDupesCmd(flags))
	diary.AddCommand(newDiaryDayCmd(flags), newCopyDayCmd(flags), newCopyMealCmd(flags), newClearDayCmd(flags),
		newDayCompleteCmd(flags, "complete", true), newDayCompleteCmd(flags, "incomplete", false))
}

func entryErr(err error) error {
	if err != nil && strings.Contains(err.Error(), cronometer.ErrEntryNotFound.Error()) {
		return notFoundErr(err)
	}
	return mapCronoErr(err)
}

const (
	unitSourceFood   = "food_default"
	unitSourceSearch = "search_default"
	unitSourceGrams  = "food_default_g"
)

// defaultServing picks the measure diary add uses when --unit is omitted:
// the default serving the REST food search reports for this exact food id
// (measureId, shown by 'foods search' as default_measure_id/measure_desc),
// looked up by the food's English names. That is stable, unlike the Food's
// own FoodMeasures default, which is per-account state that can change between
// calls (live, NCCDB 450856 reported "g"). When
// search has no hit, it falls back to the Food default unless that is plain
// "g", then to "g" (the caller warns). Search failures are not fatal.
func defaultServing(ctx context.Context, s *cronoSession, foodID int64, f *cronometer.Food, ms []cronometer.Measure) (cronometer.Measure, string) {
	names := f.EnglishNames()
	if len(names) > 2 {
		names = names[:2]
	}
	for _, n := range names {
		hits, err := s.c.SearchFoods(ctx, n, 50, "All", "ALL", "All")
		if err != nil {
			continue
		}
		for _, h := range hits {
			if h.FoodID != foodID || h.DefaultMeasureID == 0 {
				continue
			}
			for _, m := range ms {
				if m.ID == h.DefaultMeasureID {
					return m, unitSourceSearch
				}
			}
		}
	}
	def, ok := cronometer.DefaultMeasure(ms)
	if ok && !cronometer.IsGramMeasure(def) {
		return def, unitSourceFood
	}
	if ok {
		return def, unitSourceGrams
	}
	for _, m := range ms {
		if cronometer.IsGramMeasure(m) {
			return m, unitSourceGrams
		}
	}
	return cronometer.Measure{}, unitSourceFood
}

func resolveAmount(ms []cronometer.Measure, unit string, amount, grams float64) (cronometer.Measure, float64, error) {
	// No measures (or a measure id of 0) means the food detail was decoded wrong;
	// writing with measure 0 is silently dropped upstream.
	if len(ms) == 0 {
		return cronometer.Measure{}, 0, apiErr(fmt.Errorf("food has no decodable measures (Food layout changed?); nothing was logged"))
	}
	for _, m := range ms {
		if m.ID == 0 {
			return cronometer.Measure{}, 0, apiErr(fmt.Errorf("food measure %q decoded with id 0 (Measure layout changed?); nothing was logged", m.Name))
		}
	}
	if grams > 0 {
		m, err := cronometer.PickMeasure(ms, "g")
		if err != nil {
			m = cronometer.Measure{ID: 0, Name: "g", GramsPerOne: 1}
			if len(ms) > 0 {
				m, _ = cronometer.PickMeasure(ms, "")
			}
		}
		return wireSafeMeasure(ms, m, grams)
	}
	if amount <= 0 {
		return cronometer.Measure{}, 0, usageErr(fmt.Errorf("--amount must be positive"))
	}
	m, err := cronometer.PickMeasure(ms, unit)
	if err != nil {
		return cronometer.Measure{}, 0, usageErr(err)
	}
	return wireSafeMeasure(ms, m, round2(amount*m.GramsPerOne))
}

// wireSafeMeasure keeps m when its id fits the Serving's 32-bit measure
// field. Otherwise the same grams are written with the food's own "g"
// measure, and with no usable "g" measure nothing is written: a truncated id
// would log a different (or no) measure. Measure id 0 is never used as the
// fallback, since Cronometer silently drops servings with measure 0.
func wireSafeMeasure(ms []cronometer.Measure, m cronometer.Measure, grams float64) (cronometer.Measure, float64, error) {
	if cronometer.WireSafeMeasure(m.ID) {
		return m, grams, nil
	}
	for _, g := range ms {
		if cronometer.IsGramMeasure(g) && cronometer.WireSafeMeasure(g.ID) {
			return g, grams, nil
		}
	}
	return cronometer.Measure{}, 0, apiErr(fmt.Errorf("measure %q has id %d, which does not fit Cronometer's 32-bit measure field, and the food has no usable g measure to log %g g with instead; nothing was logged", m.Name, m.ID, grams))
}

// newEntryDeleteCmd deletes entries of one kind by id.
func newEntryDeleteCmd(flags *rootFlags, use, kind, short string) *cobra.Command {
	var date string
	cmd := &cobra.Command{
		Use:     use + " <entry-id>...",
		Short:   short,
		Example: fmt.Sprintf(`  cronometer-cli %s %s <id> --date 2026-10-06 --yes`, map[string]string{"serving": "diary", "biometric": "biometrics", "exercise": "exercises", "note": "notes"}[kind], use),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			d, err := parseDate(date)
			if err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			es, err := dayEntriesOrEmpty(ctx, s, d, flags)
			if err != nil {
				return err
			}
			byID := map[string]cronometer.Obj{}
			for _, e := range es {
				byID[cronometer.EntryID(e)] = e
			}
			for _, id := range args {
				e, ok := byID[id]
				if !ok {
					return notFoundErr(fmt.Errorf("no entry %s on %s", id, d))
				}
				if cronometer.KindOf(e) != kind {
					return usageErr(fmt.Errorf("%s is a %s, not a %s", id, cronometer.KindOf(e), kind))
				}
			}
			if err := requireYes(cmd, flags, fmt.Sprintf("delete %d %s(s) on %s", len(args), kind, d)); err != nil {
				return err
			}
			var deleted []string
			for _, id := range args {
				r, err := cronometer.RemoveEntryRPC(s.c.UserID64(), kind, id)
				if err != nil {
					return usageErr(err)
				}
				if _, sent, err := sendWrite(cmd, flags, s, ctx, r); err != nil {
					return err
				} else if sent {
					deleted = append(deleted, id)
				}
			}
			if flags.dryRun {
				return nil
			}
			return emitWrite(cmd, flags, map[string]any{"action": kind + ".delete", "date": d.String(), "deleted": deleted})
		},
	}
	cmd.Flags().StringVar(&date, "date", "", "Day the entries are on (required; ids are checked against it)")
	return cmd
}

func newDiaryDayCmd(flags *rootFlags) *cobra.Command {
	var date string
	cmd := &cobra.Command{
		Use:     "day",
		Short:   "Everything logged on one day with entry ids, plus its completion flag (getDayInfo)",
		Example: `  cronometer-cli diary day --date 2026-10-06 --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if date == "" {
				date = "today"
			}
			d, err := parseDate(date)
			if err != nil {
				return err
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "getDayInfo "+d.String())
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			di, err := s.c.DayInfo(ctx, d)
			if err != nil {
				return mapCronoErr(err)
			}
			var entries []map[string]any
			for _, e := range cronometer.DayEntries(di) {
				entries = append(entries, entryView(e))
			}
			return emitCrono(cmd, flags, map[string]any{"date": d.String(), "complete": cronometer.DayComplete(di), "entries": nonNil(entries)}, nil)
		},
	}
	cmd.Flags().StringVar(&date, "date", "", "Day YYYY-MM-DD (default today)")
	return annotateRead(cmd)
}

func newCopyDayCmd(flags *rootFlags) *cobra.Command {
	var from, to string
	cmd := &cobra.Command{
		Use:     "copy-day",
		Short:   "Copy every entry from one day onto another (copyDay; --yes if the target day has entries)",
		Example: `  cronometer-cli diary copy-day --from 2026-10-05 --to 2026-10-06`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if from == "" || to == "" {
				return cmd.Help()
			}
			src, err := parseDate(from)
			if err != nil {
				return err
			}
			dst, err := parseDate(to)
			if err != nil {
				return err
			}
			if src == dst {
				return usageErr(fmt.Errorf("--from and --to are the same day"))
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			es, err := dayEntriesOrEmpty(ctx, s, dst, flags)
			if err != nil {
				return err
			}
			if len(es) > 0 {
				if err := requireYes(cmd, flags, fmt.Sprintf("copy onto %s, which already has %d entries", dst, len(es))); err != nil {
					return err
				}
			}
			before := entryIDs(es)
			v, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.CopyDayRPC(s.c.UserID64(), src, dst))
			if err != nil || !sent {
				return err
			}
			ids := createdIDs(ctx, s, dst, nil, before, "")
			_ = v
			return emitWrite(cmd, flags, map[string]any{"action": "diary.copy-day", "from": src.String(), "to": dst.String(), "ids": nonNil(ids)})
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "Source day YYYY-MM-DD")
	cmd.Flags().StringVar(&to, "to", "", "Target day YYYY-MM-DD")
	return cmd
}

func newCopyMealCmd(flags *rootFlags) *cobra.Command {
	var from, to, meal, toMeal string
	cmd := &cobra.Command{
		Use:   "copy-meal",
		Short: "Copy one diary group's servings to another day/group (getDayInfo + editDiaryEntries; --yes if the target day has entries)",
		Long: `The web app copies selected items client-side and pastes them with
editDiaryEntries; this does the same: it reads the source day, then pastes a
copy of each serving in the chosen group (same food, unit and grams) onto the
target day.`,
		Example: `  cronometer-cli diary copy-meal --from 2026-10-05 --meal Lunch --to 2026-10-06`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if from == "" || to == "" || meal == "" {
				return cmd.Help()
			}
			src, err := parseDate(from)
			if err != nil {
				return err
			}
			dst, err := parseDate(to)
			if err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			g, err := mealGroup(ctx, s, flags, meal, mealOpts{})
			if err != nil {
				return err
			}
			tg := g
			if toMeal != "" {
				if tg, err = mealGroup(ctx, s, flags, toMeal, mealOpts{}); err != nil {
					return err
				}
			}
			srcEntries, err := dayEntriesOrEmpty(ctx, s, src, flags)
			if err != nil {
				return err
			}
			var copies []cronometer.Obj
			for _, e := range srcEntries {
				if cronometer.KindOf(e) == "serving" && cronometer.EntryGroup(e) == int64(g) {
					c := cronometer.Obj{Type: e.Type, F: append([]any(nil), e.F...)}
					c.F[0] = dst.Obj()
					c.F[4] = int64(tg)<<16 | (e.Int(4) & 0xFFFF)
					c.F[9] = "A"
					copies = append(copies, c)
				}
			}
			if len(copies) == 0 {
				return notFoundErr(fmt.Errorf("no servings in group %s on %s", meal, src))
			}
			dstEntries, err := dayEntriesOrEmpty(ctx, s, dst, flags)
			if err != nil {
				return err
			}
			if len(dstEntries) > 0 {
				if err := requireYes(cmd, flags, fmt.Sprintf("copy %d servings onto %s, which already has %d entries", len(copies), dst, len(dstEntries))); err != nil {
					return err
				}
			}
			v, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.EditDiaryEntriesRPC(s.c.UserID64(), copies...))
			if err != nil || !sent {
				return err
			}
			ids := createdIDs(ctx, s, dst, v, entryIDs(dstEntries), "serving")
			if err := requireCreated(ids, "diary copy-meal", dst); err != nil {
				return err
			}
			return emitWrite(cmd, flags, map[string]any{"action": "diary.copy-meal", "from": src.String(), "to": dst.String(), "group": tg, "ids": nonNil(ids)})
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "Source day YYYY-MM-DD")
	cmd.Flags().StringVar(&to, "to", "", "Target day YYYY-MM-DD")
	cmd.Flags().StringVar(&meal, "meal", "", "Diary group to copy (name from diary-groups or its number)")
	cmd.Flags().StringVar(&toMeal, "to-meal", "", "Target diary group (default: same group)")
	return cmd
}

func newClearDayCmd(flags *rootFlags) *cobra.Command {
	var date string
	cmd := &cobra.Command{
		Use:     "clear",
		Short:   "Delete every entry on a day (clearDay; needs --yes)",
		Example: `  cronometer-cli diary clear --date YYYY-MM-DD --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if date == "" {
				return cmd.Help()
			}
			d, err := parseDate(date)
			if err != nil {
				return err
			}
			if err := requireYes(cmd, flags, "delete every entry on "+d.String()); err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			if _, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.ClearDayRPC(s.c.UserID64(), d)); err != nil || !sent {
				return err
			}
			return emitWrite(cmd, flags, map[string]any{"action": "diary.clear", "date": d.String()})
		},
	}
	cmd.Flags().StringVar(&date, "date", "", "Day YYYY-MM-DD (required)")
	return cmd
}

func newDayCompleteCmd(flags *rootFlags, use string, complete bool) *cobra.Command {
	var date string
	cmd := &cobra.Command{
		Use:     use,
		Short:   map[bool]string{true: "Mark a day complete (setDayComplete)", false: "Mark a day incomplete (setDayComplete)"}[complete],
		Example: "  cronometer-cli diary " + use + " --date 2026-10-06",
		RunE: func(cmd *cobra.Command, args []string) error {
			if date == "" {
				return cmd.Help()
			}
			d, err := parseDate(date)
			if err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			if _, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.SetDayCompleteRPC(s.c.UserID64(), d, complete)); err != nil || !sent {
				return err
			}
			got, err := s.c.CalendarComplete(ctx, d)
			if err != nil {
				return mapCronoErr(err)
			}
			return emitWrite(cmd, flags, map[string]any{"action": "diary." + use, "date": d.String(), "complete": got})
		},
	}
	cmd.Flags().StringVar(&date, "date", "", "Day YYYY-MM-DD (required)")
	return cmd
}

// -------------------------------------------------------------- water

func newCronoWaterCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "water",
		Short: "Water intake: logged as servings of Cronometer's Water food",
		RunE:  parentNoSubcommandRunE(flags),
	}
	var date, unit string
	var amount float64
	add := &cobra.Command{
		Use:   "add",
		Short: "Log water (updateDiary with the getDrinkingWater food)",
		Example: `  cronometer-cli water add --date today --amount 500 --unit mL
  cronometer-cli water add --date today --amount 1 --unit cup`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if date == "" {
				return cmd.Help()
			}
			d, err := parseDate(date)
			if err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			w, err := s.c.DrinkingWater(ctx)
			if err != nil {
				return mapCronoErr(err)
			}
			waterID := cronometer.FoodID(w)
			m, g, err := resolveAmount(cronometer.FoodMeasures(w), unit, amount, 0)
			if err != nil {
				return err
			}
			before := map[string]bool{}
			if !flags.dryRun {
				es, err := dayEntriesOrEmpty(ctx, s, d, flags)
				if err != nil {
					return err
				}
				before = entryIDs(es)
			}
			v, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.UpdateDiaryRPC(s.c.UserID64(), cronometer.NewServing(d, 0, waterID, m.ID, g, nil)))
			if err != nil || !sent {
				return err
			}
			ids := createdIDs(ctx, s, d, v, before, "serving")
			if err := requireCreated(ids, "water add", d); err != nil {
				return err
			}
			return emitWrite(cmd, flags, map[string]any{"action": "water.add", "date": d.String(), "ids": nonNil(ids), "food_id": waterID, "measure": m.Name, "grams": g})
		},
	}
	add.Flags().StringVar(&date, "date", "", "Day YYYY-MM-DD (required)")
	add.Flags().Float64Var(&amount, "amount", 1, "Amount in --unit")
	add.Flags().StringVar(&unit, "unit", "", "mL, L, cup, fl oz, oz or g (default: the Water food's default, fl oz)")

	var sDate string
	show := &cobra.Command{
		Use:     "show",
		Short:   "Water servings and total on a day",
		Example: `  cronometer-cli water show --date today`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if sDate == "" {
				sDate = "today"
			}
			d, err := parseDate(sDate)
			if err != nil {
				return err
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "getDrinkingWater + getDayInfo "+d.String())
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			w, err := s.c.DrinkingWater(ctx)
			if err != nil {
				return mapCronoErr(err)
			}
			waterID := cronometer.FoodID(w)
			es, err := dayEntriesOrEmpty(ctx, s, d, flags)
			if err != nil {
				return err
			}
			var rows []map[string]any
			total := 0.0
			for _, e := range es {
				if cronometer.KindOf(e) == "serving" && e.Int(8) == waterID {
					rows = append(rows, entryView(e))
					total += e.Float(7)
				}
			}
			return emitCrono(cmd, flags, map[string]any{"date": d.String(), "water_food_id": waterID, "total_ml": round2(total), "entries": nonNil(rows)}, nil)
		},
	}
	show.Flags().StringVar(&sDate, "date", "", "Day YYYY-MM-DD (default today)")
	annotateRead(show)

	remove := newEntryDeleteCmd(flags, "remove", "serving", "Remove water servings by id (removeServing; needs --yes)")
	remove.Example = "  cronometer-cli water remove <id> --date 2026-10-06 --yes"
	cmd.AddCommand(add, show, remove)
	return cmd
}

// -------------------------------------------------------------- biometrics

func addBiometricWriteCmds(flags *rootFlags, parent *cobra.Command) {
	var date, metric, unit string
	var value float64
	add := &cobra.Command{
		Use:   "add",
		Short: "Log a biometric (addBiometric)",
		Example: `  cronometer-cli biometrics add --date today --metric weight --value 180 --unit lbs
  cronometer-cli biometrics add --date today --metric "body fat" --value 18.5`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if metric == "" || !cmd.Flags().Changed("value") {
				return cmd.Help()
			}
			d, err := parseDate(date)
			if err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			ms, err := s.c.Metrics(ctx)
			if err != nil {
				return mapCronoErr(err)
			}
			m, err := cronometer.FindMetric(ms, metric)
			if err != nil {
				return usageErr(err)
			}
			u, err := m.FindUnit(unit)
			if err != nil {
				return usageErr(err)
			}
			before := map[string]bool{}
			if !flags.dryRun {
				es, err := dayEntriesOrEmpty(ctx, s, d, flags)
				if err != nil {
					return err
				}
				before = entryIDs(es)
			}
			r, _ := cronometer.AddEntryRPC(s.c.UserID64(), cronometer.NewBiometric(d, m.ID, u.ID, value, 0))
			v, sent, err := sendWrite(cmd, flags, s, ctx, r)
			if err != nil || !sent {
				return err
			}
			ids := createdIDs(ctx, s, d, v, before, "biometric")
			if err := requireCreated(ids, "biometrics add", d); err != nil {
				return err
			}
			return emitWrite(cmd, flags, map[string]any{"action": "biometric.add", "date": d.String(), "ids": nonNil(ids), "metric": m.Name, "unit": u.Name, "value": value})
		},
	}
	add.Flags().StringVar(&date, "date", "", "Day YYYY-MM-DD (required)")
	add.Flags().StringVar(&metric, "metric", "", "Metric name or id (see biometrics metrics)")
	add.Flags().StringVar(&unit, "unit", "", "Unit name or id (default: the metric's first unit)")
	add.Flags().Float64Var(&value, "value", 0, "Value in --unit")

	var eDate string
	var eValue float64
	edit := &cobra.Command{
		Use:     "edit <entry-id>",
		Short:   "Change a biometric's value (editBiometric; needs --yes)",
		Example: `  cronometer-cli biometrics edit <entry-id> --date YYYY-MM-DD --value 179.5 --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 || !cmd.Flags().Changed("value") {
				return cmd.Help()
			}
			return editEntry(cmd, flags, eDate, args[0], "biometric", func(e *cronometer.Obj) { e.F[0] = eValue })
		},
	}
	edit.Flags().StringVar(&eDate, "date", "", "Day the entry is on (required)")
	edit.Flags().Float64Var(&eValue, "value", 0, "New value (same unit)")

	metrics := &cobra.Command{
		Use:     "metrics",
		Short:   "Biometric types and their unit ids (getMetrics)",
		Example: `  cronometer-cli biometrics metrics --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "getMetrics")
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			ms, err := s.c.Metrics(ctx)
			if err != nil {
				return mapCronoErr(err)
			}
			return emitCrono(cmd, flags, nonNil(ms), nil)
		},
	}
	parent.AddCommand(add, edit, annotateRead(metrics), newEntryDeleteCmd(flags, "delete", "biometric", "Delete biometric entries by id (removeMeasurement; needs --yes)"))
}

// editEntry loads an entry, applies mut, confirms and sends the edit.
func editEntry(cmd *cobra.Command, flags *rootFlags, date, id, kind string, mut func(*cronometer.Obj)) error {
	d, err := parseDate(date)
	if err != nil {
		return err
	}
	s, ctx, done, err := writeSetup(cmd, flags)
	if err != nil {
		return err
	}
	defer done()
	e, err := s.c.FindEntry(ctx, d, id)
	if err != nil {
		return entryErr(err)
	}
	if cronometer.KindOf(e) != kind {
		return usageErr(fmt.Errorf("%s is a %s, not a %s", id, cronometer.KindOf(e), kind))
	}
	mut(&e)
	if err := requireYes(cmd, flags, "overwrite "+kind+" "+id+" on "+d.String()); err != nil {
		return err
	}
	r, err := cronometer.EditEntryRPC(s.c.UserID64(), e)
	if err != nil {
		return usageErr(err)
	}
	if _, sent, err := sendWrite(cmd, flags, s, ctx, r); err != nil || !sent {
		return err
	}
	return emitWrite(cmd, flags, map[string]any{"action": kind + ".edit", "date": d.String(), "ids": []string{id}, "entry": entryView(e)})
}

// addEntry sends an add for a biometric/exercise/note and returns its id.
func addEntry(cmd *cobra.Command, flags *rootFlags, d cronometer.Date, kind string, build func(s *cronoSession, ctx context.Context) (cronometer.Obj, error), extra map[string]any) error {
	s, ctx, done, err := writeSetup(cmd, flags)
	if err != nil {
		return err
	}
	defer done()
	o, err := build(s, ctx)
	if err != nil {
		return err
	}
	before := map[string]bool{}
	if !flags.dryRun {
		es, err := dayEntriesOrEmpty(ctx, s, d, flags)
		if err != nil {
			return err
		}
		before = entryIDs(es)
	}
	r, err := cronometer.AddEntryRPC(s.c.UserID64(), o)
	if err != nil {
		return usageErr(err)
	}
	v, sent, err := sendWrite(cmd, flags, s, ctx, r)
	if err != nil || !sent {
		return err
	}
	ids := createdIDs(ctx, s, d, v, before, kind)
	if err := requireCreated(ids, kind+" add", d); err != nil {
		return err
	}
	out := map[string]any{"action": kind + ".add", "date": d.String(), "ids": nonNil(ids)}
	for k, v := range extra {
		out[k] = v
	}
	return emitWrite(cmd, flags, out)
}

// -------------------------------------------------------------- exercises

func addExerciseWriteCmds(flags *rootFlags, parent *cobra.Command) {
	var date, name, meal string
	var minutes, calories, weight float64
	add := &cobra.Command{
		Use:     "add",
		Short:   "Log a custom exercise with minutes and calories burned (addExercise)",
		Example: `  cronometer-cli exercises add --date today --minutes 30 --calories 250 --name "Evening walk"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("minutes") || !cmd.Flags().Changed("calories") {
				return cmd.Help()
			}
			d, err := parseDate(date)
			if err != nil {
				return err
			}
			return addEntry(cmd, flags, d, "exercise", func(s *cronoSession, ctx context.Context) (cronometer.Obj, error) {
				g, err := mealGroup(ctx, s, flags, meal, mealOpts{deviceDefault: true})
				if err != nil {
					return cronometer.Obj{}, err
				}
				return cronometer.NewExercise(d, name, minutes, calories, weight, g), nil
			}, map[string]any{"name": name, "minutes": minutes, "calories_burned": calories})
		},
	}
	add.Flags().StringVar(&date, "date", "", "Day YYYY-MM-DD (required)")
	add.Flags().StringVar(&name, "name", "Custom Exercise", "Exercise name")
	add.Flags().Float64Var(&minutes, "minutes", 0, "Duration in minutes")
	add.Flags().Float64Var(&calories, "calories", 0, "Calories burned (kcal, positive)")
	add.Flags().Float64Var(&weight, "body-weight", 0, "Body weight field sent with the entry (the web app fills it; 0 leaves it unset)")
	add.Flags().StringVar(&meal, "meal", "", "Diary group (default: the account's device-data group if set, else Uncategorized, as the web app logs exercise)")

	var eDate, eName string
	var eMin, eCal float64
	edit := &cobra.Command{
		Use:     "edit <entry-id>",
		Short:   "Change an exercise's minutes, calories or name (editExercise; needs --yes)",
		Example: `  cronometer-cli exercises edit <entry-id> --date YYYY-MM-DD --minutes 45 --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return cmd.Help()
			}
			if !cmd.Flags().Changed("minutes") && !cmd.Flags().Changed("calories") && eName == "" {
				return usageErr(fmt.Errorf("nothing to change: pass --minutes, --calories or --name"))
			}
			return editEntry(cmd, flags, eDate, args[0], "exercise", func(e *cronometer.Obj) {
				if cmd.Flags().Changed("minutes") {
					e.F[8] = eMin
				}
				if cmd.Flags().Changed("calories") {
					e.F[3] = -eCal
				}
				if eName != "" {
					e.F[9] = eName
				}
			})
		},
	}
	edit.Flags().StringVar(&eDate, "date", "", "Day the entry is on (required)")
	edit.Flags().Float64Var(&eMin, "minutes", 0, "New duration")
	edit.Flags().Float64Var(&eCal, "calories", 0, "New calories burned")
	edit.Flags().StringVar(&eName, "name", "", "New name")
	parent.AddCommand(add, edit, newEntryDeleteCmd(flags, "delete", "exercise", "Delete exercises by id (removeExercise; needs --yes)"))
}

// -------------------------------------------------------------- notes

func addNoteWriteCmds(flags *rootFlags, parent *cobra.Command) {
	var date, text, meal string
	add := &cobra.Command{
		Use:     "add",
		Short:   "Add a diary note (addNote)",
		Example: `  cronometer-cli notes add --date today --text "Felt great"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if text == "" {
				return cmd.Help()
			}
			d, err := parseDate(date)
			if err != nil {
				return err
			}
			return addEntry(cmd, flags, d, "note", func(s *cronoSession, ctx context.Context) (cronometer.Obj, error) {
				g, err := mealGroup(ctx, s, flags, meal, mealOpts{deviceDefault: true})
				if err != nil {
					return cronometer.Obj{}, err
				}
				return cronometer.NewNote(d, text, g, s.c.UserID64()), nil
			}, map[string]any{"text": text})
		},
	}
	add.Flags().StringVar(&date, "date", "", "Day YYYY-MM-DD (required)")
	add.Flags().StringVar(&text, "text", "", "Note text")
	add.Flags().StringVar(&meal, "meal", "", "Diary group (default: the account's device-data group if set, else Uncategorized)")

	var eDate, eText string
	edit := &cobra.Command{
		Use:     "edit <entry-id>",
		Short:   "Replace a note's text (editNote; needs --yes)",
		Example: `  cronometer-cli notes edit <id> --date 2026-10-06 --text "Updated" --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 || eText == "" {
				return cmd.Help()
			}
			return editEntry(cmd, flags, eDate, args[0], "note", func(e *cronometer.Obj) { e.F[5] = eText })
		},
	}
	edit.Flags().StringVar(&eDate, "date", "", "Day the note is on (required)")
	edit.Flags().StringVar(&eText, "text", "", "New text")
	parent.AddCommand(add, edit, newEntryDeleteCmd(flags, "delete", "note", "Delete notes by id (removeNote; needs --yes)"))
}

// -------------------------------------------------------------- fasts

func addFastWriteCmds(flags *rootFlags, parent *cobra.Command) {
	var name, start, end string
	var goalHours float64
	add := &cobra.Command{
		Use:   "add",
		Short: "Start or record a fast (addFast)",
		Long: `Create a fasting record via GWT addFast.

Open (in progress): pass --start only (and optional --goal-hours).
Completed: pass both --start and --end (end must be after start).

Timestamps: RFC3339, "YYYY-MM-DD HH:MM", or "YYYY-MM-DDTHH:MM" (CRONOMETER_ACCOUNT_TZ or local
when no zone is given). Prefer throwaway 2030-* dates when testing.`,
		Example: `  cronometer-cli fasts add --start "2030-06-15 20:00" --goal-hours 16 --name "16:8 test"
  cronometer-cli fasts add --start "2030-06-15T20:00:00Z" --end "2030-06-16T12:00:00Z"
  cronometer-cli fasts add --start "2030-06-15 20:00" --dry-run`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if start == "" {
				return usageErr(fmt.Errorf("--start is required (RFC3339 or YYYY-MM-DD HH:MM)"))
			}
			startMS, err := parseTimestampMS(start)
			if err != nil {
				return usageErr(err)
			}
			var f cronometer.Obj
			if end != "" {
				endMS, err := parseTimestampMS(end)
				if err != nil {
					return usageErr(err)
				}
				if endMS <= startMS {
					return usageErr(fmt.Errorf("--end must be after --start"))
				}
				if cmd.Flags().Changed("goal-hours") {
					return usageErr(fmt.Errorf("--goal-hours applies to open fasts; omit it when --end is set"))
				}
				f = cronometer.NewCompletedFast(name, startMS, endMS)
			} else {
				goalMS := int64(0)
				if cmd.Flags().Changed("goal-hours") {
					if goalHours <= 0 {
						return usageErr(fmt.Errorf("--goal-hours must be positive"))
					}
					goalMS = int64(goalHours * 3600 * 1000)
				}
				f = cronometer.NewOpenFast(name, startMS, goalMS)
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			v, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.AddFastRPC(s.c.UserID64(), f))
			if err != nil || !sent {
				return err
			}
			loc, lerr := accountLocation()
			if lerr != nil {
				loc = time.Local
			}
			out := map[string]any{"action": "fast.add", "fast": cronometer.DecodeFast(f, loc, time.Now())}
			if o, ok := v.(cronometer.Obj); ok && o.Type != "" {
				out["fast"] = cronometer.DecodeFast(o, loc, time.Now())
			} else {
				// Server assigns the id; re-list and match on start time (and name).
				if fasts, lerr := s.c.AllFasts(ctx); lerr == nil {
					for i := len(fasts) - 1; i >= 0; i-- {
						view := cronometer.DecodeFast(fasts[i], loc, time.Now())
						if view.StartMS == startMS && (name == "" || view.Name == name) {
							out["fast"] = view
							break
						}
					}
				}
			}
			return emitWrite(cmd, flags, out)
		},
	}
	add.Flags().StringVar(&name, "name", "", "Optional label shown in Cronometer")
	add.Flags().StringVar(&start, "start", "", "Start time (required)")
	add.Flags().StringVar(&end, "end", "", "End time (omit for an open/in-progress fast)")
	add.Flags().Float64Var(&goalHours, "goal-hours", 0, "Goal duration in hours (stored as a planned end at start + goal; open fasts only)")

	var eName, eStart, eEnd string
	var eGoal float64
	edit := &cobra.Command{
		Use:   "edit <fast-id>",
		Short: "Change a fast's times, goal, or name (editFast; needs --yes)",
		Example: `  cronometer-cli fasts edit 46088442 --end "2030-06-16 12:00" --yes
  cronometer-cli fasts edit 46088442 --name "Morning fast" --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return cmd.Help()
			}
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return usageErr(fmt.Errorf("fast id must be numeric (see fasts list)"))
			}
			if eName == "" && eStart == "" && eEnd == "" && !cmd.Flags().Changed("goal-hours") {
				return usageErr(fmt.Errorf("nothing to change: pass --name, --start, --end, or --goal-hours"))
			}
			if err := requireYes(cmd, flags, "edit fast "+args[0]); err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			fasts, err := s.c.AllFasts(ctx)
			if err != nil {
				return mapCronoErr(err)
			}
			f, err := cronometer.FindFast(fasts, id)
			if err != nil {
				return mapCronoErr(err)
			}
			loc, lerr := accountLocation()
			if lerr != nil {
				loc = time.Local
			}
			view := cronometer.DecodeFast(f, loc, time.Now())
			startMS, endMS := view.StartMS, view.EndMS
			if eStart != "" {
				startMS, err = parseTimestampMS(eStart)
				if err != nil {
					return usageErr(err)
				}
			}
			if eEnd != "" {
				endMS, err = parseTimestampMS(eEnd)
				if err != nil {
					return usageErr(err)
				}
			}
			if cmd.Flags().Changed("goal-hours") {
				if eEnd != "" {
					return usageErr(fmt.Errorf("pass --end or --goal-hours, not both"))
				}
				if eGoal <= 0 {
					return usageErr(fmt.Errorf("--goal-hours must be positive"))
				}
				endMS = startMS + int64(eGoal*3600*1000)
			}
			if endMS != 0 && endMS <= startMS {
				return usageErr(fmt.Errorf("end must be after start"))
			}
			// Edit the server's object in place so fields this CLI doesn't model
			// (recurrence, the Integer slots) round-trip unchanged.
			updated := cronometer.Obj{Type: f.Type, F: append([]any(nil), f.F...)}
			for len(updated.F) < 8 {
				updated.F = append(updated.F, nil)
			}
			if eName != "" {
				updated.F[5] = eName
			}
			updated.F[7] = cronometer.EncodeLong(startMS)
			if endMS != 0 {
				updated.F[2] = cronometer.Obj{Type: "java.lang.Long", F: []any{cronometer.EncodeLong(endMS)}}
			} else {
				updated.F[2] = nil
			}
			updated.F[3] = id // keep server id
			if _, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.EditFastRPC(s.c.UserID64(), updated)); err != nil || !sent {
				return err
			}
			updated.F[3] = id
			return emitWrite(cmd, flags, map[string]any{"action": "fast.edit", "fast": cronometer.DecodeFast(updated, loc, time.Now())})
		},
	}
	edit.Flags().StringVar(&eName, "name", "", "New label")
	edit.Flags().StringVar(&eStart, "start", "", "New start time")
	edit.Flags().StringVar(&eEnd, "end", "", "New end time (completes an open fast)")
	edit.Flags().Float64Var(&eGoal, "goal-hours", 0, "Set the planned end to start + this many hours")

	del := &cobra.Command{
		Use:     "delete <fast-id>",
		Short:   "Delete a fast (deleteFast; needs --yes)",
		Example: `  cronometer-cli fasts delete <fast-id> --yes  # id from fasts list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return cmd.Help()
			}
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return usageErr(fmt.Errorf("fast id must be numeric (see fasts list)"))
			}
			if err := requireYes(cmd, flags, "delete fast "+args[0]); err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			if _, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.DeleteFastRPC(s.c.UserID64(), id)); err != nil || !sent {
				return err
			}
			return emitWrite(cmd, flags, map[string]any{"action": "fast.delete", "deleted": []int64{id}})
		},
	}
	parent.AddCommand(add, edit, del)
}

// parseTimestampMS parses RFC3339 or account-local "YYYY-MM-DD HH:MM[SS]" into Unix millis.
// Naive (no offset) timestamps use CRONOMETER_ACCOUNT_TZ when set, else the process local zone.
func parseTimestampMS(s string) (int64, error) {
	s = strings.TrimSpace(s)
	loc, err := accountLocation()
	if err != nil {
		return 0, err
	}
	formats := []string{
		time.RFC3339,
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, layout := range formats {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t.UnixMilli(), nil
		}
		if t, err := time.Parse(layout, s); err == nil {
			return t.UnixMilli(), nil
		}
	}
	return 0, fmt.Errorf("invalid time %q (want RFC3339 or YYYY-MM-DD HH:MM)", s)
}

// -------------------------------------------------------------- repeat items

func addRepeatWriteCmds(flags *rootFlags, parent *cobra.Command) {
	var food, unit, days, meal string
	var amount float64
	add := &cobra.Command{
		Use:   "add",
		Short: "Create a repeat item that auto-logs a food on chosen weekdays (addRepeatItem; needs --yes)",
		Long: `Repeat items are bulk writes: Cronometer adds the food to every matching
weekday from now on, so this needs --yes. Weekdays: sun,mon,tue,wed,thu,fri,sat.`,
		Example: `  cronometer-cli repeat-items add --food 24272784 --amount 1 --unit cup --days mon,wed,fri --meal Breakfast --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if food == "" || days == "" {
				return cmd.Help()
			}
			foodID, err := strconv.ParseInt(food, 10, 64)
			if err != nil {
				return usageErr(fmt.Errorf("--food must be numeric"))
			}
			wd, err := parseWeekdays(days)
			if err != nil {
				return err
			}
			if err := requireYes(cmd, flags, "create a repeat item that logs food "+food+" every "+days); err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			g, err := mealGroup(ctx, s, flags, meal, mealOpts{})
			if err != nil {
				return err
			}
			f, err := s.c.Food(ctx, foodID)
			if err != nil {
				return foodErr(foodID, err)
			}
			m, err := cronometer.PickMeasure(f.Measures, unit)
			if err != nil {
				return usageErr(err)
			}
			if !cronometer.WireSafeMeasure(m.ID) {
				return apiErr(fmt.Errorf("measure %q has id %d, which does not fit Cronometer's 32-bit measure field; pick another --unit (see: cronometer-cli foods measures %d)", m.Name, m.ID, foodID))
			}
			name := f.Name
			if name == "" {
				name = food
			}
			if _, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.AddRepeatItemRPC(s.c.UserID64(), name, amount, wd, g, foodID, m.ID)); err != nil || !sent {
				return err
			}
			return emitWrite(cmd, flags, map[string]any{"action": "repeat-item.add", "food_id": foodID, "weekdays": wd, "note": "run repeat-items to see the new item's id"})
		},
	}
	add.Flags().StringVar(&food, "food", "", "Food id")
	add.Flags().Float64Var(&amount, "amount", 1, "Quantity in --unit")
	add.Flags().StringVar(&unit, "unit", "", "Measure name or id")
	add.Flags().StringVar(&days, "days", "", "Weekdays, e.g. mon,wed,fri")
	add.Flags().StringVar(&meal, "meal", "", "Diary group (required): a name from diary-groups or its number; default from $CRONOMETER_DEFAULT_MEAL")

	del := &cobra.Command{
		Use:     "delete <repeat-item-id>",
		Short:   "Delete a repeat item (deleteRepeatItem; needs --yes)",
		Example: `  cronometer-cli repeat-items delete <repeat-item-id> --yes  # id from repeat-items`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return cmd.Help()
			}
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return usageErr(fmt.Errorf("repeat item id must be numeric"))
			}
			if err := requireYes(cmd, flags, "delete repeat item "+args[0]); err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			if _, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.DeleteRepeatItemRPC(s.c.UserID64(), id)); err != nil || !sent {
				return err
			}
			return emitWrite(cmd, flags, map[string]any{"action": "repeat-item.delete", "deleted": []int64{id}})
		},
	}
	parent.AddCommand(add, del)
}

func parseWeekdays(s string) ([]int, error) {
	names := map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}
	seen := map[int]bool{}
	var out []int
	for _, p := range strings.Split(strings.ToLower(s), ",") {
		p = strings.TrimSpace(p)
		if len(p) >= 3 {
			p = p[:3]
		}
		n, ok := names[p]
		if !ok {
			return nil, usageErr(fmt.Errorf("unknown weekday %q (use sun,mon,tue,wed,thu,fri,sat)", p))
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out, nil
}

// -------------------------------------------------------------- custom foods

func addFoodWriteCmds(flags *rootFlags, parent *cobra.Command) {
	mine := &cobra.Command{
		Use:     "mine",
		Short:   "Your custom foods and recipes (findMyFoods)",
		Example: `  cronometer-cli foods mine --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "findMyFoods")
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			fs, err := s.c.MyFoods(ctx)
			if err != nil {
				return mapCronoErr(err)
			}
			return emitCrono(cmd, flags, nonNil(fs), nil)
		},
	}
	measures := &cobra.Command{
		Use:   "measures <food-id>",
		Short: "A food's units with ids and grams per unit (REST /api/v3/food/{id})",
		Long: `Takes a food id: food_id / food_source_id from 'foods search' (the same
number since v0.4.4) or food_id from 'foods mine'. A measure id (including
'foods search' default_measure_id, which v0.4.3 and earlier mislabeled
food_id) is not a food id and exits 3 with a hint.`,
		Example: `  cronometer-cli foods measures 24272784`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return cmd.Help()
			}
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return usageErr(fmt.Errorf("food id must be numeric"))
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "GET /api/v3/food/"+args[0])
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			f, err := s.c.Food(ctx, id)
			if err != nil {
				return foodErr(id, err)
			}
			ms := f.Measures
			if len(ms) == 0 {
				return apiErr(fmt.Errorf("food %d has no usable measures in Cronometer's food detail (GET /api/v3/food/%d)", id, id))
			}
			return emitCrono(cmd, flags, nonNil(ms), nil)
		},
	}
	del := &cobra.Command{
		Use:   "delete <food-id>",
		Short: "Delete one of your custom foods or recipes (deleteFood; needs --yes)",
		Long: `Only ids listed by 'foods mine' are accepted, so a database food can't be
targeted by mistake. Diary entries that used the food are not removed.`,
		Example: `  cronometer-cli foods delete <food-id> --yes  # id from foods mine`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return cmd.Help()
			}
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return usageErr(fmt.Errorf("food id must be numeric"))
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			fs, err := s.c.MyFoods(ctx)
			if err != nil {
				return mapCronoErr(err)
			}
			var hit *cronometer.MyFood
			for i := range fs {
				if fs[i].ID == id {
					hit = &fs[i]
				}
			}
			if hit == nil {
				return notFoundErr(fmt.Errorf("food %d is not one of your custom foods/recipes (see foods mine)", id))
			}
			if err := requireYes(cmd, flags, fmt.Sprintf("delete your %s %q (%d)", hit.Type, hit.Name, id)); err != nil {
				return err
			}
			if _, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.DeleteFoodRPC(id)); err != nil || !sent {
				return err
			}
			return emitWrite(cmd, flags, map[string]any{"action": "food.delete", "deleted": []int64{id}, "name": hit.Name})
		},
	}
	parent.AddCommand(annotateRead(mine), annotateRead(measures), del, newFoodsCustomCmd(flags))
}

// -------------------------------------------------------------- targets

func addTargetWriteCmds(flags *rootFlags, parent *cobra.Command) {
	var date string
	day := &cobra.Command{
		Use:     "day",
		Short:   "Macro targets in force on a day, incl. the default template (getDaysTargetTemplate)",
		Example: `  cronometer-cli targets day --date today --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if date == "" {
				date = "today"
			}
			d, err := parseDate(date)
			if err != nil {
				return err
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "getDaysTargetTemplate "+d.String())
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			t, err := s.c.DayTargets(ctx, d)
			if err != nil {
				return mapCronoErr(err)
			}
			out := map[string]any{"date": d.String(), "template": cronometer.MacroTemplateView(t)}
			if ratio, err := macroRatio(ctx, s); err == nil && ratio != nil {
				out["macro_settings"] = ratio
			}
			if fixed, err := s.c.Settings(ctx, cronometer.FixedTargetKeys...); err == nil {
				out["target_preferences"] = fixed
				out["calorie_note"] = "calories_kcal null means the energy target is automatic: Cronometer derives it from bmr and calories.activity (calories.goal=false means no weight-goal adjustment); no stored calorie number exists to read."
			}
			return emitCrono(cmd, flags, out, nil)
		},
	}
	day.Flags().StringVar(&date, "date", "", "Day YYYY-MM-DD (default today)")

	var p, c, f float64
	ratio := &cobra.Command{
		Use:   "set-ratio",
		Short: "Set the account-wide macro split in percent of calories (setUserPreference; needs --yes)",
		Long: `Writes the macroProtein / macroCarbs / macroLipids preferences, the same keys
the web app's macro editor saves (setUserPreference). Account-wide. The split is
used when the macro mode (macroIndex) is "ratios"; this command does not change
the mode. Values must add up to 100.`,
		Example: `  cronometer-cli targets set-ratio --protein 30 --carbs 40 --fat 30 --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("protein") || !cmd.Flags().Changed("carbs") || !cmd.Flags().Changed("fat") {
				return cmd.Help()
			}
			if p < 0 || c < 0 || f < 0 || p+c+f != 100 {
				return usageErr(fmt.Errorf("--protein + --carbs + --fat must be 100 (got %g)", p+c+f))
			}
			if err := requireYes(cmd, flags, fmt.Sprintf("change your account-wide macro split to %g/%g/%g", p, c, f)); err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			before, err := s.c.Settings(ctx, cronometer.MacroRatioKeys...)
			if err != nil {
				return mapCronoErr(err)
			}
			want := map[string]string{"macroProtein": cronometer.FormatDouble(p), "macroCarbs": cronometer.FormatDouble(c), "macroLipids": cronometer.FormatDouble(f)}
			for _, k := range []string{"macroProtein", "macroCarbs", "macroLipids"} {
				if before[k] == want[k] {
					continue // the web app also skips unchanged values
				}
				if _, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.SetUserPreferenceRPC(s.c.UserID64(), k, want[k])); err != nil {
					return err
				} else if !sent {
					continue
				}
			}
			if flags.dryRun {
				return nil
			}
			after, err := s.c.Settings(ctx, cronometer.MacroRatioKeys...)
			if err != nil {
				return mapCronoErr(err)
			}
			return emitWrite(cmd, flags, map[string]any{"action": "targets.set-ratio", "before": before, "after": after})
		},
	}
	ratio.Flags().Float64Var(&p, "protein", 0, "Protein % of calories")
	ratio.Flags().Float64Var(&c, "carbs", 0, "Carbs % of calories")
	ratio.Flags().Float64Var(&f, "fat", 0, "Fat % of calories")

	var tid int64
	var tp, tc, tf, tk float64
	var autoCal bool
	tpl := &cobra.Command{
		Use:   "set-template <template-id>",
		Short: "Change a saved macro template's protein/carbs/fat grams or calories (updateMacroTargetTemplate; needs --yes)",
		Long: `Reads the template (getMacroTargetTemplate), changes only the fields you pass,
and sends the whole object back. Template 0 is the default ("Default Macronutrient
Targets"). Account-wide: affects every day that uses the template.`,
		Example: `  cronometer-cli targets set-template <template-id> --protein 185 --yes  # id from targets templates`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return cmd.Help()
			}
			var err error
			if tid, err = strconv.ParseInt(args[0], 10, 64); err != nil {
				return usageErr(fmt.Errorf("template id must be numeric (see targets templates)"))
			}
			fl := cmd.Flags()
			if !fl.Changed("protein") && !fl.Changed("carbs") && !fl.Changed("fat") && !fl.Changed("calories") && !autoCal {
				return usageErr(fmt.Errorf("nothing to change"))
			}
			if err := requireYes(cmd, flags, "change macro template "+args[0]+" (account-wide)"); err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			t, err := s.c.MacroTemplate(ctx, tid)
			if err != nil {
				return entryErr(err)
			}
			before := cronometer.MacroTemplateView(t)
			set := func(i int, v float64) { t.F[i] = cronometer.DoubleValue(v) }
			if fl.Changed("protein") {
				set(12, tp)
			}
			if fl.Changed("carbs") {
				set(1, tc)
			}
			if fl.Changed("fat") {
				set(5, tf)
			}
			if fl.Changed("calories") {
				set(4, tk)
			}
			if autoCal {
				t.F[4] = nil
			}
			if _, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.UpdateMacroTemplateRPC(s.c.UserID64(), t)); err != nil || !sent {
				return err
			}
			after, err := s.c.MacroTemplate(ctx, tid)
			if err != nil {
				return mapCronoErr(err)
			}
			return emitWrite(cmd, flags, map[string]any{"action": "targets.set-template", "before": before, "after": cronometer.MacroTemplateView(after)})
		},
	}
	tpl.Flags().Float64Var(&tp, "protein", 0, "Protein grams")
	tpl.Flags().Float64Var(&tc, "carbs", 0, "Carbs grams")
	tpl.Flags().Float64Var(&tf, "fat", 0, "Fat grams")
	tpl.Flags().Float64Var(&tk, "calories", 0, "Calorie target (kcal)")
	tpl.Flags().BoolVar(&autoCal, "auto-calories", false, "Clear the calorie target (automatic from BMR/activity)")
	var fp, fpm, ff, ffm float64
	fixed := &cobra.Command{
		Use:   "set-fixed",
		Short: "Set fixed-amount protein/fat gram targets, account-wide (setUserPreference; needs --yes)",
		Long: `Writes targets.fixed.protein(.max) / targets.fixed.fats(.max), the keys the web
app's macro target editor saves when targets are in fixed-amount mode
(macroIndex 0). Like the web app, the max is set to the same value unless you
pass --protein-max / --fat-max. Carbs are not supported: the web app derives the
net/total carb pair from your fiber target client-side.`,
		Example: `  cronometer-cli targets set-fixed --protein 150 --yes
  cronometer-cli targets set-fixed --protein 150 --protein-max 170 --fat 60 --fat-max 70 --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			fl := cmd.Flags()
			want := map[string]string{}
			if fl.Changed("protein") {
				want["targets.fixed.protein"] = cronometer.FormatDouble(fp)
				want["targets.fixed.protein.max"] = cronometer.FormatDouble(fp)
			}
			if fl.Changed("protein-max") {
				want["targets.fixed.protein.max"] = cronometer.FormatDouble(fpm)
			}
			if fl.Changed("fat") {
				want["targets.fixed.fats"] = cronometer.FormatDouble(ff)
				want["targets.fixed.fats.max"] = cronometer.FormatDouble(ff)
			}
			if fl.Changed("fat-max") {
				want["targets.fixed.fats.max"] = cronometer.FormatDouble(ffm)
			}
			if len(want) == 0 {
				return cmd.Help()
			}
			for k, v := range want {
				if f, _ := strconv.ParseFloat(v, 64); f <= 0 {
					return usageErr(fmt.Errorf("%s must be positive", k))
				}
			}
			if err := requireYes(cmd, flags, "change your account-wide fixed macro targets"); err != nil {
				return err
			}
			s, ctx, done, err := writeSetup(cmd, flags)
			if err != nil {
				return err
			}
			defer done()
			before, err := s.c.Settings(ctx, cronometer.FixedTargetKeys...)
			if err != nil {
				return mapCronoErr(err)
			}
			keys := make([]string, 0, len(want))
			for k := range want {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if before[k] == want[k] {
					continue
				}
				if _, _, err := sendWrite(cmd, flags, s, ctx, cronometer.SetUserPreferenceRPC(s.c.UserID64(), k, want[k])); err != nil {
					return err
				}
			}
			if flags.dryRun {
				return nil
			}
			after, err := s.c.Settings(ctx, cronometer.FixedTargetKeys...)
			if err != nil {
				return mapCronoErr(err)
			}
			return emitWrite(cmd, flags, map[string]any{"action": "targets.set-fixed", "before": before, "after": after})
		},
	}
	fixed.Flags().Float64Var(&fp, "protein", 0, "Protein target (g)")
	fixed.Flags().Float64Var(&fpm, "protein-max", 0, "Protein upper bound (g; default = --protein)")
	fixed.Flags().Float64Var(&ff, "fat", 0, "Fat target (g)")
	fixed.Flags().Float64Var(&ffm, "fat-max", 0, "Fat upper bound (g; default = --fat)")
	parent.AddCommand(annotateRead(day), ratio, tpl, fixed)
}

func withWrites(c *cobra.Command, flags *rootFlags, add func(*rootFlags, *cobra.Command)) *cobra.Command {
	add(flags, c)
	return c
}
