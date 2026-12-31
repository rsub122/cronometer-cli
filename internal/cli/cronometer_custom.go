package cli

// foods custom … and recipes … on the Cronometer mobile API session
// (auth mobile-login). Removal uses the web app's retireFood RPC on the
// 'auth login' session (the web app dropped deleteFood by 2026-12-31), and
// the ownership check reads the web findMyFoods list behind 'foods mine'.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/rsub122/cronometer-cli/internal/cronometer"

	"github.com/spf13/cobra"
)

// mobileTestBaseURL lets tests point the mobile client at a fake server.
var mobileTestBaseURL string

type mobileCtx struct {
	m    *cronometer.MobileClient
	s    *cronometer.MobileSession
	path string
}

func openMobile(flags *rootFlags) (*mobileCtx, error) {
	sp, _, err := mobilePaths()
	if err != nil {
		return nil, err
	}
	s, err := cronometer.LoadMobileSession(sp)
	if errors.Is(err, cronometer.ErrNoSession) {
		return nil, authErr(fmt.Errorf("no mobile session; run: cronometer-cli auth mobile-login"))
	}
	if err != nil {
		return nil, configErr(err)
	}
	m := cronometer.NewMobile(flags.timeout)
	if mobileTestBaseURL != "" {
		m.BaseURL = mobileTestBaseURL
	}
	return &mobileCtx{m: m, s: s, path: sp}, nil
}

func mapMobileErr(err error) error {
	var le *cronometer.MobileLoginError
	if errors.As(err, &le) && le.Kind == "session" {
		return authErr(err)
	}
	if errors.Is(err, cronometer.ErrReadOnly) {
		return usageErr(err)
	}
	return apiErr(err)
}

func refuseReadOnly(what string) error {
	if cronometer.ReadOnlyMode() {
		return usageErr(fmt.Errorf("%w: refusing %s (%s is set)", cronometer.ErrReadOnly, what, cronometer.ReadOnlyEnv))
	}
	return nil
}

func emitMobileDryRun(cmd *cobra.Command, flags *rootFlags, endpoint string, payload map[string]any, extra map[string]any) error {
	out := map[string]any{"dry_run": true, "request": cronometer.RenderMobileRequest(endpoint, payload), "note": "not sent"}
	for k, v := range extra {
		out[k] = v
	}
	if flags.asJSON {
		return emitCrono(cmd, flags, out, nil)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "dry-run (not sent): %s\n", out["request"])
	for k, v := range extra {
		fmt.Fprintf(cmd.OutOrStdout(), "%s: %v\n", k, v)
	}
	return nil
}

// ---------------------------------------------------------------- flags

type foodFlags struct {
	name, servingName, comments                       string
	servingG, kcal, protein, fat, carbs, fiber, sugar float64
	sodium, satFat                                    float64
	nutrients                                         []string
}

func (f *foodFlags) bind(c *cobra.Command) {
	c.Flags().StringVar(&f.name, "name", "", "Food name")
	c.Flags().StringVar(&f.servingName, "serving-name", "", `Serving label (default "1 serving")`)
	c.Flags().Float64Var(&f.servingG, "serving-g", 0, "Grams in one serving (default 100)")
	c.Flags().Float64Var(&f.kcal, "kcal", 0, "Calories per serving")
	c.Flags().Float64Var(&f.protein, "protein", 0, "Protein g per serving")
	c.Flags().Float64Var(&f.fat, "fat", 0, "Fat g per serving")
	c.Flags().Float64Var(&f.carbs, "carbs", 0, "Total carbs g per serving")
	c.Flags().Float64Var(&f.fiber, "fiber", 0, "Fiber g per serving")
	c.Flags().Float64Var(&f.sugar, "sugar", 0, "Sugar g per serving")
	c.Flags().Float64Var(&f.sodium, "sodium-mg", 0, "Sodium mg per serving")
	c.Flags().Float64Var(&f.satFat, "sat-fat", 0, "Saturated fat g per serving")
	c.Flags().StringVar(&f.comments, "comments", "", "Notes stored with the food")
	c.Flags().StringArrayVar(&f.nutrients, "nutrient", nil, "Extra nutrient per serving as ID=AMOUNT (repeatable), e.g. 605=0.5 for trans fat")
}

