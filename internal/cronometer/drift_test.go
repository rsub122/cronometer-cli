package cronometer_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
	"github.com/rsub122/cronometer-cli/internal/cronometer/crontest"
)

// All servers here are synthetic (crontest.DriftServer).

func TestParseProxyMethods(t *testing.T) {
	js := `var a='CronometerService_Proxy',b='getDayInfo',z='OtherService_Proxy';` +
		`function f(c){var g=new Xq(this,a,b);}` +
		`function h(c){g=new Xq(this,a,'copyDay');}` +
		`function k(c){g=new Xq(this,'CronometerService_Proxy','addFast');}` +
		`function o(c){g=new Xq(this,z,'notOurs');}` +
		`function u(c){g=new Xq(this,a,unbound);}`
	got := cronometer.ParseProxyMethods(js)
	for _, m := range []string{"getDayInfo", "copyDay", "addFast"} {
		if !got[m] {
			t.Errorf("missing %s in %v", m, got)
		}
	}
	if got["notOurs"] || len(got) != 3 {
		t.Errorf("unexpected methods: %v", got)
	}
}

func fullProxy() map[string]bool {
	p := map[string]bool{}
	for m := range cronometer.UsedRPCs() {
		if cronometer.KnownNotInWebBuild[m] == "" {
			p[m] = true
		}
	}
	for i := 0; i < 50; i++ {
		p["filler"+string(rune('a'+i%26))+strings.Repeat("x", i)] = true
	}
	return p
}

func TestCompareWebBuild(t *testing.T) {
	ok := cronometer.CompareWebBuild(fullProxy(), 3)
	if !ok.OK || ok.Result != "ok" || len(ok.Missing) != 0 || len(ok.KnownAbsent) != len(cronometer.KnownNotInWebBuild) {
		t.Fatalf("healthy build: %+v", ok)
	}
	p := fullProxy()
	delete(p, "copyDay")
	delete(p, "getDayInfo")
	bad := cronometer.CompareWebBuild(p, 3)
	if bad.OK || bad.Result != "drift" || strings.Join(bad.Missing, ",") != "copyDay,getDayInfo" {
		t.Fatalf("missing methods: %+v", bad)
	}
	tiny := cronometer.CompareWebBuild(map[string]bool{"getDayInfo": true}, 0)
	if tiny.OK || tiny.Result != "drift" || !strings.Contains(tiny.Error, "compiled layout changed") {
		t.Fatalf("unparsed build: %+v", tiny)
	}
}

func TestClassifyProbe(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{200, `//EX[2,1,["com.cronometer.shared.user.exceptions.NotLoggedInException/844385496","Invalid or expired session"],0,7]`, "present"},
		{200, `//EX[2,1,["com.google.gwt.user.client.rpc.IncompatibleRemoteServiceException/3936916533","x"],0,7]`, "removed_or_changed"},
		{500, `//EX[2,1,["com.google.gwt.user.client.rpc.IncompatibleRemoteServiceException/3936916533","x"],0,7]`, "indeterminate"},
		{200, `//OK[1,[],0,7]`, "present"},
		{429, ``, "indeterminate"},
		{503, `<html>`, "indeterminate"},
		{200, `//EX[2,1,["com.google.gwt.user.client.rpc.SerializationException/1","x"],0,7]`, "unexpected"},
		{403, `<html>blocked</html>`, "unexpected"},
	}
	for _, c := range cases {
		if got, _ := cronometer.ClassifyProbe(c.status, c.body); got != c.want {
			t.Errorf("ClassifyProbe(%d, %q) = %s, want %s", c.status, c.body, got, c.want)
		}
	}
}

func TestClassifyRoute(t *testing.T) {
	form := []byte(`<input type="hidden" name="anticsrf" value="X"/>`)
	cases := []struct {
		name   string
		status int
		body   []byte
		want   string
		ok     bool
	}{
		{"food_detail", 401, nil, "auth_required", true},
		{"food_detail", 403, nil, "auth_required", true},
		{"food_detail", 404, nil, "gone", false},
		{"food_detail", 200, nil, "public", true},
		{"food_detail", 502, nil, "indeterminate", false},
		{"food_detail", 418, nil, "unexpected", false},
		{"control_missing_route", 404, nil, "not_found_as_expected", true},
		{"control_missing_route", 401, nil, "control_failed", false},
		{"login_form", 200, form, "public", true},
		{"login_form", 200, []byte("<form></form>"), "form_changed", false},
		{"login_form", 404, nil, "gone", false},
	}
	for _, c := range cases {
		got, ok := cronometer.ClassifyRoute(c.name, c.status, c.body)
		if got != c.want || ok != c.ok {
			t.Errorf("ClassifyRoute(%s, %d) = %s/%v, want %s/%v", c.name, c.status, got, ok, c.want, c.ok)
		}
	}
}

