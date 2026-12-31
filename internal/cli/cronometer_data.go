package cli

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rsub122/cronometer-cli/internal/cronometer"

	"github.com/spf13/cobra"
)

func init() {
	registerNovelCommand(func(root *cobra.Command, flags *rootFlags) {
		root.Short = "Read your Cronometer diary, nutrients, targets, biometrics, exercises, notes, and fasts"
		root.Long = `Cronometer has no public API for individuals. This CLI uses the routes the
cronometer.com web app itself calls: the form login, the GWT-RPC service
(/cronometer/app), the CSV export route (/export), and the REST food search.

Start with:  CRONOMETER_USERNAME=... CRONOMETER_PASSWORD=... cronometer-cli auth login
Then e.g.:   cronometer-cli diary --days 7
             cronometer-cli nutrition remaining
             cronometer-cli nutrition daily --days 30 --json
             cronometer-cli export all --start 2026-01-01 --end 2026-12-31 -o ./export

Add --agent to any command for JSON output + non-interactive mode.
'cronometer-cli gwt check' verifies the live web-app build without logging in.`
		for _, c := range []*cobra.Command{
			newCronoExportCmd(flags),
			withWrites(newCronoDiaryCmd(flags), flags, addDiaryWriteCmds),
			newCronoNutritionCmd(flags),
			withWrites(newCronoExercisesCmd(flags), flags, addExerciseWriteCmds),
			withWrites(newCronoBiometricsCmd(flags), flags, addBiometricWriteCmds),
			withWrites(newCronoNotesCmd(flags), flags, addNoteWriteCmds),
			withWrites(newCronoTargetsCmd(flags), flags, addTargetWriteCmds),
			withWrites(newCronoFastsCmd(flags), flags, addFastWriteCmds),
			withWrites(newCronoRepeatItemsCmd(flags), flags, addRepeatWriteCmds),
			withWrites(newCronoFoodsCmd(flags), flags, addFoodWriteCmds),
			newCronoWaterCmd(flags),
			newCronoDiaryGroupsCmd(flags),
			newCronoGWTCmd(flags),
			newWrappedCmd(flags, "wrapped"),
			newWrappedCmd(flags, "year-review"),
		} {
			addNovelCommandIfAbsent(root, c)
		}
		// The generated low-level export route needs a hand-minted nonce;
		// `export` does that for you, so keep the raw form out of the way.
		if raw, _, err := root.Find([]string{"export-raw"}); err == nil && raw != nil && raw != root {
			raw.Hidden = true
			raw.Short = "Low-level /export call that needs a nonce (use `export` instead)"
		}
	})
}

var (
	servingsDefaults  = []string{"day", "time", "group", "food_name", "amount", "energy_kcal", "protein_g", "net_carbs_g", "carbs_g", "fat_g", "fiber_g"}
	dailyDefaults     = []string{"date", "energy_kcal", "protein_g", "net_carbs_g", "carbs_g", "fat_g", "fiber_g", "sodium_mg", "completed"}
	exerciseDefaults  = []string{"day", "time", "group", "exercise", "minutes", "calories_burned"}
	biometricDefaults = []string{"day", "time", "group", "metric", "unit", "amount"}
	notesDefaults     = []string{"day", "group", "note"}
)

// fetchExportRows runs one export and parses it.
func fetchExportRows(cmd *cobra.Command, flags *rootFlags, kind string, r dateRange, rawKeys bool) ([]map[string]any, error) {
	rows, _, err := fetchExportRowsHeader(cmd, flags, kind, r, rawKeys)
	return rows, err
}

// fetchExportRowsHeader is fetchExportRows plus the parsed header keys, so
// callers can tell a missing column from an empty cell.
func fetchExportRowsHeader(cmd *cobra.Command, flags *rootFlags, kind string, r dateRange, rawKeys bool) ([]map[string]any, []string, error) {
	s, err := openWriteSession(flags)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := boundCtx(cmd.Context(), flags)
	defer cancel()
	text, err := s.c.Export(ctx, kind, r.Start, r.End)
	s.save()
	if err != nil {
		return nil, nil, mapCronoErr(err)
	}
	rows, header, err := cronometer.ParseExportCSV(text, rawKeys)
	if err != nil {
		return nil, nil, apiErr(fmt.Errorf("parse %s export: %w", kind, err))
	}
	return rows, header, nil
}

