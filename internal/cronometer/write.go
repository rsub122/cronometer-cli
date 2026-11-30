package cronometer

// Write layer (v0.2). Every request is built with the generic RPC builder and
// the type layouts generated from the live web app's serializers
// (layouts_gen.go), so field order matches what the web app itself sends.
// Method signatures come from the live CronometerService proxy. Request shapes
// for updateDiary, removeServing, addBiometric, removeMeasurement, copyDay,
// deleteFast and the repeat-item calls were cross-checked against
// cphoskins/cronometer-mcp (MIT) - see NOTICE.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	tServing   = "com.cronometer.shared.entries.models.Serving"
	tBiometric = "com.cronometer.shared.biometrics.Biometric"
	tExercise  = "com.cronometer.shared.exercise.Exercise"
	tNote      = "com.cronometer.shared.notes.Note"
	tFast      = "com.cronometer.shared.fasting.Fast"
	tAddChange = "com.cronometer.shared.entries.changes.AddEntryChange"
	tRepeat    = "com.cronometer.shared.repeatitems.RepeatItem"
	tMacroTpl  = "com.cronometer.shared.targets.models.MacroTargetTemplate"
	tList      = "java.util.List"
)

// Entry kinds and the field index of their long id / order / day.
type entryKind struct {
	Type         string
	ID, Order    int
	Day          int
	Remove, Edit string
	Add          string
}

var entryKinds = map[string]entryKind{
	"serving":   {Type: tServing, ID: 9, Order: 4, Day: 0, Remove: "removeServing", Edit: "editServing"},
	"biometric": {Type: tBiometric, ID: 3, Order: 7, Day: 1, Remove: "removeMeasurement", Edit: "editBiometric", Add: "addBiometric"},
	"exercise":  {Type: tExercise, ID: 5, Order: 11, Day: 4, Remove: "removeExercise", Edit: "editExercise", Add: "addExercise"},
	"note":      {Type: tNote, ID: 1, Order: 4, Day: 0, Remove: "removeNote", Edit: "editNote", Add: "addNote"},
}

// KindOf returns the entry kind name for a decoded object ("" if unknown).
func KindOf(o Obj) string {
	for k, v := range entryKinds {
		if v.Type == o.Type {
			return k
		}
	}
	return ""
}

// EntryID returns the GWT-base64 long id of a diary entry.
func EntryID(o Obj) string {
	k, ok := entryKinds[KindOf(o)]
	if !ok {
		return ""
	}
	s, _ := o.Field(k.ID).(string)
	return s
}

// EntryGroup returns the diary group (high 16 bits of the order field).
func EntryGroup(o Obj) int64 {
	k, ok := entryKinds[KindOf(o)]
	if !ok {
		return 0
	}
	return o.Int(k.Order) >> 16
}

// Date is a calendar day.
type Date struct{ Y, M, D int }

func ParseDate(s string) (Date, error) {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	if err != nil {
		return Date{}, fmt.Errorf("invalid date %q: want YYYY-MM-DD", s)
	}
	return Date{t.Year(), int(t.Month()), t.Day()}, nil
}
func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Y, d.M, d.D) }
func (d Date) Obj() Obj       { return DayValue(d.Y, d.M, d.D) }

// ---------------------------------------------------------------- builders

// NewServing builds a Serving for updateDiary. grams is the logged weight;
// measureID is the unit the web app shows (quantity = grams / measure grams).
func NewServing(d Date, group int, foodID, measureID int64, grams float64, at *Obj) Obj {
	s := NewObj(tServing)
	s.F[0] = d.Obj()
	s.F[1], s.F[2] = true, true
	s.F[4] = int64(group) << 16
	if at != nil {
		s.F[5] = *at
	}
	s.F[7] = grams
	s.F[8] = foodID
	s.F[9] = "A" // new entry: id 0
	s.F[10] = measureID
	return s
}

// UpdateDiaryRPC adds servings (one AddEntryChange per serving).
func UpdateDiaryRPC(uid int64, servings ...Obj) *RPC {
	r := NewRPC("updateDiary", tString, "I", tList).Nonce().Int(uid)
	if len(servings) == 1 {
		r.tok("\x00Tjava.util.Collections$SingletonList")
	} else {
		r.tok("\x00Tjava.util.ArrayList").Int(int64(len(servings)))
	}
	for _, s := range servings {
		r.Obj(tAddChange, func(w *RPC) { w.Bool(true).Bool(true).Value('o', s) })
	}
	return r
}

