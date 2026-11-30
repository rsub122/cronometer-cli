package cronometer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func okResponse(tokens []string, strs []string) string {
	q := make([]string, len(strs))
	for i, s := range strs {
		q[i] = fmt.Sprintf("%q", s)
	}
	return "//OK[" + strings.Join(tokens, ",") + ",[" + strings.Join(q, ",") + "],0,7]"
}

// reversed turns a consumption-order sequence into GWT wire order.
func reversed(seq ...string) []string {
	out := make([]string, len(seq))
	for i, s := range seq {
		out[len(seq)-1-i] = s
	}
	return out
}

func TestDecodeResponseKindsAndExceptions(t *testing.T) {
	r, err := DecodeResponse(okResponse([]string{"3", "1.5", `"BXW0DA"`, "-2"}, []string{"a", "b\\x3Cc"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Tokens) != 4 || !r.Tokens[0].IsInt() || !r.Tokens[1].IsFloat() || !r.Tokens[2].IsStr() || r.Tokens[3].Int != -2 {
		t.Fatalf("bad tokens: %+v", r.Tokens)
	}
	if _, err := DecodeResponse(`//EX[2,1,["com.cronometer.shared.user.exceptions.NotLoggedInException/844385496","Invalid or expired session"],0,7]`); err != ErrNotLoggedIn {
		t.Fatalf("want ErrNotLoggedIn, got %v", err)
	}
	if _, err := DecodeResponse(`//EX[2,1,["com.google.gwt.user.client.rpc.IncompatibleRemoteServiceException/3936916533","bad"],0,7]`); err != ErrIncompatible {
		t.Fatalf("want ErrIncompatible, got %v", err)
	}
	if _, err := DecodeResponse(`<html>`); err == nil {
		t.Fatal("want error for non-GWT body")
	}
	// GWT splits very large payloads with ].concat([
	r, err = DecodeResponse(`//OK[1,2].concat([3,["x"],0,7])`)
	if err == nil && len(r.Tokens) != 3 {
		t.Fatalf("concat handling: %+v", r.Tokens)
	}
}

func TestPolicyParseCheckAndCRCRewrite(t *testing.T) {
	policy := ParsePolicy("@FinalFields, false\n" +
		"com.cronometer.shared.entries.models.Day, true, true, true, true, com.cronometer.shared.entries.models.Day/111, 111\n" +
		"java.lang.String, true, true, true, true, java.lang.String/2004016611, 2004016611\n")
	if policy["com.cronometer.shared.entries.models.Day"] != "com.cronometer.shared.entries.models.Day/111" {
		t.Fatalf("policy parse: %v", policy)
	}
	out := renderTemplate(tplGetDailyMacroTargetTemplate, map[string]string{"header": "H", "nonce": "N", "user_id": "7", "day": "6", "month": "10", "year": "2026"}, policy)
	if !strings.Contains(out, "models.Day/111|") || strings.Contains(out, "782579793") {
		t.Fatalf("CRC not rewritten: %s", out)
	}
	if !strings.Contains(out, "|H|") || !strings.Contains(out, "|N|1|2|3|4|3|5|6|7|8|7|7|6|10|2026|") {
		t.Fatalf("placeholders: %s", out)
	}
	checks := CheckPolicy(policy)
	foundMissing := false
	for _, c := range checks {
		if c.Method == "generateAuthorizationToken" && !c.OK {
			foundMissing = true
		}
	}
	if !foundMissing {
		t.Fatal("expected AuthScope to be reported missing")
	}
}

func TestParseMacroTargets(t *testing.T) {
	strs := []string{
		"com.cronometer.shared.targets.models.MacroTargetTemplate/3691130822",
		"java.lang.Double/858496421", "Rigorous", "My Plan", "java.lang.Integer/3438268394",
	}
	seq := []string{"1", "0", "2", "100.0", "0", "0", "2", "2000.0", "2", "70.0", "0", "0", "5", "42", "3", "0", "4", "2", "150.0", "0"}
	r, err := DecodeResponse(okResponse(reversed(seq...), strs))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseMacroTargets(r)
	if err != nil {
		t.Fatal(err)
	}
	if m.TemplateID != 42 || m.TemplateName != "My Plan" || *m.Calories != 2000 || *m.ProteinG != 150 || *m.FatG != 70 || *m.NetCarbsG != 100 {
		t.Fatalf("bad parse: %+v", m)
	}
}

func TestParseRepeatedItems(t *testing.T) {
	strs := []string{"java.util.ArrayList/4159755760", "com.cronometer.shared.repeatitems.RepeatItem/477684891", "java.lang.Integer/3438268394", "Coffee, brewed"}
	seq := []string{"1", "1", "2", "12.0", "1", "2", "3", "0", "3", "1", "0", "4", "0", "658545", "5828", "16104", "0"}
	r, err := DecodeResponse(okResponse(reversed(seq...), strs))
	if err != nil {
		t.Fatal(err)
	}
	items := ParseRepeatedItems(r)
	if len(items) != 1 {
		t.Fatalf("want 1 item, got %+v", items)
	}
	it := items[0]
	if it.RepeatItemID != 658545 || it.FoodSourceID != 5828 || it.FoodID != 16104 || it.Quantity != 12 || it.FoodName != "Coffee, brewed" || len(it.DaysOfWeek) != 2 || *it.DaysOfWeek[1] != 1 {
		t.Fatalf("bad item: %+v", it)
	}
}

func TestParseDiaryGroups(t *testing.T) {
	strs := []string{"java.util.HashMap/1", "java.lang.String/2004016611", "Breakfast", "DG02", "true", "DG02ON", "Pre-Workout", "DG06", "false", "DG06ON"}
	// value precedes key: (type, value), (type, key)
	tokens := []string{"123", "2", "3", "2", "4", "2", "5", "2", "6", "2", "7", "2", "8", "2", "9", "2", "10"}
	r, err := DecodeResponse(okResponse(tokens, strs))
	if err != nil {
		t.Fatal(err)
	}
	g := ParseDiaryGroups(r)
	if len(g) != 2 || g[0].Name != "Breakfast" || !g[0].Enabled || g[0].WireIndex != 1 || g[1].Name != "Pre-Workout" || g[1].Enabled {
		t.Fatalf("bad groups: %+v", g)
	}
}

func TestNormalizeKeyAndCSV(t *testing.T) {
	cases := map[string]string{
		"Energy (kcal)":        "energy_kcal",
		"B12 (Cobalamin) (µg)": "b12_cobalamin_ug",
		"Food Name":            "food_name",
		"Trans-Fats (g)":       "trans_fats_g",
		"Omega-3 (g)":          "omega_3_g",
	}
	for in, want := range cases {
		if got := NormalizeKey(in); got != want {
			t.Errorf("NormalizeKey(%q)=%q want %q", in, got, want)
		}
	}
	rows, keys, err := ParseExportCSV("\ufeffDay,Time,Group,Food Name,Amount,Energy (kcal),Protein (g)\n2026-10-05,08:00,Breakfast,\"Oats, rolled\",1.00 cup,307.2,10.7\n2026-10-05,,Lunch,Apple,1 medium,,0.5\n", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || keys[3] != "food_name" || rows[0]["food_name"] != "Oats, rolled" || rows[0]["energy_kcal"] != 307.2 || rows[1]["energy_kcal"] != nil || rows[0]["amount"] != "1.00 cup" {
		t.Fatalf("bad rows: %+v", rows)
	}
	raw, _, _ := ParseExportCSV("Energy (kcal)\n5\n", true)
	if raw[0]["Energy (kcal)"] != 5.0 {
		t.Fatalf("raw keys: %+v", raw)
	}
}

func TestSessionFileIsPrivateAndRefusesOpenPerms(t *testing.T) {
	dir := t.TempDir()
	p := SessionPath(filepath.Join(dir, "cfg"))
	s := &Session{UserID: "1", Cookies: map[string]string{"sesnonce": "x"}}
	if err := SaveSession(p, s); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}
	dst, _ := os.Stat(filepath.Dir(p))
	if dst.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", dst.Mode().Perm())
	}
	if _, err := LoadSession(p); err != nil {
		t.Fatal(err)
	}
	os.Chmod(p, 0o644)
	if _, err := LoadSession(p); err == nil {
		t.Fatal("expected refusal on 0644 session file")
	}
	if _, err := LoadSession(filepath.Join(dir, "nope.json")); err != ErrNoSession {
		t.Fatalf("want ErrNoSession, got %v", err)
	}
	if MaskEmail("user@example.com") != "u***@example.com" {
		t.Fatal(MaskEmail("user@example.com"))
	}
}

// fakeCronometer emulates the routes this client uses, with the shapes
// documented by the open-source clients.
func fakeCronometer(t *testing.T, password string) *httptest.Server {
	t.Helper()
	const perm = "ABCDEF0123456789ABCDEF0123456789"
	const pol = "11112222333344445555666677778888"
	nonce := "N1"
	rotations := 1
	mux := http.NewServeMux()
	mux.HandleFunc("/cronometer/cronometer.nocache.js", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "function cronometer(){var a='%s';}", perm)
	})
	mux.HandleFunc("/cronometer/"+perm+".cache.js", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "x('app','%s')", pol)
	})
	mux.HandleFunc("/cronometer/"+pol+".gwt.rpc", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "com.cronometer.shared.entries.models.Day, true, true, true, true, com.cronometer.shared.entries.models.Day/999, 999\n")
	})
	mux.HandleFunc("/login/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<form><input type="hidden" name="anticsrf" value="CSRF1"/></form>`)
	})
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("anticsrf") != "CSRF1" || r.Form.Get("password") != password {
			fmt.Fprint(w, `{"error":"Invalid email or password"}`)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "sesnonce", Value: nonce, Path: "/"})
		fmt.Fprint(w, `{"success":true,"redirect":"/"}`)
	})
	mux.HandleFunc("/cronometer/app", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-GWT-Permutation") != perm || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/x-gwt-rpc") {
			http.Error(w, "bad headers", 500)
			return
		}
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		if !strings.Contains(body, "|"+pol+"|") {
			fmt.Fprint(w, `//EX[2,1,["com.google.gwt.user.client.rpc.IncompatibleRemoteServiceException/3936916533","x"],0,7]`)
			return
		}
		if c, _ := r.Cookie("sesnonce"); c == nil || c.Value != nonce {
			fmt.Fprint(w, `//EX[2,1,["com.cronometer.shared.user.exceptions.NotLoggedInException/844385496","Invalid or expired session"],0,7]`)
			return
		}
		switch {
		case strings.Contains(body, "|authenticate|"):
			rotations++
			nonce = fmt.Sprintf("N%d", rotations) // authenticate rotates the session nonce
			http.SetCookie(w, &http.Cookie{Name: "sesnonce", Value: nonce, Path: "/"})
			fmt.Fprint(w, okResponse([]string{"123456", "1", "2", "1", "3"}, []string{"java.lang.String/2004016611", "Breakfast", "DG02"}))
		case strings.Contains(body, "|generateAuthorizationToken|"):
			if !strings.Contains(body, "|"+nonce+"|") || !strings.Contains(body, "|123456|3600|") {
				http.Error(w, "bad token request", 500)
				return
			}
			fmt.Fprint(w, `//OK[1,["TOKEN123"],0,7]`)
		case strings.Contains(body, "|getDailyMacroTargetTemplate|"):
			if !strings.Contains(body, "models.Day/999") {
				fmt.Fprint(w, `//EX[2,1,["com.google.gwt.user.client.rpc.IncompatibleRemoteServiceException/3936916533","crc"],0,7]`)
				return
			}
			strs := []string{"com.cronometer.shared.targets.models.MacroTargetTemplate/3691130822", "java.lang.Double/858496421", "Rigorous", "Daily", "java.lang.Integer/3438268394"}
			fmt.Fprint(w, okResponse(reversed("1", "0", "2", "120.0", "0", "0", "2", "2100.0", "2", "80.0", "0", "0", "0", "3", "0", "4", "2", "160.0", "0"), strs))
		case strings.Contains(body, "|logout|"):
			fmt.Fprint(w, `//OK[[],0,7]`)
		default:
			http.Error(w, "unknown rpc", 500)
		}
	})
	mux.HandleFunc("/export", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("nonce") != "TOKEN123" {
			w.WriteHeader(403)
			return
		}
		fmt.Fprintf(w, "Day,Group,Food Name,Energy (kcal)\n%s,Breakfast,%s,100\n", q.Get("start"), q.Get("generate"))
	})
	mux.HandleFunc("/api/v3/user/123456/food-search/string", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") != "OATS" {
			http.Error(w, "query not uppercased", 400)
			return
		}
		fmt.Fprint(w, `[{"id":24272784,"measureId":66395420,"name":"Oats","measureDisplayName":"1 cup - 81g","score":10,"source":"NCCDB","type":"FOOD"}]`)
	})
	return httptest.NewServer(mux)
}