// newExportListCmd builds a date-ranged read command over one export kind.
func newExportListCmd(flags *rootFlags, cmd *cobra.Command, kind string, defaults []string, filter func(*cobra.Command) func(map[string]any) bool) *cobra.Command {
	var df dateFlags
	var rawKeys bool
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		r, err := df.resolveAccount()
		if err != nil {
			return err
		}
		if dryRunOK(flags) {
			return writeDryRun(cmd.OutOrStdout(), flags, fmt.Sprintf("GET /export generate=%s start=%s end=%s", cronometer.ExportKinds[kind], r.Start, r.End))
		}
		rows, header, err := fetchExportRowsHeader(cmd, flags, kind, r, rawKeys)
		if err != nil {
			return err
		}
		if kind == "servings" {
			if has, known := servingsHasNutrients(header); known && !has {
				fmt.Fprintln(cmd.ErrOrStderr(), servingsNutrientWarning)
			}
		}
		if filter != nil {
			keep := filter(cmd)
			out := rows[:0]
			for _, row := range rows {
				if keep(row) {
					out = append(out, row)
				}
			}
			rows = out
		}
		if rawKeys {
			defaults = nil
		}
		return emitCrono(cmd, flags, rows, defaults)
	}
	addDateFlags(cmd, &df)
	cmd.Flags().BoolVar(&rawKeys, "raw-keys", false, "Keep Cronometer's original CSV column headers instead of snake_case keys")
	return annotateRead(cmd)
}

// ------------------------------------------------------------------ export

func newCronoExportCmd(flags *rootFlags) *cobra.Command {
	var df dateFlags
	var format, output string
	var rawKeys bool
	cmd := &cobra.Command{
		Use:   "export <servings|daily-summary|exercises|biometrics|notes|all>",
		Short: "Download Cronometer's CSV exports (what Account > Export Data produces)",
		Long: `Download any of Cronometer's five data exports for a date range.
--format csv (default) writes Cronometer's CSV byte-for-byte; --format json parses it.
'all' writes every kind into the --output directory as <kind>_<start>_<end>.<ext>
(5 exports). Each kind costs one of Cronometer's ~10 exports a day; the CLI
counts them across processes and refuses at the limit (see 'export budget').`,
		Example: `  cronometer-cli export servings --days 7 > servings.csv
  cronometer-cli export daily-summary --start 2026-01-01 --end 2026-06-30 --format json
  cronometer-cli export all --start 2026-01-01 --end 2026-12-31 --output ./cronometer-2026`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			kind := strings.ToLower(args[0])
			if kind == "daily" || kind == "dailysummary" || kind == "daily_summary" {
				kind = "daily-summary"
			}
			if _, ok := cronometer.ExportKinds[kind]; !ok && kind != "all" {
				return usageErr(fmt.Errorf("unknown export kind %q; want one of %s, all", args[0], strings.Join(cronometer.ExportKindNames(), ", ")))
			}
			if format != "csv" && format != "json" {
				return usageErr(fmt.Errorf("--format must be csv or json"))
			}
			if cmd.Flags().Changed("format") {
				if format == "json" && (flags.csv || flags.plain) {
					return usageErr(fmt.Errorf("--format json cannot be combined with --csv or --plain"))
				}
				if format == "csv" && flags.asJSON && cmd.Flags().Changed("json") {
					return usageErr(fmt.Errorf("--format csv cannot be combined with --json"))
				}
			}
			if kind == "all" && output == "" {
				return usageErr(fmt.Errorf("export all needs --output <directory>"))
			}
			r, err := df.resolveAccount()
			if err != nil {
				return err
			}
			kinds := []string{kind}
			if kind == "all" {
				kinds = cronometer.ExportKindNames()
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, fmt.Sprintf("export %s %s..%s as %s (%d export(s))", strings.Join(kinds, ","), r.Start, r.End, format, len(kinds)))
			}
			s, err := openWriteSession(flags)
			if err != nil {
				return err
			}
			if b := s.c.ExportLedger.Status(); len(kinds) > 1 && b.Guard && b.Remaining < len(kinds) {
				// Refuse up front rather than stop half-way through 'all'.
				return rateLimitErr(fmt.Errorf("export all needs %d exports but only %d of %d are left in the last 24 h on this machine (see 'export budget'; %s=N or off to override)", len(kinds), b.Remaining, b.Limit, cronometer.ExportLimitEnv))
			}
			defer s.save()
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			var written []map[string]any
			for _, k := range kinds {
				text, err := s.c.Export(ctx, k, r.Start, r.End)
				if err != nil {
					return mapCronoErr(fmt.Errorf("%s: %w", k, err))
				}
				payload := []byte(text)
				if k == "servings" {
					if _, header, perr := cronometer.ParseExportCSV(text, true); perr == nil {
						if has, known := servingsHasNutrients(header); known && !has {
							fmt.Fprintln(cmd.ErrOrStderr(), servingsNutrientWarning)
						}
					}
				}
				if format == "json" {
					rows, _, err := cronometer.ParseExportCSV(text, rawKeys)
					if err != nil {
						return apiErr(fmt.Errorf("parse %s: %w", k, err))
					}
					if output == "" {
						return emitCrono(cmd, flags, rows, nil)
					}
					payload, _ = jsonIndent(rows)
				}
				if output == "" {
					_, err := cmd.OutOrStdout().Write(payload)
					return err
				}
				dest := output
				if kind == "all" {
					if err := os.MkdirAll(output, 0o700); err != nil {
						return configErr(err)
					}
					dest = filepath.Join(output, fmt.Sprintf("%s_%s_%s.%s", k, r.Start, r.End, format))
				}
				if err := os.WriteFile(dest, payload, 0o600); err != nil {
					return configErr(err)
				}
				written = append(written, map[string]any{"kind": k, "path": dest, "bytes": len(payload)})
			}
			return emitCrono(cmd, flags, written, nil)
		},
	}
	addDateFlags(cmd, &df)
	cmd.Flags().StringVar(&format, "format", "csv", "Output format: csv (Cronometer's raw CSV) or json (parsed rows)")
	cmd.Flags().StringVarP(&output, "output", "o", "", "Write to this file (or directory for 'all') instead of stdout")
	cmd.Flags().BoolVar(&rawKeys, "raw-keys", false, "With --format json, keep original CSV headers as keys")
	cmd.AddCommand(newExportBudgetCmd(flags))
	return annotateRead(cmd)
}

