package cronometer

import (
	"fmt"
	"strings"
)

// Decoders written against live response shapes (sanitized copies of those
// shapes are in cronometer_test.go).

// ------------------------------------------------------------ macro targets

// ParseDailyMacroTargets parses getDailyMacroTargetTemplate. Cronometer
// answers //OK[0,[],0,7] (a null object) when no macro target template is
// assigned to the day, which is the normal state for accounts that never
// created templates; that returns (nil, nil).
func ParseDailyMacroTargets(r *Response) (*MacroTargets, error) {
	g := newReader(r)
	v, err := g.object()
	if err != nil {
		return nil, err
	}
	if err := g.done(); err != nil {
		return nil, err
	}
	if v == nil {
		return nil, nil
	}
	t, ok := v.(MacroTargets)
	if !ok {
		return nil, fmt.Errorf("GWT parse: expected MacroTargetTemplate")
	}
	return &t, nil
}

// ------------------------------------------------------------ settings map

// ParseSettings reads String->String entries of the user settings HashMap in
// the authenticate response. Each entry is serialized as
// <String type ref> <key ref> <String type ref> <value ref>, read back to
// front, so a value's string ref sits two tokens before its key's ref.
// Only the requested keys are returned.
func ParseSettings(r *Response, keys ...string) map[string]string {
	strType := r.TypeIndex(func(s string) bool { return strings.HasPrefix(s, "java.lang.String/") })
	out := map[string]string{}
	for _, key := range keys {
		ref := int64(0)
		for i, s := range r.Strings {
			if s == key {
				ref = int64(i + 1)
				break
			}
		}
		if ref == 0 {
			continue
		}
		for i, t := range r.Tokens {
			if !t.IsInt() || t.Int != ref || i < 2 || i+1 >= len(r.Tokens) {
				continue
			}
			// key must be preceded (in reading order) by a String type ref,
			// and the value by another.
			if strType != 0 && (!r.Tokens[i+1].IsInt() || r.Tokens[i+1].Int != strType) {
				continue
			}
			if strType != 0 && (!r.Tokens[i-1].IsInt() || r.Tokens[i-1].Int != strType) {
				continue
			}
			if v, ok := r.StringAt(r.Tokens[i-2].Int); ok && r.Tokens[i-2].IsInt() {
				out[key] = v
			}
			break
		}
	}
	return out
}

// MacroRatioKeys are the settings keys holding the account's macro split
// (percent of calories) and diet preset.
var MacroRatioKeys = []string{"macroProtein", "macroCarbs", "macroLipids", "macro.keto.level", "macroIndex"}

// FixedTargetKeys are the preferences behind "fixed amounts" macro targets
// (macroIndex 0) and the energy-target inputs, as the web app's target editor
// reads and writes them (setUserPreference).
var FixedTargetKeys = []string{"targets.fixed.protein", "targets.fixed.protein.max", "targets.fixed.fats", "targets.fixed.fats.max",
	"targets.fixed.net.carbs", "targets.fixed.net.carbs.max", "targets.fixed.total.carbs", "targets.fixed.total.carbs.max",
	"targets.macros.netcarbs", "targets.include.exercises", "bmr", "calories.activity", "calories.activity.custom", "calories.goal",
	"use.thermic.effect.food"}

// ------------------------------------------------------------ biometrics

// Biometric is one entry from getRecentBiometrics.
type Biometric struct {
	BiometricID string  `json:"biometric_id"`
	MetricID    int64   `json:"metric_id"`
	UnitID      int64   `json:"unit_id"`
	Metric      string  `json:"metric,omitempty"`
	Unit        string  `json:"unit,omitempty"`
	Value       float64 `json:"value"`
	Date        string  `json:"date"`
	Flags       int64   `json:"flags"`
	Composite   string  `json:"composite,omitempty"`
}

// biometric reads com.cronometer.shared.biometrics.Biometric. Field order
// (reading order) was derived from the addBiometric request body in
// cphoskins/cronometer-mcp and confirmed against live responses: value,
// Day, <obj>, id (GWT long), composite JSON, int, int, flags, int, int,
// <obj, an Integer>, int, int, metric id, user id.
func (g *gwtReader) biometric() (any, error) {
	b := Biometric{}
	t, err := g.next()
	if err != nil {
		return nil, err
	}
	b.Value = t.Number()
	day, err := g.object()
	if err != nil {
		return nil, err
	}
	if s, ok := day.(string); ok {
		b.Date = s
	}
	if _, err := g.object(); err != nil {
		return nil, err
	}
	if b.BiometricID, err = g.long(); err != nil {
		return nil, err
	}
	if b.Composite, err = g.str(); err != nil {
		return nil, err
	}
	if b.Composite == "{}" {
		b.Composite = ""
	}
	ints := make([]int64, 0, 8)
	for _, kind := range []string{"int", "int", "int", "int", "int", "obj", "int", "int", "int", "int"} {
		if kind == "obj" {
			if _, err := g.object(); err != nil {
				return nil, err
			}
			continue
		}
		v, err := g.nextInt()
		if err != nil {
			return nil, err
		}
		ints = append(ints, v)
	}
	// v0.2: field 5 is the metric id and field 13 the unit id (confirmed
	// against getMetrics: Weight=1 with units kg=1/lbs=2; Body Fat=8 with %=13).
	b.Flags = ints[2]
	b.MetricID = ints[0]
	b.UnitID = ints[7]
	return b, nil
}

