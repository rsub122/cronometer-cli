package cronometer

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// gwtReader reads a GWT-RPC response object by object, from the end of the
// token stream, the way the GWT client deserializer does. Ported from
// cphoskins/cronometer-mcp _GwtReader (MIT). Only the types the macro-target
// responses use are understood; anything else is an error, not a guess.
type gwtReader struct {
	r    *Response
	pos  int // next token index to consume (counts down)
	seen []any
}

func newReader(r *Response) *gwtReader { return &gwtReader{r: r, pos: len(r.Tokens) - 1} }

func (g *gwtReader) next() (Token, error) {
	if g.pos < 0 {
		return Token{}, fmt.Errorf("GWT parse: ran out of tokens")
	}
	t := g.r.Tokens[g.pos]
	g.pos--
	return t, nil
}

func (g *gwtReader) nextInt() (int64, error) {
	t, err := g.next()
	if err != nil {
		return 0, err
	}
	if t.IsInt() {
		return t.Int, nil
	}
	if t.IsFloat() {
		return int64(t.Float), nil
	}
	return 0, fmt.Errorf("GWT parse: expected int, got %q", t.Str)
}

func (g *gwtReader) str() (string, error) {
	ref, err := g.nextInt()
	if err != nil || ref == 0 {
		return "", err
	}
	s, _ := g.r.StringAt(ref)
	return s, nil
}

func (g *gwtReader) object() (any, error) {
	ref, err := g.nextInt()
	if err != nil {
		return nil, err
	}
	if ref == 0 {
		return nil, nil
	}
	if ref < 0 {
		idx := int(-ref - 1)
		if idx >= len(g.seen) {
			return nil, fmt.Errorf("GWT parse: bad back-reference %d", ref)
		}
		return g.seen[idx], nil
	}
	typ, ok := g.r.StringAt(ref)
	if !ok {
		return nil, fmt.Errorf("GWT parse: bad type ref %d", ref)
	}
	slot := len(g.seen)
	g.seen = append(g.seen, nil)
	v, err := g.read(strings.SplitN(typ, "/", 2)[0])
	if err != nil {
		return nil, err
	}
	g.seen[slot] = v
	return v, nil
}

func (g *gwtReader) read(typ string) (any, error) {
	short := typ[strings.LastIndex(typ, ".")+1:]
	switch {
	case typ == "java.lang.Boolean" || typ == "java.lang.Integer" || strings.HasSuffix(short, "Enum") || strings.HasSuffix(short, "$Type"):
		return g.nextInt()
	case typ == "java.lang.Double":
		t, err := g.next()
		if err != nil {
			return nil, err
		}
		v := t.Number()
		return &v, nil
	case typ == "java.util.ArrayList":
		n, err := g.nextInt()
		if err != nil {
			return nil, err
		}
		out := make([]any, 0, n)
		for i := int64(0); i < n; i++ {
			o, err := g.object()
			if err != nil {
				return nil, err
			}
			out = append(out, o)
		}
		return out, nil
	case short == "Day":
		d, err := g.nextInt()
		if err != nil {
			return nil, err
		}
		m, err := g.nextInt()
		if err != nil {
			return nil, err
		}
		y, err := g.nextInt()
		if err != nil {
			return nil, err
		}
		return fmt.Sprintf("%04d-%02d-%02d", y, m, d), nil
	case short == "DayOfWeek":
		return g.object()
	case short == "MacroSchedule":
		dow, err := g.object()
		if err != nil {
			return nil, err
		}
		tpl, err := g.object()
		if err != nil {
			return nil, err
		}
		return macroSchedule{dow: dow, tpl: tpl}, nil
	case short == "MacroTargetTemplate":
		return g.macroTargetTemplate()
	case short == "Biometric":
		return g.biometric()
	}
	return nil, fmt.Errorf("GWT parse: unexpected type %s", typ)
}

type macroSchedule struct {
	dow any
	tpl any
}

// MacroTargets is one macro target template. Nil macros are unset in Cronometer.
type MacroTargets struct {
	TemplateID   int64    `json:"template_id"`
	TemplateName string   `json:"template_name"`
	Calories     *float64 `json:"calories"`
	ProteinG     *float64 `json:"protein_g"`
	NetCarbsG    *float64 `json:"carbs_g"`
	FatG         *float64 `json:"fat_g"`
}

func asFloatPtr(v any) *float64 {
	if p, ok := v.(*float64); ok {
		return p
	}
	return nil
}