// ------------------------------------------------------------- diary etc.

func newCronoDiaryCmd(flags *rootFlags) *cobra.Command {
	var group, contains string
	cmd := newExportListCmd(flags, &cobra.Command{Use: "diary", Short: "Food diary entries (servings): day, group, food, amount, category (Cronometer's export has no per-food nutrients since July 2026)", Example: `  cronometer-cli diary
  cronometer-cli diary --date yesterday --group Breakfast
  cronometer-cli diary --days 30 --json --select day,food_name,energy_kcal,protein_g`}, "servings", servingsDefaults,
		func(*cobra.Command) func(map[string]any) bool {
			g, q := strings.ToLower(group), strings.ToLower(contains)
			return func(row map[string]any) bool {
				if g != "" && !strings.EqualFold(fmt.Sprint(firstOf(row, "group", "Group")), g) {
					return false
				}
				if q != "" && !strings.Contains(strings.ToLower(fmt.Sprint(firstOf(row, "food_name", "Food Name"))), q) {
					return false
				}
				return true
			}
		})
	cmd.Flags().StringVar(&group, "group", "", "Only entries in this diary group (e.g. Breakfast)")
	cmd.Flags().StringVar(&contains, "food", "", "Only entries whose food name contains this text")
	cmd.AddCommand(newDiaryFindFoodCmd(flags))
	return cmd
}