func TestDriftStatus(t *testing.T) {
	okBuild := cronometer.WebBuildCheck{OK: true, Result: "ok"}
	present := []cronometer.RPCProbe{{Method: "getDayInfo", OK: true, Result: "present"}}
	routes := []cronometer.RouteProbe{{Name: "food_detail", OK: true, Result: "auth_required"}}
	if s := cronometer.DriftStatus(okBuild, present, routes); s != "ok" {
		t.Fatalf("healthy: %s", s)
	}
	if s := cronometer.DriftStatus(cronometer.WebBuildCheck{Result: "indeterminate"}, present, routes); s != "indeterminate" {
		t.Fatalf("network only: %s", s)
	}
	gone := []cronometer.RouteProbe{{Name: "food_detail", Result: "gone"}, {Name: "export", Result: "indeterminate"}}
	if s := cronometer.DriftStatus(okBuild, present, gone); s != "drift" {
		t.Fatalf("gone route beats indeterminate: %s", s)
	}
	removed := []cronometer.RPCProbe{{Method: "getDayInfo", Result: "removed_or_changed"}}
	if s := cronometer.DriftStatus(okBuild, removed, routes); s != "drift" {
		t.Fatalf("removed rpc: %s", s)
	}
}

func probeAll(t *testing.T, d *crontest.DriftServer) (cronometer.WebBuildCheck, []cronometer.RPCProbe, []cronometer.RouteProbe, string) {
	t.Helper()
	c := cronometer.New(5*time.Second, nil)
	c.BaseURL = d.URL
	ctx := context.Background()
	info, err := c.DiscoverGWT(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b := c.CheckWebBuild(ctx, info.Permutation)
	r := c.ProbeRPCs(ctx, info)
	rt := c.ProbeRoutes(ctx)
	return b, r, rt, cronometer.DriftStatus(b, r, rt)
}

func TestProbesHealthy(t *testing.T) {
	d := crontest.NewDriftServer(t)
	b, rpcs, routes, status := probeAll(t, d)
	if status != "ok" || b.Fragments != 2 || !b.OK {
		t.Fatalf("status %s build %+v rpcs %+v routes %+v", status, b, rpcs, routes)
	}
	if len(rpcs) < 15 {
		t.Fatalf("only %d RPC probes", len(rpcs))
	}
	for _, p := range rpcs {
		if p.Method == "logout" || p.Method == "getFood" || p.Method == "getNutrientInfo" || p.Method == "getRecentExercises" {
			t.Fatalf("probed %s", p.Method)
		}
		if cronometer.UsedRPCs()[p.Method] == "write" {
			t.Fatalf("probed write method %s", p.Method)
		}
	}
	if d.CookieSeen {
		t.Fatal("a probe sent a Cookie header")
	}
	for _, body := range d.RPCBodies {
		if !strings.Contains(body, "|"+cronometer.ProbeNonce+"|") && !strings.Contains(body, "|authenticate|") {
			t.Fatalf("probe body without the placeholder nonce: %s", body)
		}
	}
}

func TestProbesDetectDrift(t *testing.T) {
	d := crontest.NewDriftServer(t)
	d.RemovedRPCs["getDayInfo"] = true
	d.NotInBuild["copyDay"] = true
	d.GoneRoutes["/api/v3/food/"] = true
	b, rpcs, routes, status := probeAll(t, d)
	if status != "drift" {
		t.Fatalf("status %s", status)
	}
	if strings.Join(b.Missing, ",") != "copyDay" {
		t.Fatalf("missing %v", b.Missing)
	}
	found := false
	for _, p := range rpcs {
		if p.Method == "getDayInfo" {
			found = p.Result == "removed_or_changed" && !p.OK
		} else if p.Result != "present" {
			t.Fatalf("%s: %s", p.Method, p.Result)
		}
	}
	if !found {
		t.Fatalf("getDayInfo removal not reported: %+v", rpcs)
	}
	for _, p := range routes {
		if p.Name == "food_detail" && (p.Result != "gone" || p.Status != 404) {
			t.Fatalf("food_detail: %+v", p)
		}
	}
}

// Every GWT method the package sends must be in UsedRPCs, so the web-build
// check covers new commands automatically.
func TestUsedRPCsCoversSource(t *testing.T) {
	re := regexp.MustCompile(`NewRPC\("([A-Za-z]+)"|CronometerService\|([A-Za-z]+)\|`)
	files, _ := filepath.Glob("*.go")
	used := cronometer.UsedRPCs()
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			name := m[1] + m[2]
			n++
			if used[name] == "" {
				t.Errorf("%s sends %s, which UsedRPCs does not list", f, name)
			}
		}
	}
	if n < 20 {
		t.Fatalf("only %d methods found in source", n)
	}
}

