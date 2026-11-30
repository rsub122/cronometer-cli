package cronometer

// Custom food and recipe writes on the mobile API. Payload shapes
// (add_food body, nutrient ids incl. the negative mirror rows, per-100g
// scaling, weight-based recipe measures, get_foods batch lookup) are ported
// from atticoos/cronometer-mcp (MIT License, Copyright (c) 2026 Atticus
// White), packages/cronometer-client/src/mobile.ts. See NOTICE.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Nutrient ids used by custom foods.
const (
	NutEnergy       = 208
	NutProtein      = 203
	NutFat          = 204
	NutCarbs        = 205
	NutFiber        = 291
	NutSugar        = 269
	NutSodium       = 307
	NutSaturatedFat = 606
	NutTransFat     = 605
	NutNetCarbs     = -1205
)

// OzGrams matches the "oz" measure Cronometer attaches to recipes.
const OzGrams = 28.3495231

// requestV2 sends an authenticated v2 POST. write=true calls are refused
// under CRONOMETER_READ_ONLY.
func (m *MobileClient) requestV2(ctx context.Context, s *MobileSession, endpoint string, payload map[string]any, write bool) (map[string]any, error) {
	if write && ReadOnlyMode() {
		return nil, fmt.Errorf("%w: refusing mobile %s (%s is set)", ErrReadOnly, endpoint, ReadOnlyEnv)
	}
	id, tok := s.UserID, s.SessionKey
	body := map[string]any{}
	for k, v := range payload {
		body[k] = v
	}
	body["auth"] = newMobileAuth(&id, &tok)
	body["lastSeen"] = 0
	if _, ok := body["config"]; !ok {
		body["config"] = map[string]int{"call_version": 1}
	}
	data, status, err := m.post(ctx, endpoint, body)
	if status == 401 || status == 403 {
		return nil, &MobileLoginError{Kind: "session", Message: "rejected", Step: endpoint, Status: status}
	}
	if err != nil {
		return nil, err
	}
	if status >= 400 {
		return nil, &MobileAPIError{Endpoint: endpoint, Status: status, Message: sanitizeServerMessage(data, "")}
	}
	if r, _ := data["result"].(string); r == "FAIL" || r == "FAILURE" {
		return nil, classifyMobileFail(endpoint, status, data)
	}
	return data, nil
}

// MobileAPIError is a sanitized non-auth mobile API failure.
type MobileAPIError struct {
	Endpoint string
	Status   int
	Message  string
	// Rejected is true when Cronometer answered result=FAIL: the request
	// reached the server and was refused, so resending it unchanged will
	// fail the same way.
	Rejected bool
}

func (e *MobileAPIError) Error() string {
	if e.Rejected {
		return fmt.Sprintf("cronometer mobile %s rejected the request (HTTP %d): %s (change the request before retrying; the session is fine)", e.Endpoint, e.Status, e.Message)
	}
	return fmt.Sprintf("cronometer mobile %s failed (HTTP %d): %s", e.Endpoint, e.Status, e.Message)
}

// MyFoodItem is one row of get_myfoods (foods or recipes).
type MyFoodItem struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"` // food | recipe
	Measures int    `json:"measures,omitempty"`
}

// MyFoods lists the user's custom foods and recipes.
func (m *MobileClient) MyFoods(ctx context.Context, s *MobileSession) (foods, recipes []MyFoodItem, err error) {
	data, err := m.requestV2(ctx, s, "/api/v2/get_myfoods", map[string]any{"config": map[string]int{"call_version": 2}}, false)
	if err != nil {
		return nil, nil, err
	}
	return parseMyFoods(data["foods"], "food"), parseMyFoods(data["recipes"], "recipe"), nil
}

