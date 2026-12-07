package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
	"github.com/rsub122/cronometer-cli/internal/cronometer/crontest"
)

// All data here is fake. Cronometer removed the getFood GWT-RPC (the fake
// answers it with IncompatibleRemoteServiceException, like the live service
// since 2026-12-05); every food lookup must go through GET /api/v3/food/{id}.

func noGetFood(t *testing.T, f *crontest.Fake) {
	t.Helper()
	for _, c := range f.Calls {
		if c == "getFood" {
			t.Fatalf("getFood RPC was called (removed upstream): %v", f.Calls)
		}
	}
}

func TestFoodsGetUsesREST(t *testing.T) {
	f := setupFake(t)
	f.Foods = map[int64]cronometer.Obj{7001: withNutrients(crontest.Food(7001, "Fake Lentils", 71,
		crontest.Measure(7001, 71, "cup", 1, 198), crontest.Measure(7001, 72, "g", 1, 1)),
		map[int64]float64{cronometer.NutEnergy: 116, cronometer.NutProtein: 9, cronometer.NutCarbs: 20, cronometer.NutFiber: 8})}
	out := wantExit(t, 0, "foods", "get", "7001", "--json")
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("not JSON: %s", out)
	}
	if m["food_source_id"].(float64) != 7001 || m["name"] != "Fake Lentils" || m["default_measure_id"].(float64) != 71 {
		t.Fatalf("food: %v", m)
	}
	ms := m["measures"].([]any)
	cup := ms[0].(map[string]any)
	if len(ms) != 2 || cup["measure_id"].(float64) != 71 || cup["description"] != "cup" || cup["weight_grams"].(float64) != 198 {
		t.Fatalf("measures: %v", ms)
	}
	n := m["nutrients_per_100g"].(map[string]any)
	if n["energy_kcal"].(float64) != 116 || n["protein_g"].(float64) != 9 || n["net_carbs_g"].(float64) != 12 || n["fat_g"].(float64) != 0 {
		t.Fatalf("nutrients: %v", n)
	}
	if len(f.FoodReads) != 1 || f.FoodReads[0] != 7001 {
		t.Fatalf("food reads: %v", f.FoodReads)
	}
	// No nutrient list: null, not zeros.
	out = wantExit(t, 0, "foods", "get", "1001", "--json")
	if !strings.Contains(out, `"nutrients_per_100g": null`) {
		t.Fatalf("oats without nutrients: %s", out)
	}
	// --raw passes the upstream JSON through.
	out = wantExit(t, 0, "foods", "get", "1001", "--raw", "--json")
	if !strings.Contains(out, `"defaultMeasureId": 11`) {
		t.Fatalf("raw: %s", out)
	}
	// A measure id is not a food id: 404 -> exit 3 with the id hint, never re-login.
	out = wantExit(t, 3, "foods", "get", "11")
	if !strings.Contains(out, "measure id") || strings.Contains(out, "auth login") {
		t.Fatalf("404: %s", out)
	}
	wantExit(t, 2, "foods", "get", "abc")
	if out := wantExit(t, 0, "foods", "get", "7001", "--dry-run"); !strings.Contains(out, "/api/v3/food/7001") {
		t.Fatalf("dry-run: %s", out)
	}
	noGetFood(t, f)
}

func TestFoodLookupAuthFailureIsExit4(t *testing.T) {
	f := setupFake(t)
	f.FoodStatus = 401
	out := wantExit(t, 4, "foods", "measures", "1001")
	if !strings.Contains(out, "auth login") {
		t.Fatalf("401: %s", out)
	}
	// diary add --food reads the food first; nothing is written.
	f.FoodStatus = 0
	f.FoodBody = map[int64]string{1001: `<!DOCTYPE html><html>Log in</html>`}
	wantExit(t, 4, "diary", "add", "--date", "2030-03-17", "--food", "1001", "--meal", "Breakfast")
	if len(f.Writes) != 0 {
		t.Fatalf("wrote after a failed food read: %v", f.Writes)
	}
}

func TestFoodPathsNeverCallGetFood(t *testing.T) {
	f := setupFake(t)
	const d = "2030-03-18"
	runJSON(t, "diary", "add", "--date", d, "--food", "1001", "--unit", "cup", "--meal", "Breakfast")
	runJSON(t, "diary", "add", "--date", d, "--food", "4004", "--meal", "Breakfast")
	wantExit(t, 0, "foods", "measures", "4004", "--json")
	wantExit(t, 0, "foods", "recent", "--days", "1", "--end", d, "--json")
	wantExit(t, 0, "diary", "find-food", "--date", d, "--rebuild-nutrients", "--no-verify", "--json")
	noGetFood(t, f)
	if len(f.FoodReads) == 0 {
		t.Fatal("no REST food reads")
	}
	// foods recent names come from the REST food, not "food <id>".
	out := wantExit(t, 0, "foods", "recent", "--days", "1", "--end", d, "--json")
	if strings.Contains(out, `"food 1001"`) || !strings.Contains(out, "Fake Oats") {
		t.Fatalf("recent names: %s", out)
	}
}