func (g *gwtReader) macroTargetTemplate() (any, error) {
	// Field order from cphoskins/cronometer-mcp, cross-checked there against
	// the saveMacroTargetTemplate payload and live templates.
	steps := make([]any, 0, 16)
	read := func(kind string) error {
		var v any
		var err error
		switch kind {
		case "obj":
			v, err = g.object()
		case "int":
			v, err = g.nextInt()
		case "str":
			v, err = g.str()
		}
		steps = append(steps, v)
		return err
	}
	for _, k := range []string{"obj", "obj", "obj", "obj", "obj", "obj", "obj", "int", "obj", "str", "int", "str", "obj", "obj"} {
		if err := read(k); err != nil {
			return nil, err
		}
	}
	t := MacroTargets{
		NetCarbsG: asFloatPtr(steps[1]),
		Calories:  asFloatPtr(steps[4]),
		FatG:      asFloatPtr(steps[5]),
		ProteinG:  asFloatPtr(steps[12]),
	}
	if id, ok := steps[8].(int64); ok {
		t.TemplateID = id
	}
	if s, ok := steps[11].(string); ok {
		t.TemplateName = s
	}
	return t, nil
}

func (g *gwtReader) done() error {
	if g.pos >= 0 {
		return fmt.Errorf("GWT parse: %d unread tokens", g.pos+1)
	}
	return nil
}

// ParseMacroTargets parses getDailyMacroTargetTemplate.
func ParseMacroTargets(r *Response) (MacroTargets, error) {
	g := newReader(r)
	v, err := g.object()
	if err != nil {
		return MacroTargets{}, err
	}
	if err := g.done(); err != nil {
		return MacroTargets{}, err
	}
	t, ok := v.(MacroTargets)
	if !ok {
		return MacroTargets{}, fmt.Errorf("GWT parse: expected MacroTargetTemplate")
	}
	return t, nil
}

// ParseMacroTemplates parses getMacroTargetTemplates.
func ParseMacroTemplates(r *Response) ([]MacroTargets, error) {
	g := newReader(r)
	v, err := g.object()
	if err != nil {
		return nil, err
	}
	if err := g.done(); err != nil {
		return nil, err
	}
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("GWT parse: expected list of MacroTargetTemplate")
	}
	out := make([]MacroTargets, 0, len(list))
	for _, item := range list {
		if t, ok := item.(MacroTargets); ok {
			out = append(out, t)
		}
	}
	return out, nil
}

// MacroScheduleDay is the template assigned to one weekday.
type MacroScheduleDay struct {
	DayOfWeek int64  `json:"day_of_week"`
	DayName   string `json:"day_name"`
	MacroTargets
}

var dowNames = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// ParseMacroSchedules parses getAllMacroSchedules (0=Sunday..6=Saturday).
func ParseMacroSchedules(r *Response) ([]MacroScheduleDay, error) {
	g := newReader(r)
	v, err := g.object()
	if err != nil {
		return nil, err
	}
	if err := g.done(); err != nil {
		return nil, err
	}
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("GWT parse: expected list of MacroSchedule")
	}
	var out []MacroScheduleDay
	for _, item := range list {
		ms, ok := item.(macroSchedule)
		if !ok {
			continue
		}
		d := MacroScheduleDay{}
		if n, ok := ms.dow.(int64); ok {
			d.DayOfWeek = n
		}
		if d.DayOfWeek >= 0 && int(d.DayOfWeek) < len(dowNames) {
			d.DayName = dowNames[d.DayOfWeek]
		}
		if t, ok := ms.tpl.(MacroTargets); ok {
			d.MacroTargets = t
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DayOfWeek < out[j].DayOfWeek })
	return out, nil
}

// DiaryGroup is one of the account's diary group slots (DG01..DG08).
type DiaryGroup struct {
	WireIndex   int    `json:"wire_index"`
	SettingsKey string `json:"settings_key"`
	Name        string `json:"name"`
	Enabled     bool   `json:"enabled"`
	Source      string `json:"source,omitempty"` // "settings" or "default"
	// DeviceData marks the group the account's "device data goes to"
	// setting (DIDEVIMP) points at, when that setting is present.
	DeviceData bool `json:"device_data,omitempty"`
}

// DiaryGroupLayout is everything the authenticate settings map says about
// the account's diary groups.
type DiaryGroupLayout struct {
	// Groups are the DGnn slots found in the settings (wire index = nn-1).
	Groups []DiaryGroup
	// Unreadable lists DGnn keys that appear in the settings but whose
	// value could not be read; writes must refuse rather than guess.
	Unreadable []string
	// DeviceGroup is DIDEVIMP (0-based wire index), when present.
	DeviceGroup *int
}

// ParseDiaryGroups reads DGnn / DGnnON from the settings map carried by the
// authenticate response. The value token precedes its key by two positions.
func ParseDiaryGroups(r *Response) []DiaryGroup { return ParseDiaryGroupLayout(r).Groups }