func parseNutrientFlags(vals []string) (map[int64]float64, error) {
	if len(vals) == 0 {
		return nil, nil
	}
	out := map[int64]float64{}
	for _, v := range vals {
		k, a, ok := strings.Cut(v, "=")
		id, err1 := strconv.ParseInt(strings.TrimSpace(k), 10, 64)
		amt, err2 := strconv.ParseFloat(strings.TrimSpace(a), 64)
		if !ok || err1 != nil || err2 != nil {
			return nil, fmt.Errorf("--nutrient %q: want ID=AMOUNT", v)
		}
		out[id] = amt
	}
	return out, nil
}

func parseIngredients(vals []string) ([]cronometer.RecipeIngredient, error) {
	out := make([]cronometer.RecipeIngredient, 0, len(vals))
	for _, v := range vals {
		k, g, ok := strings.Cut(v, ":")
		id, err1 := strconv.ParseInt(strings.TrimSpace(k), 10, 64)
		grams, err2 := strconv.ParseFloat(strings.TrimSpace(g), 64)
		if !ok || err1 != nil || err2 != nil {
			return nil, fmt.Errorf("--ingredient %q: want FOOD_ID:GRAMS", v)
		}
		out = append(out, cronometer.RecipeIngredient{FoodID: id, Grams: grams})
	}
	return out, nil
}

// findMine checks that id is one of the user's custom foods (kind food) or
// recipes (kind recipe).
func findMine(ctx context.Context, mc *mobileCtx, id int64, kind string) (*cronometer.MyFoodItem, error) {
	foods, recipes, err := mc.m.MyFoods(ctx, mc.s)
	if err != nil {
		return nil, mapMobileErr(err)
	}
	list := foods
	if kind == "recipe" {
		list = recipes
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, notFoundErr(fmt.Errorf("%d is not one of your custom %ss (see %s list)", id, kind, map[string]string{"food": "foods custom", "recipe": "recipes"}[kind]))
}

func nutrientMap(doc map[string]any) map[int64]float64 {
	out := map[int64]float64{}
	ns, _ := doc["nutrients"].([]any)
	for _, n := range ns {
		r, _ := n.(map[string]any)
		if r == nil {
			continue
		}
		id, ok := toInt64(r["id"])
		amt, ok2 := r["amount"].(float64)
		if ok && ok2 {
			out[id] = amt
		}
	}
	return out
}

func toInt64(v any) (int64, bool) {
	f, ok := v.(float64)
	if !ok {
		return 0, false
	}
	return int64(f), true
}

// foodSummary is a short, stable read-back of a food document.
func foodSummary(doc map[string]any) map[string]any {
	out := map[string]any{"id": doc["id"], "name": doc["name"]}
	var ms []map[string]any
	if arr, ok := doc["measures"].([]any); ok {
		for _, m := range arr {
			if r, ok := m.(map[string]any); ok {
				ms = append(ms, map[string]any{"id": r["id"], "name": r["name"], "grams": r["value"], "type": r["type"]})
			}
		}
	}
	out["measures"] = ms
	n := nutrientMap(doc)
	out["per_100g"] = map[string]float64{"kcal": n[cronometer.NutEnergy], "protein_g": n[cronometer.NutProtein],
		"fat_g": n[cronometer.NutFat], "carbs_g": n[cronometer.NutCarbs], "fiber_g": n[cronometer.NutFiber],
		"net_carbs_g": n[cronometer.NutNetCarbs]}
	if ig, ok := doc["ingredients"].([]any); ok {
		var rows []map[string]any
		raw := 0.0
		for _, x := range ig {
			if r, ok := x.(map[string]any); ok {
				rows = append(rows, map[string]any{"food_id": r["foodId"], "grams": r["grams"], "measure_id": r["measureId"], "value": r["value"]})
				if g, ok := r["grams"].(float64); ok {
					raw += g
				}
			}
		}
		out["ingredients"] = rows
		out["raw_ingredient_grams"] = raw
		for _, m := range ms {
			if m["name"] == "full recipe" {
				out["stored_batch_grams"] = m["grams"]
			}
		}
	}
	return out
}

func newShowCmd(flags *rootFlags, kind string) *cobra.Command {
	use := map[string]string{"food": "foods custom", "recipe": "recipes"}[kind]
	return annotateRead(&cobra.Command{
		Use:     "show <id>",
		Short:   "Show one of your " + kind + "s as Cronometer stored it (measures, per-100 g macros" + map[string]string{"food": ")", "recipe": ", ingredients, stored batch weight)"}[kind],
		Example: "  cronometer-cli " + use + " show <id> --json",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return cmd.Help()
			}
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return usageErr(fmt.Errorf("id must be numeric"))
			}
			if flags.dryRun {
				return writeDryRun(cmd.OutOrStdout(), flags, "POST /api/v2/get_myfoods + /api/v2/get_foods "+args[0])
			}
			mc, err := openMobile(flags)
			if err != nil {
				return err
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			if _, err := findMine(ctx, mc, id, kind); err != nil {
				return err
			}
			doc, err := mc.m.GetFood(ctx, mc.s, id)
			if err != nil {
				return mapMobileErr(err)
			}
			return emitCrono(cmd, flags, foodSummary(doc), nil)
		},
	})
}

