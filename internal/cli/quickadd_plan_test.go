package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestQuickAddMacroKcal(t *testing.T) {
	if got := quickAddMacroKcal(20, 5, 3); got != 127 {
		t.Fatalf("4*20+4*5+9*3 = 127, got %v", got)
	}
	if got := quickAddMacroKcal(0, 0, 0); got != 0 {
		t.Fatalf("zero: %v", got)
	}
	if got := quickAddMacroKcal(10.5, 0, 1.1); got != 51.9 {
		t.Fatalf("fractional: %v", got)
	}
}

func TestPlanQuickAddTotalCalories(t *testing.T) {
	p, err := planQuickAdd(20, 5, 3, 0, 300, false, true)
	if err != nil {
		t.Fatal(err)
	}
	last := p.Specs[len(p.Specs)-1]
	if len(p.Specs) != 4 || last.Macro != "calories" || last.Amount != 173 || last.Unit != "kcal" || p.Warning != "" {
		t.Fatalf("plan: %+v", p)
	}
	if tot := p.Totals(); tot["total_kcal"] != 300.0 || tot["macro_kcal"] != 127.0 || tot["extra_kcal"] != 173.0 {
		t.Fatalf("totals: %v", tot)
	}
	// exact match: no calorie item
	p, err = planQuickAdd(10, 0, 0, 0, 40, false, true)
	if err != nil || len(p.Specs) != 1 || p.Specs[0].Macro != "protein" {
		t.Fatalf("exact: %+v %v", p, err)
	}
	// negative remainder errors
	if _, err = planQuickAdd(20, 5, 3, 0, 100, false, true); err == nil || !strings.Contains(err.Error(), "127") {
		t.Fatalf("want negative-remainder error, got %v", err)
	}
	// total only, no macros
	p, err = planQuickAdd(0, 0, 0, 0, 250, false, true)
	if err != nil || len(p.Specs) != 1 || p.Specs[0].Amount != 250 {
		t.Fatalf("total only: %+v %v", p, err)
	}
	// both flags rejected; zero total rejected
	if _, err = planQuickAdd(10, 0, 0, 50, 100, true, true); err == nil {
		t.Fatal("--calories with --total-calories must error")
	}
	if _, err = planQuickAdd(10, 0, 0, 0, 0, false, true); err == nil {
		t.Fatal("--total-calories 0 must error")
	}
	if _, err = planQuickAdd(-1, 0, 0, 0, 0, false, false); err == nil {
		t.Fatal("negative must error")
	}
}

func TestPlanQuickAddCaloriesWarning(t *testing.T) {
	p, err := planQuickAdd(10, 0, 0, 50, 0, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Warning, "ON TOP") || !strings.Contains(p.Warning, "90 kcal total") || !strings.Contains(p.Warning, "--total-calories 50") {
		t.Fatalf("warning: %q", p.Warning)
	}
	if p.Specs[len(p.Specs)-1].Amount != 50 {
		t.Fatalf("--calories must stay additive: %+v", p.Specs)
	}
	// no warning: calories alone, or macros alone
	if p, _ = planQuickAdd(0, 0, 0, 50, 0, true, false); p.Warning != "" {
		t.Fatalf("calories alone warned: %q", p.Warning)
	}
	if p, _ = planQuickAdd(10, 0, 0, 0, 0, false, false); p.Warning != "" {
		t.Fatalf("macros alone warned: %q", p.Warning)
	}
}

func TestQuickAddCLIWarningAndTotal(t *testing.T) {
	f := setupFake(t)
	const d = "2030-07-21"
	// warning goes to stderr; JSON on stdout stays parseable
	stdout, stderr, code := runCLIStreams(t, "diary", "quick-add", "--date", d, "--meal", "Breakfast", "--protein", "10", "--calories", "50", "--dry-run", "--json")
	if code != 0 || !strings.Contains(stderr, "warning: --calories 50 is logged ON TOP") || strings.Contains(stdout, "warning:") {
		t.Fatalf("dry-run warning: %d stdout=%s stderr=%s", code, stdout, stderr)
	}
	var dry map[string]any
	if err := json.Unmarshal([]byte(stdout), &dry); err != nil {
		t.Fatalf("stdout not JSON: %s", stdout)
	}
	if out, _ := runCLI(t, "diary", "quick-add", "--date", d, "--meal", "Breakfast", "--protein", "10", "--dry-run", "--json"); strings.Contains(out, "warning:") {
		t.Fatalf("unexpected warning: %s", out)
	}
	wantExit(t, 2, "diary", "quick-add", "--date", d, "--meal", "Breakfast", "--protein", "20", "--fat", "3", "--total-calories", "50")
	wantExit(t, 2, "diary", "quick-add", "--date", d, "--meal", "Breakfast", "--protein", "20", "--calories", "5", "--total-calories", "500")

	m := runJSON(t, "diary", "quick-add", "--date", d, "--meal", "Breakfast", "--protein", "20", "--carbs", "5", "--fat", "3", "--total-calories", "300")
	entries := m["entries"].([]any)
	if len(entries) != 4 {
		t.Fatalf("entries: %v", entries)
	}
	cal := entries[3].(map[string]any)
	if cal["macro"] != "calories" || cal["kcal"].(float64) != 173 || cal["amount"].(float64) != 173 {
		t.Fatalf("calorie remainder: %v", cal)
	}
	tot := m["totals"].(map[string]any)
	if tot["total_kcal"].(float64) != 300 || tot["macro_kcal"].(float64) != 127 {
		t.Fatalf("totals: %v", tot)
	}
	b, _ := json.Marshal(m)
	if strings.Contains(string(b), `"grams":17300`) {
		t.Fatalf("calorie item reported wire grams as grams: %s", b)
	}
	runJSON(t, "diary", "clear", "--date", d, "--yes")
	if len(f.Errors) != 0 {
		t.Fatalf("fake errors: %v", f.Errors)
	}
}
