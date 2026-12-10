package crontest

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/rsub122/cronometer-cli/internal/cronometer"
)

// DriftServer is a fake of the public, unauthenticated surface gwt check
// probes: GWT bootstrap, permutation cache.js plus deferred fragments with a
// CronometerService proxy, the serialization policy, /cronometer/app without
// a session, and the REST routes. All data is synthetic.
type DriftServer struct {
	URL string

	// RemovedRPCs answer IncompatibleRemoteServiceException.
	RemovedRPCs map[string]bool
	// NotInBuild are left out of the compiled proxy.
	NotInBuild map[string]bool
	// GoneRoutes (probe path prefixes, e.g. "/api/v3/food/") answer 404.
	GoneRoutes map[string]bool

	mu         sync.Mutex
	CookieSeen bool
	RPCBodies  []string
}

// NewDriftServer starts a DriftServer.
func NewDriftServer(t *testing.T) *DriftServer {
	t.Helper()
	d := &DriftServer{RemovedRPCs: map[string]bool{}, NotInBuild: map[string]bool{}, GoneRoutes: map[string]bool{}}
	srv := httptest.NewServer(http.HandlerFunc(d.serve))
	t.Cleanup(srv.Close)
	d.URL = srv.URL
	return d
}

// proxyJS renders a minified-looking proxy: half the methods through string
// variables, half inline, split over two fragments.
func (d *DriftServer) proxyJS() (string, string) {
	var names []string
	for m := range cronometer.UsedRPCs() {
		if !d.NotInBuild[m] && cronometer.KnownNotInWebBuild[m] == "" {
			names = append(names, m)
		}
	}
	// Pad with unrelated methods so the proxy looks like a real one.
	for i := 0; i < 60; i++ {
		names = append(names, fmt.Sprintf("otherMethod%d", i))
	}
	sort.Strings(names)
	var a, b strings.Builder
	a.WriteString("var Svc='CronometerService_Proxy',Oth='OtherService_Proxy';")
	for i, m := range names {
		w := &a
		if i%2 == 1 {
			w = &b
		}
		if i%3 == 0 {
			fmt.Fprintf(w, "var v%d='%s';function p%d(b,c){var g=new Rq(this,Svc,v%d);return g}\n", i, m, i, i)
		} else {
			fmt.Fprintf(w, "function p%d(b,c){var g=new Rq(this,Svc,'%s');return g}\n", i, m)
		}
	}
	b.WriteString("function q(){new Rq(this,Oth,'notCronometerMethod')}\n")
	return a.String(), b.String()
}

func (d *DriftServer) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Cookie") != "" {
		d.mu.Lock()
		d.CookieSeen = true
		d.mu.Unlock()
	}
	for prefix := range d.GoneRoutes {
		if strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
	}
	fragA, fragB := d.proxyJS()
	switch p := r.URL.Path; {
	case p == "/cronometer/cronometer.nocache.js":
		fmt.Fprintf(w, "function cronometer(){var a='%s';}", Perm)
	case p == "/cronometer/"+Perm+".cache.js":
		fmt.Fprintf(w, "x('app','%s');function __gwtStartLoadingFragment(f){return 'deferredjs/'+f}", Policy)
	case p == "/cronometer/deferredjs/"+Perm+"/1.cache.js":
		fmt.Fprint(w, fragA)
	case p == "/cronometer/deferredjs/"+Perm+"/2.cache.js":
		fmt.Fprint(w, fragB)
	case p == "/cronometer/"+Policy+".gwt.rpc":
		seen := map[string]bool{}
		for _, tpl := range cronometer.ReadTemplates {
			for _, sig := range cronometer.TypeSignatures(tpl) {
				if !seen[sig] {
					seen[sig] = true
					name := sig[:strings.LastIndex(sig, "/")]
					fmt.Fprintf(w, "%s, true, true, false, false, %s, %s\n", name, sig, sig[strings.LastIndex(sig, "/")+1:])
				}
			}
		}
	case p == "/cronometer/app":
		body, _ := io.ReadAll(r.Body)
		d.mu.Lock()
		d.RPCBodies = append(d.RPCBodies, string(body))
		d.mu.Unlock()
		parts := strings.Split(string(body), "|")
		method := ""
		if len(parts) > 6 {
			method = parts[6]
		}
		if d.RemovedRPCs[method] {
			fmt.Fprint(w, `//EX[2,1,["com.google.gwt.user.client.rpc.IncompatibleRemoteServiceException/3936916533","This application is out of date"],0,7]`)
			return
		}
		fmt.Fprint(w, `//EX[2,1,["com.cronometer.shared.user.exceptions.NotLoggedInException/844385496","Invalid or expired session"],0,7]`)
	case strings.HasPrefix(p, "/api/v3/food/"), strings.HasPrefix(p, "/api/v3/user/"):
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"code":401,"message":"Unauthorized"}`)
	case p == "/export":
		w.WriteHeader(http.StatusForbidden)
	case p == "/login/":
		fmt.Fprint(w, `<form><input type="hidden" name="anticsrf" value="SYNTHETIC"/></form>`)
	default:
		http.NotFound(w, r)
	}
}