// customInputFromDoc turns a stored food back into per-serving input.
func customInputFromDoc(doc map[string]any) cronometer.CustomFoodInput {
	in := cronometer.CustomFoodInput{ServingGrams: 100, ServingName: "1 serving"}
	in.Name, _ = doc["name"].(string)
	in.Comments, _ = doc["comments"].(string)
	if ms, ok := doc["measures"].([]any); ok && len(ms) > 0 {
		if r, ok := ms[0].(map[string]any); ok {
			if v, ok := r["value"].(float64); ok && v > 0 {
				in.ServingGrams = v
			}
			if s, ok := r["name"].(string); ok && s != "" {
				in.ServingName = s
			}
		}
	}
	n := nutrientMap(doc)
	k := in.ServingGrams / 100
	r := func(v float64) float64 { return math.Round(v*k*100) / 100 }
	in.Calories, in.ProteinG, in.FatG, in.CarbsG = r(n[cronometer.NutEnergy]), r(n[cronometer.NutProtein]), r(n[cronometer.NutFat]), r(n[cronometer.NutCarbs])
	in.FiberG, in.SugarG, in.SodiumMg, in.SaturatedFatG = r(n[cronometer.NutFiber]), r(n[cronometer.NutSugar]), r(n[cronometer.NutSodium]), r(n[cronometer.NutSaturatedFat])
	return in
}

func (f *foodFlags) apply(cmd *cobra.Command, in *cronometer.CustomFoodInput) error {
	set := func(name string) bool { return cmd.Flags().Changed(name) }
	if set("name") {
		in.Name = f.name
	}
	if set("serving-name") {
		in.ServingName = f.servingName
	}
	if set("serving-g") {
		in.ServingGrams = f.servingG
	}
	for name, p := range map[string]*float64{"kcal": &in.Calories, "protein": &in.ProteinG, "fat": &in.FatG, "carbs": &in.CarbsG,
		"fiber": &in.FiberG, "sugar": &in.SugarG, "sodium-mg": &in.SodiumMg, "sat-fat": &in.SaturatedFatG} {
		if set(name) {
			v, _ := cmd.Flags().GetFloat64(name)
			*p = v
		}
	}
	if set("comments") {
		in.Comments = f.comments
	}
	extra, err := parseNutrientFlags(f.nutrients)
	if err != nil {
		return err
	}
	in.Extra = extra
	return nil
}