// EditEntryRPC sends a modified entry back (editServing/editBiometric/
// editExercise/editNote all take (String, Entry, I)).
func EditEntryRPC(uid int64, o Obj) (*RPC, error) {
	k, ok := entryKinds[KindOf(o)]
	if !ok {
		return nil, fmt.Errorf("cannot edit %s", o.Type)
	}
	return NewRPC(k.Edit, tString, k.Type, "I").Nonce().Value('o', o).Int(uid), nil
}

// AddEntryRPC adds a biometric/exercise/note.
func AddEntryRPC(uid int64, o Obj) (*RPC, error) {
	k, ok := entryKinds[KindOf(o)]
	if !ok || k.Add == "" {
		return nil, fmt.Errorf("cannot add %s with this route", o.Type)
	}
	return NewRPC(k.Add, tString, k.Type, "I").Nonce().Value('o', o).Int(uid), nil
}

// RemoveEntryRPC deletes an entry by kind and long id.
func RemoveEntryRPC(uid int64, kind, id string) (*RPC, error) {
	k, ok := entryKinds[kind]
	if !ok {
		return nil, fmt.Errorf("unknown entry kind %q", kind)
	}
	if _, err := DecodeLong(id); err != nil || id == "" {
		return nil, fmt.Errorf("invalid entry id %q", id)
	}
	return NewRPC(k.Remove, tString, "J", "I").Nonce().LongRaw(id).Int(uid), nil
}

func CopyDayRPC(uid int64, from, to Date) *RPC {
	return NewRPC("copyDay", tString, "I", tDay, tDay).Nonce().Int(uid).Value('o', from.Obj()).Value('o', to.Obj())
}

func ClearDayRPC(uid int64, d Date) *RPC {
	return NewRPC("clearDay", tString, "I", tDay).Nonce().Int(uid).Value('o', d.Obj())
}

func SetDayCompleteRPC(uid int64, d Date, complete bool) *RPC {
	return NewRPC("setDayComplete", tString, tDay, "Z", "I").Nonce().Value('o', d.Obj()).Bool(complete).Int(uid)
}

// NewBiometric builds a Biometric mirroring the live shape.
func NewBiometric(d Date, metricID, unitID int64, value float64, order int64) Obj {
	b := NewObj(tBiometric)
	b.F[0] = value
	b.F[1] = d.Obj()
	b.F[3] = "A"
	b.F[4] = "{}"
	b.F[5] = metricID
	b.F[7] = order
	b.F[10] = IntegerValue(0)
	b.F[13] = unitID
	return b
}

// NewExercise builds a custom exercise (activity 0) mirroring the live shape.
// Calories burned are stored negative, as the web app does.
func NewExercise(d Date, name string, minutes, caloriesBurned, bodyWeight float64, group int) Obj {
	e := NewObj(tExercise)
	e.F[3] = -caloriesBurned
	e.F[4] = d.Obj()
	e.F[5] = "A"
	e.F[8] = minutes
	e.F[9] = name
	e.F[11] = int64(group) << 16
	e.F[15] = bodyWeight
	return e
}

// NewNote builds a diary note. Field 2 is the JSON metadata string ("{}",
// like Biometric/Exercise) and field 5 the text: fields serialize in name
// order, so metadata sits between id and order, text between order and time.
// (v0.2 live testing first sent the text in field 2; the server then failed
// to load that day - keep this mapping.)
func NewNote(d Date, text string, group int, uid int64) Obj {
	n := NewObj(tNote)
	n.F[0] = d.Obj()
	n.F[1] = "A"
	n.F[2] = "{}"
	n.F[4] = int64(group) << 16
	n.F[5] = text
	n.F[7] = uid
	return n
}

// NoteText returns a note's text.
func NoteText(o Obj) string { return o.Str(5) }

// EditDiaryEntriesRPC is the web app's paste route: entries with id "A" are
// created (greggdonovan/cronometer-mcp captured it for copy/paste).
func EditDiaryEntriesRPC(uid int64, entries ...Obj) *RPC {
	r := NewRPC("editDiaryEntries", tString, tList, "I").Nonce()
	r.tok("\x00Tjava.util.ArrayList").Int(int64(len(entries)))
	for _, e := range entries {
		r.Value('o', e)
	}
	return r.Int(uid)
}

