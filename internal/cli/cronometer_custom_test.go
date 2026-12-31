package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/rsub122/cronometer-cli/internal/cliutil"
	"github.com/rsub122/cronometer-cli/internal/cronometer"
	"github.com/rsub122/cronometer-cli/internal/cronometer/crontest"
)

// fakeMobile is an in-memory mobile API; custom foods/recipes share ids with
// the GWT fake so deleteFood removes them from both.
type fakeMobile struct {
	mu     sync.Mutex
	gwt    *crontest.Fake
	docs   map[int64]map[string]any
	kinds  map[int64]string
	nextID int64
	adds   int
	// failMyFoods, when set, is returned for every get_myfoods call.
	failMyFoods map[string]any
	myFoodsHits int
}

func setupMobile(t *testing.T) *fakeMobile {
	t.Helper()
	g := setupFake(t)
	fm := &fakeMobile{gwt: g, docs: map[int64]map[string]any{}, kinds: map[int64]string{}, nextID: 9000}
	// one database food usable as an ingredient
	fm.docs[500] = map[string]any{"id": 500.0, "name": "Rice", "measures": []any{map[string]any{"id": 1.0, "name": "g", "value": 1.0}},
		"nutrients": []any{map[string]any{"id": 208.0, "amount": 130.0}, map[string]any{"id": 205.0, "amount": 28.0}}}
	srv := httptest.NewServer(http.HandlerFunc(fm.serve))
	t.Cleanup(srv.Close)
	mobileTestBaseURL = srv.URL
	t.Cleanup(func() { mobileTestBaseURL = "" })
	dir, err := cliutil.ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := cronometer.SaveMobileSession(cronometer.MobileSessionPath(dir), &cronometer.MobileSession{UserID: 77, SessionKey: "fake-key"}); err != nil {
		t.Fatal(err)
	}
	return fm
}

func (fm *fakeMobile) serve(w http.ResponseWriter, r *http.Request) {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	var b map[string]any
	_ = json.Unmarshal(raw, &b)
	out := map[string]any{"result": "SUCCESS"}
	switch r.URL.Path {
	case "/api/v2/get_myfoods":
		fm.myFoodsHits++
		if fm.failMyFoods != nil {
			_ = json.NewEncoder(w).Encode(fm.failMyFoods)
			return
		}
		var foods, recipes []any
		for id, name := range fm.gwt.MyFoods {
			row := map[string]any{"id": float64(id), "name": name}
			if fm.kinds[id] == "recipe" {
				recipes = append(recipes, row)
			} else {
				foods = append(foods, row)
			}
		}
		out["foods"], out["recipes"] = foods, recipes
	case "/api/v2/get_foods":
		var fs []any
		for _, x := range b["ids"].([]any) {
			if d, ok := fm.docs[int64(x.(float64))]; ok {
				fs = append(fs, d)
			}
		}
		out["foods"] = fs
	case "/api/v2/add_food":
		fm.adds++
		d := b["data"].(map[string]any)
		id := int64(d["id"].(float64))
		if id == 0 {
			fm.nextID++
			id = fm.nextID
		}
		d["id"] = float64(id)
		fm.docs[id] = d
		fm.gwt.MyFoods[id] = d["name"].(string)
		if igs, ok := d["ingredients"].([]any); ok {
			fm.kinds[id] = "recipe"
			fm.gwt.MyRecipes[id] = true
			// emulate the live server: custom-food ingredients (ids >= 9000
			// here) are left out of the stored batch weight
			w := 0.0
			for _, x := range igs {
				r := x.(map[string]any)
				if r["foodId"].(float64) < 9000 {
					w += r["grams"].(float64)
				}
			}
			for _, m := range d["measures"].([]any) {
				if mm := m.(map[string]any); mm["name"] == "full recipe" {
					mm["value"] = w
				}
			}
		}
		out["id"] = float64(id)
	default:
		w.WriteHeader(404)
	}
	_ = json.NewEncoder(w).Encode(out)
}

