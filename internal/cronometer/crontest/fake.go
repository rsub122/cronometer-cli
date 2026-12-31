// Package crontest is a stateful fake of the Cronometer GWT-RPC endpoint for
// tests. It parses every request against the generated type layouts (so a
// malformed write fails the test) and keeps fake diary state in memory. All
// data here is invented.
package crontest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
)

const (
	Perm   = "ABCDEF0123456789ABCDEF0123456789"
	Policy = "11112222333344445555666677778888"
	UserID = 123456
	// Fake food ids.
	OatsID   = 1001
	WaterID  = 2002
	MyFoodID = 3003
	// BananaID mirrors live NCCDB 450856: the Food's own default measure is
	// "g" (45) but food search names "1 medium" (41) as the default serving.
	BananaID = 4004
	// GramsOnlyID has a "g" default and no search hit (no serving to infer).
	GramsOnlyID = 5005
)

type Obj = cronometer.Obj

// ------------------------------------------------------------ request parser

type reqReader struct {
	strs []string
	toks []string
	pos  int
}

func (r *reqReader) next() (string, error) {
	if r.pos >= len(r.toks) {
		return "", fmt.Errorf("request ran out of tokens")
	}
	t := r.toks[r.pos]
	r.pos++
	return t, nil
}

func (r *reqReader) int() (int64, error) {
	t, err := r.next()
	if err != nil {
		return 0, err
	}
	if f, err := strconv.ParseFloat(t, 64); err == nil && f == float64(int64(f)) {
		return int64(f), nil
	}
	return 0, fmt.Errorf("want int, got %q", t)
}

func (r *reqReader) str() (any, error) {
	i, err := r.int()
	if err != nil {
		return nil, err
	}
	if i == 0 {
		return nil, nil
	}
	if i < 0 || int(i) > len(r.strs) {
		return nil, fmt.Errorf("bad string ref %d", i)
	}
	return r.strs[i-1], nil
}

func (r *reqReader) scalar(kind byte) (any, error) {
	switch kind {
	case 's':
		return r.str()
	case 'z':
		t, err := r.next()
		if t != "0" && t != "1" {
			return nil, fmt.Errorf("want bool, got %q", t)
		}
		return t == "1", err
	case 'j':
		t, err := r.next()
		if err != nil {
			return nil, err
		}
		if _, err := cronometer.DecodeLong(t); err != nil {
			return nil, fmt.Errorf("bad long %q", t)
		}
		return t, nil
	case 'd':
		t, err := r.next()
		if err != nil {
			return nil, err
		}
		f, err := strconv.ParseFloat(t, 64)
		return f, err
	case 'o':
		return r.object()
	default:
		return r.int()
	}
}