// long reads a GWT long, serialized as a quoted base64 string.
func (g *gwtReader) long() (string, error) {
	t, err := g.next()
	if err != nil {
		return "", err
	}
	if t.IsStr() {
		return t.Str, nil
	}
	return fmt.Sprint(int64(t.Number())), nil
}

// ParseRecentBiometrics parses getRecentBiometrics (an ArrayList of
// Biometric).
func ParseRecentBiometrics(r *Response) ([]Biometric, error) {
	g := newReader(r)
	v, err := g.object()
	if err != nil {
		return nil, err
	}
	if err := g.done(); err != nil {
		return nil, err
	}
	if v == nil {
		return []Biometric{}, nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("GWT parse: expected list of Biometric")
	}
	out := make([]Biometric, 0, len(list))
	for _, item := range list {
		if b, ok := item.(Biometric); ok {
			out = append(out, b)
		}
	}
	return out, nil
}

// KnownMetricNames maps metric ids confirmed by cross-referencing
// getRecentBiometrics with the biometrics export. Used only when the
// export lookup cannot name an entry.
var KnownMetricNames = map[int64]string{1: "Weight", 3: "Heart Rate", 6: "Blood Glucose", 8: "Body Fat"}

// ------------------------------------------------------------ foods

// ParseFoodMeasures extracts the serving measures from a legacy getFood response (removed upstream 2026-12-05).
// A Measure is serialized (reading order) as: amount (double), int,
// food source id, int, measure id, int, description ref, translations
// (HashMap), Measure$Type (enum), weight in grams (double). Measures are
// located by their type ref followed by the food source id three tokens
// later, which rules out stray small integers that equal the type ref.
func ParseFoodMeasures(r *Response, foodSourceID int64) []FoodMeasure {
	mIdx := r.TypeIndex(func(s string) bool {
		return strings.Contains(s, ".Measure/") && !strings.HasPrefix(s, "[")
	})
	if mIdx == 0 {
		return nil
	}
	toks := r.Tokens
	isInt := func(i int) bool { return i >= 0 && i < len(toks) && toks[i].IsInt() }
	var out []FoodMeasure
	for i := len(toks) - 1; i >= 9; i-- {
		if !isInt(i) || toks[i].Int != mIdx {
			continue
		}
		if !isInt(i-3) || (foodSourceID != 0 && toks[i-3].Int != foodSourceID) || !isInt(i-5) || !isInt(i-7) {
			continue
		}
		desc, ok := r.StringAt(toks[i-7].Int)
		if !ok || isTypeString(desc) {
			continue
		}
		m := FoodMeasure{
			MeasureID:   toks[i-5].Int,
			Amount:      toks[i-1].Number(),
			Description: desc,
		}
		j := i - 8
		// translations HashMap: new (type, size, entries) or back-ref/null.
		if isInt(j) && toks[j].Int > 0 {
			if !isInt(j-1) || toks[j-1].Int != 0 {
				m.WeightGrams = -1 // non-empty map: layout not decoded
				out = append(out, m)
				continue
			}
			j -= 2
		} else {
			j--
		}
		// Measure$Type enum: new (type, ordinal) or back-ref.
		if isInt(j) && toks[j].Int > 0 {
			j -= 2
		} else {
			j--
		}
		if j >= 0 && !toks[j].IsStr() {
			m.WeightGrams = float64(int64(toks[j].Number()*100+0.5)) / 100
		}
		out = append(out, m)
	}
	return out
}

// FoodDisplayName returns the English display name from a legacy getFood response
// (the string after "en","English",<flag url>), falling back to the first
// human string.
func FoodDisplayName(r *Response) string {
	for i := 0; i+3 < len(r.Strings); i++ {
		if r.Strings[i] == "en" && r.Strings[i+1] == "English" && strings.HasPrefix(r.Strings[i+2], "http") {
			return r.Strings[i+3]
		}
	}
	for _, s := range r.Strings {
		if s != "" && !isTypeString(s) {
			return s
		}
	}
	return ""
}