// DeleteFastRPC deletes one fast (deleteFast(String, I, I, Integer)).
func DeleteFastRPC(uid, fastID int64) *RPC {
	return NewRPC("deleteFast", tString, "I", "I", "java.lang.Integer").Nonce().Int(uid).Int(fastID).Null()
}

// Fast field layout (osoiosoj). Field roles come from the live web app's
// Fast class (cronometer.nocache.js permutation E67982D3..., 2026-10-15):
// the fasting page treats F[7] as the start, F[2] as the (possibly future)
// end, and F[5] as the display name; F[1] is not persisted by the server.
//
//	F[2] Long    end (null = open-ended; a future end is the goal)
//	F[3] int     fast id (0 on create; server assigns)
//	F[4] FastingRecurrance (null rule = not repeating)
//	F[5] string  name
//	F[7] long    start
//
// F[0]/F[6] are Integer objects in some payloads; leave null.

// NewOpenFast builds a fast starting at startMS (Unix millis). goalMS is the
// target duration in milliseconds; the web app stores a goal as a planned end
// (start+goal), so 0 means open-ended.
func NewOpenFast(name string, startMS, goalMS int64) Obj {
	f := newFast(name, startMS)
	if goalMS > 0 {
		f.F[2] = Obj{Type: "java.lang.Long", F: []any{EncodeLong(startMS + goalMS)}}
	}
	return f
}

// NewCompletedFast builds a finished fast from startMS to endMS (Unix millis).
func NewCompletedFast(name string, startMS, endMS int64) Obj {
	f := newFast(name, startMS)
	f.F[2] = Obj{Type: "java.lang.Long", F: []any{EncodeLong(endMS)}}
	return f
}

func newFast(name string, startMS int64) Obj {
	f := NewObj(tFast)
	if name != "" {
		f.F[5] = name
	}
	f.F[3] = int64(0)
	f.F[4] = Obj{Type: "com.cronometer.shared.fasting.FastingRecurrance", F: []any{nil}}
	f.F[7] = EncodeLong(startMS)
	return f
}

// AddFastRPC creates a fast (addFast(String, I, Fast)).
func AddFastRPC(uid int64, f Obj) *RPC {
	return NewRPC("addFast", tString, "I", tFast).Nonce().Int(uid).Value('o', f)
}

// EditFastRPC updates a fast (editFast(String, I, Fast)).
func EditFastRPC(uid int64, f Obj) *RPC {
	return NewRPC("editFast", tString, "I", tFast).Nonce().Int(uid).Value('o', f)
}

// FastID returns the numeric id from a decoded Fast (field 3).
func FastID(o Obj) int64 { return o.Int(3) }

// FastName returns the display name (field 5, falling back to field 1).
func FastName(o Obj) string {
	if s := o.Str(5); s != "" {
		return s
	}
	return o.Str(1)
}

// FindFast locates a fast by id in a decoded list.
func FindFast(fasts []Obj, id int64) (Obj, error) {
	for _, f := range fasts {
		if FastID(f) == id {
			return f, nil
		}
	}
	return Obj{}, fmt.Errorf("%w: no fast %d", ErrEntryNotFound, id)
}

// RepeatItem fields follow cphoskins/cronometer-mcp GWT_ADD_REPEAT_ITEM (MIT)
// token for token: quantity, ArrayList<Integer> weekdays, null, food name,
// diary group, 0, food id, measure id, null.
func AddRepeatItemRPC(uid int64, foodName string, quantity float64, weekdays []int, group int, foodID, measureID int64) *RPC {
	return NewRPC("addRepeatItem", tString, "I", tRepeat).Nonce().Int(uid).Obj(tRepeat, func(w *RPC) {
		w.Double(quantity)
		w.tok("\x00Tjava.util.ArrayList").Int(int64(len(weekdays)))
		for _, d := range weekdays {
			w.Integer(int64(d))
		}
		w.Null().Str(foodName).Int(int64(group)).Int(0).Int(foodID).Int(measureID).Null()
	})
}

func DeleteRepeatItemRPC(uid, id int64) *RPC {
	return NewRPC("deleteRepeatItem", tString, "I", "I").Nonce().Int(uid).Int(id)
}