// newDiaryFindFoodCmd ranks foods by how often they appear in the diary.
// Cronometer's product team has said in-app diary frequency search is not available yet;
// this is the CLI equivalent over Account > Export Data > servings, or (with
// --rebuild-nutrients) over getDayInfo + food lookup.
func newDiaryFindFoodCmd(flags *rootFlags) *cobra.Command {
	var df dateFlags
	var limit int
	var rebuild, noVerify bool
	var v2 findFoodV2
	cmd := &cobra.Command{
		Use:   "find-food [query]",
		Short: "Search diary history for a food and show how often you logged it",
		Long: `Aggregates matching food names (case-insensitive substring), ranked by log
count. This fills a gap Cronometer has acknowledged is not in the product UI yet.

Default source: the servings export (one export). Since about July 2026 that
export has no per-food nutrient columns, so energy_kcal_total and
protein_g_total are null (with a warning on stderr), never a silent 0.

--rebuild-nutrients reads getDayInfo (one call per day, at most 93 days) and
the REST food lookup (once per distinct food) instead of the servings export, and computes
each serving's kcal and protein from its grams and the food's per-100 g values.
It then checks each day's rebuilt kcal (all foods) against the day totals
(getTotalNutrients for ranges of 90 days or less, 0 exports; else one
daily-summary export) and prints the result on stderr; --no-verify skips that.
Rebuilt food names are the food lookup's English names, which can differ slightly from
the export's names.

Food-history views (v0.6.6, same single servings export): --by-day lists each
matching logged entry (day, meal group, food, amount, grams when the amount is
a weight), --group <meal> keeps only one meal (breakfast, lunch, dinner,
snacks, supplements, uncategorized, or any diary group name), --variants
breaks the matches down by food name and brand, --trend week|month shows how
often it was logged per period (empty periods kept), and --compare previous
compares the window with the window of the same length right before it. With
--group alone the usual ranking is shown for that meal. These views cannot be
combined with --rebuild-nutrients.`,
		Example: `  cronometer-cli diary find-food chicken --days 30
  cronometer-cli diary find-food yogurt --start 2026-01-01 --end 2026-03-31 --json
  cronometer-cli diary find-food --days 90 --limit 20
  cronometer-cli diary find-food banana --days 14 --rebuild-nutrients --json
  cronometer-cli diary find-food chicken --days 30 --by-day
  cronometer-cli diary find-food eggs --days 60 --group breakfast --trend week
  cronometer-cli diary find-food yogurt --days 30 --compare previous --json
  cronometer-cli diary find-food oats --days 90 --variants`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			q := ""
			if len(args) == 1 {
				q = strings.ToLower(strings.TrimSpace(args[0]))
			}
			if limit < 1 {
				return usageErr(fmt.Errorf("--limit must be >= 1"))
			}
			if noVerify && !rebuild {
				return usageErr(fmt.Errorf("--no-verify only applies with --rebuild-nutrients"))
			}
			r, err := df.resolveAccount()
			if err != nil {
				return err
			}
			if v2.active(cmd) {
				return runFindFoodV2(cmd, flags, &v2, q, limit, rebuild, r)
			}
			defaults := []string{"food_name", "count", "days", "first_day", "last_day", "energy_kcal_total", "protein_g_total"}
			if rebuild {
				days, err := dupesDays(r)
				if err != nil {
					return err
				}
				if dryRunOK(flags) {
					vsrc, _ := pickDailySource(sourceAuto, r, false)
					verify := " + " + dailySourceDryRun(vsrc, r) + " (verify)"
					if noVerify {
						verify = ""
					}
					return writeDryRun(cmd.OutOrStdout(), flags, fmt.Sprintf("getDayInfo x%d (%s..%s) + food lookup per distinct food%s; read-only (aggregate food frequency query=%q)", len(days), r.Start, r.End, verify, q))
				}
				all, err := rebuildServings(cmd, flags, days)
				if err != nil {
					return err
				}
				if !noVerify {
					// v0.4.11: <= 90 days verify against getTotalNutrients (0 exports).
					vsrc, _ := pickDailySource(sourceAuto, r, false)
					drows, _, derr := fetchDailyRows(cmd, flags, r, vsrc, true, false)
					if derr != nil {
						fmt.Fprintf(cmd.ErrOrStderr(), "warning: could not verify against day totals: %v\n", derr)
					} else {
						totals := map[string]*float64{}
						for _, row := range drows {
							d := strings.TrimSpace(fmt.Sprint(firstOf(row, "date", "Date", "day", "Day")))
							totals[d] = cellFloat(firstOf(row, "energy_kcal", "Energy (kcal)"))
						}
						names := make([]string, len(days))
						for i, d := range days {
							names[i] = d.String()
						}
						fmt.Fprintln(cmd.ErrOrStderr(), verifySummary(verifyRebuilt(all, totals, names)))
					}
				}
				return emitCrono(cmd, flags, aggregateFoodServings(all, q, limit, "rpc"), defaults)
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, fmt.Sprintf("GET /export generate=servings start=%s end=%s (aggregate food frequency query=%q)", r.Start, r.End, q))
			}
			rows, header, err := fetchExportRowsHeader(cmd, flags, "servings", r, false)
			if err != nil {
				return err
			}
			has, known := servingsHasNutrients(header)
			if known && !has {
				fmt.Fprintln(cmd.ErrOrStderr(), servingsNutrientWarning)
			}
			return emitCrono(cmd, flags, aggregateFoodServings(exportFoodServings(rows, has), q, limit, "export"), defaults)
		},
	}
	addDateFlags(cmd, &df)
	cmd.Flags().IntVar(&limit, "limit", 25, "Max foods to return in the ranking and in --variants (highest count first); --by-day entries and --trend periods are not limited")
	cmd.Flags().BoolVar(&rebuild, "rebuild-nutrients", false, "Rebuild per-food kcal/protein from getDayInfo + food lookup instead of the servings export (max 93 days)")
	cmd.Flags().BoolVar(&noVerify, "no-verify", false, "With --rebuild-nutrients, skip the check against day totals (getTotalNutrients for <= 90 days, else one daily-summary export)")
	v2.addFlags(cmd)
	return annotateRead(cmd)
}

