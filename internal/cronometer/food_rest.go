package cronometer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

// FoodRoute is the REST route the web app reads one food from. Cronometer
// removed the getFood GWT-RPC around 2026-12-05 (calls answer
// IncompatibleRemoteServiceException on the current build); the web app now
// fetches food details here with the same session cookies as food search.
const FoodRoute = "/api/v3/food/%d"

// Food is one food's detail as the CLI uses it: names, measures and the
// per-100 g nutrient amounts.
type Food struct {
	ID               int64     `json:"food_id"`
	Name             string    `json:"name"`
	Names            []string  `json:"names,omitempty"`
	Source           string    `json:"source,omitempty"`
	FoodType         string    `json:"food_type,omitempty"`
	DefaultMeasureID int64     `json:"default_measure_id,omitempty"`
	Measures         []Measure `json:"measures"`
	// Per100g maps nutrient id to the amount in 100 g of the food. The REST
	// answer is per 100 g (verified live 2026-12-07: NCCDB kiwi lists 61 kcal,
	// Water lists 100 g water). HasNutrients is false when the answer had no
	// nutrient list at all; then nothing may be read as 0.
	Per100g      map[int64]float64 `json:"-"`
	HasNutrients bool              `json:"-"`
}

// EnglishNames returns the display name and the other English names,
// de-duplicated, display name first.
func (f *Food) EnglishNames() []string {
	if f == nil {
		return nil
	}
	return f.Names
}

// NutrientPer100g is the amount of a nutrient in 100 g of the food. A food
// with a nutrient list but no entry for a nutrient has none of it (0, true).
func (f *Food) NutrientPer100g(nutrientID int64) (float64, bool) {
	if f == nil || !f.HasNutrients {
		return 0, false
	}
	return f.Per100g[nutrientID], true
}

// ServingNutrient is the amount of a nutrient in grams g of the food.
func (f *Food) ServingNutrient(nutrientID int64, grams float64) (float64, bool) {
	per100, ok := f.NutrientPer100g(nutrientID)
	if !ok {
		return 0, false
	}
	return per100 * grams / 100, true
}

type restFood struct {
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	Source           string `json:"source"`
	FoodType         string `json:"foodType"`
	DefaultMeasureID int64  `json:"defaultMeasureId"`
	Measures         []struct {
		ID      int64   `json:"id"`
		Name    string  `json:"name"`
		Value   float64 `json:"value"`
		Amount  float64 `json:"amount"`
		Derived bool    `json:"derived"`
	} `json:"measures"`
	Nutrients *[]struct {
		ID     int64    `json:"id"`
		Amount *float64 `json:"amount"`
	} `json:"nutrients"`
	Translations []struct {
		Name         string `json:"name"`
		LanguageCode string `json:"languageCode"`
	} `json:"translations"`
}

// ErrFoodShape means the REST food answer did not have the expected shape.
var ErrFoodShape = errors.New("unexpected food detail response")

// ParseFood decodes a GET /api/v3/food/{id} answer. A measure's "value" is
// the weight in grams of "amount" units (live: "mL" value 100 amount 100).
// Derived measures are left out (computed by the web app, not stored food
// measures), as are measures with no id or no positive weight.
func ParseFood(body []byte) (*Food, error) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || trimmed == "null" {
		return nil, ErrFoodNotFound
	}
	if !strings.HasPrefix(trimmed, "{") {
		return nil, fmt.Errorf("%w: not a JSON object", ErrFoodShape)
	}
	var rf restFood
	if err := json.Unmarshal(body, &rf); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFoodShape, err)
	}
	if rf.ID <= 0 {
		return nil, fmt.Errorf("%w: no food id", ErrFoodShape)
	}
	f := &Food{ID: rf.ID, Name: strings.TrimSpace(rf.Name), Source: rf.Source, FoodType: rf.FoodType, DefaultMeasureID: rf.DefaultMeasureID, Measures: []Measure{}}
	seen := map[string]bool{}
	addName := func(n string) {
		n = strings.TrimSpace(n)
		if n != "" && !seen[n] {
			seen[n] = true
			f.Names = append(f.Names, n)
		}
	}
	addName(f.Name)
	for _, t := range rf.Translations {
		if strings.EqualFold(t.LanguageCode, "en") {
			addName(t.Name)
		}
	}
	for _, m := range rf.Measures {
		if m.Derived || m.ID <= 0 || m.Value <= 0 || math.IsNaN(m.Value) || math.IsInf(m.Value, 0) {
			continue
		}
		amount := m.Amount
		if amount <= 0 {
			amount = 1
		}
		f.Measures = append(f.Measures, Measure{
			ID: m.ID, Name: strings.TrimSpace(m.Name), Amount: amount, Grams: m.Value,
			GramsPerOne: m.Value / amount, Default: m.ID == rf.DefaultMeasureID,
		})
	}
	if rf.Nutrients != nil {
		f.HasNutrients = true
		f.Per100g = map[int64]float64{}
		for _, n := range *rf.Nutrients {
			if n.Amount != nil && n.ID > 0 {
				f.Per100g[n.ID] = *n.Amount
			}
		}
	}
	return f, nil
}