// DeleteFoodRPC deletes one of the user's custom foods/recipes.
func DeleteFoodRPC(foodID int64) *RPC {
	return NewRPC("deleteFood", tString, "I").Nonce().Int(foodID)
}

// SetUserPreferenceRPC is the route the web app's macro-split editor uses
// (C$b -> D$b -> setUserPreference(nonce, uid, key, value)).
func SetUserPreferenceRPC(uid int64, key, value string) *RPC {
	return NewRPC("setUserPreference", tString, "I", tString, tString).Nonce().Int(uid).Str(key).Str(value)
}

// UpdateMacroTemplateRPC sends a full MacroTargetTemplate back
// (updateMacroTargetTemplate(String, I, MacroTargetTemplate)).
func UpdateMacroTemplateRPC(uid int64, t Obj) *RPC {
	return NewRPC("updateMacroTargetTemplate", tString, "I", tMacroTpl).Nonce().Int(uid).Value('o', t)
}

// ---------------------------------------------------------------- reads used by writes

// DayInfo reads getDayInfo for one day.
func (c *Client) DayInfo(ctx context.Context, d Date) (Obj, error) {
	r := NewRPC("getDayInfo", tString, tDay, "I").Nonce().Value('o', d.Obj()).Int(c.uid())
	v, _, err := c.CallValue(ctx, r)
	if err != nil {
		return Obj{}, err
	}
	o, ok := v.(Obj)
	if !ok || !strings.HasSuffix(o.Type, ".DayInfo") {
		return Obj{}, fmt.Errorf("unexpected getDayInfo value %T", v)
	}
	return o, nil
}

// DayEntries returns the entries list of a DayInfo.
func DayEntries(di Obj) []Obj {
	var out []Obj
	if l, ok := di.Field(2).([]any); ok {
		for _, e := range l {
			if o, ok := e.(Obj); ok {
				out = append(out, o)
			}
		}
	}
	return out
}

// DayComplete reports the DayInfo completion flag.
func DayComplete(di Obj) bool { return di.Bool(0) }

// FindEntry locates an entry by id on a day.
func (c *Client) FindEntry(ctx context.Context, d Date, id string) (Obj, error) {
	di, err := c.DayInfo(ctx, d)
	if err != nil {
		return Obj{}, err
	}
	for _, e := range DayEntries(di) {
		if EntryID(e) == id {
			return e, nil
		}
	}
	return Obj{}, fmt.Errorf("%w: no entry %s on %s", ErrEntryNotFound, id, d)
}

// ErrEntryNotFound means a write target was not on the given day.
var ErrEntryNotFound = fmt.Errorf("entry not found")

// Fasts in a range (decoded).
func (c *Client) FastsInRange(ctx context.Context, a, b Date) ([]Obj, error) {
	r := NewRPC("getUserFastsForRange", tString, "I", tDay, tDay).Nonce().Int(c.uid()).Value('o', a.Obj()).Value('o', b.Obj())
	v, _, err := c.CallValue(ctx, r)
	if err != nil {
		return nil, err
	}
	return objList(v), nil
}

// ObjList returns the Obj elements of a decoded list value.
func ObjList(v any) []Obj { return objList(v) }

// AllFasts returns every fast (getUserFasts). Unlike getUserFastsForRange it
// includes open-ended fasts (no end), which the range query omits.
func (c *Client) AllFasts(ctx context.Context) ([]Obj, error) {
	r := NewRPC("getUserFasts", tString, "I").Nonce().Int(c.uid())
	v, _, err := c.CallValue(ctx, r)
	if err != nil {
		return nil, err
	}
	return objList(v), nil
}

func objList(v any) []Obj {
	var out []Obj
	if l, ok := v.([]any); ok {
		for _, e := range l {
			if o, ok := e.(Obj); ok {
				out = append(out, o)
			}
		}
	}
	return out
}

// Food reads getFood and returns the decoded Food object.
func (c *Client) Food(ctx context.Context, foodID int64) (Obj, error) {
	r := NewRPC("getFood", tString, "I").Nonce().Int(foodID)
	v, _, err := c.CallValue(ctx, r)
	if err != nil {
		return Obj{}, err
	}
	o, ok := v.(Obj)
	if !ok {
		return Obj{}, fmt.Errorf("%w: food %d", ErrFoodNotFound, foodID)
	}
	return o, nil
}

