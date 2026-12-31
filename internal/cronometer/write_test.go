package cronometer

import (
	"strings"
	"testing"
	"time"
)

// fill substitutes {placeholders} in a cphoskins/cronometer-mcp template.
func fill(tpl string, kv map[string]string) string {
	for k, v := range kv {
		tpl = strings.ReplaceAll(tpl, "{"+k+"}", v)
	}
	return tpl
}

func encodeNoSession(t *testing.T, r *RPC) string {
	t.Helper()
	c := New(0, nil)
	got, err := r.Encode("H", "N", c.ResolveType)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Reference templates below are copied from cphoskins/cronometer-mcp (MIT),
// with {gwt_header}/{nonce} fixed to H/N, to prove byte-for-byte parity.
func TestUpdateDiaryMatchesReference(t *testing.T) {
	ref := "7|0|12|https://cronometer.com/cronometer/|H|com.cronometer.shared.rpc.CronometerService|" +
		"updateDiary|java.lang.String/2004016611|I|java.util.List|N|" +
		"java.util.Collections$SingletonList/1586180994|" +
		"com.cronometer.shared.entries.changes.AddEntryChange/3949104564|" +
		"com.cronometer.shared.entries.models.Serving/2895043750|" +
		"com.cronometer.shared.entries.models.Day/782579793|" +
		"1|2|3|4|3|5|6|7|8|{user_id}|9|10|1|1|11|12|" +
		"{day}|{month}|{year}|{quantity}|{diary_group}|0|{measure_id}|0|0|" +
		"{weight_grams}|{food_source_id}|A|{food_id}|0|"
	want := fill(ref, map[string]string{"user_id": "1000001", "day": "1", "month": "1", "year": "2030", "quantity": "1",
		"diary_group": "1", "measure_id": "65547", "weight_grams": "40", "food_source_id": "1001", "food_id": "11"})
	s := NewServing(Date{2030, 1, 1}, 1, 1001, 11, 40, nil)
	s.F[4] = int64(65547) // cphoskins packs the measure's low bits into the order field
	// Cronometer web build 462A37A7 (2026-11-02, Serving CRC 2553599101 ->
	// 2895043750) dropped the reference's trailing int field (was F[12]).
	if got := encodeNoSession(t, UpdateDiaryRPC(1000001, s)); got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
}

func TestAddBiometricMatchesReference(t *testing.T) {
	ref := "7|0|9|https://cronometer.com/cronometer/|H|com.cronometer.shared.rpc.CronometerService|" +
		"addBiometric|java.lang.String/2004016611|com.cronometer.shared.biometrics.Biometric/2989635787|I|N|" +
		"com.cronometer.shared.entries.models.Day/782579793|" +
		"1|2|3|4|3|5|6|7|8|6|{value}|9|{day}|{month}|{year}|0|A|0|1|0|{flags}|0|0|0|0|0|{metric_position}|0|{user_id}|"
	want := fill(ref, map[string]string{"value": "180.5", "day": "2", "month": "1", "year": "2030", "flags": "65539", "metric_position": "2", "user_id": "1000001"})
	b := NewBiometric(Date{2030, 1, 2}, 1, 2, 180.5, 65539)
	b.F[4], b.F[10] = nil, nil // our default mirrors the live shape ("{}", Integer 0); the reference sends nulls
	r, err := AddEntryRPC(1000001, b)
	if err != nil {
		t.Fatal(err)
	}
	if got := encodeNoSession(t, r); got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
}

func TestSimpleWritesMatchReference(t *testing.T) {
	cases := []struct {
		name string
		r    *RPC
		want string
	}{
		{"copyDay", CopyDayRPC(1000001, Date{2026, 7, 6}, Date{2030, 1, 2}),
			"7|0|8|https://cronometer.com/cronometer/|H|com.cronometer.shared.rpc.CronometerService|copyDay|java.lang.String/2004016611|I|com.cronometer.shared.entries.models.Day/782579793|N|1|2|3|4|4|5|6|7|7|8|1000001|7|6|7|2026|7|2|1|2030|"},
		{"deleteFast", DeleteFastRPC(1000001, 77),
			"7|0|8|https://cronometer.com/cronometer/|H|com.cronometer.shared.rpc.CronometerService|deleteFast|java.lang.String/2004016611|I|java.lang.Integer/3438268394|N|1|2|3|4|4|5|6|6|7|8|1000001|77|0|"},
		{"deleteRepeatItem", DeleteRepeatItemRPC(1000001, 42),
			"7|0|7|https://cronometer.com/cronometer/|H|com.cronometer.shared.rpc.CronometerService|deleteRepeatItem|java.lang.String/2004016611|I|N|1|2|3|4|3|5|6|6|7|1000001|42|"},
		{"addRepeatItem", AddRepeatItemRPC(1000001, "Fake Oats", 2, []int{1, 3}, 1, 1001, 11),
			"7|0|11|https://cronometer.com/cronometer/|H|com.cronometer.shared.rpc.CronometerService|addRepeatItem|java.lang.String/2004016611|I|com.cronometer.shared.repeatitems.RepeatItem/477684891|N|java.util.ArrayList/4159755760|java.lang.Integer/3438268394|Fake Oats|1|2|3|4|3|5|6|7|8|1000001|7|2|9|2|10|1|10|3|0|11|1|0|1001|11|0|"},
		{"removeMeasurement", mustRPC(RemoveEntryRPC(1000001, "biometric", "FAKE01")),
			"7|0|8|https://cronometer.com/cronometer/|H|com.cronometer.shared.rpc.CronometerService|removeMeasurement|java.lang.String/2004016611|J|I|N|1|2|3|4|3|5|6|7|8|FAKE01|1000001|"},
		// Live signature is (String, Day, Z, I); cphoskins' older template used a Boolean object.
		{"setDayComplete", SetDayCompleteRPC(1000001, Date{2030, 1, 1}, true),
			"7|0|9|https://cronometer.com/cronometer/|H|com.cronometer.shared.rpc.CronometerService|setDayComplete|java.lang.String/2004016611|com.cronometer.shared.entries.models.Day/782579793|Z|I|N|1|2|3|4|4|5|6|7|8|9|6|1|1|2030|1|1000001|"},
		{"setUserPreference", SetUserPreferenceRPC(1000001, "macroProtein", "26"),
			"7|0|9|https://cronometer.com/cronometer/|H|com.cronometer.shared.rpc.CronometerService|setUserPreference|java.lang.String/2004016611|I|N|macroProtein|26|1|2|3|4|4|5|6|5|5|7|1000001|8|9|"},
		// Live web app shape (2026-12-31): retireFood(nonce, foodId, replacementFoodId=0).
		{"retireFood", RetireFoodRPC(3003),
			"7|0|7|https://cronometer.com/cronometer/|H|com.cronometer.shared.rpc.CronometerService|retireFood|java.lang.String/2004016611|I|N|1|2|3|4|3|5|6|6|7|3003|0|"},
	}
	for _, c := range cases {
		if got := encodeNoSession(t, c.r); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

func mustRPC(r *RPC, err error) *RPC {
	if err != nil {
		panic(err)
	}
	return r
}

func TestGenericEncodeRoundTripsDecodedEntries(t *testing.T) {
	// A decoded serving (live shape, fake values) re-encodes field for field.
	s := Obj{Type: tServing, F: []any{DayValue(2030, 1, 1), true, true, nil, int64(65537), TimeValue(8, 30), int64(1000001),
		float64(40), int64(1001), "FAKE02", int64(11), int64(0)}}
	r, err := EditEntryRPC(1000001, s)
	if err != nil {
		t.Fatal(err)
	}
	got := encodeNoSession(t, r)
	if !strings.Contains(got, "|1|1|0|65537|") || !strings.Contains(got, "|8|30|0|1000001|40|1001|FAKE02|11|0|1000001|") {
		t.Fatalf("edit encode: %s", got)
	}
	if _, err := RemoveEntryRPC(1, "serving", "not base64!"); err == nil {
		t.Fatal("bad id must be rejected")
	}
	if _, err := AddEntryRPC(1, s); err == nil {
		t.Fatal("servings must go through updateDiary")
	}
	bad := Obj{Type: tServing, F: []any{1}}
	if _, err := EditEntryRPC(1, bad); err != nil {
		t.Fatal(err)
	} else if _, err := mustRPC(EditEntryRPC(1, bad)).Encode("H", "N", New(0, nil).ResolveType); err == nil {
		t.Fatal("wrong field count must fail to encode")
	}
}

func TestMeasuresAndPickers(t *testing.T) {
	m := func(id int64, name string, amt, g float64) Obj {
		o := NewObj("com.cronometer.shared.foods.models.Measure")
		o.F[0], o.F[4], o.F[6], o.F[9] = amt, id, name, g
		return o
	}
	f := NewObj("com.cronometer.shared.foods.models.Food")
	f.F[10] = Obj{Type: "com.cronometer.shared.foods.models.FoodMeasures", F: []any{int64(2), []any{m(1, "mL", 100, 100), m(2, "fl oz", 1, 29.574)}}}
	ms := FoodMeasures(f)
	if len(ms) != 2 || ms[0].GramsPerOne != 1 || !ms[1].Default {
		t.Fatalf("measures: %+v", ms)
	}
	if p, _ := PickMeasure(ms, ""); p.ID != 2 {
		t.Fatalf("default pick: %+v", p)
	}
	if p, _ := PickMeasure(ms, "ML"); p.ID != 1 {
		t.Fatalf("name pick: %+v", p)
	}
	if _, err := PickMeasure(ms, "cup"); err == nil {
		t.Fatal("unknown measure must error")
	}
}

func TestAddFastRPCShape(t *testing.T) {
	start := int64(1909159200000)
	f := NewOpenFast("probe", start, 16*3600*1000)
	got := encodeNoSession(t, AddFastRPC(1000001, f))
	if !strings.Contains(got, "addFast") {
		t.Fatalf("missing addFast: %s", got)
	}
	if !strings.Contains(got, "com.cronometer.shared.fasting.Fast/") {
		t.Fatalf("missing Fast type: %s", got)
	}
	if !strings.Contains(got, "probe") {
		t.Fatalf("missing name: %s", got)
	}
	// Open with goal: F[7] is the start, F[2] the planned end (start+goal).
	if f.F[7] != EncodeLong(start) || !strings.Contains(got, EncodeLong(start+16*3600*1000)) {
		t.Fatalf("goal fast shape: F7=%v body=%s", f.F[7], got)
	}
	if f.F[5] != "probe" || f.F[1] != nil {
		t.Fatalf("name must be in F[5] (F[1] is not persisted): %#v", f.F)
	}
	open := NewOpenFast("", start, 0)
	if open.F[2] != nil || open.F[7] != EncodeLong(start) {
		t.Fatalf("open-ended fast shape: %#v", open.F)
	}
}

func TestCompletedFastUsesStartInF7(t *testing.T) {
	startMS := int64(1909159200000)
	endMS := int64(1909216800000)
	f := NewCompletedFast("done", startMS, endMS)
	if f.F[7] != EncodeLong(startMS) {
		t.Fatalf("F[7] want start, got %v", f.F[7])
	}
	got := encodeNoSession(t, AddFastRPC(1000001, f))
	if !strings.Contains(got, EncodeLong(endMS)) {
		t.Fatalf("missing end long: %s", got)
	}
	edit := encodeNoSession(t, EditFastRPC(1000001, f))
	if !strings.Contains(edit, "editFast") {
		t.Fatalf("missing editFast: %s", edit)
	}
}

func TestFastViewStatuses(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	start, end := int64(1909159200000), int64(1909216800000) // 2030-07-01 18:00Z .. 07-02 10:00Z
	done := NewCompletedFast("c", start, end)
	done.F[3] = int64(43)
	cases := []struct {
		now  int64
		want string
	}{{start - 1, "upcoming"}, {start + 1000, "active"}, {end + 1, "completed"}}
	for _, c := range cases {
		v := DecodeFast(done, ny, time.UnixMilli(c.now))
		if v.Status != c.want || v.FastID != 43 || v.Name != "c" || v.DurationHours != 16 {
			t.Fatalf("now=%d: %+v", c.now, v)
		}
	}
	v := DecodeFast(done, ny, time.UnixMilli(end+1))
	if v.Start != "2030-07-01T14:00:00-04:00" || v.End != "2030-07-02T06:00:00-04:00" {
		t.Fatalf("times: %+v", v)
	}
	open := DecodeFast(NewOpenFast("o", start, 0), ny, time.UnixMilli(start+2*3600*1000))
	if open.Status != "active" || !open.IsActive || open.End != "" || open.ElapsedHours != 2 {
		t.Fatalf("open: %+v", open)
	}
}
