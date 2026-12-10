package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rsub122/cronometer-cli/internal/cronometer"

	"github.com/spf13/cobra"
)

func jsonMarshalIndent(v any) ([]byte, error) { return json.MarshalIndent(v, "", "  ") }

type rawGWT struct {
	Strings []string           `json:"strings"`
	Tokens  []cronometer.Token `json:"tokens"`
}

// newGWTReadCmd builds a read command over one GWT-RPC method. extra, when
// set, derives extra template variables from flags.
func newGWTReadCmd(flags *rootFlags, use, short, method, example string,
	parse func(*cronoSession, *cronometer.Response) any,
	extra func() (string, map[string]string, error)) *cobra.Command {
	var raw bool
	cmd := &cobra.Command{
		Use:     use,
		Short:   short,
		Example: example,
		RunE: func(cmd *cobra.Command, args []string) error {
			var vars map[string]string
			rpc := method
			if extra != nil {
				m, v, err := extra()
				if err != nil {
					return err
				}
				if m != "" {
					rpc = m
				}
				vars = v
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "POST /cronometer/app "+rpc)
			}
			s, err := openCronoSession(flags)
			if err != nil {
				return err
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			defer s.save() // parse may make further calls (settings, exports)
			resp, err := s.c.Call(ctx, rpc, vars)
			if err != nil {
				return mapCronoErr(err)
			}
			if raw {
				return emitCrono(cmd, flags, rawGWT{Strings: resp.Strings, Tokens: resp.Tokens}, nil)
			}
			return emitCrono(cmd, flags, parse(s, resp), nil)
		},
	}
	cmd.Flags().BoolVar(&raw, "raw", false, "Print the decoded GWT string table and tokens instead of parsed fields (debugging)")
	return annotateRead(cmd)
}

func dayVars(prefix string, t time.Time) map[string]string {
	return map[string]string{
		prefix + "day":   strconv.Itoa(t.Day()),
		prefix + "month": strconv.Itoa(int(t.Month())),
		prefix + "year":  strconv.Itoa(t.Year()),
	}
}

func newCronoTargetsCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "targets",
		Short: "Macro targets: the effective target for a day, the weekly schedule, saved templates",
		RunE:  parentNoSubcommandRunE(flags),
	}
	var date string
	show := newGWTReadCmd(flags, "show", "Effective macro targets (calories, protein, net carbs, fat) for a day", "getDailyMacroTargetTemplate",
		`  cronometer-cli targets show
  cronometer-cli targets show --date 2026-10-01 --json`,
		func(s *cronoSession, r *cronometer.Response) any {
			now, nerr := accountNow()
			if nerr != nil {
				now = time.Now()
			}
			d, _ := parseDay(date, now)
			t, err := cronometer.ParseDailyMacroTargets(r)
			if err != nil {
				return map[string]any{"parse_error": err.Error(), "hint": "re-run with --raw and report the output"}
			}
			if t != nil {
				return t
			}
			out := map[string]any{
				"date":     d.Format("2006-01-02"),
				"template": nil,
				"note":     noTemplateNote,
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if ratio, err := macroRatio(ctx, s); err == nil && ratio != nil {
				out["macro_ratio_pct"] = ratio
			}
			return out
		},
		func() (string, map[string]string, error) {
			now, err := accountNow()
			if err != nil {
				return "", nil, err
			}
			d, err := parseDay(date, now)
			if err != nil {
				return "", nil, err
			}
			return "", dayVars("", d), nil
		})
	show.Flags().StringVar(&date, "date", "", "Day YYYY-MM-DD (default today)")
	cmd.AddCommand(show,
		newGWTReadCmd(flags, "schedule", "Weekly macro schedule: which template applies each weekday", "getAllMacroSchedules",
			`  cronometer-cli targets schedule`,
			func(_ *cronoSession, r *cronometer.Response) any {
				v, err := cronometer.ParseMacroSchedules(r)
				if err != nil {
					return map[string]any{"parse_error": err.Error()}
				}
				return nonNil(v)
			}, nil),
		newGWTReadCmd(flags, "templates", "Saved macro target templates", "getMacroTargetTemplates",
			`  cronometer-cli targets templates --json`,
			func(_ *cronoSession, r *cronometer.Response) any {
				v, err := cronometer.ParseMacroTemplates(r)
				if err != nil {
					return map[string]any{"parse_error": err.Error()}
				}
				return nonNil(v)
			}, nil),
	)
	return cmd
}

func newCronoFastsCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "fasts",
		Short: "Fasting history and statistics",
		RunE:  parentNoSubcommandRunE(flags),
	}
	var start, end string
	list := newRPCReadCmd(flags, "list", "Fasts with decoded start/end times, names, and status (all history, or --start/--end)",
		`  cronometer-cli fasts list
  cronometer-cli fasts list --start 2026-09-01 --end 2026-09-30 --json`,
		func(s *cronoSession) (*cronometer.RPC, error) {
			if start == "" && end == "" {
				return s.c.ReadRPC("getUserFasts", nil)
			}
			now, err := accountNow()
			if err != nil {
				return nil, err
			}
			rng, err := resolveRange("", start, end, 0, now)
			if err != nil {
				return nil, err
			}
			return s.c.ReadRPC("getUserFastsForRange", map[string]string{"start": rng.Start, "end": rng.End})
		},
		func(_ *cronoSession, r *cronometer.Response) any {
			loc, err := accountLocation()
			if err != nil {
				loc = time.Local
			}
			v, err := cronometer.ParseFasts(r, loc, time.Now())
			if err != nil {
				return map[string]any{"parse_error": err.Error(), "hint": "re-run with --raw and report the output"}
			}
			return v
		})
	list.Long = "Lists fasts with decoded times. Without --start/--end it reads getUserFasts (all fasts,\n" +
		"including open-ended ones). With a range it reads getUserFastsForRange, which Cronometer\n" +
		"limits to fasts that have an end, so an open-ended fast only appears in the full list."
	list.Flags().StringVar(&start, "start", "", "Range start YYYY-MM-DD")
	list.Flags().StringVar(&end, "end", "", "Range end YYYY-MM-DD")
	stats := newRPCReadCmd(flags, "stats", "Fasting statistics (Cronometer's completed-fast stats plus active/upcoming counts)",
		`  cronometer-cli fasts stats
  cronometer-cli fasts stats --json`,
		func(s *cronoSession) (*cronometer.RPC, error) { return s.c.ReadRPC("getFastingStats", nil) },
		func(s *cronoSession, r *cronometer.Response) any {
			st, err := cronometer.ParseFastingStats(r)
			if err != nil {
				return map[string]any{"parse_error": err.Error(), "hint": "re-run with --raw and report the output"}
			}
			return fastingStatsView(s, st)
		})
	cmd.AddCommand(list, stats)
	return cmd
}

// newRPCReadCmd is newGWTReadCmd for calls built with the generic RPC writer
// (type CRCs resolved from the session's live policy).
func newRPCReadCmd(flags *rootFlags, use, short, example string,
	build func(*cronoSession) (*cronometer.RPC, error),
	parse func(*cronoSession, *cronometer.Response) any) *cobra.Command {
	var raw bool
	cmd := &cobra.Command{
		Use:     use,
		Short:   short,
		Example: example,
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "POST /cronometer/app "+use)
			}
			s, err := openWriteSession(flags) // honors the test fake's base URL
			if err != nil {
				return err
			}
			rpc, err := build(s)
			if err != nil {
				return usageErr(err)
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			defer s.save() // parse may make further calls
			resp, err := s.c.CallRPC(ctx, rpc)
			if err != nil {
				return mapCronoErr(err)
			}
			if raw {
				return emitCrono(cmd, flags, rawGWT{Strings: resp.Strings, Tokens: resp.Tokens}, nil)
			}
			return emitCrono(cmd, flags, parse(s, resp), nil)
		},
	}
	cmd.Flags().BoolVar(&raw, "raw", false, "Print the decoded GWT string table and tokens instead of parsed fields (debugging)")
	return annotateRead(cmd)
}