// ErrFoodNotFound means getFood returned null for the id (wrong kind of id,
// e.g. a measure id, or a deleted food).
var ErrFoodNotFound = errors.New("food not found")

// foodIDIndex is the Food field holding the food id in the current layout
// (Food CRC 3482863798, Cronometer web build 2026-10). It was 7 before that
// build dropped an int field; reading the stale index made water add send
// food id 0, which Cronometer silently ignored.
const foodIDIndex = 6

// FoodID returns a decoded Food's id. It prefers the food id every Measure
// carries (Measure field 2), which does not move when Food's own layout
// changes, and falls back to the Food field. 0 means the id could not be
// decoded; callers must treat that as an error, never write with it.
func FoodID(food Obj) int64 {
	var fromMeasures int64
	for _, v := range food.F {
		fm, is := v.(Obj)
		if !is || fm.Type != "com.cronometer.shared.foods.models.FoodMeasures" {
			continue
		}
		for _, m := range objList(fm.Field(1)) {
			if id := m.Int(2); id > 0 {
				fromMeasures = id
				break
			}
		}
		break
	}
	if fromMeasures > 0 {
		return fromMeasures
	}
	if id := food.Int(foodIDIndex); id > 0 {
		return id
	}
	return 0
}

// Measure is one unit of a food.
type Measure struct {
	ID          int64   `json:"measure_id"`
	Name        string  `json:"name"`
	Amount      float64 `json:"amount"`
	Grams       float64 `json:"grams"`
	GramsPerOne float64 `json:"grams_per_unit"`
	Default     bool    `json:"default,omitempty"`
}

// FoodMeasures lists a decoded Food's measures. The FoodMeasures field is
// found by type, not index: Cronometer's 2026-10 web build dropped an int
// field from Food (CRC 2097636843 -> 3482863798), moving it from 11 to 10.
func FoodMeasures(food Obj) []Measure {
	var fm Obj
	ok := false
	for _, v := range food.F {
		if o, is := v.(Obj); is && o.Type == "com.cronometer.shared.foods.models.FoodMeasures" {
			fm, ok = o, true
			break
		}
	}
	if !ok {
		return nil
	}
	def := fm.Int(0)
	var out []Measure
	for _, m := range objList(fm.Field(1)) {
		ms := Measure{ID: m.Int(4), Name: m.Str(6), Amount: m.Float(0), Grams: m.Float(9)}
		if ms.Amount != 0 {
			ms.GramsPerOne = ms.Grams / ms.Amount
		}
		ms.Default = ms.ID == def
		out = append(out, ms)
	}
	return out
}

// IsGramMeasure reports whether m is the plain 1 g measure every food has.
func IsGramMeasure(m Measure) bool {
	return strings.EqualFold(strings.TrimSpace(m.Name), "g") && m.GramsPerOne > 0.999 && m.GramsPerOne < 1.001
}

// DefaultMeasure returns the measure FoodMeasures marks as the Food's own
// default. It is per-account state, not a fixed property (NCCDB 450856
// "Banana, Fresh" reported "g" here, and it can change between calls),
// while the web app's food search offers "1 medium".
func DefaultMeasure(ms []Measure) (Measure, bool) {
	for _, m := range ms {
		if m.Default {
			return m, true
		}
	}
	return Measure{}, false
}