func (r *reqReader) object() (any, error) {
	ref, err := r.int()
	if err != nil {
		return nil, err
	}
	if ref == 0 {
		return nil, nil
	}
	if ref < 0 || int(ref) > len(r.strs) {
		return nil, fmt.Errorf("bad type ref %d", ref)
	}
	sig := r.strs[ref-1]
	name := sig
	if i := strings.LastIndex(sig, "/"); i > 0 {
		name = sig[:i]
		if want := cronometer.TypeSignature(name); want != sig && want != name {
			return nil, fmt.Errorf("type %s sent with wrong CRC (want %s)", sig, want)
		}
	} else {
		return nil, fmt.Errorf("type %q sent without CRC", sig)
	}
	switch name {
	case "java.lang.String":
		return r.str()
	case "java.lang.Integer", "java.lang.Short":
		v, err := r.int()
		return Obj{Type: name, F: []any{v}}, err
	case "java.lang.Double":
		v, err := r.scalar('d')
		return Obj{Type: name, F: []any{v}}, err
	case "java.lang.Boolean":
		v, err := r.scalar('z')
		return Obj{Type: name, F: []any{v}}, err
	case "java.lang.Long":
		v, err := r.scalar('j')
		return Obj{Type: name, F: []any{v}}, err
	case "java.util.ArrayList":
		n, err := r.int()
		if err != nil {
			return nil, err
		}
		out := []any{}
		for i := int64(0); i < n; i++ {
			v, err := r.object()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case "java.util.Collections$SingletonList":
		v, err := r.object()
		return []any{v}, err
	}
	layout := cronometer.Layout(name)
	if layout == "" {
		return nil, fmt.Errorf("no layout for %s", name)
	}
	o := Obj{Type: name, F: make([]any, len(layout))}
	for i := 0; i < len(layout); i++ {
		v, err := r.scalar(layout[i])
		if err != nil {
			return nil, fmt.Errorf("%s field %d: %w", name, i, err)
		}
		o.F[i] = v
	}
	return o, nil
}

// Request is a parsed GWT-RPC call.
type Request struct {
	Method string
	Header string
	Args   []any
}

func unescape(s string) string {
	return strings.NewReplacer(`\!`, "|", `\\`, `\`).Replace(s)
}

// ParseRequest decodes a GWT-RPC v7 request body against the layouts.
func ParseRequest(body string) (*Request, error) {
	parts := strings.Split(body, "|")
	if len(parts) < 4 || parts[0] != "7" {
		return nil, fmt.Errorf("not a v7 request")
	}
	n, err := strconv.Atoi(parts[2])
	if err != nil || len(parts) < 3+n {
		return nil, fmt.Errorf("bad string table")
	}
	r := &reqReader{}
	for _, s := range parts[3 : 3+n] {
		r.strs = append(r.strs, unescape(s))
	}
	r.toks = parts[3+n:]
	if len(r.toks) > 0 && r.toks[len(r.toks)-1] == "" {
		r.toks = r.toks[:len(r.toks)-1]
	}
	req := &Request{}
	for i := 0; i < 4; i++ {
		v, err := r.str()
		if err != nil {
			return nil, err
		}
		s, _ := v.(string)
		switch i {
		case 1:
			req.Header = s
		case 3:
			req.Method = s
		}
	}
	pc, err := r.int()
	if err != nil {
		return nil, err
	}
	var types []string
	for i := int64(0); i < pc; i++ {
		v, err := r.str()
		if err != nil {
			return nil, err
		}
		s, _ := v.(string)
		types = append(types, s)
	}
	for _, t := range types {
		var v any
		switch t {
		case "I":
			v, err = r.int()
		case "J":
			v, err = r.scalar('j')
		case "Z":
			v, err = r.scalar('z')
		case "D":
			v, err = r.scalar('d')
		case "java.lang.String/2004016611":
			v, err = r.str()
		default:
			v, err = r.object()
		}
		if err != nil {
			return nil, fmt.Errorf("%s arg %s: %w", req.Method, t, err)
		}
		req.Args = append(req.Args, v)
	}
	if r.pos != len(r.toks) {
		return nil, fmt.Errorf("%s: %d unread tokens", req.Method, len(r.toks)-r.pos)
	}
	return req, nil
}

// ------------------------------------------------------------ response encoder

type respWriter struct {
	strs []string
	idx  map[string]int
	toks []string
}

func (w *respWriter) ref(s string) string {
	if i, ok := w.idx[s]; ok {
		return strconv.Itoa(i)
	}
	w.strs = append(w.strs, s)
	w.idx[s] = len(w.strs)
	return strconv.Itoa(len(w.strs))
}

func (w *respWriter) value(kind byte, v any) {
	switch kind {
	case 's':
		if v == nil {
			w.toks = append(w.toks, "0")
		} else {
			w.toks = append(w.toks, w.ref(v.(string)))
		}
	case 'z':
		if b, _ := v.(bool); b {
			w.toks = append(w.toks, "1")
		} else {
			w.toks = append(w.toks, "0")
		}
	case 'j':
		s, _ := v.(string)
		if s == "" {
			s = "A"
		}
		w.toks = append(w.toks, strconv.Quote(s))
	case 'd':
		f, _ := v.(float64)
		w.toks = append(w.toks, strconv.FormatFloat(f, 'f', -1, 64))
	case 'o':
		w.object(v)
	default:
		var n int64
		switch x := v.(type) {
		case int64:
			n = x
		case float64:
			n = int64(x)
		}
		w.toks = append(w.toks, strconv.FormatInt(n, 10))
	}
}

func (w *respWriter) object(v any) {
	switch x := v.(type) {
	case nil:
		w.toks = append(w.toks, "0")
	case string:
		w.toks = append(w.toks, w.ref(cronometer.TypeSignature("java.lang.String")), w.ref(x))
	case []cronometer.MapEntry:
		w.toks = append(w.toks, w.ref(cronometer.TypeSignature("java.util.HashMap")), strconv.Itoa(len(x)))
		for _, e := range x {
			w.object(e.K)
			w.object(e.V)
		}
	case []any:
		w.toks = append(w.toks, w.ref(cronometer.TypeSignature("java.util.ArrayList")), strconv.Itoa(len(x)))
		for _, e := range x {
			w.object(e)
		}
	case Obj:
		w.toks = append(w.toks, w.ref(cronometer.TypeSignature(x.Type)))
		switch x.Type {
		case "java.lang.Integer", "java.lang.Short":
			w.value('i', x.F[0])
			return
		case "java.lang.Double":
			w.value('d', x.F[0])
			return
		case "java.lang.Long":
			w.value('j', x.F[0])
			return
		}
		layout := cronometer.Layout(x.Type)
		for i := 0; i < len(layout); i++ {
			w.value(layout[i], x.F[i])
		}
	default:
		panic(fmt.Sprintf("crontest: cannot encode %T", v))
	}
}

// EncodeResponse renders v (object return) as a //OK response.
func EncodeResponse(v any) string {
	w := &respWriter{idx: map[string]int{}}
	w.object(v)
	return render(w)
}

func render(w *respWriter) string {
	wire := make([]string, len(w.toks))
	for i, t := range w.toks {
		wire[len(w.toks)-1-i] = t
	}
	q := make([]string, len(w.strs))
	for i, s := range w.strs {
		q[i] = strconv.Quote(s)
	}
	body := strings.Join(wire, ",")
	if body != "" {
		body += ","
	}
	return "//OK[" + body + "[" + strings.Join(q, ",") + "],0,7]"
}

const voidOK = "//OK[[],0,7]"

// ------------------------------------------------------------ fake server

// Fake is the stateful fake server.
type Fake struct {
	*httptest.Server
	mu       sync.Mutex
	nonce    int
	nextID   int64
	Days     map[string][]Obj
	Complete map[string]bool
	Prefs    map[string]string
	Template Obj
	MyFoods  map[int64]string
	// MyRecipes marks MyFoods ids that findMyFoods reports as recipes.
	MyRecipes map[int64]bool
	// Retired lists ids retired with retireFood, in order.
	Retired  []int64
	Fasts    map[int64]bool
	FastObjs map[int64]Obj
	Repeats  map[int64]string
	Calls    []string
	Writes   []string
	Errors   []string
	// Water, when set, replaces the getDrinkingWater/getFood(WaterID) answer
	// (e.g. a Food in a stale layout).
	Water *Obj
	// IgnoreAdds makes updateDiary and add* answer success but store nothing.
	IgnoreAdds bool
	// Search is what the REST food search returns (filtered by name).
	Search   []map[string]any
	Searches []string
	// BananaDefault overrides the Banana Food's FoodMeasures default (45 = g).
	BananaDefault int64
	// Foods, when it has an entry for an id, is what getFood returns for it
	// (e.g. a Food with a NutrientMap); other ids use the built-in foods.
	Foods map[int64]Obj
	// FoodStatus, when set, is the HTTP status GET /api/v3/food/{id}
	// answers with (e.g. 401, 503); FoodBody, when set, replaces its JSON.
	FoodStatus int
	FoodBody   map[int64]string
	// FoodReads records each GET /api/v3/food/{id} id (also logged in Calls
	// as "food").
	FoodReads []int64
	// Totals is what getTotalNutrients returns per day (nutrient id ->
	// amount); the serving count comes from Days.
	Totals map[string]map[int64]float64
	// RangeAverages makes a multi-day getTotalNutrients answer the average
	// of Totals over every calendar day of the range (live behaviour).
	RangeAverages bool
	// Exports records each GET /export generate= value; ExportStatus, when
	// set, is the HTTP status /export answers with; ExportCSV overrides the
	// CSV per generate value.
	Exports      []string
	ExportStatus int
	ExportCSV    map[string]string
}

var readMethods = map[string]bool{"authenticate": true, "getDayInfo": true, "getFood": true, "getDrinkingWater": true,
	"findMyFoods": true, "getMetrics": true, "getUserFastsForRange": true, "getUserFasts": true, "getFastingStats": true, "getMacroTargetTemplate": true, "getDaysTargetTemplate": true, "getCalendarInfo": true, "getTotalNutrients": true}

func day(o any) string { return cronometer.DayString(o) }

func nextDay(d cronometer.Date) cronometer.Date {
	t := time.Date(d.Y, time.Month(d.M), d.D, 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
	return cronometer.Date{Y: t.Year(), M: int(t.Month()), D: t.Day()}
}

func dayObj(s string) Obj {
	d, _ := cronometer.ParseDate(s)
	return d.Obj()
}

func measure(food int64, id int64, name string, amount, grams float64) Obj {
	m := cronometer.NewObj("com.cronometer.shared.foods.models.Measure")
	m.F[0], m.F[2], m.F[4], m.F[6], m.F[7], m.F[9] = amount, food, id, name, []any{}, grams
	m.F[8] = Obj{Type: "com.cronometer.shared.foods.models.Measure$Type", F: []any{int64(0)}}
	return m
}

// Food builds a fake Food in the current live layout (id at field 6,
// FoodMeasures at 10).
func Food(id int64, name string, def int64, ms ...Obj) Obj { return food(id, name, def, ms...) }

// Measure builds a fake Measure (food id back-reference at field 2).
func Measure(food, id int64, name string, amount, grams float64) Obj {
	return measure(food, id, name, amount, grams)
}

func translation(lang, name string) Obj {
	l := Obj{Type: "com.cronometer.shared.user.models.Language", F: []any{lang, lang, "", lang}}
	return Obj{Type: "com.cronometer.shared.foods.models.Translation", F: []any{l, name, int64(1)}}
}

func food(id int64, name string, def int64, ms ...Obj) Obj {
	f := cronometer.NewObj("com.cronometer.shared.foods.models.Food")
	f.F[4], f.F[6] = name, id
	l := make([]any, len(ms))
	for i, m := range ms {
		l[i] = m
	}
	f.F[10] = Obj{Type: "com.cronometer.shared.foods.models.FoodMeasures", F: []any{def, l}}
	return f
}

// New starts a fake with one custom food, one fast and a default template.
func New(t *testing.T) *Fake {
	t.Helper()
	tpl := cronometer.NewObj("com.cronometer.shared.targets.models.MacroTargetTemplate")
	tpl.F[1], tpl.F[5], tpl.F[12] = cronometer.DoubleValue(200), cronometer.DoubleValue(60), cronometer.DoubleValue(150)
	tpl.F[7], tpl.F[8], tpl.F[11] = true, cronometer.IntegerValue(0), "Default Macronutrient Targets"
	f := &Fake{nonce: 1, nextID: 1000, Days: map[string][]Obj{}, Complete: map[string]bool{},
		Prefs:    map[string]string{"macroProtein": "25", "macroCarbs": "50", "macroLipids": "25", "macro.keto.level": "Moderate"},
		Template: tpl, MyFoods: map[int64]string{MyFoodID: "Fake Bar"}, MyRecipes: map[int64]bool{}, Fasts: map[int64]bool{77: true}, Repeats: map[int64]string{},
		Search: []map[string]any{
			{"id": int64(BananaID + 1), "name": "Banana, Fresh (other brand)", "measureId": int64(99), "measureDisplayName": "1 medium - 118g", "source": "CRDB", "type": "FOOD"},
			{"id": int64(BananaID), "name": "Banana, Fresh", "measureId": int64(41), "measureDisplayName": "1 medium - 118g", "source": "NCCDB", "type": "FOOD"},
		}}
	seed := cronometer.NewCompletedFast("Seed fast", 1893456000000, 1893513600000) // 2030-01-01 00:00Z .. 16:00Z
	seed.F[3] = int64(77)
	f.FastObjs = map[int64]Obj{77: seed}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// Session returns a session pinned to the fake.
func (f *Fake) Session() *cronometer.Session {
	return &cronometer.Session{Version: 1, UserID: strconv.Itoa(UserID), Cookies: map[string]string{"sesnonce": "N1"},
		GWT: cronometer.GWTInfo{Permutation: Perm, PolicyHeader: Policy}, CreatedAt: time.Now()}
}

func (f *Fake) newID() string { f.nextID++; return cronometer.EncodeLong(f.nextID) }

func idField(o Obj) int {
	switch cronometer.KindOf(o) {
	case "serving":
		return 9
	case "biometric":
		return 3
	case "exercise":
		return 5
	case "note":
		return 1
	}
	return -1
}

func dayField(o Obj) int {
	switch cronometer.KindOf(o) {
	case "biometric":
		return 1
	case "exercise":
		return 4
	}
	return 0
}

func (f *Fake) fail(w http.ResponseWriter, format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	f.Errors = append(f.Errors, msg)
	http.Error(w, msg, 500)
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasPrefix(r.URL.Path, "/api/v3/user/") && strings.HasSuffix(r.URL.Path, "/food-search/string") {
		q := strings.ToUpper(r.URL.Query().Get("query"))
		f.Searches = append(f.Searches, q)
		out := []map[string]any{}
		for _, h := range f.Search {
			if strings.Contains(strings.ToUpper(fmt.Sprint(h["name"])), q) {
				out = append(out, h)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v3/food/") {
		f.serveFood(w, r)
		return
	}
	if r.URL.Path == "/export" {
		gen := r.URL.Query().Get("generate")
		f.Exports = append(f.Exports, gen)
		if r.URL.Query().Get("nonce") != "fake-export-token" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if f.ExportStatus != 0 {
			w.WriteHeader(f.ExportStatus)
			return
		}
		if csv, ok := f.ExportCSV[gen]; ok {
			fmt.Fprint(w, csv)
			return
		}
		fmt.Fprint(w, "Date,Energy (kcal),Protein (g),Completed\n")
		return
	}
	if r.URL.Path != "/cronometer/app" {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("X-GWT-Permutation") != Perm {
		f.fail(w, "bad permutation header")
		return
	}
	b, _ := io.ReadAll(r.Body)
	req, err := ParseRequest(string(b))
	if err != nil {
		f.fail(w, "parse: %v", err)
		return
	}
	nonce := fmt.Sprintf("N%d", f.nonce)
	if c, _ := r.Cookie("sesnonce"); c == nil || c.Value != nonce || req.Header != Policy {
		fmt.Fprint(w, `//EX[2,1,["com.cronometer.shared.user.exceptions.NotLoggedInException/844385496","Invalid or expired session"],0,7]`)
		return
	}
	if req.Method != "authenticate" {
		if s, _ := req.Args[0].(string); s != nonce {
			f.fail(w, "%s: nonce arg %q != cookie %q", req.Method, s, nonce)
			return
		}
	}
	f.Calls = append(f.Calls, req.Method)
	if !readMethods[req.Method] {
		f.Writes = append(f.Writes, req.Method)
	}
	resp, err := f.handle(w, req)
	if err != nil {
		f.fail(w, "%s: %v", req.Method, err)
		return
	}
	fmt.Fprint(w, resp)
}

func argInt(a any) int64 {
	switch x := a.(type) {
	case int64:
		return x
	case Obj:
		if len(x.F) == 1 {
			return argInt(x.F[0])
		}
	}
	return -1
}

func (f *Fake) removeByID(id string, kind string) bool {
	for d, es := range f.Days {
		for i, e := range es {
			if cronometer.EntryID(e) == id && cronometer.KindOf(e) == kind {
				f.Days[d] = append(es[:i:i], es[i+1:]...)
				return true
			}
		}
	}
	return false
}

func (f *Fake) handle(w http.ResponseWriter, req *Request) (string, error) {
	a := req.Args
	switch req.Method {
	case "authenticate":
		f.nonce++
		http.SetCookie(w, &http.Cookie{Name: "sesnonce", Value: fmt.Sprintf("N%d", f.nonce), Path: "/"})
		rw := &respWriter{idx: map[string]int{}}
		st := rw.ref("java.lang.String/2004016611")
		var wire []string
		wire = append(wire, strconv.Itoa(UserID))
		keys := make([]string, 0, len(f.Prefs))
		for k := range f.Prefs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			wire = append(wire, rw.ref(f.Prefs[k]), st, rw.ref(k), st)
		}
		q := make([]string, len(rw.strs))
		for i, s := range rw.strs {
			q[i] = strconv.Quote(s)
		}
		return "//OK[" + strings.Join(wire, ",") + ",[" + strings.Join(q, ",") + "],0,7]", nil
	case "generateAuthorizationToken":
		return `//OK[1,["fake-export-token"],0,7]`, nil
	case "getDayInfo":
		d := day(a[1])
		for _, e := range f.Days[d] {
			if cronometer.KindOf(e) == "note" {
				if m, _ := e.F[2].(string); m != "" && !strings.HasPrefix(m, "{") {
					return "", fmt.Errorf("note metadata is not JSON (live server fails the whole day)")
				}
			}
		}
		es := []any{}
		for _, e := range f.Days[d] {
			es = append(es, e)
		}
		di := Obj{Type: "com.cronometer.shared.entries.models.DayInfo", F: []any{f.Complete[d], a[1], es, nil, false, nil}}
		return EncodeResponse(di), nil
	case "updateDiary":
		list, _ := a[2].([]any)
		var out []any
		for _, c := range list {
			ch, ok := c.(Obj)
			if !ok || ch.Type != "com.cronometer.shared.entries.changes.AddEntryChange" {
				return "", fmt.Errorf("want AddEntryChange, got %v", c)
			}
			s := ch.F[2].(Obj)
			if s.F[9] != "A" {
				return "", fmt.Errorf("new serving must have id A")
			}
			// Live (2026-10-22): a serving with food id 0 is answered with
			// success and nothing is logged.
			if f.IgnoreAdds || s.Int(8) == 0 {
				continue
			}
			s.F[9] = f.newID()
			d := day(s.F[0])
			f.Days[d] = append(f.Days[d], s)
			out = append(out, s)
		}
		if out == nil {
			out = []any{}
		}
		return EncodeResponse(out), nil
	case "editDiaryEntries":
		list, _ := a[1].([]any)
		for _, e := range list {
			o := e.(Obj)
			if o.F[idField(o)] != "A" {
				return "", fmt.Errorf("paste expects new entries")
			}
			o.F[idField(o)] = f.newID()
			d := day(o.F[dayField(o)])
			f.Days[d] = append(f.Days[d], o)
		}
		return voidOK, nil
	case "editServing", "editBiometric", "editExercise", "editNote":
		o := a[1].(Obj)
		id := cronometer.EntryID(o)
		d := day(o.F[dayField(o)])
		for i, e := range f.Days[d] {
			if cronometer.EntryID(e) == id {
				f.Days[d][i] = o
				return voidOK, nil
			}
		}
		return "", fmt.Errorf("no entry %s on %s", id, d)
	case "removeServing", "removeMeasurement", "removeExercise", "removeNote":
		kind := map[string]string{"removeServing": "serving", "removeMeasurement": "biometric", "removeExercise": "exercise", "removeNote": "note"}[req.Method]
		if !f.removeByID(a[1].(string), kind) {
			return "", fmt.Errorf("no %s %v", kind, a[1])
		}
		return voidOK, nil
	case "addBiometric", "addExercise", "addNote":
		o := a[1].(Obj)
		if o.F[idField(o)] != "A" {
			return "", fmt.Errorf("new entry must have id A")
		}
		if f.IgnoreAdds {
			return voidOK, nil
		}
		id := f.newID()
		o.F[idField(o)] = id
		d := day(o.F[dayField(o)])
		f.Days[d] = append(f.Days[d], o)
		return "//OK[" + strconv.Quote(id) + ",[],0,7]", nil // live: bare long id
	case "getCalendarInfo":
		// Live shape: one CalendarDayInfo per day with anything on it;
		// fields 5/6/7 = has biometrics / exercise / food (live 2026-11-19).
		var days []any
		a1, a2 := day(a[2]), day(a[3])
		seen := map[string]bool{}
		for d := range f.Complete {
			seen[d] = true
		}
		for d := range f.Days {
			seen[d] = true
		}
		keys := []string{}
		for d := range seen {
			if d >= a1 && d <= a2 {
				keys = append(keys, d)
			}
		}
		sort.Strings(keys)
		for _, d := range keys {
			var bio, ex, food bool
			for _, e := range f.Days[d] {
				switch cronometer.KindOf(e) {
				case "biometric":
					bio = true
				case "exercise":
					ex = true
				case "serving":
					food = true
				}
			}
			days = append(days, Obj{Type: "com.cronometer.shared.entries.models.CalendarDayInfo", F: []any{f.Complete[d], dayObj(d), nil, nil, nil, bio, ex, food, false, nil}})
		}
		if days == nil {
			days = []any{}
		}
		return EncodeResponse(Obj{Type: "com.cronometer.shared.entries.models.CalendarInfo", F: []any{days}}), nil
	case "getTotalNutrients":
		a1, a2 := day(a[2]), day(a[3])
		if a1 == "" || a2 == "" {
			return "", fmt.Errorf("getTotalNutrients: bad day args")
		}
		if q, ok := a[4].(Obj); !ok || q.Type != "com.cronometer.shared.entries.DayQueryType" {
			return "", fmt.Errorf("getTotalNutrients: arg 4 is not a DayQueryType: %v", a[4])
		}
		var count int64
		for d, es := range f.Days {
			if d < a1 || d > a2 {
				continue
			}
			for _, e := range es {
				if cronometer.KindOf(e) == "serving" {
					count++
				}
			}
		}
		var totals map[int64]float64
		if a1 == a2 {
			totals = f.Totals[a1]
		} else if f.RangeAverages {
			// Live (2026-12-14): a range answers the per-day average over
			// every calendar day of the range, empty days included.
			totals = map[int64]float64{}
			n := 0
			for d, _ := cronometer.ParseDate(a1); d.String() <= a2; d = nextDay(d) {
				n++
				for id, v := range f.Totals[d.String()] {
					totals[id] += v
				}
			}
			for id := range totals {
				totals[id] /= float64(n)
			}
		}
		return TotalNutrientsResponse(a2, count, totals), nil
	case "copyDay":
		from, to := day(a[2]), day(a[3])
		for _, e := range f.Days[from] {
			c := Obj{Type: e.Type, F: append([]any(nil), e.F...)}
			c.F[dayField(c)] = a[3]
			c.F[idField(c)] = f.newID()
			f.Days[to] = append(f.Days[to], c)
		}
		return voidOK, nil
	case "clearDay":
		delete(f.Days, day(a[2]))
		return voidOK, nil
	case "setDayComplete":
		f.Complete[day(a[1])] = a[2].(bool)
		return voidOK, nil
	case "getFood":
		// Removed upstream around 2026-12-05: the live service answers
		// IncompatibleRemoteServiceException even on the current build.
		return `//EX[2,1,["com.google.gwt.user.client.rpc.IncompatibleRemoteServiceException/3936916533","getFood removed"],0,7]`, nil
	case "getDrinkingWater":
		return EncodeResponse(f.water()), nil
	case "findMyFoods":
		var out []any
		for id, name := range f.MyFoods {
			h := cronometer.NewObj("com.cronometer.shared.foods.models.SearchHit")
			h.F[2], h.F[6] = id, name
			ft := int64(0)
			if f.MyRecipes[id] {
				ft = 1
			}
			h.F[12] = Obj{Type: "com.cronometer.shared.foods.FoodType", F: []any{ft}}
			out = append(out, h)
		}
		if out == nil {
			out = []any{}
		}
		return EncodeResponse(out), nil
	case "getMetrics":
		unit := func(f float64, id int64, n string) Obj {
			return Obj{Type: "com.cronometer.shared.entries.models.Unit", F: []any{f, id, n}}
		}
		m := Obj{Type: "com.cronometer.shared.metrics.Metric", F: []any{false, int64(1), "weight.png", false, "Weight", []any{unit(1, 1, "kg"), unit(0.45, 2, "lbs")}, int64(0)}}
		return EncodeResponse([]any{m}), nil
	case "getUserFastsForRange", "getUserFasts":
		ids := make([]int64, 0, len(f.FastObjs))
		for id := range f.FastObjs {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		out := []any{}
		for _, id := range ids {
			// live: the range query omits open-ended fasts (null end)
			if req.Method == "getUserFastsForRange" && f.FastObjs[id].Field(2) == nil {
				continue
			}
			out = append(out, f.FastObjs[id])
		}
		return EncodeResponse(out), nil
	case "getFastingStats":
		// Server-side stats cover completed fasts only (end in the past).
		var n int64
		var total, longest float64
		var durs []float64
		now := time.Now().UnixMilli()
		ids := make([]int64, 0, len(f.FastObjs))
		for id := range f.FastObjs {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			v := cronometer.DecodeFast(f.FastObjs[id], time.UTC, time.UnixMilli(now))
			if v.Status != "completed" {
				continue
			}
			n++
			total += v.DurationHours
			durs = append(durs, v.DurationHours)
			if v.DurationHours > longest {
				longest = v.DurationHours
			}
		}
		avg := 0.0
		if k := len(durs); k > 0 {
			last := durs[max(0, k-7):]
			for _, d := range last {
				avg += d
			}
			avg /= float64(len(last))
		}
		return EncodeResponse(Obj{Type: "com.cronometer.shared.fasting.FastingStats", F: []any{n, avg, longest, total}}), nil
	case "addFast", "editFast":
		o := a[2].(Obj)
		v := cronometer.DecodeFast(o, time.UTC, time.Now())
		if v.StartMS <= 0 {
			return "", fmt.Errorf("fast needs a start in F[7]")
		}
		if v.EndMS != 0 && v.EndMS <= v.StartMS {
			return "", fmt.Errorf("Start must be before end")
		}
		if req.Method == "addFast" {
			f.nextID++
			o.F[3] = f.nextID
		} else if _, ok := f.FastObjs[cronometer.FastID(o)]; !ok {
			return "", fmt.Errorf("no fast %d", cronometer.FastID(o))
		}
		if o.F[5] == nil {
			o.F[5] = "" // live server returns "" for an unnamed fast; F[1] is dropped
		}
		o.F[1] = nil
		f.FastObjs[cronometer.FastID(o)] = o
		f.Fasts[cronometer.FastID(o)] = true
		if req.Method == "addFast" {
			return EncodeResponse(o), nil
		}
		return voidOK, nil
	case "deleteFast":
		id := argInt(a[2])
		if !f.Fasts[id] {
			return "", fmt.Errorf("no fast %d", id)
		}
		delete(f.Fasts, id)
		delete(f.FastObjs, id)
		return voidOK, nil
	case "addRepeatItem":
		ri := a[2].(Obj)
		f.Repeats[f.nextID] = fmt.Sprint(ri.F[3])
		f.nextID++
		return voidOK, nil
	case "deleteRepeatItem":
		delete(f.Repeats, argInt(a[2]))
		return voidOK, nil
	case "retireFood":
		// retireFood(nonce, foodId, replacementFoodId); the CLI always
		// sends replacement 0 like the web app's plain retire.
		id := argInt(a[1])
		if _, ok := f.MyFoods[id]; !ok {
			return "", fmt.Errorf("no custom food %d", id)
		}
		if argInt(a[2]) != 0 {
			return "", fmt.Errorf("unexpected replacement food %d", argInt(a[2]))
		}
		delete(f.MyFoods, id)
		delete(f.MyRecipes, id)
		f.Retired = append(f.Retired, id)
		return voidOK, nil
	case "setUserPreference":
		f.Prefs[a[2].(string)] = a[3].(string)
		return voidOK, nil
	case "getMacroTargetTemplate", "getDaysTargetTemplate":
		return EncodeResponse(f.Template), nil
	case "updateMacroTargetTemplate":
		f.Template = a[2].(Obj)
		return voidOK, nil
	}
	return "", fmt.Errorf("unknown method")
}

// serveFood answers GET /api/v3/food/{id} like the live route (2026-12-07):
// 200 JSON, or 404 {"code":404,"message":"Not Found: Food not found"}.
func (f *Fake) serveFood(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/v3/food/"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f.Calls = append(f.Calls, "food")
	f.FoodReads = append(f.FoodReads, id)
	w.Header().Set("Content-Type", "application/json")
	if f.FoodStatus != 0 {
		w.WriteHeader(f.FoodStatus)
		return
	}
	if b, ok := f.FoodBody[id]; ok {
		fmt.Fprint(w, b)
		return
	}
	o, ok := f.foodObj(id)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"code":404,"message":"Not Found: Food not found"}`)
		return
	}
	_ = json.NewEncoder(w).Encode(RESTFood(id, o))
}

// RESTFood renders a fake GWT Food as the REST food JSON: name is the first
// English translation (as live), measures carry value = grams of amount
// units, and nutrients are present only when the Food has a NutrientMap.
func RESTFood(id int64, o Obj) map[string]any {
	names := cronometer.FoodEnglishNames(o)
	name := o.Str(4)
	if len(names) > 0 {
		name = names[0]
	}
	var def int64
	for _, v := range o.F {
		if fm, is := v.(Obj); is && fm.Type == "com.cronometer.shared.foods.models.FoodMeasures" {
			def = fm.Int(0)
		}
	}
	ms := []map[string]any{}
	for _, m := range cronometer.FoodMeasures(o) {
		ms = append(ms, map[string]any{"id": m.ID, "name": m.Name, "value": m.Grams, "amount": m.Amount, "type": "Weight", "derived": false, "derivable": false, "hidden": false})
	}
	tr := []map[string]any{}
	for _, n := range names {
		tr = append(tr, map[string]any{"name": n, "languageCode": "en"})
	}
	out := map[string]any{"id": id, "owner": 0, "name": name, "source": "CRDB", "defaultMeasureId": def,
		"measures": ms, "translations": tr, "foodType": "FOOD"}
	for _, v := range o.F {
		nm, is := v.(Obj)
		if !is || nm.Type != "com.cronometer.shared.foods.models.NutrientMap" {
			continue
		}
		ns := []map[string]any{}
		entries, _ := nm.Field(1).([]cronometer.MapEntry)
		for _, e := range entries {
			if n, ok := e.V.(Obj); ok {
				ns = append(ns, map[string]any{"id": n.Int(1), "amount": n.Float(0), "type": "PRIMARY"})
			}
		}
		out["nutrients"] = ns
	}
	return out
}

// foodObj is the fake's food for an id, in the old GWT Food layout (tests
// build foods that way); restFood converts it to the REST JSON the CLI reads.
func (f *Fake) foodObj(id0 int64) (Obj, bool) {
	if fo, ok := f.Foods[id0]; ok {
		return fo, true
	}
	switch id := id0; id {
	case OatsID:
		return food(OatsID, "Fake Oats", 11, measure(OatsID, 11, "cup", 1, 80), measure(OatsID, 12, "g", 1, 1)), true
	case WaterID:
		return f.water(), true
	case BananaID:
		def := int64(45)
		if f.BananaDefault != 0 {
			def = f.BananaDefault
		}
		b := food(BananaID, "fruit, banana, fresh or ripe", def, measure(BananaID, 40, "cup, mashed", 1, 225), measure(BananaID, 41, "medium", 1, 118), measure(BananaID, 45, "g", 1, 1))
		b.F[16] = []any{translation("fr", "Banane, Crue"), translation("en", "Banana, Fresh"), translation("en", "Bananas, Raw")}
		return b, true
	case GramsOnlyID:
		return food(GramsOnlyID, "Fake Powder", 51, measure(GramsOnlyID, 50, "scoop", 1, 30), measure(GramsOnlyID, 51, "g", 1, 1)), true
	// CRDB Quick Add system foods (ids match cli quickAdd*FoodID constants).
	case 8272035:
		return food(id, "Protein", id, measure(id, id, "g", 1, 1)), true
	case 8272039:
		return food(id, "Carbohydrate", id, measure(id, id, "g", 1, 1)), true
	case 8272040:
		return food(id, "Fat", id, measure(id, id, "g", 1, 1)), true
	case 8272053:
		// Live CRDB: 110 kcal is sent as 11000 g (100 g per kcal measure).
		return food(id, "Calorie", id, measure(id, id, "kcal", 1, 100)), true
	}
	return Obj{}, false
}

func (f *Fake) water() Obj {
	if f.Water != nil {
		return *f.Water
	}
	return food(WaterID, "Water", 21, measure(WaterID, 21, "fl oz", 1, 29.574), measure(WaterID, 22, "mL", 1, 1), measure(WaterID, 23, "cup", 1, 236.59))
}

// TotalNutrientsResponse renders a getTotalNutrients answer in the live
// shape (2026-11-19): NutritionReportContext{HashSet flags, serving count,
// ConfidenceScores{HashMap}, FoodContributionMap (size 0), Day, null,
// HashMap<Integer, Double> totals, HashMap<String, Double>, Day, null}.
func TotalNutrientsResponse(d string, count int64, totals map[int64]float64) string {
	w := &respWriter{idx: map[string]int{}}
	t := func(name string) string { return w.ref(cronometer.TypeSignature(name)) }
	day := func() {
		dd, _ := cronometer.ParseDate(d)
		w.toks = append(w.toks, t("com.cronometer.shared.entries.models.Day"), strconv.Itoa(dd.D), strconv.Itoa(dd.M), strconv.Itoa(dd.Y))
	}
	w.toks = append(w.toks, t("com.cronometer.shared.foods.models.NutritionReportContext"))
	w.toks = append(w.toks, w.ref("java.util.HashSet/3273092938"), "0")
	w.toks = append(w.toks, strconv.FormatInt(count, 10))
	w.toks = append(w.toks, t("com.cronometer.shared.foods.models.ConfidenceScores"), t("java.util.HashMap"), "0")
	w.toks = append(w.toks, t("com.cronometer.shared.foods.models.FoodContributionMap"), "0")
	day()
	w.toks = append(w.toks, "0")
	ids := make([]int64, 0, len(totals))
	for id := range totals {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	w.toks = append(w.toks, t("java.util.HashMap"), strconv.Itoa(len(ids)))
	for _, id := range ids {
		w.toks = append(w.toks, t("java.lang.Integer"), strconv.FormatInt(id, 10), t("java.lang.Double"), strconv.FormatFloat(totals[id], 'f', -1, 64))
	}
	w.toks = append(w.toks, t("java.util.HashMap"), "1", t("java.lang.String"), w.ref("CalciumAbsorption"), t("java.lang.Double"), "25.5")
	day()
	w.toks = append(w.toks, "0")
	return render(w)
}