// editDoc keeps the server document (ids, measure ids, other nutrients) and
// overwrites name, the serving measure, comments, and the named nutrients.
func editFoodDoc(cur map[string]any, in cronometer.CustomFoodInput) map[string]any {
	doc := map[string]any{}
	for k, v := range cur {
		doc[k] = v
	}
	doc["name"] = in.Name
	if in.Comments != "" {
		doc["comments"] = in.Comments
	}
	if ms, ok := cur["measures"].([]any); ok && len(ms) > 0 {
		nm := make([]any, len(ms))
		copy(nm, ms)
		if r, ok := ms[0].(map[string]any); ok {
			m0 := map[string]any{}
			for k, v := range r {
				m0[k] = v
			}
			m0["name"], m0["value"] = in.ServingName, in.ServingGrams
			nm[0] = m0
		}
		doc["measures"] = nm
	}
	repl := map[int64]float64{}
	for _, r := range cronometer.CustomFoodNutrients(in) {
		repl[r["id"].(int64)] = r["amount"].(float64)
	}
	var nuts []any
	seen := map[int64]bool{}
	if ns, ok := cur["nutrients"].([]any); ok {
		for _, n := range ns {
			r, _ := n.(map[string]any)
			id, ok := toInt64(r["id"])
			if !ok {
				nuts = append(nuts, n)
				continue
			}
			if v, hit := repl[id]; hit {
				c := map[string]any{}
				for k, x := range r {
					c[k] = x
				}
				c["amount"] = v
				nuts = append(nuts, c)
				seen[id] = true
				continue
			}
			nuts = append(nuts, n)
		}
	}
	for _, r := range cronometer.CustomFoodNutrients(in) {
		if id := r["id"].(int64); !seen[id] {
			nuts = append(nuts, r)
		}
	}
	doc["nutrients"] = nuts
	return doc
}

// ---------------------------------------------------------------- foods custom