// getRecentExercises was removed by Cronometer by 2026-12-15: it is listed
// in RemovedRPCs, off the gwt read allow-list, and not in KnownNotInWebBuild.
func TestRecentExercisesIsRemoved(t *testing.T) {
	if _, ok := cronometer.RemovedRPCs["getRecentExercises"]; !ok {
		t.Fatal("getRecentExercises is not in RemovedRPCs")
	}
	for _, m := range cronometer.ReadMethods {
		if m == "getRecentExercises" {
			t.Fatal("getRecentExercises is still allow-listed for gwt read")
		}
	}
	if _, ok := cronometer.KnownNotInWebBuild["getRecentExercises"]; ok {
		t.Fatal("getRecentExercises is still in KnownNotInWebBuild")
	}
	c := cronometer.New(time.Second, &cronometer.Session{UserID: "1", Cookies: map[string]string{}})
	_, err := c.ReadRPC("getRecentExercises", nil)
	if err == nil || !strings.Contains(err.Error(), "no longer a Cronometer RPC") || !strings.Contains(err.Error(), "exercises export") {
		t.Fatalf("getRecentExercises read: %v", err)
	}
}

// A removed RPC that the fake server still answers as removed must not make
// the drift status fail, because it is no longer probed.
func TestProbesSkipRemovedRecentExercises(t *testing.T) {
	d := crontest.NewDriftServer(t)
	d.RemovedRPCs["getRecentExercises"] = true
	d.NotInBuild["getRecentExercises"] = true
	_, rpcs, _, status := probeAll(t, d)
	if status != "ok" {
		t.Fatalf("status %s", status)
	}
	for _, p := range rpcs {
		if p.Method == "getRecentExercises" {
			t.Fatal("probed removed getRecentExercises")
		}
	}
	for _, body := range d.RPCBodies {
		if strings.Contains(body, "|getRecentExercises|") {
			t.Fatal("sent getRecentExercises")
		}
	}
}

// deleteFood left Cronometer's web build by 2026-12-31 (issue #2). The CLI
// retires foods with retireFood instead, so deleteFood is recorded in
// RemovedRPCs, is no longer a used write, and a web build without it is ok.
func TestDeleteFoodReplacedByRetireFood(t *testing.T) {
	if why, ok := cronometer.RemovedRPCs["deleteFood"]; !ok || !strings.Contains(why, "retireFood") {
		t.Fatalf("deleteFood RemovedRPCs note: %q", why)
	}
	used := cronometer.UsedRPCs()
	if _, ok := used["deleteFood"]; ok {
		t.Fatal("deleteFood is still a used RPC")
	}
	if used["retireFood"] != "write" {
		t.Fatalf("retireFood = %q, want write", used["retireFood"])
	}
	if _, ok := cronometer.KnownNotInWebBuild["deleteFood"]; ok {
		t.Fatal("deleteFood is in KnownNotInWebBuild")
	}
	d := crontest.NewDriftServer(t)
	d.NotInBuild["deleteFood"] = true
	wb, _, _, status := probeAll(t, d)
	if status != "ok" {
		t.Fatalf("status %s: %+v", status, wb)
	}
	for _, body := range d.RPCBodies {
		if strings.Contains(body, "|deleteFood|") || strings.Contains(body, "|retireFood|") {
			t.Fatalf("probe sent a food write: %s", body)
		}
	}
	// A web build that drops retireFood is drift.
	d2 := crontest.NewDriftServer(t)
	d2.NotInBuild["retireFood"] = true
	if _, _, _, status := probeAll(t, d2); status == "ok" {
		t.Fatal("missing retireFood was not reported")
	}
}