// ParseDiaryGroupLayout is ParseDiaryGroups plus the unreadable-key and
// DIDEVIMP checks. A slot whose DGnnON key is missing counts as enabled
// (Cronometer only stores the flag once it has been toggled).
func ParseDiaryGroupLayout(r *Response) DiaryGroupLayout {
	refOf := map[string]int64{}
	for i, s := range r.Strings {
		if _, ok := refOf[s]; !ok {
			refOf[s] = int64(i + 1)
		}
	}
	present := func(key string) bool { _, ok := refOf[key]; return ok }
	valueFor := func(key string) (string, bool) {
		ref, ok := refOf[key]
		if !ok {
			return "", false
		}
		for i, t := range r.Tokens {
			if t.IsInt() && t.Int == ref {
				if i < 2 || !r.Tokens[i-2].IsInt() {
					return "", false
				}
				return r.StringAt(r.Tokens[i-2].Int)
			}
		}
		return "", false
	}
	var out DiaryGroupLayout
	for slot := 1; slot <= 8; slot++ {
		key := fmt.Sprintf("DG%02d", slot)
		name, ok := valueFor(key)
		if !ok {
			if present(key) {
				out.Unreadable = append(out.Unreadable, key)
			}
			continue
		}
		if strings.TrimSpace(name) == "" {
			out.Unreadable = append(out.Unreadable, key)
			continue
		}
		enabled := true
		if on, ok := valueFor(key + "ON"); ok {
			enabled = strings.EqualFold(strings.TrimSpace(on), "true")
		} else if present(key + "ON") {
			out.Unreadable = append(out.Unreadable, key+"ON")
		}
		out.Groups = append(out.Groups, DiaryGroup{WireIndex: slot - 1, SettingsKey: key, Name: name, Enabled: enabled, Source: "settings"})
	}
	if v, ok := ParseSettings(r, "DIDEVIMP")["DIDEVIMP"]; ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 && n <= 7 {
			out.DeviceGroup = &n
			for i := range out.Groups {
				if out.Groups[i].WireIndex == n {
					out.Groups[i].DeviceData = true
				}
			}
		} else {
			out.Unreadable = append(out.Unreadable, "DIDEVIMP")
		}
	}
	return out
}

// FoodMeasure is one serving measure for a food.
type FoodMeasure struct {
	MeasureID   int64   `json:"measure_id"`
	Amount      float64 `json:"amount"`
	Description string  `json:"description"`
	WeightGrams float64 `json:"weight_grams"`
}

// FoodNames returns the human strings in a legacy getFood response (getFood was removed upstream 2026-12-05; kept for old captures) (food name,
// source, measure names); useful context alongside the parsed measures.
func FoodNames(r *Response) []string {
	var out []string
	for _, s := range r.Strings {
		if s != "" && !isTypeString(s) {
			out = append(out, s)
		}
	}
	return out
}

func hasUpper(s string) bool {
	for _, c := range s {
		if c >= 'A' && c <= 'Z' {
			return true
		}
	}
	return false
}

func isAlnum(s string) bool {
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// RepeatItem is one recurring food entry.
type RepeatItem struct {
	RepeatItemID int64    `json:"repeat_item_id"`
	FoodName     string   `json:"food_name"`
	FoodSourceID int64    `json:"food_source_id"`
	FoodID       int64    `json:"food_id"`
	Quantity     float64  `json:"quantity"`
	DaysOfWeek   []*int64 `json:"days_of_week"`
}

// ParseRepeatedItems ports cphoskins/cronometer-mcp _parse_repeated_items
// (read back to front: ArrayList ref, count, then each RepeatItem).
func ParseRepeatedItems(r *Response) []RepeatItem {
	rev := make([]Token, len(r.Tokens))
	for i, t := range r.Tokens {
		rev[len(r.Tokens)-1-i] = t
	}
	at := func(i int) (Token, bool) {
		if i < 0 || i >= len(rev) {
			return Token{}, false
		}
		return rev[i], true
	}
	var out []RepeatItem
	i := 1
	cnt, ok := at(i)
	if !ok || !cnt.IsInt() || cnt.Int < 0 {
		return nil
	}
	i++
	for k := int64(0); k < cnt.Int; k++ {
		i++ // RepeatItem type ref
		q, ok := at(i)
		if !ok {
			return out
		}
		i++
		i++ // flag
		dc, ok := at(i)
		if !ok || !dc.IsInt() {
			return out
		}
		i++
		item := RepeatItem{Quantity: q.Number()}
		for d := int64(0); d < dc.Int; d++ {
			t, ok := at(i)
			if !ok {
				return out
			}
			if t.IsInt() && t.Int < 0 {
				item.DaysOfWeek = append(item.DaysOfWeek, nil)
				i++
				continue
			}
			i++
			v, ok := at(i)
			if !ok {
				return out
			}
			n := v.Int
			item.DaysOfWeek = append(item.DaysOfWeek, &n)
			i++
		}
		i++ // unknown
		if t, ok := at(i); ok && t.IsInt() {
			item.FoodName, _ = r.StringAt(t.Int)
		}
		i++
		i++ // flag (not the diary group)
		ids := make([]int64, 3)
		for j := range ids {
			t, ok := at(i)
			if !ok {
				return out
			}
			ids[j] = t.Int
			i++
		}
		item.RepeatItemID, item.FoodSourceID, item.FoodID = ids[0], ids[1], ids[2]
		i++ // trailing
		out = append(out, item)
	}
	return out
}