// fastingStatsView adds list-derived counts to Cronometer's server-side stats,
// which only cover completed fasts: a fast scheduled in the future (or still
// running) is listed by `fasts list` but not counted until it ends.
func fastingStatsView(s *cronoSession, st cronometer.FastingStats) map[string]any {
	out := map[string]any{
		"completed_count":      st.CompletedCount,
		"longest_fast_hours":   st.LongestFastHours,
		"total_hours":          st.TotalHours,
		"seven_fast_avg_hours": st.SevenFastAvgHours,
		"source":               "getFastingStats (server-side; completed fasts only)",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rpc, err := s.c.ReadRPC("getUserFasts", nil)
	if err != nil {
		return out
	}
	v, _, err := s.c.CallValue(ctx, rpc)
	if err != nil {
		out["list_error"] = err.Error()
		return out
	}
	loc, lerr := accountLocation()
	if lerr != nil {
		loc = time.Local
	}
	counts := map[string]int{"active": 0, "upcoming": 0, "completed": 0}
	for _, f := range cronometer.DecodeFasts(cronometer.ObjList(v), loc, time.Now()) {
		counts[f.Status]++
	}
	out["listed"] = counts
	if counts["completed"] != int(st.CompletedCount) || counts["upcoming"] > 0 || counts["active"] > 0 {
		out["note"] = "Cronometer's stats count completed fasts only; active and upcoming fasts appear under listed until they end."
	}
	return out
}

func newCronoRepeatItemsCmd(flags *rootFlags) *cobra.Command {
	return newGWTReadCmd(flags, "repeat-items", "Recurring foods that auto-log on chosen weekdays", "getRepeatedItems",
		`  cronometer-cli repeat-items`,
		func(_ *cronoSession, r *cronometer.Response) any { return nonNil(cronometer.ParseRepeatedItems(r)) }, nil)
}

func newCronoFoodsCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "foods",
		Short: "Search Cronometer's food database (incl. your custom foods/recipes when they match), inspect a food, or list the foods you log (foods recent)",
		RunE:  parentNoSubcommandRunE(flags),
	}
	var max int
	var sources, tab, typ, onlyType string
	search := &cobra.Command{
		Use:   "search <query>",
		Short: "Search foods via the web app's REST food search",
		Example: `  cronometer-cli foods search "greek yogurt"
  cronometer-cli foods search oats --max 10 --json`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			if max < 1 || max > 250 {
				return usageErr(fmt.Errorf("--max must be between 1 and 250"))
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "GET /api/v3/user/{id}/food-search/string query="+args[0])
			}
			s, err := openCronoSession(flags)
			if err != nil {
				return err
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			hits, err := s.c.SearchFoods(ctx, args[0], max, sources, tab, typ)
			s.save()
			if err != nil {
				return mapCronoErr(err)
			}
			if onlyType != "" {
				out := hits[:0]
				for _, h := range hits {
					if equalFoldTrim(h.Type, onlyType) || equalFoldTrim(h.Source, onlyType) {
						out = append(out, h)
					}
				}
				hits = out
			}
			return emitCrono(cmd, flags, nonNil(hits), nil)
		},
	}
	search.Flags().IntVar(&max, "max", 50, "Maximum results (web app uses 50 for typeahead, 250 for full search)")
	search.Flags().StringVar(&sources, "sources", "All", "Upstream 'sources' parameter (only 'All' has been observed)")
	search.Flags().StringVar(&tab, "tab", "ALL", "Upstream 'selectedTab' parameter (only 'ALL' has been observed)")
	search.Flags().StringVar(&typ, "type", "All", "Upstream 'type' parameter (only 'All' has been observed)")
	search.Flags().StringVar(&onlyType, "only", "", "Client-side filter on the result's type or source (e.g. RECIPE, CRDB, NCCDB, USDA)")
	annotateRead(search)

	get := newFoodsGetCmd(flags)
	cmd.AddCommand(search, get, newFoodsRecentCmd(flags))
	return cmd
}

func equalFoldTrim(a, b string) bool { return stringsEqualFold(a, b) }