func TestCustomFoodsAndRecipesCLI(t *testing.T) {
	fm := setupMobile(t)
	for id := range fm.gwt.MyFoods {
		delete(fm.gwt.MyFoods, id) // start empty
	}

	// dry-run sends nothing and never shows the session key
	out := wantExit(t, 0, "foods", "custom", "create", "--name", "ZZ PP Test bar", "--serving-g", "50", "--kcal", "200", "--protein", "10", "--dry-run", "--json")
	if fm.adds != 0 || !strings.Contains(out, "SESSION_KEY_NOT_SHOWN") || strings.Contains(out, "fake-key") {
		t.Fatalf("dry-run: adds=%d %s", fm.adds, out)
	}
	wantExit(t, 2, "foods", "custom", "create", "--kcal", "1")                                 // no name
	wantExit(t, 2, "foods", "custom", "create", "--name", "x", "--carbs", "1", "--fiber", "2") // fiber > carbs
	m := runJSON(t, "foods", "custom", "create", "--name", "ZZ PP Test bar", "--serving-g", "50", "--kcal", "200", "--protein", "10", "--carbs", "20", "--fiber", "4")
	id := int64(m["id"].(float64))
	st := m["stored"].(map[string]any)["per_100g"].(map[string]any)
	if st["kcal"].(float64) != 400 || st["net_carbs_g"].(float64) != 32 {
		t.Fatalf("stored %v", st)
	}
	l := wantExit(t, 0, "foods", "custom", "list", "--json")
	if !strings.Contains(l, "ZZ PP Test bar") {
		t.Fatal(l)
	}

	// edit keeps the id and only changes what was passed
	wantExit(t, 2, "foods", "custom", "edit", itoa(id), "--kcal", "250") // needs --yes
	m = runJSON(t, "foods", "custom", "edit", itoa(id), "--kcal", "250", "--yes")
	after := m["after"].(map[string]any)["per_100g"].(map[string]any)
	if after["kcal"].(float64) != 500 || after["protein_g"].(float64) != 20 {
		t.Fatalf("after %v", after)
	}
	wantExit(t, 3, "foods", "custom", "edit", "12345", "--kcal", "1", "--yes")

	// recipe: plan is the raw total; the stored weight is reported and a
	// mismatch warns
	if out, code := runCLI(t, "recipes", "create", "--name", "x", "--ingredient", "500:10", "--cooked-weight-g", "5"); code == 0 || !strings.Contains(out, "unknown flag") {
		t.Fatalf("--cooked-weight-g should be gone: %d %s", code, out)
	}
	m = runJSON(t, "recipes", "create", "--name", "ZZ PP Test rice", "--ingredient", "500:300", "--ingredient", itoa(id)+":100", "--serving-g", "250")
	rid := int64(m["id"].(float64))
	plan := m["plan"].(map[string]any)
	if plan["batch_grams"].(float64) != 400 || plan["raw_grams"].(float64) != 400 {
		t.Fatalf("plan %v", plan)
	}
	if m["stored_batch_grams"].(float64) != 300 || !strings.Contains(m["warning"].(string), "300 g") {
		t.Fatalf("stored/warning %v %v", m["stored_batch_grams"], m["warning"])
	}
	m2 := runJSON(t, "recipes", "create", "--name", "ZZ PP Test plain", "--ingredient", "500:200")
	if _, warned := m2["warning"]; warned || m2["stored_batch_grams"].(float64) != 200 {
		t.Fatalf("plain recipe %v", m2)
	}
	rid2 := int64(m2["id"].(float64))
	if !strings.Contains(wantExit(t, 0, "recipes", "list", "--json"), "ZZ PP Test rice") {
		t.Fatal("recipe not listed")
	}
	show := runJSON(t, "recipes", "show", itoa(rid))
	if show["stored_batch_grams"].(float64) != 300 || show["raw_ingredient_grams"].(float64) != 400 {
		t.Fatalf("show %v", show)
	}
	wantExit(t, 3, "recipes", "show", itoa(id)) // a food is not a recipe
	if out, _ := runCLI(t, "recipes", "edit", itoa(rid)); strings.Contains(out, "add_food") {
		t.Fatal("recipes edit should not exist")
	}

	// read-only refuses every write before any request
	t.Setenv(cronometer.ReadOnlyEnv, "1")
	n := fm.adds
	wantExit(t, 2, "foods", "custom", "create", "--name", "ZZ PP Test ro", "--kcal", "1")
	wantExit(t, 2, "recipes", "create", "--name", "ZZ PP Test ro", "--ingredient", "500:10")
	wantExit(t, 2, "foods", "custom", "edit", itoa(id), "--kcal", "1")
	wantExit(t, 2, "recipes", "delete", itoa(rid), "--yes")
	wantExit(t, 2, "recipes", "retire", itoa(rid), "--yes")
	wantExit(t, 2, "foods", "custom", "retire", itoa(id), "--yes")
	wantExit(t, 0, "foods", "custom", "list")
	if fm.adds != n {
		t.Fatal("write sent in read-only mode")
	}
	t.Setenv(cronometer.ReadOnlyEnv, "")

	// retire needs --yes and only accepts your own ids of the right kind,
	// checked against the web findMyFoods list; the mobile session is not
	// used (it may be dead).
	wantExit(t, 2, "recipes", "retire", itoa(rid))
	wantExit(t, 3, "foods", "custom", "retire", itoa(rid), "--yes")
	wantExit(t, 3, "recipes", "retire", itoa(id), "--yes")
	wantExit(t, 3, "recipes", "retire", "123456", "--yes")
	fm.failMyFoods = map[string]any{"result": "FAIL", "error": "Authentication Failed"}
	hits := fm.myFoodsHits
	m = runJSON(t, "recipes", "retire", itoa(rid), "--yes")
	if m["verified_gone"] != true || m["action"] != "recipe.retire" {
		t.Fatalf("%v", m)
	}
	if fm.myFoodsHits != hits {
		t.Fatal("retire read the mobile get_myfoods list")
	}
	// 'delete' stays as an alias that retires
	m = runJSON(t, "recipes", "delete", itoa(rid2), "--yes")
	if m["action"] != "recipe.retire" {
		t.Fatalf("%v", m)
	}
	m = runJSON(t, "foods", "custom", "delete", itoa(id), "--yes")
	if m["verified_gone"] != true || m["action"] != "food.retire" || len(fm.gwt.MyFoods) != 0 {
		t.Fatalf("%v %v", m, fm.gwt.MyFoods)
	}
	if len(fm.gwt.Retired) != 3 {
		t.Fatalf("retired %v", fm.gwt.Retired)
	}
	fm.failMyFoods = nil
}

func itoa(v int64) string { b, _ := json.Marshal(v); return string(b) }