// Food reads one food's detail from the REST food route. 404 is
// ErrFoodNotFound (wrong kind of id, e.g. a measure id, or a deleted food);
// 401/403, or a 200 that is not JSON (an expired session lands on the login
// page), is ErrNotLoggedIn. A 5xx or network failure is retried once.
func (c *Client) Food(ctx context.Context, foodID int64) (*Food, error) {
	f, _, err := c.FoodJSON(ctx, foodID)
	return f, err
}

// FoodJSON is Food plus the raw JSON answer (for foods get --raw).
func (c *Client) FoodJSON(ctx context.Context, foodID int64) (*Food, []byte, error) {
	if c.Session == nil {
		return nil, nil, ErrNoSession
	}
	if foodID <= 0 {
		return nil, nil, fmt.Errorf("%w: food %d", ErrFoodNotFound, foodID)
	}
	u := c.BaseURL + fmt.Sprintf(FoodRoute, foodID)
	var raw []byte
	attempt := func() (*Food, error) {
		resp, body, err := c.get(ctx, u, map[string]string{"Accept": "application/json"})
		if err != nil {
			var rl *RateLimitedError
			if errors.As(err, &rl) || ctx.Err() != nil {
				return nil, err
			}
			return nil, &UnavailableError{Err: err}
		}
		switch {
		case resp.StatusCode == http.StatusNotFound:
			return nil, fmt.Errorf("%w: food %d", ErrFoodNotFound, foodID)
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			return nil, ErrNotLoggedIn
		case resp.StatusCode >= 500:
			return nil, &UnavailableError{Status: resp.StatusCode}
		case resp.StatusCode != http.StatusOK:
			return nil, fmt.Errorf("food %d: HTTP %d", foodID, resp.StatusCode)
		}
		raw = body
		if looksLikeHTML(string(body)) {
			return nil, ErrNotLoggedIn
		}
		f, err := ParseFood(body)
		if errors.Is(err, ErrFoodNotFound) {
			return nil, fmt.Errorf("%w: food %d", ErrFoodNotFound, foodID)
		}
		if err != nil {
			return nil, fmt.Errorf("food %d: %w", foodID, err)
		}
		return f, nil
	}
	f, err := attempt()
	if transient(ctx, err) {
		c.Retries++
		if c.OnReadRetry != nil {
			c.OnReadRetry("read", err)
		}
		t := time.NewTimer(readRetryDelay)
		select {
		case <-ctx.Done():
			t.Stop()
		case <-t.C:
			f, err = attempt()
		}
	}
	if err != nil {
		return nil, nil, err
	}
	c.Session.LastUsedAt = time.Now().UTC()
	return f, raw, nil
}

// MaxWireMeasureID is the largest measure id a Serving can carry: the
// measure field is a GWT int (32-bit signed). REST measure ids observed so
// far (2026-12-07) are 7-8 digits, far below it, and real diary servings
// logged by the web app carry the same ids, so they are written as is; an id
// above this would be truncated on the wire, so writers must refuse it.
const MaxWireMeasureID = math.MaxInt32

// WireSafeMeasure reports whether a measure id fits the Serving's measure
// field.
func WireSafeMeasure(id int64) bool { return id > 0 && id <= MaxWireMeasureID }
