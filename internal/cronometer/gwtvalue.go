package cronometer

import (
	"fmt"
	"strconv"
	"strings"
)

// Generic GWT-RPC object model, driven by typeLayouts (generated from the
// live web-app JS by tools/gen_layouts.py). Decoding uses the same field
// orders the server writes; encoding uses the orders the server reads.

// Obj is a decoded GWT object: its type name (no CRC) and its fields in
// stream order. Field values are nil, int64, float64, bool, string (string
// fields and GWT longs, which stay in their base64 wire form), Obj, []any
// (lists/sets/arrays), or []MapEntry.
type Obj struct {
	Type string `json:"type"`
	F    []any  `json:"fields"`
}

// MapEntry is one key/value pair of a decoded java.util map.
type MapEntry struct {
	K any `json:"k"`
	V any `json:"v"`
}

// Short returns the simple class name.
func (o Obj) Short() string { return o.Type[strings.LastIndexAny(o.Type, ".$")+1:] }

// Field returns field i or nil.
func (o Obj) Field(i int) any {
	if i < 0 || i >= len(o.F) {
		return nil
	}
	return o.F[i]
}

// Int returns field i as int64 (0 if absent or not numeric).
func (o Obj) Int(i int) int64 {
	switch v := o.Field(i).(type) {
	case int64:
		return v
	case float64:
		return int64(v)
	case bool:
		if v {
			return 1
		}
	case Obj: // boxed Integer/Long/Double
		return v.Int(0)
	}
	return 0
}

// Float returns field i as float64.
func (o Obj) Float(i int) float64 {
	switch v := o.Field(i).(type) {
	case int64:
		return float64(v)
	case float64:
		return v
	case Obj:
		return v.Float(0)
	}
	return 0
}

// FloatPtr returns field i as *float64 (nil when null).
func (o Obj) FloatPtr(i int) *float64 {
	if o.Field(i) == nil {
		return nil
	}
	f := o.Float(i)
	return &f
}

// Str returns field i as a string ("" when null).
func (o Obj) Str(i int) string {
	if s, ok := o.Field(i).(string); ok {
		return s
	}
	if v, ok := o.Field(i).(Obj); ok && len(v.F) == 1 {
		if s, ok := v.F[0].(string); ok {
			return s
		}
	}
	return ""
}

// Bool returns field i as bool.
func (o Obj) Bool(i int) bool {
	switch v := o.Field(i).(type) {
	case bool:
		return v
	case int64:
		return v != 0
	case Obj:
		return v.Bool(0)
	}
	return false
}

// ObjAt returns field i as an Obj.
func (o Obj) ObjAt(i int) (Obj, bool) {
	v, ok := o.Field(i).(Obj)
	return v, ok
}