func parseMyFoods(v any, kind string) []MyFoodItem {
	arr, _ := v.([]any)
	out := make([]MyFoodItem, 0, len(arr))
	for _, it := range arr {
		r, ok := it.(map[string]any)
		if !ok {
			continue
		}
		id, ok := asInt64(firstOf(r, "id", "foodId"))
		if !ok {
			continue
		}
		name, _ := firstOf(r, "name", "foodName").(string)
		row := MyFoodItem{ID: id, Name: name, Kind: kind}
		if ms, ok := r["measures"].([]any); ok {
			row.Measures = len(ms)
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func firstOf(r map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := r[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

// GetFoods batch-fetches full food documents.
func (m *MobileClient) GetFoods(ctx context.Context, s *MobileSession, ids []int64) ([]map[string]any, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	data, err := m.requestV2(ctx, s, "/api/v2/get_foods", map[string]any{"ids": ids}, false)
	if err != nil {
		return nil, err
	}
	arr, _ := data["foods"].([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, it := range arr {
		if r, ok := it.(map[string]any); ok {
			out = append(out, r)
		}
	}
	return out, nil
}

// GetFood fetches one food document.
func (m *MobileClient) GetFood(ctx context.Context, s *MobileSession, id int64) (map[string]any, error) {
	fs, err := m.GetFoods(ctx, s, []int64{id})
	if err != nil {
		return nil, err
	}
	for _, f := range fs {
		if fid, ok := asInt64(f["id"]); ok && fid == id {
			return f, nil
		}
	}
	return nil, &MobileAPIError{Endpoint: "/api/v2/get_foods", Status: 200, Message: fmt.Sprintf("food %d not returned", id)}
}

// CustomFoodInput is per-serving nutrition for a custom food.
type CustomFoodInput struct {
	Name          string            `json:"name"`
	ServingName   string            `json:"serving_name"`
	ServingGrams  float64           `json:"serving_g"`
	Calories      float64           `json:"kcal"`
	ProteinG      float64           `json:"protein_g"`
	FatG          float64           `json:"fat_g"`
	CarbsG        float64           `json:"carbs_g"`
	FiberG        float64           `json:"fiber_g"`
	SugarG        float64           `json:"sugar_g"`
	SodiumMg      float64           `json:"sodium_mg"`
	SaturatedFatG float64           `json:"sat_fat_g"`
	Comments      string            `json:"comments,omitempty"`
	Extra         map[int64]float64 `json:"extra_nutrients,omitempty"`
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

var reservedNutrients = map[int64]bool{NutEnergy: true, NutProtein: true, NutFat: true, NutCarbs: true, NutFiber: true,
	NutSugar: true, NutSodium: true, NutSaturatedFat: true, NutNetCarbs: true, -203: true, -204: true, -205: true, -221: true}

// Validate checks a custom food input.
func (in *CustomFoodInput) Validate() error {
	if strings.TrimSpace(in.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if in.ServingGrams <= 0 {
		return fmt.Errorf("serving grams must be > 0")
	}
	for _, v := range []float64{in.Calories, in.ProteinG, in.FatG, in.CarbsG, in.FiberG, in.SugarG, in.SodiumMg, in.SaturatedFatG} {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("nutrient amounts must be >= 0")
		}
	}
	if in.FiberG > in.CarbsG {
		return fmt.Errorf("fiber (%g g) cannot exceed carbs (%g g)", in.FiberG, in.CarbsG)
	}
	for id := range in.Extra {
		if reservedNutrients[id] {
			return fmt.Errorf("extra nutrient %d is already covered by a named flag", id)
		}
	}
	return nil
}

// CustomFoodNutrients converts per-serving input to Cronometer's per-100g rows.
func CustomFoodNutrients(in CustomFoodInput) []map[string]any {
	scale := 100 / in.ServingGrams
	net := math.Max(0, in.CarbsG-in.FiberG)
	rows := []struct {
		id  int64
		amt float64
	}{
		{NutEnergy, in.Calories}, {NutProtein, in.ProteinG}, {NutFat, in.FatG}, {NutCarbs, in.CarbsG},
		{NutFiber, in.FiberG}, {NutSugar, in.SugarG}, {NutSodium, in.SodiumMg}, {NutSaturatedFat, in.SaturatedFatG},
		{-203, in.ProteinG}, {-204, in.FatG}, {-205, in.CarbsG}, {-221, 0}, {NutNetCarbs, net},
	}
	out := make([]map[string]any, 0, len(rows)+len(in.Extra))
	for _, r := range rows {
		out = append(out, map[string]any{"amount": round2(r.amt * scale), "id": r.id})
	}
	ids := make([]int64, 0, len(in.Extra))
	for id := range in.Extra {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		out = append(out, map[string]any{"amount": round2(in.Extra[id] * scale), "id": id})
	}
	return out
}

// CustomFoodDoc builds the add_food data document. id=0 creates.
func CustomFoodDoc(in CustomFoodInput, id int64) map[string]any {
	sn := in.ServingName
	if sn == "" {
		sn = "1 serving"
	}
	var comments any
	if in.Comments != "" {
		comments = in.Comments
	}
	return map[string]any{
		"alternateId": nil, "category": 0, "comments": comments, "defaultMeasureId": 0, "foodTags": []any{},
		"id": id, "labelType": "AMERICAN_2016",
		// The spec's add_food note: the first measure is the user serving and
		// the app appends g and oz Weight measures. The g measure is what
		// recipes need to use this food as a by-weight ingredient.
		"measures": []any{
			map[string]any{"amount": 1, "id": 0, "name": sn, "type": "Atomic", "value": in.ServingGrams},
			map[string]any{"amount": 1, "id": 0, "name": "g", "type": "Weight", "value": 1},
			map[string]any{"amount": 1, "id": 0, "name": "oz", "type": "Weight", "value": OzGrams},
		},
		"name":      in.Name,
		"nutrients": CustomFoodNutrients(in),
		"owner":     nil, "properties": map[string]any{}, "retired": nil, "source": nil,
	}
}

// RecipeIngredient is one recipe line, by weight.
type RecipeIngredient struct {
	FoodID    int64   `json:"food_id"`
	Grams     float64 `json:"grams"`
	MeasureID *int64  `json:"measure_id,omitempty"`
}

// RecipeInput describes a weight-based recipe.
type RecipeInput struct {
	Name         string             `json:"name"`
	Ingredients  []RecipeIngredient `json:"ingredients"`
	ServingName  string             `json:"serving_name,omitempty"`
	ServingGrams float64            `json:"serving_g,omitempty"` // 0 = whole batch
	Comments     string             `json:"comments,omitempty"`
}

// RecipePlan is the computed recipe document plus a summary.
type RecipePlan struct {
	Doc          map[string]any     `json:"-"`
	RawGrams     float64            `json:"raw_grams"`
	BatchGrams   float64            `json:"batch_grams"`
	ServingGrams float64            `json:"serving_grams"`
	Ingredients  int                `json:"ingredients"`
	PerServing   map[string]float64 `json:"per_serving"`
}

func (in *RecipeInput) Validate() error {
	if strings.TrimSpace(in.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if len(in.Ingredients) == 0 {
		return fmt.Errorf("a recipe needs at least one ingredient")
	}
	for _, ig := range in.Ingredients {
		if ig.FoodID <= 0 || !(ig.Grams > 0) {
			return fmt.Errorf("each ingredient needs a food id and grams > 0 (got %d:%g)", ig.FoodID, ig.Grams)
		}
	}
	if in.ServingGrams < 0 {
		return fmt.Errorf("serving grams must be >= 0")
	}
	return nil
}

// GramMeasureID returns the food's plain 1 g measure id, if it has one.
func GramMeasureID(food map[string]any) (int64, bool) {
	if ms, ok := food["measures"].([]any); ok {
		for _, m := range ms {
			r, _ := m.(map[string]any)
			if r == nil {
				continue
			}
			if r["name"] == "g" && r["value"] == 1.0 {
				if id, ok := asInt64(r["id"]); ok {
					return id, true
				}
			}
		}
	}
	return 0, false
}

func primaryTranslationID(food map[string]any) int64 {
	if ts, ok := food["translations"].([]any); ok && len(ts) > 0 {
		if r, ok := ts[0].(map[string]any); ok {
			if id, ok := asInt64(r["translationId"]); ok {
				return id
			}
		}
	}
	return 0
}

// BuildRecipe resolves ingredient foods (already fetched) into an add_food
// document. Cronometer stores recipe nutrients per 100 g of the batch and
// recomputes both the nutrients and the "full recipe" weight server-side, so
// the plan here is an estimate; read the stored food back for the truth.
func BuildRecipe(in RecipeInput, foods []map[string]any, id int64) (*RecipePlan, error) {
	byID := map[int64]map[string]any{}
	for _, f := range foods {
		if fid, ok := asInt64(f["id"]); ok {
			byID[fid] = f
		}
	}
	var missing, noGram []string
	for _, ig := range in.Ingredients {
		f := byID[ig.FoodID]
		if f == nil {
			missing = append(missing, fmt.Sprint(ig.FoodID))
			continue
		}
		if _, ok := GramMeasureID(f); !ok && ig.MeasureID == nil {
			noGram = append(noGram, fmt.Sprint(ig.FoodID))
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("ingredient food ids not found: %s", strings.Join(missing, ", "))
	}
	if len(noGram) > 0 {
		// A non-gram measure makes Cronometer count the line in that unit,
		// which skews the recipe weight (seen live 2026-11-09).
		return nil, fmt.Errorf("ingredient foods with no 1 g measure: %s; add a g measure to it in the Cronometer app first", strings.Join(noGram, ", "))
	}
	raw := 0.0
	totals := map[int64]float64{}
	rows := make([]any, 0, len(in.Ingredients))
	for _, ig := range in.Ingredients {
		f := byID[ig.FoodID]
		mid, _ := GramMeasureID(f)
		if ig.MeasureID != nil {
			mid = *ig.MeasureID
		}
		rows = append(rows, map[string]any{"foodId": ig.FoodID, "grams": ig.Grams, "id": 0, "measureId": mid,
			"translationId": primaryTranslationID(f), "value": ig.Grams})
		raw += ig.Grams
		ns, _ := f["nutrients"].([]any)
		for _, n := range ns {
			r, _ := n.(map[string]any)
			nid, ok1 := asInt64(r["id"])
			amt, ok2 := r["amount"].(float64)
			if ok1 && ok2 {
				totals[nid] += amt * ig.Grams / 100
			}
		}
	}
	// Cronometer recomputes the batch weight itself (no yield field); the
	// raw ingredient total is what we send and what the estimate uses.
	batch := raw
	serving := in.ServingGrams
	if serving <= 0 {
		serving = batch
	}
	scale := 100 / batch
	ids := make([]int64, 0, len(totals))
	for nid := range totals {
		ids = append(ids, nid)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	nuts := make([]any, 0, len(ids))
	per := map[string]float64{}
	names := map[int64]string{NutEnergy: "kcal", NutProtein: "protein_g", NutFat: "fat_g", NutCarbs: "carbs_g", NutNetCarbs: "net_carbs_g", NutFiber: "fiber_g"}
	for _, nid := range ids {
		nuts = append(nuts, map[string]any{"amount": math.Round(totals[nid]*scale*1e6) / 1e6, "id": nid})
		if k, ok := names[nid]; ok {
			per[k] = round2(totals[nid] * serving / batch)
		}
	}
	sn := in.ServingName
	if sn == "" {
		sn = "Serving"
	}
	var comments any
	if in.Comments != "" {
		comments = in.Comments
	}
	doc := map[string]any{
		"alternateId": nil, "category": 0, "comments": comments, "defaultMeasureId": 0, "foodTags": []any{},
		"id": id, "ingredients": rows, "labelType": "AMERICAN_2016",
		"measures": []any{
			map[string]any{"amount": 1, "id": 0, "name": sn, "type": "Weight", "value": serving},
			map[string]any{"amount": 1, "id": 0, "name": "g", "type": "Weight", "value": 1},
			map[string]any{"amount": 1, "id": 0, "name": "oz", "type": "Weight", "value": OzGrams},
			map[string]any{"amount": 1, "id": 0, "name": "full recipe", "type": "Weight", "value": batch},
		},
		"name": in.Name, "nutrients": nuts, "owner": nil,
		"properties": map[string]any{"advancedServingSize": "false"}, "retired": nil, "source": nil,
	}
	return &RecipePlan{Doc: doc, RawGrams: raw, BatchGrams: batch, ServingGrams: serving, Ingredients: len(rows), PerServing: per}, nil
}

// AddFood posts an add_food document and returns the server's food id.
func (m *MobileClient) AddFood(ctx context.Context, s *MobileSession, doc map[string]any) (int64, error) {
	data, err := m.requestV2(ctx, s, "/api/v2/add_food", map[string]any{"data": doc}, true)
	if err != nil {
		return 0, err
	}
	id, ok := asInt64(data["id"])
	if !ok || id <= 0 {
		return 0, &MobileAPIError{Endpoint: "/api/v2/add_food", Status: 200, Message: "Cronometer did not return a food id"}
	}
	return id, nil
}

// RenderMobileRequest returns the JSON body that would be sent, with the auth
// block's token replaced by a placeholder (for --dry-run).
func RenderMobileRequest(endpoint string, payload map[string]any) string {
	body := map[string]any{}
	for k, v := range payload {
		body[k] = v
	}
	tok := "SESSION_KEY_NOT_SHOWN"
	var uid int64
	body["auth"] = newMobileAuth(&uid, &tok)
	body["lastSeen"] = 0
	if _, ok := body["config"]; !ok {
		body["config"] = map[string]int{"call_version": 1}
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(body)
	return "POST " + DefaultMobileBaseURL + endpoint + "\n" + strings.TrimRight(buf.String(), "\n")
}