func newFoodsCustomCmd(flags *rootFlags) *cobra.Command {
	parent := &cobra.Command{
		Use:   "custom",
		Short: "Create, edit, show, retire, or list your custom foods (mobile API session; see auth mobile-login)",
		Long: `Custom foods are written through Cronometer's mobile API, so run
'cronometer-cli auth mobile-login' once first. Nutrition flags are per
serving; Cronometer stores them per 100 g. Retire (alias delete) goes
through the web app's retireFood call on the 'auth login' session only.
CRONOMETER_READ_ONLY=1 refuses every write. New foods also get g and oz
measures so they can be recipe ingredients. Cronometer renames the first serving label to "serving" (e.g.
"1 serving" is stored as "serving"); the gram weight is kept.`,
		RunE: parentNoSubcommandRunE(flags),
	}

	list := &cobra.Command{
		Use:     "list",
		Short:   "List your custom foods (mobile get_myfoods)",
		Example: `  cronometer-cli foods custom list --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return listMine(cmd, flags, "food")
		},
	}

	var cf foodFlags
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a custom food from per-serving nutrition (mobile add_food)",
		Example: `  cronometer-cli foods custom create --name "Protein bar" --serving-g 60 --kcal 210 --protein 20 --fat 7 --carbs 22 --fiber 9
  cronometer-cli foods custom create --name "Test" --serving-g 100 --kcal 100 --dry-run --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			in := cronometer.CustomFoodInput{ServingGrams: 100}
			if err := cf.apply(cmd, &in); err != nil {
				return usageErr(err)
			}
			if !cmd.Flags().Changed("name") && !flags.dryRun {
				return usageErr(fmt.Errorf("--name is required"))
			}
			if in.Name == "" {
				in.Name = "Example food"
			}
			if err := in.Validate(); err != nil {
				return usageErr(err)
			}
			doc := cronometer.CustomFoodDoc(in, 0)
			if flags.dryRun {
				return emitMobileDryRun(cmd, flags, "/api/v2/add_food", map[string]any{"data": doc}, nil)
			}
			if err := refuseReadOnly("foods custom create"); err != nil {
				return err
			}
			mc, err := openMobile(flags)
			if err != nil {
				return err
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			id, err := mc.m.AddFood(ctx, mc.s, doc)
			if err != nil {
				return mapMobileErr(err)
			}
			out := map[string]any{"action": "food.custom.create", "id": id, "name": in.Name}
			if got, gerr := mc.m.GetFood(ctx, mc.s, id); gerr == nil {
				out["stored"] = foodSummary(got)
			} else {
				out["readback_error"] = gerr.Error()
			}
			return emitWrite(cmd, flags, out)
		},
	}
	cf.bind(create)

	var ef foodFlags
	edit := &cobra.Command{
		Use:   "edit <food-id>",
		Short: "Edit one of your custom foods; only the flags you pass change (mobile add_food with the food's id)",
		Example: `  cronometer-cli foods custom edit <food-id> --kcal 220 --protein 21 --yes
  cronometer-cli foods custom edit <food-id> --name "Protein bar (choc)" --dry-run`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return cmd.Help()
			}
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return usageErr(fmt.Errorf("food id must be numeric"))
			}
			if !flags.dryRun {
				if err := refuseReadOnly("foods custom edit"); err != nil {
					return err
				}
			}
			mc, err := openMobile(flags)
			if err != nil {
				if flags.dryRun {
					return writeDryRun(cmd.OutOrStdout(), flags, "foods custom edit "+args[0]+" (get_foods, then add_food with id)")
				}
				return err
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			hit, err := findMine(ctx, mc, id, "food")
			if err != nil {
				return err
			}
			if err := requireYes(cmd, flags, fmt.Sprintf("edit your custom food %q (%d)", hit.Name, id)); err != nil {
				return err
			}
			cur, err := mc.m.GetFood(ctx, mc.s, id)
			if err != nil {
				return mapMobileErr(err)
			}
			in := customInputFromDoc(cur)
			if err := ef.apply(cmd, &in); err != nil {
				return usageErr(err)
			}
			if err := in.Validate(); err != nil {
				return usageErr(err)
			}
			doc := editFoodDoc(cur, in)
			if flags.dryRun {
				return emitMobileDryRun(cmd, flags, "/api/v2/add_food", map[string]any{"data": doc}, map[string]any{"before": foodSummary(cur)})
			}
			newID, err := mc.m.AddFood(ctx, mc.s, doc)
			if err != nil {
				return mapMobileErr(err)
			}
			if newID != id {
				return apiErr(fmt.Errorf("cronometer saved the edit as a NEW food %d instead of updating %d; check both in the app", newID, id))
			}
			out := map[string]any{"action": "food.custom.edit", "id": id, "before": foodSummary(cur)}
			if got, gerr := mc.m.GetFood(ctx, mc.s, id); gerr == nil {
				out["after"] = foodSummary(got)
			}
			return emitWrite(cmd, flags, out)
		},
	}
	ef.bind(edit)

	del := &cobra.Command{
		Use:     "retire <food-id>",
		Aliases: []string{"delete"},
		Short:   "Retire one of your custom foods (needs --yes; web retireFood; alias: delete)",
		Long: `Retires the food the way Cronometer's web app removes it: it leaves your
food list ('foods mine'), while diary entries, recipes and repeat items that
already use it are kept. Only your own custom foods (web findMyFoods, the list
behind 'foods mine') are accepted. Needs only the 'auth login' web session.
'delete' is kept as an alias and also retires.`,
		Example: `  cronometer-cli foods custom retire <food-id> --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return retireMine(cmd, flags, args, "food")
		},
	}
	parent.AddCommand(annotateRead(list), newShowCmd(flags, "food"), create, edit, del)
	return parent
}

func listMine(cmd *cobra.Command, flags *rootFlags, kind string) error {
	if flags.dryRun {
		return writeDryRun(cmd.OutOrStdout(), flags, "POST /api/v2/get_myfoods")
	}
	mc, err := openMobile(flags)
	if err != nil {
		return err
	}
	ctx, cancel := boundCtx(cmd.Context(), flags)
	defer cancel()
	foods, recipes, err := mc.m.MyFoods(ctx, mc.s)
	if err != nil {
		return mapMobileErr(err)
	}
	if kind == "recipe" {
		return emitCrono(cmd, flags, nonNil(recipes), nil)
	}
	return emitCrono(cmd, flags, nonNil(foods), nil)
}

// findMineWeb looks id up in the web findMyFoods list (the list behind
// 'foods mine'). kind "" accepts a food or a recipe.
func findMineWeb(ctx context.Context, s *cronoSession, id int64, kind string) (*cronometer.MyFood, error) {
	fs, err := s.c.MyFoods(ctx)
	if err != nil {
		return nil, mapCronoErr(err)
	}
	for i := range fs {
		if fs[i].ID != id {
			continue
		}
		if kind != "" && fs[i].Type != kind {
			return nil, notFoundErr(fmt.Errorf("%d is your %s, not a %s (see foods mine)", id, fs[i].Type, kind))
		}
		return &fs[i], nil
	}
	if kind == "" {
		return nil, notFoundErr(fmt.Errorf("food %d is not one of your custom foods/recipes (see foods mine)", id))
	}
	return nil, notFoundErr(fmt.Errorf("%d is not one of your custom %ss (see foods mine)", id, kind))
}

// retireMine retires one of your own custom foods/recipes with the web
// app's retireFood(nonce, id, 0), after checking id against the web
// findMyFoods list, and reads that list again to confirm it is gone.
// kind "" accepts a food or a recipe.
func retireMine(cmd *cobra.Command, flags *rootFlags, args []string, kind string) error {
	if len(args) != 1 {
		return cmd.Help()
	}
	id, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil {
		return usageErr(fmt.Errorf("id must be numeric"))
	}
	what := kind
	if what == "" {
		what = "food"
	}
	if flags.dryRun {
		return writeDryRun(cmd.OutOrStdout(), flags, fmt.Sprintf("check %d is your %s (web findMyFoods), then web retireFood %d (no replacement)", id, what, id))
	}
	if err := refuseReadOnly(what + " retire"); err != nil {
		return err
	}
	s, ctx, done, err := writeSetup(cmd, flags)
	if err != nil {
		return err
	}
	defer done()
	hit, err := findMineWeb(ctx, s, id, kind)
	if err != nil {
		return err
	}
	if err := requireYes(cmd, flags, fmt.Sprintf("retire your %s %q (%d)", hit.Type, hit.Name, id)); err != nil {
		return err
	}
	if _, sent, err := sendWrite(cmd, flags, s, ctx, cronometer.RetireFoodRPC(id)); err != nil || !sent {
		return err
	}
	out := map[string]any{"action": hit.Type + ".retire", "retired": []int64{id}, "name": hit.Name, "type": hit.Type}
	if _, err := findMineWeb(ctx, s, id, ""); err == nil {
		out["warning"] = "still listed by findMyFoods after retireFood"
		out["verified_gone"] = false
	} else {
		out["verified_gone"] = true
	}
	return emitWrite(cmd, flags, out)
}

// ---------------------------------------------------------------- recipes

func newCronoRecipesCmd(flags *rootFlags) *cobra.Command {
	parent := &cobra.Command{
		Use:   "recipes",
		Short: "Create, show, retire, or list your recipes by ingredient weight",
		Long: `Recipes are weight-based: each --ingredient is FOOD_ID:GRAMS (ids from
'foods search' or 'foods custom list'). Cronometer stores recipe nutrients per
100 g of the batch, and Cronometer computes the batch weight itself: there is
no cooked-weight / yield field in the mobile API, and the "full recipe" weight
the CLI sends is ignored. create reports the weight Cronometer actually stored
(stored_batch_grams) and warns when it differs from the ingredient total. Seen
live 2026-11-09: a custom food used as an ingredient is left out of the batch
weight but its nutrients are counted, which inflates per-100 g values; set a
cooked weight in the Cronometer app if you need one. Every ingredient must have
a 1 g measure. There is no 'recipes edit' yet (an edit test dropped the serving
measure); edit recipes in the app. Needs 'auth mobile-login'; retire (alias delete)
needs only 'auth login'. CRONOMETER_READ_ONLY=1 refuses every write.`,
		RunE: parentNoSubcommandRunE(flags),
	}
	list := &cobra.Command{
		Use:     "list",
		Short:   "List your recipes (mobile get_myfoods)",
		Example: `  cronometer-cli recipes list --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return listMine(cmd, flags, "recipe")
		},
	}

	var name, servingName, comments string
	var ings []string
	var servingG float64
	bind := func(c *cobra.Command) {
		c.Flags().StringVar(&name, "name", "", "Recipe name")
		c.Flags().StringArrayVar(&ings, "ingredient", nil, "FOOD_ID:GRAMS (repeatable)")
		c.Flags().StringVar(&servingName, "serving-name", "", `Serving label (default "Serving")`)
		c.Flags().Float64Var(&servingG, "serving-g", 0, "Grams in one serving (default = whole batch)")
		c.Flags().StringVar(&comments, "comments", "", "Notes stored with the recipe")
	}

	create := &cobra.Command{
		Use:   "create",
		Short: "Create a recipe from ingredients (mobile get_foods + add_food)",
		Example: `  cronometer-cli recipes create --name "Chili" --ingredient 123:500 --ingredient 456:400 --serving-g 200
  cronometer-cli recipes create --name "Oats" --ingredient 123:40 --dry-run --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			list, err := parseIngredients(ings)
			if err != nil {
				return usageErr(err)
			}
			in := cronometer.RecipeInput{Name: name, Ingredients: list, ServingName: servingName, ServingGrams: servingG, Comments: comments}
			if flags.dryRun && (in.Name == "" || len(in.Ingredients) == 0) {
				return writeDryRun(cmd.OutOrStdout(), flags, "recipes create (get_foods for ingredients, then add_food)")
			}
			if err := in.Validate(); err != nil {
				return usageErr(err)
			}
			if !flags.dryRun {
				if err := refuseReadOnly("recipes create"); err != nil {
					return err
				}
			}
			mc, err := openMobile(flags)
			if err != nil {
				return err
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			ids := make([]int64, 0, len(list))
			for _, ig := range list {
				ids = append(ids, ig.FoodID)
			}
			foods, err := mc.m.GetFoods(ctx, mc.s, ids)
			if err != nil {
				return mapMobileErr(err)
			}
			plan, err := cronometer.BuildRecipe(in, foods, 0)
			if err != nil {
				return usageErr(err)
			}
			if flags.dryRun {
				return emitMobileDryRun(cmd, flags, "/api/v2/add_food", map[string]any{"data": plan.Doc}, map[string]any{"plan": plan})
			}
			id, err := mc.m.AddFood(ctx, mc.s, plan.Doc)
			if err != nil {
				return mapMobileErr(err)
			}
			out := map[string]any{"action": "recipe.create", "id": id, "name": in.Name, "plan": plan}
			if got, gerr := mc.m.GetFood(ctx, mc.s, id); gerr == nil {
				sum := foodSummary(got)
				out["stored"] = sum
				if bg, ok := sum["stored_batch_grams"].(float64); ok {
					out["stored_batch_grams"] = bg
					if math.Abs(bg-plan.RawGrams) > 0.5 {
						out["warning"] = fmt.Sprintf("Cronometer stored the batch weight as %g g, not the %g g of ingredients sent; its per-100 g values use %g g. Seen live when a custom food is an ingredient: its grams are left out of the weight but its nutrients are counted.", bg, plan.RawGrams, bg)
					}
				}
			} else {
				out["readback_error"] = gerr.Error()
			}
			return emitWrite(cmd, flags, out)
		},
	}
	bind(create)

	del := &cobra.Command{
		Use:     "retire <recipe-id>",
		Aliases: []string{"delete"},
		Short:   "Retire one of your recipes (needs --yes; web retireFood; alias: delete)",
		Long: `Retires the recipe the way Cronometer's web app removes it: it leaves your
food list, while diary entries that already use it are kept. Only your own
recipes (web findMyFoods) are accepted. 'delete' is kept as an alias.`,
		Example: `  cronometer-cli recipes retire <recipe-id> --yes`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return retireMine(cmd, flags, args, "recipe")
		},
	}
	parent.AddCommand(annotateRead(list), newShowCmd(flags, "recipe"), create, del)
	return parent
}

func init() {
	registerNovelCommand(func(root *cobra.Command, flags *rootFlags) {
		addNovelCommandIfAbsent(root, newCronoRecipesCmd(flags))
	})
}
