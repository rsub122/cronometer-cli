package cronometer

import "testing"

func TestRPCEncodeMatchesWebAppShape(t *testing.T) {
	// removeServing as the web app sends it (shape from cphoskins/cronometer-mcp).
	r := NewRPC("removeServing", "java.lang.String", "J", "I").Nonce().LongRaw("D80lp$").Int(1000001)
	got, err := r.Encode("HEADER", "NONCE", func(n string) string { return n + "/2004016611" })
	if err != nil {
		t.Fatal(err)
	}
	want := "7|0|8|https://cronometer.com/cronometer/|HEADER|com.cronometer.shared.rpc.CronometerService|removeServing|java.lang.String/2004016611|J|I|NONCE|1|2|3|4|3|5|6|7|8|D80lp$|1000001|"
	if got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
	// Re-encoding with a rotated nonce must not keep the old one.
	got2, _ := r.Encode("HEADER", "NONCE2", func(n string) string { return n + "/2004016611" })
	if want2 := "7|0|8|https://cronometer.com/cronometer/|HEADER|com.cronometer.shared.rpc.CronometerService|removeServing|java.lang.String/2004016611|J|I|NONCE2|1|2|3|4|3|5|6|7|8|D80lp$|1000001|"; got2 != want2 {
		t.Fatalf("re-encode: %s", got2)
	}
}

func TestRPCEscapesUserText(t *testing.T) {
	r := NewRPC("x", "java.lang.String", "java.lang.String").Nonce().Str(`a|b\c {nonce}`)
	got, _ := r.Encode("H", "N", func(n string) string { return n })
	if want := `7|0|7|https://cronometer.com/cronometer/|H|com.cronometer.shared.rpc.CronometerService|x|java.lang.String|N|a\!b\\c {nonce}|1|2|3|4|2|5|5|6|7|`; got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
}

func TestGWTLongRoundTrip(t *testing.T) {
	for _, v := range []int64{0, 1, 63, 64, 1 << 40, 123456789012} {
		s := EncodeLong(v)
		back, err := DecodeLong(s)
		if err != nil || back != v {
			t.Fatalf("%d -> %s -> %d %v", v, s, back, err)
		}
	}
	if EncodeLong(0) != "A" {
		t.Fatal("zero long must be A")
	}
}

func TestDecodeValueBiometricList(t *testing.T) {
	strs := []string{"java.util.ArrayList/4159755760", "com.cronometer.shared.biometrics.Biometric/2989635787",
		"com.cronometer.shared.entries.models.Day/782579793", "{}", "java.lang.Integer/3438268394"}
	reading := []string{"1", "1", "2", "180.5", "3", "9", "3", "2026", "0", `"AAAAAB"`, "4", "1", "0", "5", "0", "0", "5", "0", "0", "0", "2", "1000001"}
	v, err := DecodeValue(gwtOK(t, reading, strs))
	if err != nil {
		t.Fatal(err)
	}
	list := v.([]any)
	b := list[0].(Obj)
	if b.Short() != "Biometric" || b.Float(0) != 180.5 || DayString(b.F[1]) != "2026-03-09" || b.Str(3) != "AAAAAB" || b.Int(13) != 2 {
		t.Fatalf("bad decode: %+v", b)
	}
}