// FoodEnglishNames lists a decoded Food's English display names from its
// Translation list (found by type, not index), first one first. Food field
// 4 is not the display name on live NCCDB foods (it holds search aliases).
func FoodEnglishNames(food Obj) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range food.F {
		l, ok := v.([]any)
		if !ok {
			continue
		}
		for _, it := range l {
			t, ok := it.(Obj)
			if !ok || t.Type != "com.cronometer.shared.foods.models.Translation" {
				continue
			}
			lang, ok := t.ObjAt(0)
			if !ok || !strings.EqualFold(lang.Str(0), "en") {
				continue
			}
			if n := strings.TrimSpace(t.Str(1)); n != "" && !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}

// PickMeasure finds a measure by id, or by case-insensitive name.
func PickMeasure(ms []Measure, sel string) (Measure, error) {
	sel = strings.TrimSpace(sel)
	if sel == "" {
		for _, m := range ms {
			if m.Default {
				return m, nil
			}
		}
		for _, m := range ms {
			if strings.EqualFold(m.Name, "g") {
				return m, nil
			}
		}
	}
	for _, m := range ms {
		if fmt.Sprint(m.ID) == sel || strings.EqualFold(m.Name, sel) {
			return m, nil
		}
	}
	names := make([]string, 0, len(ms))
	for _, m := range ms {
		names = append(names, fmt.Sprintf("%s (%d)", m.Name, m.ID))
	}
	return Measure{}, fmt.Errorf("no measure %q; available: %s", sel, strings.Join(names, ", "))
}

// DrinkingWater returns the water food the web app logs.
func (c *Client) DrinkingWater(ctx context.Context) (Obj, error) {
	v, _, err := c.CallValue(ctx, NewRPC("getDrinkingWater", tString).Nonce())
	if err != nil {
		return Obj{}, err
	}
	o, ok := v.(Obj)
	if !ok {
		return Obj{}, fmt.Errorf("unexpected getDrinkingWater value %T", v)
	}
	if FoodID(o) == 0 {
		return Obj{}, fmt.Errorf("getDrinkingWater: could not decode the Water food id (Food layout %s changed?); nothing was logged", TypeSignature(o.Type))
	}
	return o, nil
}

// MyFoods lists custom foods and recipes (findMyFoods).
type MyFood struct {
	ID   int64  `json:"food_id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

func (c *Client) MyFoods(ctx context.Context) ([]MyFood, error) {
	v, _, err := c.CallValue(ctx, NewRPC("findMyFoods", tString, "I").Nonce().Int(c.uid()))
	if err != nil {
		return nil, err
	}
	var out []MyFood
	for _, h := range objList(v) {
		typ := "food"
		if ft, ok := h.ObjAt(12); ok && ft.Int(0) == 1 {
			typ = "recipe"
		}
		if h.Int(2) == 0 {
			return nil, fmt.Errorf("findMyFoods: decoded a food with id 0 (%s layout changed?)", TypeSignature(h.Type))
		}
		out = append(out, MyFood{ID: h.Int(2), Name: h.Str(6), Type: typ})
	}
	return out, nil
}

// DayTargets reads getDaysTargetTemplate (the macro template in force for a day).
func (c *Client) DayTargets(ctx context.Context, d Date) (Obj, error) {
	v, _, err := c.CallValue(ctx, NewRPC("getDaysTargetTemplate", tString, "I", tDay).Nonce().Int(c.uid()).Value('o', d.Obj()))
	if err != nil {
		return Obj{}, err
	}
	o, _ := v.(Obj)
	return o, nil
}

// MacroTemplateView names the MacroTargetTemplate fields this CLI understands.
// Field order follows the live serializer; names for 0/2/6/7/9/10/13 are not
// confirmed, so they are passed through raw.
func MacroTemplateView(t Obj) map[string]any {
	if t.Type == "" {
		return nil
	}
	num := func(i int) any {
		if f := t.FloatPtr(i); f != nil {
			return *f
		}
		return nil
	}
	var id any
	if o, ok := t.ObjAt(8); ok {
		id = o.Int(0)
	}
	return map[string]any{
		"template_id":   id,
		"name":          t.Field(11),
		"calories_kcal": num(4),
		"protein_g":     num(12),
		"carbs_g":       num(1),
		"fat_g":         num(5),
		"calories_note": "null calories = automatic (from BMR and activity level)",
		"raw_fields":    t.F,
	}
}

// ResultIDs collects entry ids from a write response value.
func ResultIDs(v any) []string {
	var out []string
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case []any:
			for _, e := range t {
				walk(e)
			}
		case Obj:
			if id := EntryID(t); id != "" && id != "A" {
				out = append(out, id)
				return
			}
			for _, f := range t.F {
				walk(f)
			}
		case MapEntry:
			walk(t.K)
			walk(t.V)
		}
	}
	walk(v)
	return out
}

// Metric is a biometric type with its units (getMetrics).
type Metric struct {
	ID    int64        `json:"metric_id"`
	Name  string       `json:"name"`
	Units []MetricUnit `json:"units"`
}

type MetricUnit struct {
	ID     int64   `json:"unit_id"`
	Name   string  `json:"name"`
	Factor float64 `json:"factor"`
}

func (c *Client) Metrics(ctx context.Context) ([]Metric, error) {
	v, _, err := c.CallValue(ctx, NewRPC("getMetrics", tString, "I").Nonce().Int(c.uid()))
	if err != nil {
		return nil, err
	}
	var out []Metric
	for _, m := range objList(v) {
		mt := Metric{ID: m.Int(1), Name: m.Str(4)}
		if mt.ID == 0 {
			return nil, fmt.Errorf("getMetrics: decoded a metric with id 0 (%s layout changed?)", TypeSignature(m.Type))
		}
		for _, u := range objList(m.Field(5)) {
			if u.Int(1) == 0 {
				return nil, fmt.Errorf("getMetrics: metric %s has a unit with id 0 (%s layout changed?)", mt.Name, TypeSignature(u.Type))
			}
			mt.Units = append(mt.Units, MetricUnit{ID: u.Int(1), Name: u.Str(2), Factor: u.Float(0)})
		}
		out = append(out, mt)
	}
	return out, nil
}

// FindMetric matches a metric by id or case-insensitive name ("body-fat" ok).
func FindMetric(ms []Metric, sel string) (Metric, error) {
	norm := func(s string) string {
		return strings.NewReplacer("-", " ", "_", " ").Replace(strings.ToLower(strings.TrimSpace(s)))
	}
	for _, m := range ms {
		if fmt.Sprint(m.ID) == sel || norm(m.Name) == norm(sel) {
			return m, nil
		}
	}
	return Metric{}, fmt.Errorf("unknown metric %q (see: biometrics metrics)", sel)
}

// FindUnit picks a unit by id/name, or the metric's first unit.
func (m Metric) FindUnit(sel string) (MetricUnit, error) {
	if len(m.Units) == 0 {
		return MetricUnit{}, fmt.Errorf("metric %s has no units", m.Name)
	}
	if strings.TrimSpace(sel) == "" {
		return m.Units[0], nil
	}
	for _, u := range m.Units {
		if fmt.Sprint(u.ID) == sel || strings.EqualFold(u.Name, sel) {
			return u, nil
		}
	}
	return MetricUnit{}, fmt.Errorf("metric %s has no unit %q", m.Name, sel)
}

// MacroTemplate reads one saved template (getMacroTargetTemplate).
func (c *Client) MacroTemplate(ctx context.Context, id int64) (Obj, error) {
	v, _, err := c.CallValue(ctx, NewRPC("getMacroTargetTemplate", tString, "I", "I").Nonce().Int(c.uid()).Int(id))
	if err != nil {
		return Obj{}, err
	}
	o, ok := v.(Obj)
	if !ok {
		return Obj{}, fmt.Errorf("%w: macro template %d has no saved template (the default targets live in preferences; use targets set-fixed or targets set-ratio)", ErrEntryNotFound, id)
	}
	return o, nil
}

// RestoreCookies reloads the session cookies into the jar (after BaseURL changes).
func (c *Client) RestoreCookies() {
	if c.Session != nil {
		c.restoreCookies()
	}
}

// UserID64 is the numeric user id from the session.
func (c *Client) UserID64() int64 { return c.uid() }

// Layout returns the generated field-kind string for a type ("" if unknown).
func Layout(typeName string) string { return typeLayouts[typeName] }

// TypeSignature returns "name/crc" for a type (generated or JRE), or name.
func TypeSignature(typeName string) string {
	if crc, ok := typeCRCs[typeName]; ok {
		return typeName + "/" + crc
	}
	if crc, ok := javaCRCs[typeName]; ok {
		return typeName + "/" + crc
	}
	return typeName
}

// CalendarComplete reads a day's completion flag from getCalendarInfo
// (CalendarDayInfo field 0), which does not load the day's entries.
func (c *Client) CalendarComplete(ctx context.Context, d Date) (bool, error) {
	v, _, err := c.CallValue(ctx, NewRPC("getCalendarInfo", tString, "I", tDay, tDay).Nonce().Int(c.uid()).Value('o', d.Obj()).Value('o', d.Obj()))
	if err != nil {
		return false, err
	}
	ci, _ := v.(Obj)
	for _, e := range objList(ci.Field(0)) {
		if DayString(e.Field(1)) == d.String() {
			return e.Bool(0), nil
		}
	}
	return false, nil
}