// rebuildServings reads every day's servings (getDayInfo) and each distinct
// food once (REST food lookup) and returns the servings with kcal/protein computed
// from grams. Foods the lookup cannot read keep nil nutrients.
func rebuildServings(cmd *cobra.Command, flags *rootFlags, days []cronometer.Date) ([]foodServing, error) {
	s, ctx, done, err := writeSetup(cmd, flags)
	if err != nil {
		return nil, err
	}
	defer done()
	foods := map[int64]rpcFoodInfo{}
	var out []foodServing
	for _, d := range days {
		objs, err := dayEntriesOrEmpty(ctx, s, d, flags)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			if cronometer.KindOf(o) != "serving" {
				continue
			}
			id, grams := o.Int(8), o.Float(7)
			fi, ok := foods[id]
			if !ok {
				fi = rpcFoodInfo{Name: fmt.Sprintf("food %d", id)}
				if f, ferr := s.c.Food(ctx, id); ferr == nil {
					fi = foodInfoFromFood(id, f)
				}
				foods[id] = fi
			}
			out = append(out, rpcServing(d.String(), id, grams, fi))
		}
	}
	return out, nil
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case int:
		return float64(x)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	default:
		f, _ := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(v)), 64)
		return f
	}
}

func round1(f float64) float64 {
	return math.Round(f*10) / 10
}

func firstOf(row map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := row[k]; ok && v != nil {
			return v
		}
	}
	return ""
}

func newCronoNutritionCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "nutrition",
		Short: "Daily nutrient totals (energy, macros, every micronutrient) and range rollups",
		RunE:  parentNoSubcommandRunE(flags),
	}
	cmd.AddCommand(newNutritionDailyCmd(flags))
	cmd.AddCommand(newCronoNutritionTotalsCmd(flags), newCronoVsTargetsCmd(flags), newCronoNutritionRemainingCmd(flags))
	return cmd
}