// newFoodsGetCmd reads one food from the REST food route. Cronometer removed
// the getFood GWT-RPC this command used before v0.6.2.
func newFoodsGetCmd(flags *rootFlags) *cobra.Command {
	var raw bool
	cmd := &cobra.Command{
		Use:   "get <food-source-id>",
		Short: "Food detail: names, serving measures (ids, grams) and per-100 g macros (REST /api/v3/food/{id})",
		Long: `Reads one food the way the web app does since Cronometer removed the
getFood GWT-RPC (around 2026-12-05): GET /api/v3/food/{id} with the saved web
session. measures lists each serving measure (weight_grams is the weight of
"amount" units); nutrients_per_100g has the main macros from the food's
per-100 g nutrient list (null when the answer had none). --raw prints the
upstream JSON unchanged.`,
		Example: `  cronometer-cli foods get 24272784
  cronometer-cli foods get 24272784 --json`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil || id <= 0 {
				return usageErr(fmt.Errorf("food-source-id must be a positive number (see foods search)"))
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, fmt.Sprintf("GET "+cronometer.FoodRoute, id))
			}
			s, err := openWriteSession(flags) // a read; same session setup as diary commands
			if err != nil {
				return err
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			f, body, err := s.c.FoodJSON(ctx, id)
			s.save()
			if err != nil {
				return foodErr(id, err)
			}
			if raw {
				var v any
				if err := json.Unmarshal(body, &v); err != nil {
					return apiErr(err)
				}
				return emitCrono(cmd, flags, v, nil)
			}
			return emitCrono(cmd, flags, foodDetailView(f), nil)
		},
	}
	cmd.Flags().BoolVar(&raw, "raw", false, "Print the upstream JSON answer instead of parsed fields (debugging)")
	return annotateRead(cmd)
}

// foodDetailView is the foods get output. measures keeps the pre-v0.6.2
// shape (measure_id, amount, description, weight_grams rounded to 2
// decimals as before).
func foodDetailView(f *cronometer.Food) map[string]any {
	ms := make([]cronometer.FoodMeasure, 0, len(f.Measures))
	for _, m := range f.Measures {
		ms = append(ms, cronometer.FoodMeasure{MeasureID: m.ID, Amount: m.Amount, Description: m.Name, WeightGrams: round2(m.Grams)})
	}
	var per100 map[string]any
	if f.HasNutrients {
		get := func(id int64) float64 { v, _ := f.NutrientPer100g(id); return v }
		per100 = map[string]any{
			"energy_kcal": get(cronometer.NutEnergy),
			"protein_g":   get(cronometer.NutProtein),
			"carbs_g":     get(cronometer.NutCarbs),
			"fiber_g":     get(cronometer.NutFiber),
			"net_carbs_g": round2(get(cronometer.NutCarbs) - get(cronometer.NutFiber)),
			"fat_g":       get(cronometer.NutFat),
			"sugar_g":     get(cronometer.NutSugar),
			"sodium_mg":   get(cronometer.NutSodium),
		}
	}
	return map[string]any{
		"food_source_id":     f.ID,
		"name":               f.Name,
		"source":             f.Source,
		"default_measure_id": f.DefaultMeasureID,
		"measures":           ms,
		"nutrients_per_100g": per100,
		"nutrient_count":     len(f.Per100g),
		"strings":            nonNil(f.Names),
		"route":              "GET /api/v3/food/{id}",
	}
}