// DayString renders a Day object as YYYY-MM-DD ("" if not a Day).
func DayString(v any) string {
	d, ok := v.(Obj)
	if !ok || d.Short() != "Day" || len(d.F) != 3 {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", d.Int(2), d.Int(1), d.Int(0))
}

// ------------------------------------------------------------------ decode

type gwtDecoder struct {
	r    *Response
	pos  int
	seen []any
}

// DecodeValue decodes the single top-level value of a response using the
// generated layouts.
func DecodeValue(r *Response) (any, error) {
	d := &gwtDecoder{r: r, pos: len(r.Tokens) - 1}
	v, err := d.object()
	if err != nil {
		return nil, err
	}
	if d.pos >= 0 {
		return v, fmt.Errorf("GWT decode: %d unread tokens", d.pos+1)
	}
	return v, nil
}

func (d *gwtDecoder) next() (Token, error) {
	if d.pos < 0 {
		return Token{}, fmt.Errorf("GWT decode: ran out of tokens")
	}
	t := d.r.Tokens[d.pos]
	d.pos--
	return t, nil
}

func (d *gwtDecoder) int() (int64, error) {
	t, err := d.next()
	if err != nil {
		return 0, err
	}
	switch {
	case t.IsInt():
		return t.Int, nil
	case t.IsFloat():
		return int64(t.Float), nil
	}
	return 0, fmt.Errorf("GWT decode: expected int, got string %q", t.Str)
}

func (d *gwtDecoder) scalar(kind byte) (any, error) {
	t, err := d.next()
	if err != nil {
		return nil, err
	}
	switch kind {
	case 'z':
		return t.Number() != 0, nil
	case 'j':
		if t.IsStr() {
			return t.Str, nil
		}
		return EncodeLong(int64(t.Number())), nil
	case 's':
		if !t.IsInt() || t.Int == 0 {
			return nil, nil
		}
		s, _ := d.r.StringAt(t.Int)
		return s, nil
	case 'd':
		return t.Number(), nil
	default:
		if t.IsInt() {
			return t.Int, nil
		}
		return t.Number(), nil
	}
}

func (d *gwtDecoder) object() (any, error) {
	ref, err := d.int()
	if err != nil {
		return nil, err
	}
	if ref == 0 {
		return nil, nil
	}
	if ref < 0 {
		i := int(-ref - 1)
		if i >= len(d.seen) {
			return nil, fmt.Errorf("GWT decode: bad back-reference %d", ref)
		}
		return d.seen[i], nil
	}
	sig, ok := d.r.StringAt(ref)
	if !ok {
		return nil, fmt.Errorf("GWT decode: bad type ref %d", ref)
	}
	name := sig
	if i := strings.LastIndex(sig, "/"); i > 0 {
		name = sig[:i]
	}
	slot := len(d.seen)
	d.seen = append(d.seen, nil)
	v, err := d.read(name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	d.seen[slot] = v
	return v, nil
}

func (d *gwtDecoder) list(n int64) ([]any, error) {
	if n < 0 || n > 1_000_000 {
		return nil, fmt.Errorf("GWT decode: bad collection size %d", n)
	}
	out := make([]any, 0, n)
	for i := int64(0); i < n; i++ {
		v, err := d.object()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (d *gwtDecoder) mapEntries() ([]MapEntry, error) {
	n, err := d.int()
	if err != nil {
		return nil, err
	}
	out := make([]MapEntry, 0, n)
	for i := int64(0); i < n; i++ {
		k, err := d.object()
		if err != nil {
			return nil, err
		}
		v, err := d.object()
		if err != nil {
			return nil, err
		}
		out = append(out, MapEntry{k, v})
	}
	return out, nil
}

func (d *gwtDecoder) read(name string) (any, error) {
	switch name {
	case "java.lang.String":
		return d.scalar('s')
	case "java.lang.Integer", "java.lang.Short", "java.lang.Byte", "java.lang.Character":
		v, err := d.int()
		return Obj{Type: name, F: []any{v}}, err
	case "java.lang.Double", "java.lang.Float":
		v, err := d.scalar('d')
		return Obj{Type: name, F: []any{v}}, err
	case "java.lang.Boolean":
		v, err := d.scalar('z')
		return Obj{Type: name, F: []any{v}}, err
	case "java.lang.Long", "java.util.Date", "java.sql.Date", "java.sql.Time":
		v, err := d.scalar('j')
		return Obj{Type: name, F: []any{v}}, err
	case "java.sql.Timestamp":
		v, err := d.scalar('j')
		if err != nil {
			return nil, err
		}
		n, err := d.int()
		return Obj{Type: name, F: []any{v, n}}, err
	case "java.util.ArrayList", "java.util.LinkedList", "java.util.HashSet", "java.util.LinkedHashSet",
		"java.util.Vector", "java.util.Arrays$ArrayList", "java.util.Stack":
		n, err := d.int()
		if err != nil {
			return nil, err
		}
		return d.list(n)
	case "java.util.TreeSet":
		if _, err := d.object(); err != nil { // comparator
			return nil, err
		}
		n, err := d.int()
		if err != nil {
			return nil, err
		}
		return d.list(n)
	case "java.util.Collections$SingletonList":
		return d.list(1)
	case "java.util.Collections$EmptyList", "java.util.Collections$EmptySet":
		return []any{}, nil
	case "java.util.Collections$EmptyMap":
		return []MapEntry{}, nil
	case "java.util.HashMap", "java.util.IdentityHashMap",
		// FoodContributionMap (getTotalNutrients) is a custom-serialized map:
		// size, then Integer nutrient id -> ArrayList<FoodContribution>
		// (live 2026-11-19).
		"com.cronometer.shared.foods.models.FoodContributionMap":
		return d.mapEntries()
	case "java.util.LinkedHashMap":
		if _, err := d.scalar('z'); err != nil { // accessOrder
			return nil, err
		}
		return d.mapEntries()
	case "java.util.TreeMap":
		if _, err := d.object(); err != nil { // comparator
			return nil, err
		}
		return d.mapEntries()
	}
	if strings.HasPrefix(name, "[L") || strings.HasPrefix(name, "[") {
		n, err := d.int()
		if err != nil {
			return nil, err
		}
		if name == "[I" || name == "[J" || name == "[D" || name == "[Z" {
			out := make([]any, 0, n)
			for i := int64(0); i < n; i++ {
				v, err := d.scalar(name[1] | 0x20)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			}
			return out, nil
		}
		return d.list(n)
	}
	layout, ok := typeLayouts[name]
	if !ok {
		return nil, fmt.Errorf("no layout for type %s", name)
	}
	o := Obj{Type: name, F: make([]any, 0, len(layout))}
	for i := 0; i < len(layout); i++ {
		var v any
		var err error
		if layout[i] == 'o' {
			v, err = d.object()
		} else {
			v, err = d.scalar(layout[i])
		}
		if err != nil {
			return nil, err
		}
		o.F = append(o.F, v)
	}
	return o, nil
}

// ------------------------------------------------------------------ longs

const gwtB64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789$_"

// EncodeLong renders a long the way GWT-RPC does (base64 digits, most
// significant first, no leading zeros; 0 is "A").
func EncodeLong(v int64) string {
	u := uint64(v)
	if u == 0 {
		return "A"
	}
	var buf [11]byte
	i := len(buf)
	for u > 0 {
		i--
		buf[i] = gwtB64[u&63]
		u >>= 6
	}
	return string(buf[i:])
}

// DecodeLong parses a GWT base64 long.
func DecodeLong(s string) (int64, error) {
	if s == "" {
		return 0, fmt.Errorf("empty GWT long")
	}
	var u uint64
	for _, c := range []byte(s) {
		i := strings.IndexByte(gwtB64, c)
		if i < 0 {
			return 0, fmt.Errorf("bad GWT long %q", s)
		}
		u = u<<6 | uint64(i)
	}
	return int64(u), nil
}

// ------------------------------------------------------------------ encode

// RPC builds a GWT-RPC v7 request: string table, method header, parameter
// types and values. Type names are given without CRCs and resolved through
// the live serialization policy (falling back to the CRCs in typeCRCs).
type RPC struct {
	Method string
	params []string
	strs   []string
	idx    map[string]int
	toks   []string
	err    error
}

// NewRPC starts a CronometerService call. paramTypes are GWT parameter
// signatures without CRC ("java.lang.String", "I", "J", "Z", type names).
func NewRPC(method string, paramTypes ...string) *RPC {
	return &RPC{Method: method, params: paramTypes, idx: map[string]int{}}
}

func (r *RPC) ref(s string) int {
	if i, ok := r.idx[s]; ok {
		return i
	}
	r.strs = append(r.strs, s)
	r.idx[s] = len(r.strs)
	return len(r.strs)
}

func (r *RPC) tok(s string) *RPC { r.toks = append(r.toks, s); return r }

// Str writes a string value (nil-able via Null).
func (r *RPC) Str(s string) *RPC { return r.tok("\x00S" + s) }

// Int writes an int.
func (r *RPC) Int(i int64) *RPC { return r.tok(strconv.FormatInt(i, 10)) }

// Long writes a long.
func (r *RPC) Long(v int64) *RPC { return r.tok(EncodeLong(v)) }

// LongRaw writes a long already in GWT base64 form (ids from responses).
func (r *RPC) LongRaw(s string) *RPC {
	if _, err := DecodeLong(s); err != nil && r.err == nil {
		r.err = err
	}
	return r.tok(s)
}

// Double writes a double.
func (r *RPC) Double(f float64) *RPC { return r.tok(FormatDouble(f)) }

// Bool writes a boolean.
func (r *RPC) Bool(b bool) *RPC {
	if b {
		return r.tok("1")
	}
	return r.tok("0")
}

// Null writes a null object or string.
func (r *RPC) Null() *RPC { return r.tok("0") }

// Obj writes an object of the given type name; fields writes its fields.
func (r *RPC) Obj(typeName string, fields func(*RPC)) *RPC {
	r.tok("\x00T" + typeName)
	if fields != nil {
		fields(r)
	}
	return r
}

// DayObj writes a Day.
func (r *RPC) DayObj(y, m, d int) *RPC {
	return r.Obj("com.cronometer.shared.entries.models.Day", func(w *RPC) {
		w.Int(int64(d)).Int(int64(m)).Int(int64(y))
	})
}

// Boxed writers.
func (r *RPC) Integer(i int64) *RPC {
	return r.Obj("java.lang.Integer", func(w *RPC) { w.Int(i) })
}
func (r *RPC) DoubleObj(f float64) *RPC {
	return r.Obj("java.lang.Double", func(w *RPC) { w.Double(f) })
}
func (r *RPC) DoublePtr(f *float64) *RPC {
	if f == nil {
		return r.Null()
	}
	return r.DoubleObj(*f)
}
func (r *RPC) BooleanObj(b bool) *RPC {
	return r.Obj("java.lang.Boolean", func(w *RPC) { w.Bool(b) })
}

// FormatDouble renders a float the way the web app does: integral values
// without a decimal point.
func FormatDouble(f float64) string {
	if f == float64(int64(f)) && f < 1e15 && f > -1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func gwtEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "|", `\!`)
	return strings.ReplaceAll(s, "\x00", `\0`)
}

// Encode renders the request body. header is the policy strong name,
// nonce the session nonce, resolve maps a type name to "name/crc".
func (r *RPC) Encode(header, nonce string, resolve func(string) string) (string, error) {
	if r.err != nil {
		return "", r.err
	}
	r.strs, r.idx = nil, map[string]int{}
	sig := func(t string) string {
		switch t {
		case "I", "J", "Z", "D", "F", "S", "B", "C", "java.util.List", "java.util.Map", "java.util.Set", "java.util.Collection":
			return t
		}
		return resolve(t)
	}
	head := []int{
		r.ref("https://cronometer.com/cronometer/"),
		r.ref(header),
		r.ref("com.cronometer.shared.rpc.CronometerService"),
		r.ref(r.Method),
	}
	var body []string
	for _, h := range head {
		body = append(body, strconv.Itoa(h))
	}
	body = append(body, strconv.Itoa(len(r.params)))
	for _, p := range r.params {
		body = append(body, strconv.Itoa(r.ref(sig(p))))
	}
	// The nonce is always the first parameter value of these methods; it is
	// written as a string like any other.
	for _, t := range r.toks {
		switch {
		case strings.HasPrefix(t, "\x00S"):
			v := t[2:]
			if v == "\x00NONCE" {
				v = nonce
			}
			body = append(body, strconv.Itoa(r.ref(v)))
		case strings.HasPrefix(t, "\x00T"):
			body = append(body, strconv.Itoa(r.ref(sig(t[2:]))))
		default:
			body = append(body, t)
		}
	}
	var b strings.Builder
	b.WriteString("7|0|")
	b.WriteString(strconv.Itoa(len(r.strs)))
	b.WriteByte('|')
	for _, s := range r.strs {
		b.WriteString(gwtEscape(s))
		b.WriteByte('|')
	}
	for _, t := range body {
		b.WriteString(t)
		b.WriteByte('|')
	}
	return b.String(), nil
}

// Nonce writes the session nonce string placeholder.
func (r *RPC) Nonce() *RPC { return r.Str("\x00NONCE") }

// Value writes v as a field of the given kind (layout letter). Objects are
// written generically from their layout, so an Obj decoded from a response
// can be modified and sent back unchanged in every other field.
func (r *RPC) Value(kind byte, v any) *RPC {
	if kind != 'o' {
		switch kind {
		case 'z':
			b, _ := v.(bool)
			if n, ok := v.(int64); ok {
				b = n != 0
			}
			return r.Bool(b)
		case 'j':
			switch x := v.(type) {
			case string:
				return r.LongRaw(x)
			case int64:
				return r.Long(x)
			case nil:
				return r.Long(0)
			}
		case 's':
			if v == nil {
				return r.Null()
			}
			s, _ := v.(string)
			return r.Str(s)
		case 'd':
			switch x := v.(type) {
			case float64:
				return r.Double(x)
			case int64:
				return r.Double(float64(x))
			case nil:
				return r.Double(0)
			}
		default:
			switch x := v.(type) {
			case int64:
				return r.Int(x)
			case float64:
				return r.Int(int64(x))
			case bool:
				if x {
					return r.Int(1)
				}
				return r.Int(0)
			case nil:
				return r.Int(0)
			}
		}
		if r.err == nil {
			r.err = fmt.Errorf("cannot write %T as kind %c", v, kind)
		}
		return r
	}
	switch x := v.(type) {
	case nil:
		return r.Null()
	case []any:
		r.tok("\x00Tjava.util.ArrayList").Int(int64(len(x)))
		for _, e := range x {
			r.Value('o', e)
		}
		return r
	case Obj:
		switch x.Type {
		case "java.lang.Integer", "java.lang.Short", "java.lang.Byte", "java.lang.Character":
			return r.Obj(x.Type, func(w *RPC) { w.Value('i', x.Field(0)) })
		case "java.lang.Double", "java.lang.Float":
			return r.Obj(x.Type, func(w *RPC) { w.Value('d', x.Field(0)) })
		case "java.lang.Boolean":
			return r.Obj(x.Type, func(w *RPC) { w.Value('z', x.Field(0)) })
		case "java.lang.Long":
			return r.Obj(x.Type, func(w *RPC) { w.Value('j', x.Field(0)) })
		case "java.lang.String":
			return r.Obj(x.Type, func(w *RPC) { w.Value('s', x.Field(0)) })
		}
		layout, ok := typeLayouts[x.Type]
		if !ok || len(layout) != len(x.F) {
			if r.err == nil {
				r.err = fmt.Errorf("cannot encode %s (layout %q, %d fields)", x.Type, layout, len(x.F))
			}
			return r
		}
		return r.Obj(x.Type, func(w *RPC) {
			for i := 0; i < len(layout); i++ {
				w.Value(layout[i], x.F[i])
			}
		})
	}
	if r.err == nil {
		r.err = fmt.Errorf("cannot encode %T as object", v)
	}
	return r
}

// NewObj builds an Obj with every field zero/null per its layout.
func NewObj(typeName string) Obj {
	layout := typeLayouts[typeName]
	o := Obj{Type: typeName, F: make([]any, len(layout))}
	for i := 0; i < len(layout); i++ {
		switch layout[i] {
		case 'o', 's':
			o.F[i] = nil
		case 'z':
			o.F[i] = false
		case 'd':
			o.F[i] = float64(0)
		case 'j':
			o.F[i] = "A"
		default:
			o.F[i] = int64(0)
		}
	}
	return o
}

// DayValue returns a Day object for YYYY-MM-DD.
func DayValue(y, m, d int) Obj {
	return Obj{Type: "com.cronometer.shared.entries.models.Day", F: []any{int64(d), int64(m), int64(y)}}
}

// TimeValue returns a Time object (hour, minute, second).
func TimeValue(h, m int) Obj {
	return Obj{Type: "com.cronometer.shared.entries.models.Time", F: []any{int64(h), int64(m), int64(0)}}
}

// Boxed values.
func IntegerValue(i int64) Obj  { return Obj{Type: "java.lang.Integer", F: []any{i}} }
func ShortValue(i int64) Obj    { return Obj{Type: "java.lang.Short", F: []any{i}} }
func DoubleValue(f float64) Obj { return Obj{Type: "java.lang.Double", F: []any{f}} }