func TestEndToEndAgainstFakeServer(t *testing.T) {
	const pw = "s3cret-Pa55word"
	srv := fakeCronometer(t, pw)
	defer srv.Close()
	ctx := context.Background()

	bad := New(5*time.Second, nil)
	bad.BaseURL = srv.URL
	if _, err := bad.Login(ctx, "user@example.com", "wrong"); err == nil {
		t.Fatal("expected login failure")
	} else if le := new(LoginError); !errors.As(err, &le) || !strings.Contains(err.Error(), "login step credentials (HTTP 200)") {
		t.Fatalf("want LoginError at step credentials, got %T %v", err, err)
	}

	c := New(5*time.Second, nil)
	c.BaseURL = srv.URL
	sess, err := c.Login(ctx, "user@example.com", pw)
	if err != nil {
		t.Fatal(err)
	}
	if sess.UserID != "123456" || sess.Cookies["sesnonce"] != "N2" || len(sess.DiaryGroups) != 1 {
		t.Fatalf("bad session: %+v", sess)
	}
	path := SessionPath(t.TempDir())
	if err := SaveSession(path, sess); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), pw) || strings.Contains(string(data), "user@example.com") {
		t.Fatal("session file leaked the password or full email")
	}

	loaded, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	c2 := New(5*time.Second, loaded)
	c2.BaseURL = srv.URL
	c2.restoreCookies()
	csv, err := c2.Export(ctx, "daily-summary", "2026-10-01", "2026-10-05")
	if err != nil {
		t.Fatal(err)
	}
	rows, _, _ := ParseExportCSV(csv, false)
	if len(rows) != 1 || rows[0]["food_name"] != "dailySummary" || rows[0]["day"] != "2026-10-01" {
		t.Fatalf("export rows: %+v", rows)
	}
	r, err := c2.Call(ctx, "getDailyMacroTargetTemplate", map[string]string{"day": "5", "month": "10", "year": "2026"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseMacroTargets(r)
	if err != nil || *m.Calories != 2100 || m.TemplateName != "Daily" {
		t.Fatalf("targets: %+v %v", m, err)
	}
	hits, err := c2.SearchFoods(ctx, "oats", 5, "All", "ALL", "All")
	if err != nil || len(hits) != 1 || hits[0].FoodSourceID != 24272784 || hits[0].FoodID != 24272784 || hits[0].DefaultMeasureID != 66395420 {
		t.Fatalf("search: %+v %v", hits, err)
	}
	// Regression (live, 2026-10-06): a call that re-runs authenticate after
	// the command already saved its session rotated the nonce, the new value
	// was never written, and the saved session died. AfterCookieChange must
	// persist the rotated nonce without any call-site help.
	cs := New(5*time.Second, loaded)
	cs.BaseURL = srv.URL
	cs.restoreCookies()
	cs.AfterCookieChange = func() {
		cs.SnapshotCookies()
		if err := SaveSession(path, cs.Session); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cs.Settings(ctx, MacroRatioKeys...); err != nil {
		t.Fatal(err)
	}
	onDisk, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if onDisk.Cookies["sesnonce"] != "N3" {
		t.Fatalf("rotated nonce not persisted: %q", onDisk.Cookies["sesnonce"])
	}
	c4 := New(5*time.Second, onDisk)
	c4.BaseURL = srv.URL
	c4.restoreCookies()
	if err := c4.Verify(ctx); err != nil {
		t.Fatalf("session from disk should still be live: %v", err)
	}
	c2 = c4
	if err := c2.Logout(ctx); err != nil {
		t.Fatal(err)
	}

	// A dead nonce surfaces as ErrNotLoggedIn, not as a bogus token.
	loaded.Cookies["sesnonce"] = "stale"
	c3 := New(5*time.Second, loaded)
	c3.BaseURL = srv.URL
	c3.restoreCookies()
	if err := c3.Verify(ctx); err != ErrNotLoggedIn {
		t.Fatalf("want ErrNotLoggedIn, got %v", err)
	}
	_ = url.Values{}
}

// Layout from rwestergren/cronometer-api-mcp #90 (DG01 = Breakfast), plus an
// unreadable key and DIDEVIMP. Missing DGnnON counts as enabled.
func TestParseDiaryGroupLayout(t *testing.T) {
	strs := []string{"java.util.HashMap/1", "java.lang.String/2004016611", "Breakfast", "DG01", "Uncategorized", "DG05", "4", "DIDEVIMP", "DG03"}
	tokens := []string{"9", "2", "3", "2", "4", "2", "5", "2", "6", "2", "7", "2", "8", "2"}
	r, err := DecodeResponse(okResponse(tokens, strs))
	if err != nil {
		t.Fatal(err)
	}
	l := ParseDiaryGroupLayout(r)
	if len(l.Groups) != 2 || l.Groups[0].Name != "Breakfast" || l.Groups[0].WireIndex != 0 || !l.Groups[0].Enabled ||
		l.Groups[1].Name != "Uncategorized" || l.Groups[1].WireIndex != 4 || !l.Groups[1].DeviceData {
		t.Fatalf("groups: %+v", l.Groups)
	}
	if l.DeviceGroup == nil || *l.DeviceGroup != 4 {
		t.Fatalf("DIDEVIMP: %v", l.DeviceGroup)
	}
	if len(l.Unreadable) != 1 || l.Unreadable[0] != "DG03" {
		t.Fatalf("unreadable: %v", l.Unreadable)
	}
	s := &Session{}
	s.SetDiaryGroupLayout(l, time.Now())
	if s.DiaryGroupsReadAt.IsZero() || len(s.DiaryGroups) != 2 || s.DeviceGroup == nil || len(s.DiaryGroupsUnreadable) != 1 {
		t.Fatalf("session: %+v", s)
	}
}