func newCronoDiaryGroupsCmd(flags *rootFlags) *cobra.Command {
	var live, raw bool
	cmd := &cobra.Command{
		Use:   "diary-groups",
		Short: "Your diary group slots (Breakfast, Lunch, ...; custom names on Gold)",
		Long: `Lists the account's diary groups with the wire_index writes send.
Accounts with no DGnn settings use Cronometer's default layout
(Uncategorized=0, Breakfast=1, Lunch=2, Dinner=3, Snacks=4). Accounts that
carry DGnn settings use them as stored (DGnn -> wire index nn-1; on some
accounts DG01 is Breakfast, so Breakfast is 0). device_data marks the group
the "device data goes to" setting (DIDEVIMP) points at; it is omitted on
every other group, and on default-layout accounts (no DIDEVIMP) it appears
nowhere, so --select device_data then warns "matched no fields". Writes resolve --meal
against this list (name, ignoring case and spaces; number; or auto) and
refuse disabled groups.`,
		Example: `  cronometer-cli diary-groups
  cronometer-cli diary-groups --live`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "read diary groups")
			}
			s, err := openWriteSession(flags) // honours the test fake's base URL
			if err != nil {
				return err
			}
			groups := s.c.Session.DiaryGroups
			if raw {
				ctx, cancel := boundCtx(cmd.Context(), flags)
				defer cancel()
				_, resp, err := s.c.DiaryGroupsLiveRaw(ctx)
				s.save()
				if err != nil {
					return mapCronoErr(err)
				}
				return emitCrono(cmd, flags, rawGWT{Strings: resp.Strings, Tokens: resp.Tokens}, nil)
			}
			if live || (len(groups) == 0 && s.c.Session.DiaryGroupsReadAt.IsZero()) {
				ctx, cancel := boundCtx(cmd.Context(), flags)
				defer cancel()
				groups, err = s.c.DiaryGroupsLive(ctx)
				s.save()
				if err != nil {
					return mapCronoErr(err)
				}
			}
			if u := s.c.Session.DiaryGroupsUnreadable; len(u) > 0 {
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: diary-group settings present but unreadable: %s; writes refuse to resolve --meal until this is fixed\n", strings.Join(u, ", "))
			}
			if len(groups) == 0 {
				groups = cronometer.DefaultDiaryGroups()
				if dg := s.c.Session.DeviceGroup; dg != nil {
					for i := range groups {
						groups[i].DeviceData = groups[i].WireIndex == *dg
					}
				}
			}
			return emitCrono(cmd, flags, nonNil(groups), nil)
		},
	}
	cmd.Flags().BoolVar(&live, "live", false, "Re-read from Cronometer instead of the copy saved at login")
	cmd.Flags().BoolVar(&raw, "raw", false, "Print the decoded authenticate response (string table and tokens) instead of parsed groups (debugging)")
	return annotateRead(cmd)
}

// --------------------------------------------------------------- gwt check

func newCronoGWTCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gwt",
		Short: "Inspect Cronometer's GWT-RPC build pins (no login needed)",
		RunE:  parentNoSubcommandRunE(flags),
	}
	var noLive, unauth bool
	check := &cobra.Command{
		Use:   "check",
		Short: "Discover the live web-app build and confirm every RPC this CLI uses is still in its serialization policy",
		Long: `Fetches the public GWT bootstrap (cronometer.nocache.js), the permutation's
cache.js, and the public serialization policy (<strong-name>.gwt.rpc), then
checks every type signature in this CLI's RPC payloads against it. It also
compares the live CRC of every type the CLI decodes by field index
(Serving, Food, Exercise, ...) with the CRC its field-layout table was
generated from: layout_drift lists changes, and the command exits 5 when any
are found (a changed CRC usually means a field was added or dropped). The
policy checks need no credentials; run it when commands start failing after a
Cronometer deploy.

The policy file does not list method names, so a removed method (getFood,
2026-12-05) passes the type checks. When a saved web session exists, the
command therefore also reads one public database food (Water) through the
food detail route the CLI uses (GET /api/v3/food/{id}) and reports it under
food_lookup; a failed lookup exits non-zero. --no-live skips it.

Three unauthenticated drift probes run as well (no cookies, no session):
  web_build    every CronometerService method this CLI sends must still be
               in the web app's compiled RPC proxy (cache.js plus deferred
               fragments); missing lists the ones that are not.
  rpc_probes   each read method is sent once with a placeholder nonce and
               user id 0: NotLoggedInException means the method exists,
               IncompatibleRemoteServiceException means it was removed or
               its signature changed.
  rest_probes  the REST/web routes the CLI uses must answer 401/403 (exists,
               needs a session) rather than 404 (gone); a control route must
               404 so the two can be told apart.
drift.status is ok, drift (exit 5) or indeterminate (network, rate limit or
5xx only; exit 5). --unauthenticated never reads the saved session (no
session_pinned, no food_lookup); the scheduled drift-check workflow uses it.`,
		Example: `  cronometer-cli gwt check
  cronometer-cli gwt check --json
  cronometer-cli gwt check --unauthenticated --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "GET cronometer.nocache.js, <perm>.cache.js, deferredjs/<perm>/<n>.cache.js, <policy>.gwt.rpc; unauthenticated POST /cronometer/app per read RPC (placeholder nonce); unauthenticated GET of the REST routes and a control route; GET /api/v3/food/27536487 with the saved session unless --no-live or --unauthenticated")
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			c := cronometer.New(flags.timeout, nil)
			if testBaseURL != "" {
				c.BaseURL = testBaseURL
			}
			info, err := c.DiscoverGWT(ctx)
			if err != nil {
				return apiErr(err)
			}
			checks := cronometer.CheckPolicy(info.Policy)
			allOK := len(info.Policy) > 0
			for _, pc := range checks {
				allOK = allOK && pc.OK
			}
			drift := cronometer.LayoutDrift(info.Policy)
			out := map[string]any{
				"layout_ok":        len(drift) == 0,
				"layout_drift":     nonNil(drift),
				"permutation":      info.Permutation,
				"policy_header":    info.PolicyHeader,
				"policy_types":     len(info.Policy),
				"all_rpcs_ok":      allOK,
				"rpcs":             checks,
				"session_pinned":   nil,
				"discovered_at":    info.DiscoveredAt,
				"note_method_name": "RPC method names are not listed in the policy file. web_build checks them against the compiled RPC proxy, rpc_probes sends each read method unauthenticated, and food_lookup reads one food with the saved session (getFood was removed upstream around 2026-12-05).",
				"removed_rpcs":     cronometer.RemovedRPCs,
			}
			build := c.CheckWebBuild(ctx, info.Permutation)
			rpcProbes := c.ProbeRPCs(ctx, info)
			routeProbes := c.ProbeRoutes(ctx)
			status := cronometer.DriftStatus(build, rpcProbes, routeProbes)
			out["web_build"] = build
			out["rpc_probes"] = rpcProbes
			out["rest_probes"] = routeProbes
			out["drift"] = driftSummary(status, build, rpcProbes, routeProbes)
			var lookupErr error
			if unauth {
				out["food_lookup"] = map[string]any{"route": "GET /api/v3/food/{id}", "food_id": gwtCheckFoodID, "ok": nil, "skipped": "--unauthenticated"}
			} else {
				out["food_lookup"], lookupErr = gwtCheckFoodLookup(ctx, flags, noLive)
				if path, err := cronoSessionPath(); err == nil {
					if sess, err := cronometer.LoadSession(path); err == nil {
						out["session_pinned"] = map[string]any{
							"permutation": sess.GWT.Permutation, "policy_header": sess.GWT.PolicyHeader,
							"matches_live": sess.GWT.Permutation == info.Permutation && sess.GWT.PolicyHeader == info.PolicyHeader,
						}
					}
				}
			}
			if err := emitCrono(cmd, flags, out, nil); err != nil {
				return err
			}
			if lookupErr != nil {
				return lookupErr
			}
			if status != "ok" {
				return apiErr(fmt.Errorf("drift check %s: %s", status, out["drift"].(map[string]any)["summary"]))
			}
			if !allOK {
				return apiErr(fmt.Errorf("one or more RPC type signatures are missing from the live policy"))
			}
			if len(drift) > 0 {
				return apiErr(fmt.Errorf("live type CRCs changed for %d decoded type(s); field layouts are likely stale (regenerate internal/cronometer/layouts_gen.go with tools/gen_layouts.py)", len(drift)))
			}
			return nil
		},
	}
	check.Flags().BoolVar(&noLive, "no-live", false, "Skip the live food lookup (food_lookup) that uses the saved web session")
	check.Flags().BoolVar(&unauth, "unauthenticated", false, "Never read the saved session: run only the public checks and unauthenticated drift probes (for CI)")
	cmd.AddCommand(annotateRead(check), newGWTReadAnyCmd(flags))
	return cmd
}

// driftSummary lists what the unauthenticated probes found, in one line.
func driftSummary(status string, build cronometer.WebBuildCheck, rpcs []cronometer.RPCProbe, routes []cronometer.RouteProbe) map[string]any {
	var parts []string
	if len(build.Missing) > 0 {
		parts = append(parts, "methods missing from the web build: "+strings.Join(build.Missing, ", "))
	}
	if build.Error != "" {
		parts = append(parts, "web build: "+build.Error)
	}
	for _, p := range rpcs {
		if p.Result != "present" {
			parts = append(parts, fmt.Sprintf("RPC %s: %s (%s)", p.Method, p.Result, p.Detail))
		}
	}
	for _, p := range routes {
		if !p.OK {
			parts = append(parts, fmt.Sprintf("%s %s: %s (HTTP %d, expected %s)", p.Name, p.Route, p.Result, p.Status, p.Expect))
		}
	}
	summary := "no drift"
	if len(parts) > 0 {
		summary = strings.Join(parts, "; ")
	}
	return map[string]any{"status": status, "summary": summary}
}

// gwtCheckFoodID is the food gwt check reads live: CRDB "Water", the food
// the web app's water tracker logs (public database food, no user data).
const gwtCheckFoodID = 27536487

// gwtCheckFoodLookup reads gwtCheckFoodID through Client.Food. It is skipped
// (nil error) with --no-live or when no web session is saved; a failed read
// is reported and returned as the command's error.
func gwtCheckFoodLookup(ctx context.Context, flags *rootFlags, noLive bool) (map[string]any, error) {
	out := map[string]any{"route": "GET /api/v3/food/{id}", "food_id": gwtCheckFoodID, "ok": nil}
	if noLive {
		out["skipped"] = "--no-live"
		return out, nil
	}
	s, err := openWriteSession(flags)
	if err != nil {
		out["skipped"] = "no saved web session (run auth login to enable this check)"
		return out, nil
	}
	f, err := s.c.Food(ctx, gwtCheckFoodID)
	s.save()
	if err != nil {
		out["ok"] = false
		out["error"] = err.Error()
		return out, mapCronoErr(fmt.Errorf("food lookup check: %w", err))
	}
	out["ok"] = len(f.Measures) > 0
	out["measures"] = len(f.Measures)
	out["nutrients_per_100g"] = f.HasNutrients
	if len(f.Measures) == 0 {
		out["error"] = "food detail decoded with no measures"
		return out, apiErr(fmt.Errorf("food lookup check: food %d decoded with no measures (food detail shape changed?)", gwtCheckFoodID))
	}
	return out, nil
}

const noTemplateNote = "No macro target template is assigned to this day (getDailyMacroTargetTemplate returned null). " +
	"Cronometer then uses the account's default energy target, which no known route exposes; macro_ratio_pct is the account's macro split setting."

// macroRatio reads the account's macro split (percent of calories) from the
// settings map in the authenticate response.
func macroRatio(ctx context.Context, s *cronoSession) (map[string]any, error) {
	set, err := s.c.Settings(ctx, cronometer.MacroRatioKeys...)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	for k, name := range map[string]string{"macroProtein": "protein", "macroCarbs": "carbs", "macroLipids": "fat"} {
		if v, ok := set[k]; ok {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				out[name] = f
			}
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	if v, ok := set["macro.keto.level"]; ok {
		out["keto_level"] = v
	}
	// macroIndex selects how targets are set (web app JS: 0 fixed amounts,
	// 5 keto, 6 macro ratios); the percentages only apply in ratio mode.
	if v, ok := set["macroIndex"]; ok {
		out["mode_index"] = v
		out["mode"] = map[string]string{"0": "fixed amounts (template grams)", "5": "keto", "6": "macro ratios (these percentages)"}[v]
	}
	return out, nil
}