func newCronoVsTargetsCmd(flags *rootFlags) *cobra.Command {
	var df dateFlags
	var source string
	cmd := &cobra.Command{
		Use:   "vs-targets",
		Short: "Each day's calories/protein/net carbs/fat against that day's macro target, with remaining and percent",
		Long: `Joins each day's totals (getTotalNutrients, 0 exports; --source export for
the daily-summary export) with the effective macro target for each day.
Prefers GWT getDailyMacroTargetTemplate; when that returns null (common for
fixed/default targets), falls back to getDaysTargetTemplate. Max 31 days.`,
		Example: `  cronometer-cli nutrition vs-targets
  cronometer-cli nutrition vs-targets --days 7 --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := df.resolveAccount()
			if err != nil {
				return err
			}
			s0, _ := time.Parse("2006-01-02", r.Start)
			e0, _ := time.Parse("2006-01-02", r.End)
			if n := int(e0.Sub(s0).Hours()/24) + 1; n > 31 {
				return usageErr(fmt.Errorf("vs-targets covers at most 31 days (got %d); use nutrition daily for longer ranges", n))
			}
			src, err := pickDailySource(source, r, false)
			if err != nil {
				return err
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, dailySourceDryRun(src, r)+" and getDailyMacroTargetTemplate/getDaysTargetTemplate per day "+r.Start+".."+r.End)
			}
			rows, _, err := fetchDailyRows(cmd, flags, r, src, source == "" || source == sourceAuto, false)
			if err != nil {
				return err
			}
			s, err := openWriteSession(flags)
			if err != nil {
				return err
			}
			defer s.save()
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			byDate := map[string]map[string]any{}
			for _, row := range rows {
				byDate[fmt.Sprint(firstOf(row, "date", "day"))] = row
			}
			var out []map[string]any
			var ratio map[string]any
			ratioLoaded := false
			for d := s0; !d.After(e0); d = d.AddDate(0, 0, 1) {
				key := d.Format("2006-01-02")
				resp, err := s.c.Call(ctx, "getDailyMacroTargetTemplate", dayVars("", d))
				if err != nil {
					return mapCronoErr(err)
				}
				tp, perr := cronometer.ParseDailyMacroTargets(resp)
				var tgt cronometer.MacroTargets
				row := byDate[key]
				item := map[string]any{"date": key, "logged": row != nil}
				switch {
				case perr != nil:
					item["target_parse_error"] = perr.Error()
				case tp == nil:
					// Accounts on fixed/default targets often get null here; getDaysTargetTemplate
					// still returns the effective Default Macronutrient Targets.
					day, derr := s.c.DayTargets(ctx, cronometer.Date{Y: d.Year(), M: int(d.Month()), D: d.Day()})
					if derr == nil {
						if fallback := macroTargetsFromDayObj(day); fallback != nil {
							tgt = *fallback
							item["target_template"] = tgt.TemplateName
							item["target_source"] = "getDaysTargetTemplate"
							break
						}
					}
					item["target_template"] = nil
					item["target_note"] = "no macro target template assigned; showing the account macro split instead"
					if !ratioLoaded {
						ratio, _ = macroRatio(ctx, s)
						ratioLoaded = true
					}
				default:
					tgt = *tp
					item["target_template"] = tgt.TemplateName
					item["target_source"] = "getDailyMacroTargetTemplate"
				}
				if item["target_template"] == nil && perr == nil && ratio != nil && row != nil {
					addMacroShares(item, row, ratio)
				}
				fillMacroRemaining(item, row, tgt)
				out = append(out, item)
			}
			return emitCrono(cmd, flags, out, []string{"date", "calories", "calories_target", "calories_remaining", "protein_g", "protein_g_target", "protein_g_remaining", "net_carbs_g", "net_carbs_g_target", "net_carbs_g_remaining", "fat_g", "fat_g_target", "fat_g_remaining"})
		},
	}
	addDateFlags(cmd, &df)
	addSourceFlag(cmd, &source)
	return annotateRead(cmd)
}

func newCronoNutritionRemainingCmd(flags *rootFlags) *cobra.Command {
	var date, source string
	cmd := &cobra.Command{
		Use:   "remaining",
		Short: "Macros left today (or --date) vs getDaysTargetTemplate",
		Long: `Shows protein / net carbs / fat (and calories when the template stores them)
consumed vs the effective day target from getDaysTargetTemplate — the same
source as 'targets day'. Prefer this over vs-targets when you want a single
day's remaining macros; vs-targets covers ranges and also falls back to
getDaysTargetTemplate when no scheduled template is assigned.

Relative --date values (today/yesterday) honor CRONOMETER_ACCOUNT_TZ.`,
		Example: `  cronometer-cli nutrition remaining
  cronometer-cli nutrition remaining --date yesterday --json
  CRONOMETER_ACCOUNT_TZ=America/New_York cronometer-cli nutrition remaining`,
		Annotations: map[string]string{"pp:data-source": "live"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if date == "" {
				date = "today"
			}
			d, err := parseDate(date)
			if err != nil {
				return err
			}
			r := dateRange{Start: d.String(), End: d.String()}
			src, err := pickDailySource(source, r, false)
			if err != nil {
				return err
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, dailySourceDryRun(src, r)+" + getDaysTargetTemplate "+d.String())
			}
			rows, _, err := fetchDailyRows(cmd, flags, r, src, source == "" || source == sourceAuto, false)
			if err != nil {
				return err
			}
			s, err := openWriteSession(flags)
			if err != nil {
				return err
			}
			defer s.save()
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			day, err := s.c.DayTargets(ctx, d)
			if err != nil {
				return mapCronoErr(err)
			}
			tgtPtr := macroTargetsFromDayObj(day)
			var tgt cronometer.MacroTargets
			if tgtPtr != nil {
				tgt = *tgtPtr
			}
			var row map[string]any
			if len(rows) > 0 {
				row = rows[0]
			}
			out := map[string]any{
				"date":            d.String(),
				"logged":          row != nil,
				"target_source":   "getDaysTargetTemplate",
				"target_template": tgt.TemplateName,
				"account_tz":      accountTZName(),
			}
			fillMacroRemaining(out, row, tgt)
			if fixed, err := s.c.Settings(ctx, cronometer.FixedTargetKeys...); err == nil && len(fixed) > 0 {
				out["target_preferences"] = map[string]string{
					"protein":     fixed["targets.fixed.protein"],
					"protein_max": fixed["targets.fixed.protein.max"],
					"net_carbs":   fixed["targets.fixed.net.carbs"],
					"fat":         fixed["targets.fixed.fats"],
					"fat_max":     fixed["targets.fixed.fats.max"],
				}
			}
			return emitCrono(cmd, flags, out, []string{
				"date", "protein_g", "protein_g_target", "protein_g_remaining",
				"net_carbs_g", "net_carbs_g_target", "net_carbs_g_remaining",
				"fat_g", "fat_g_target", "fat_g_remaining",
				"calories", "calories_target",
			})
		},
	}
	cmd.Flags().StringVar(&date, "date", "", "Day YYYY-MM-DD|today|yesterday (default today)")
	addSourceFlag(cmd, &source)
	return annotateRead(cmd)
}

// fillMacroRemaining writes consumed / target / remaining / pct for the four macros.
// When food is logged but a column is missing, actual stays nil. When nothing is
// logged and a target exists, remaining equals the target (actual treated as 0).
func fillMacroRemaining(item map[string]any, row map[string]any, tgt cronometer.MacroTargets) {
	for _, m := range []struct {
		name, col string
		target    *float64
	}{
		{"calories", "energy_kcal", tgt.Calories},
		{"protein_g", "protein_g", tgt.ProteinG},
		{"net_carbs_g", "net_carbs_g", tgt.NetCarbsG},
		{"fat_g", "fat_g", tgt.FatG},
	} {
		var actual *float64
		if row != nil {
			if f, ok := row[m.col].(float64); ok {
				actual = &f
			}
		}
		item[m.name] = actual
		item[m.name+"_target"] = m.target
		if m.target == nil {
			continue
		}
		actualVal := 0.0
		if actual != nil {
			actualVal = *actual
		} else if row != nil {
			// Row exists but this nutrient column is absent — leave remaining unset.
			continue
		}
		item[m.name+"_remaining"] = round2(*m.target - actualVal)
		if *m.target != 0 {
			item[m.name+"_pct"] = round2(actualVal / *m.target * 100)
		}
	}
}

// macroTargetsFromDayObj maps a getDaysTargetTemplate Obj into MacroTargets.
func macroTargetsFromDayObj(t cronometer.Obj) *cronometer.MacroTargets {
	v := cronometer.MacroTemplateView(t)
	if v == nil {
		return nil
	}
	asPtr := func(key string) *float64 {
		switch x := v[key].(type) {
		case float64:
			return &x
		case int:
			f := float64(x)
			return &f
		case int64:
			f := float64(x)
			return &f
		default:
			return nil
		}
	}
	mt := &cronometer.MacroTargets{
		Calories:  asPtr("calories_kcal"),
		ProteinG:  asPtr("protein_g"),
		NetCarbsG: asPtr("carbs_g"),
		FatG:      asPtr("fat_g"),
	}
	if name, ok := v["name"].(string); ok {
		mt.TemplateName = name
	} else if v["name"] != nil {
		mt.TemplateName = fmt.Sprint(v["name"])
	}
	switch id := v["template_id"].(type) {
	case int64:
		mt.TemplateID = id
	case int:
		mt.TemplateID = int64(id)
	case float64:
		mt.TemplateID = int64(id)
	}
	if mt.ProteinG == nil && mt.NetCarbsG == nil && mt.FatG == nil && mt.Calories == nil && mt.TemplateName == "" {
		return nil
	}
	return mt
}

func newCronoNutritionTotalsCmd(flags *rootFlags) *cobra.Command {
	var df dateFlags
	var source string
	cmd := &cobra.Command{
		Use:   "totals",
		Short: "Sum and per-day average of every nutrient over a date range",
		Long: `Sums each nutrient over the logged days in the range and averages it per
logged day (days = days with food logged). Ranges of 90 days or less use
getTotalNutrients (0 exports); longer ranges or --source export use the
daily-summary export.`,
		Example: `  cronometer-cli nutrition totals --days 7
  cronometer-cli nutrition totals --start 2026-09-01 --end 2026-09-30 --json --select nutrient,avg_per_day`,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := df.resolveAccount()
			if err != nil {
				return err
			}
			src, err := pickDailySource(source, r, false)
			if err != nil {
				return err
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, dailySourceDryRun(src, r)+" and aggregate")
			}
			rows, _, err := fetchDailyRows(cmd, flags, r, src, source == "" || source == sourceAuto, false)
			if err != nil {
				return err
			}
			return emitCrono(cmd, flags, nutrientTotals(rows), nil)
		},
	}
	addDateFlags(cmd, &df)
	addSourceFlag(cmd, &source)
	return annotateRead(cmd)
}

// nutrientTotals aggregates numeric columns of daily-summary rows.
func nutrientTotals(rows []map[string]any) []map[string]any {
	sums := map[string]float64{}
	counts := map[string]int{}
	for _, row := range rows {
		for k, v := range row {
			if f, ok := v.(float64); ok {
				sums[k] += f
				counts[k]++
			}
		}
	}
	keys := make([]string, 0, len(sums))
	for k := range sums {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]any{
			"nutrient":    k,
			"total":       round2(sums[k]),
			"avg_per_day": round2(sums[k] / float64(len(rows))),
			"days_logged": counts[k],
			"days":        len(rows),
		})
	}
	return out
}

func round2(f float64) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(f, 'f', 2, 64), 64)
	return v
}

func newCronoExercisesCmd(flags *rootFlags) *cobra.Command {
	return newExportListCmd(flags, &cobra.Command{Use: "exercises", Short: "Logged exercises (minutes, calories burned)", Example: `  cronometer-cli exercises --days 14`}, "exercises", exerciseDefaults, nil)
}

func newCronoNotesCmd(flags *rootFlags) *cobra.Command {
	return newExportListCmd(flags, &cobra.Command{Use: "notes", Short: "Diary notes", Example: `  cronometer-cli notes --days 30`}, "notes", notesDefaults, nil)
}

func newCronoBiometricsCmd(flags *rootFlags) *cobra.Command {
	var metric string
	cmd := &cobra.Command{
		Use:   "biometrics",
		Short: "Biometrics (weight, body fat, blood pressure, glucose, ...) from export or the recent-entries RPC",
		RunE:  parentNoSubcommandRunE(flags),
	}
	list := newExportListCmd(flags, &cobra.Command{Use: "list", Short: "Biometric entries for a date range (from the biometrics export)", Example: `  cronometer-cli biometrics list --days 90 --metric Weight`}, "biometrics", biometricDefaults,
		func(*cobra.Command) func(map[string]any) bool {
			m := strings.ToLower(metric)
			return func(row map[string]any) bool {
				return m == "" || strings.Contains(strings.ToLower(fmt.Sprint(firstOf(row, "metric", "Metric"))), m)
			}
		})
	list.Flags().StringVar(&metric, "metric", "", "Only metrics whose name contains this text (e.g. Weight)")
	var noNames bool
	recent := newGWTReadCmd(flags, "recent", "Most recent entry per manually logged biometric (GWT getRecentBiometrics)", "getRecentBiometrics",
		`  cronometer-cli biometrics recent
  cronometer-cli biometrics recent --no-names`, func(s *cronoSession, r *cronometer.Response) any {
			list, err := cronometer.ParseRecentBiometrics(r)
			if err != nil {
				return map[string]any{"parse_error": err.Error(), "hint": "re-run with --raw and report the output"}
			}
			if !noNames {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				ms, err := s.c.Metrics(ctx)
				cancel()
				if err == nil {
					for i := range list {
						for _, m := range ms {
							if m.ID != list[i].MetricID {
								continue
							}
							list[i].Metric = m.Name
							for _, u := range m.Units {
								if u.ID == list[i].UnitID {
									list[i].Unit = u.Name
								}
							}
						}
					}
				} else {
					nameBiometrics(s, list)
				}
			}
			for i := range list {
				if list[i].Metric == "" {
					list[i].Metric = cronometer.KnownMetricNames[list[i].MetricID]
				}
			}
			return nonNil(list)
		}, nil)
	recent.Flags().BoolVar(&noNames, "no-names", false, "Skip the per-date biometrics export used to attach metric names and units")
	cmd.AddCommand(list, recent)
	return cmd
}

func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

func jsonIndent(v any) ([]byte, error) {
	b, err := jsonMarshalIndent(v)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// nameBiometrics attaches metric name and unit to recent biometrics by
// matching date and value against the biometrics export for that date (one
// export per distinct date, capped at 10).
func nameBiometrics(s *cronoSession, list []cronometer.Biometric) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	byDate := map[string][]map[string]any{}
	for i := range list {
		d := list[i].Date
		if d == "" {
			continue
		}
		rows, seen := byDate[d]
		if !seen {
			if len(byDate) >= 10 {
				continue
			}
			text, err := s.c.Export(ctx, "biometrics", d, d)
			if err != nil {
				return
			}
			rows, _, _ = cronometer.ParseExportCSV(text, false)
			byDate[d] = rows
		}
		var match map[string]any
		n := 0
		for _, row := range rows {
			if f, ok := row["amount"].(float64); ok && math.Abs(f-list[i].Value) < 0.005 {
				if match == nil || fmt.Sprint(match["metric"]) != fmt.Sprint(row["metric"]) {
					n++
				}
				match = row
			}
		}
		if n == 1 {
			list[i].Metric = fmt.Sprint(match["metric"])
			if u, ok := match["unit"].(string); ok {
				list[i].Unit = u
			}
		}
	}
}

// addMacroShares adds each macro's share of P+C+F calories (4/4/9 kcal/g on
// total carbs) next to the account's macro split.
func addMacroShares(item, row map[string]any, ratio map[string]any) {
	p, ok1 := row["protein_g"].(float64)
	c, ok2 := row["carbs_g"].(float64)
	f, ok3 := row["fat_g"].(float64)
	if !ok1 || !ok2 || !ok3 {
		return
	}
	total := p*4 + c*4 + f*9
	if total <= 0 {
		return
	}
	item["protein_kcal_pct"] = round2(p * 4 / total * 100)
	item["carbs_kcal_pct"] = round2(c * 4 / total * 100)
	item["fat_kcal_pct"] = round2(f * 9 / total * 100)
	for _, k := range []string{"protein", "carbs", "fat"} {
		if v, ok := ratio[k]; ok {
			item[k+"_ratio_target_pct"] = v
		}
	}
}
