package cli

import (
	"fmt"
	"math"
	"strings"

	"github.com/rsub122/cronometer-cli/internal/cronometer"

	"github.com/spf13/cobra"
)

// newNutritionDailyCmd: one row per day (v0.4.6 --water; v0.4.11 --source).
// Ranges of 90 days or less come from getTotalNutrients (0 exports); water_g
// already counts logged water (live 2026-11-02: logging 500 mL raised water_g
// by exactly 500), so --water splits it into the Water-food servings
// (getDayInfo) and the rest, from food.
func newNutritionDailyCmd(flags *rootFlags) *cobra.Command {
	var df dateFlags
	var water, rawKeys bool
	var source, format string
	var excludeGroups []string
	cmd := &cobra.Command{Use: "daily", Short: "One row per day with every nutrient total Cronometer tracks (--format cronometer-csv for a dailysummary.csv-compatible file; --exclude-group to drop a group such as Supplements)",
		Long: `One row per logged day: energy, macros and every micronutrient, including
water_g (total water from food plus logged water), and completed.

Ranges of 90 days or less come from getTotalNutrients, the read RPC behind
the web app's nutrient panel: one call per day plus one getCalendarInfo, and
0 of Cronometer's ~10 daily exports (see 'export budget'). Longer ranges,
--raw-keys and --source export use the daily-summary export. Both paths emit
the same snake_case keys rounded to 2 decimals; unlogged days are left out.

--water adds per-day water_logged_g (servings of the Water food, the one
'water add' logs; 1 g = 1 mL), water_from_food_g (water_g minus logged) and
water_logged_entries. It costs one getDayInfo call per day (at most 93 days).

--exclude-group NAME (repeatable or comma-separated; matched case-insensitively
against the account's diary groups, see 'diary-groups') takes that group's
servings out of each day's totals, e.g. --exclude-group Supplements when
supplements are logged in their own group. Each excluded serving's nutrients
come from the food lookup's per-100 g nutrient list and are subtracted (net_carbs_g by
the excluded carbs minus fiber); results are rounded to 2 decimals and
floored at 0. If an excluded food cannot be read, that day's nutrients are
null with exclusion_error set, never a guess. Cost: one getDayInfo per logged
day plus one food lookup per distinct excluded food (still 0 exports on the RPC
path). An unknown group name exits 2.

Provenance (JSON/CSV rows, not with --raw-keys): supplements_included is
false only when a group whose name contains "supplement" was excluded;
otherwise it is true (Cronometer's day totals count everything logged).
With --exclude-group, rows also carry excluded_groups and excluded_servings.

--format cronometer-csv writes a file an importer or coach can read as
Cronometer's own dailysummary.csv: the same header text, column order and
units (Date, Energy (kcal) ... Valine (g), Completed), blank cells for no
value, values at the export's 2 decimals. It needs no export for ranges of
90 days or less. Provenance columns are left out to keep the format exact;
a stderr note says when a group was excluded. Not combinable with --water,
--raw-keys, --json, --csv, --plain or --select.`,
		Example: `  cronometer-cli nutrition daily --days 7
  cronometer-cli nutrition daily --days 90 --json --select date,energy_kcal,protein_g
  cronometer-cli nutrition daily --start 2026-01-01 --end 2026-09-30 --source export --csv
  cronometer-cli nutrition daily --days 7 --water --json --select date,water_g,water_logged_g,water_from_food_g
  cronometer-cli nutrition daily --days 7 --format cronometer-csv > dailysummary.csv
  cronometer-cli nutrition daily --days 30 --exclude-group Supplements --format cronometer-csv > food-only.csv
  cronometer-cli nutrition daily --days 7 --exclude-group Supplements --json --select date,energy_kcal,supplements_included`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if water && rawKeys {
				return usageErr(fmt.Errorf("--water needs snake_case keys; drop --raw-keys"))
			}
			format = strings.ToLower(strings.TrimSpace(format))
			csvOut := false
			switch format {
			case "", "default":
			case formatCronometerCSV:
				csvOut = true
				// --agent implies --json; an explicit --format wins over that.
				if water || rawKeys || cmd.Flags().Changed("json") || flags.csv || flags.plain || flags.selectFields != "" {
					return usageErr(fmt.Errorf("--format cronometer-csv writes Cronometer's dailysummary.csv columns only; drop --water/--raw-keys/--json/--csv/--plain/--select"))
				}
			default:
				return usageErr(fmt.Errorf("--format must be cronometer-csv (or omitted for the normal output), got %q", format))
			}
			excluding := false
			for _, g := range excludeGroups {
				if strings.TrimSpace(strings.ReplaceAll(g, ",", "")) != "" {
					excluding = true
				}
			}
			if excluding && rawKeys {
				return usageErr(fmt.Errorf("--exclude-group needs snake_case keys; drop --raw-keys"))
			}
			r, err := df.resolveAccount()
			if err != nil {
				return err
			}
			src, err := pickDailySource(source, r, rawKeys)
			if err != nil {
				return err
			}
			var ds []cronometer.Date
			if water || excluding {
				if ds, err = dupesDays(r); err != nil {
					return err
				}
			}
			if dryRunOK(flags) {
				msg := dailySourceDryRun(src, r)
				if excluding {
					msg += fmt.Sprintf(" + getDayInfo per logged day (at most %d) + food lookup per distinct excluded food (exclude %s)", len(ds), strings.Join(excludeGroups, ","))
				}
				if water {
					msg += fmt.Sprintf(" + getDrinkingWater + getDayInfo x%d", len(ds))
				}
				if csvOut {
					msg += "; output: dailysummary.csv columns"
				}
				return writeDryRun(cmd.OutOrStdout(), flags, msg)
			}
			var ex map[int64]string
			if excluding {
				// Resolve names before any network call so a typo costs nothing
				// (read-only use of the saved session; it is not saved back).
				sess, err := openWriteSession(flags)
				if err != nil {
					return err
				}
				groups := cronometer.DefaultDiaryGroups()
				if len(sess.c.Session.DiaryGroups) > 0 {
					groups = sess.c.Session.DiaryGroups
				}
				if ex, err = resolveExcludedGroups(excludeGroups, groups); err != nil {
					return err
				}
			}
			rows, _, err := fetchDailyRows(cmd, flags, r, src, source == "" || source == sourceAuto, rawKeys)
			if err != nil {
				return err
			}
			if excluding {
				// A fresh session: fetchDailyRows saved any refreshed cookies.
				s, err := openWriteSession(flags)
				if err != nil {
					return err
				}
				ctx, cancel := rpcCtx(cmd.Context(), flags, 2*len(rows))
				err = applyGroupExclusion(ctx, s, flags, cmd.ErrOrStderr(), rows, ex)
				cancel()
				s.save()
				if err != nil {
					return err
				}
			} else if !rawKeys {
				for _, row := range rows {
					row["supplements_included"] = true
				}
			}
			if csvOut {
				if excluding && !flags.quiet {
					fmt.Fprintf(cmd.ErrOrStderr(), "note: totals exclude diary group(s) %s (supplements_included=%t); the CSV has Cronometer's columns only\n", strings.Join(excludedGroupNames(ex), ", "), supplementsIncluded(excludedGroupNames(ex)))
				}
				return writeCronometerCSV(cmd.OutOrStdout(), rows)
			}
			if !water {
				defs := dailyDefaults
				if rawKeys {
					defs = nil
				}
				return emitCrono(cmd, flags, rows, defs)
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
			if waterID == 0 {
				return apiErr(fmt.Errorf("getDrinkingWater: could not decode the Water food id; cannot split logged water"))
			}
			logged := map[string][2]float64{} // grams, entries
			for _, d := range ds {
				es, err := dayEntriesOrEmpty(ctx, s, d, flags)
				if err != nil {
					return err
				}
				logged[d.String()] = sumWater(es, waterID)
			}
			addWaterSplit(rows, logged)
			defs := append(append([]string{}, dailyDefaults...), "water_g", "water_logged_g", "water_from_food_g")
			return emitCrono(cmd, flags, rows, defs)
		},
	}
	addDateFlags(cmd, &df)
	addSourceFlag(cmd, &source)
	cmd.Flags().BoolVar(&rawKeys, "raw-keys", false, "Keep Cronometer's original CSV column headers instead of snake_case keys (export only)")
	cmd.Flags().StringVar(&format, "format", "", "cronometer-csv: write Cronometer's dailysummary.csv header, column order and units (for importers/coaches)")
	cmd.Flags().StringSliceVar(&excludeGroups, "exclude-group", nil, "Leave this diary group's servings out of the totals, e.g. Supplements (repeatable; case-insensitive; one getDayInfo per day + food lookup per excluded food)")
	cmd.Flags().BoolVar(&water, "water", false, "Add water_logged_g / water_from_food_g / water_logged_entries per day (one getDayInfo per day)")
	return annotateRead(cmd)
}

// sumWater totals the grams (= mL) of Water-food servings among entries.
func sumWater(es []cronometer.Obj, waterID int64) [2]float64 {
	var out [2]float64
	for _, e := range es {
		if cronometer.KindOf(e) == "serving" && e.Int(8) == waterID {
			out[0] += e.Float(7)
			out[1]++
		}
	}
	return out
}

// addWaterSplit adds the logged / from-food split to daily-summary rows.
func addWaterSplit(rows []map[string]any, logged map[string][2]float64) {
	for _, row := range rows {
		day := fmt.Sprint(firstOf(row, "date", "day"))
		l := logged[day]
		row["water_logged_g"] = round2(l[0])
		row["water_logged_entries"] = int(l[1])
		if _, ok := row["water_g"]; ok {
			row["water_from_food_g"] = round2(math.Max(0, toFloat(row["water_g"])-l[0]))
		} else {
			row["water_from_food_g"] = nil
		}
	}
}