func TestRPCChangedErrorSaysUpgradeNotLogin(t *testing.T) {
	err := mapCronoErr(fmt.Errorf("wrapped: %w", &cronometer.RPCChangedError{Method: "getFood"}))
	msg := err.Error()
	if ExitCode(err) != 5 || !strings.Contains(msg, "getFood") || !strings.Contains(msg, "upgrade cronometer-cli") || strings.Contains(msg, "auth login") {
		t.Fatalf("exit %d: %s", ExitCode(err), msg)
	}
	generic := mapCronoErr(cronometer.ErrIncompatible).Error()
	if strings.Contains(generic, "auth login") || !strings.Contains(generic, "gwt check") {
		t.Fatalf("generic: %s", generic)
	}
}

func TestGWTReadGetFoodExplainsRemoval(t *testing.T) {
	setupFake(t)
	out, errOut, code := runCLIStreams(t, "gwt", "read", "getFood", "--id", "1001")
	if code == 0 || !strings.Contains(out+errOut, "/api/v3/food/") {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
}

func TestResolveAmountKeepsMeasureIDsWireSafe(t *testing.T) {
	big := int64(cronometer.MaxWireMeasureID) + 10
	ms := []cronometer.Measure{
		{ID: big, Name: "cup", Amount: 1, Grams: 200, GramsPerOne: 200, Default: true},
		{ID: 75114402, Name: "g", Amount: 1, Grams: 1, GramsPerOne: 1},
	}
	m, g, err := resolveAmount(ms, "cup", 1.5, 0)
	if err != nil || m.ID != 75114402 || g != 300 {
		t.Fatalf("oversized id should fall back to g with the same grams: %+v %v %v", m, g, err)
	}
	// Real 8-digit REST ids are written as is.
	ms[0].ID = 75114657
	if m, g, err := resolveAmount(ms, "cup", 1, 0); err != nil || m.ID != 75114657 || g != 200 {
		t.Fatalf("8-digit id: %+v %v %v", m, g, err)
	}
	// No usable g measure: refuse, and never fall back to measure 0.
	_, _, err = resolveAmount([]cronometer.Measure{{ID: big, Name: "cup", Amount: 1, Grams: 200, GramsPerOne: 200}}, "cup", 1, 0)
	if err == nil || ExitCode(err) != 5 || !strings.Contains(err.Error(), "nothing was logged") {
		t.Fatalf("no g: %v", err)
	}
}

func TestGWTCheckFoodLookup(t *testing.T) {
	f := setupFake(t)
	f.Foods = map[int64]cronometer.Obj{27536487: crontest.Food(27536487, "Water", 1, crontest.Measure(27536487, 1, "fl oz", 1, 29.574))}
	var flags rootFlags
	flags.timeout = 5e9
	ctx := context.Background()
	out, err := gwtCheckFoodLookup(ctx, &flags, false)
	if err != nil || out["ok"] != true || out["measures"] != 1 {
		t.Fatalf("lookup: %v %v", out, err)
	}
	if out, err := gwtCheckFoodLookup(ctx, &flags, true); err != nil || out["skipped"] != "--no-live" {
		t.Fatalf("no-live: %v %v", out, err)
	}
	f.FoodStatus = 404 // food route gone or moved
	out, err = gwtCheckFoodLookup(ctx, &flags, false)
	if err == nil || out["ok"] != false || ExitCode(err) == 0 {
		t.Fatalf("broken route must fail the check: %v %v", out, err)
	}
	f.FoodStatus = 0
	f.FoodBody = map[int64]string{27536487: `{"id":27536487,"name":"Water","measures":[]}`}
	if _, err := gwtCheckFoodLookup(ctx, &flags, false); err == nil {
		t.Fatal("no measures must fail the check")
	}
	// No saved session: skipped, not failed.
	t.Setenv("CRONOMETER_HOME", t.TempDir())
	if out, err := gwtCheckFoodLookup(ctx, &flags, false); err != nil || out["skipped"] == nil {
		t.Fatalf("no session: %v %v", out, err)
	}
}

func withNutrients(food cronometer.Obj, per100 map[int64]float64) cronometer.Obj {
	nm := fakeFoodNutrients("", per100).F[2]
	food.F[2] = nm
	return food
}
