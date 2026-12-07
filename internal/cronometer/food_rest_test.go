package cronometer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// All values here are invented; the JSON shape mirrors the live
// GET /api/v3/food/{id} answer (2026-12-07).
const fakeRESTFood = `{"id":900001,"owner":0,"name":"Fake Fruit, Green","source":"NCCDB",
"defaultMeasureId":70000003,"foodType":"FOOD",
"measures":[
 {"id":70000001,"name":"cup","value":150.5,"amount":1.0,"type":"Weight","derived":false,"hidden":false},
 {"id":70000002,"name":"mL","value":100.0,"amount":100.0,"type":"Weight","derived":false,"hidden":false},
 {"id":70000003,"name":"each","value":70.0,"amount":1.0,"type":"Weight","derived":false,"hidden":false},
 {"id":70000004,"name":"serving (derived)","value":33.0,"amount":1.0,"type":"Weight","derived":true,"hidden":false},
 {"id":0,"name":"broken","value":10.0,"amount":1.0,"derived":false},
 {"id":70000005,"name":"g","value":1.0,"amount":1.0,"type":"Weight","derived":false,"hidden":false}],
"nutrients":[{"id":208,"amount":60.0,"type":"PRIMARY"},{"id":203,"amount":1.5,"type":"PRIMARY"},{"id":205,"amount":14.0,"type":"PRIMARY"},{"id":291,"amount":3.0,"type":"PRIMARY"}],
"translations":[{"name":"Fake Fruit, Green","languageCode":"en"},{"name":"Fake Fruit, Raw","languageCode":"en"},{"name":"Fausse Frucht","languageCode":"de"}]}`

func TestParseFoodLiveShape(t *testing.T) {
	f, err := ParseFood([]byte(fakeRESTFood))
	if err != nil {
		t.Fatal(err)
	}
	if f.ID != 900001 || f.Name != "Fake Fruit, Green" || f.Source != "NCCDB" || f.DefaultMeasureID != 70000003 {
		t.Fatalf("food: %+v", f)
	}
	if got := strings.Join(f.EnglishNames(), "|"); got != "Fake Fruit, Green|Fake Fruit, Raw" {
		t.Fatalf("english names: %q", got)
	}
	if len(f.Measures) != 4 {
		t.Fatalf("want 4 measures (derived and id-0 left out), got %+v", f.Measures)
	}
	ml, err := PickMeasure(f.Measures, "mL")
	if err != nil || ml.GramsPerOne != 1 || ml.Grams != 100 || ml.Amount != 100 {
		t.Fatalf("mL: value is grams of amount units: %+v %v", ml, err)
	}
	def, ok := DefaultMeasure(f.Measures)
	if !ok || def.Name != "each" || def.GramsPerOne != 70 {
		t.Fatalf("default: %+v %v", def, ok)
	}
	if v, ok := f.NutrientPer100g(NutEnergy); !ok || v != 60 {
		t.Fatalf("kcal: %v %v", v, ok)
	}
	if v, ok := f.ServingNutrient(NutProtein, 200); !ok || v != 3 {
		t.Fatalf("protein in 200 g: %v %v", v, ok)
	}
	// Sparse list: a missing nutrient is 0, not unknown.
	if v, ok := f.NutrientPer100g(NutFat); !ok || v != 0 {
		t.Fatalf("fat: %v %v", v, ok)
	}
}

func TestParseFoodNoNutrientsIsUnknown(t *testing.T) {
	f, err := ParseFood([]byte(`{"id":5,"name":"X","measures":[{"id":9,"name":"g","value":1,"amount":1}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if f.HasNutrients {
		t.Fatal("no nutrient list must not count as all-zero")
	}
	if _, ok := f.NutrientPer100g(NutEnergy); ok {
		t.Fatal("nutrient must be unknown")
	}
	var nilFood *Food
	if _, ok := nilFood.ServingNutrient(NutEnergy, 1); ok || nilFood.EnglishNames() != nil {
		t.Fatal("nil food")
	}
}

func TestParseFoodRejectsBadShapes(t *testing.T) {
	for _, body := range []string{"", "null", `[]`, `{"name":"no id"}`, `{"id":"x"}`, `<html>login</html>`} {
		_, err := ParseFood([]byte(body))
		if err == nil {
			t.Errorf("%q: want error", body)
		}
	}
	if _, err := ParseFood([]byte("null")); !errors.Is(err, ErrFoodNotFound) {
		t.Fatalf("null: %v", err)
	}
}

func foodServer(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	old := readRetryDelay
	readRetryDelay = 5 * time.Millisecond
	t.Cleanup(func() { readRetryDelay = old })
	c := New(5*time.Second, &Session{UserID: "123456", Cookies: map[string]string{}})
	c.BaseURL = srv.URL
	return c
}

func TestClientFoodREST(t *testing.T) {
	var path, accept string
	c := foodServer(t, func(w http.ResponseWriter, r *http.Request) {
		path, accept = r.URL.Path, r.Header.Get("Accept")
		if r.Method != http.MethodGet {
			t.Errorf("method %s", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, fakeRESTFood)
	})
	f, err := c.Food(context.Background(), 900001)
	if err != nil {
		t.Fatal(err)
	}
	if path != "/api/v3/food/900001" || accept != "application/json" || len(f.Measures) != 4 {
		t.Fatalf("path %q accept %q food %+v", path, accept, f)
	}
	if c.Session.LastUsedAt.IsZero() {
		t.Fatal("LastUsedAt not updated")
	}
}

func TestClientFoodErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"404 is not found", 404, `{"code":404,"message":"Not Found: Food not found"}`, ErrFoodNotFound},
		{"401 is logged out", 401, ``, ErrNotLoggedIn},
		{"403 is logged out", 403, ``, ErrNotLoggedIn},
		{"login page is logged out", 200, `<!DOCTYPE html><html>sign in</html>`, ErrNotLoggedIn},
		{"bad JSON is a shape error", 200, `{"id":`, ErrFoodShape},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := foodServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			_, err := c.Food(context.Background(), 42)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
	if _, err := (&Client{}).Food(context.Background(), 1); !errors.Is(err, ErrNoSession) {
		t.Fatalf("no session: %v", err)
	}
	c := foodServer(t, func(w http.ResponseWriter, r *http.Request) { t.Error("no request expected for id 0") })
	if _, err := c.Food(context.Background(), 0); !errors.Is(err, ErrFoodNotFound) {
		t.Fatalf("id 0: %v", err)
	}
}

func TestClientFoodRetriesOnce(t *testing.T) {
	var n int32
	c := foodServer(t, func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) == 1 {
			w.WriteHeader(503)
			return
		}
		fmt.Fprint(w, fakeRESTFood)
	})
	if _, err := c.Food(context.Background(), 900001); err != nil || n != 2 || c.Retries != 1 {
		t.Fatalf("err %v calls %d retries %d", err, n, c.Retries)
	}
	n = 0
	c = foodServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.WriteHeader(502)
	})
	_, err := c.Food(context.Background(), 900001)
	var ue *UnavailableError
	if !errors.As(err, &ue) || n != 2 {
		t.Fatalf("err %v calls %d", err, n)
	}
}

func TestWireSafeMeasure(t *testing.T) {
	for id, want := range map[int64]bool{0: false, -1: false, 1: true, 75114657: true, MaxWireMeasureID: true, MaxWireMeasureID + 1: false, 1 << 40: false} {
		if WireSafeMeasure(id) != want {
			t.Errorf("WireSafeMeasure(%d) != %v", id, want)
		}
	}
}

// A method rejected with IncompatibleRemoteServiceException while the
// session is pinned to the live build is a removed/changed RPC, named, and
// still errors.Is ErrIncompatible.
func TestRemovedRPCIsNamedNotReLogin(t *testing.T) {
	const perm = "ABCDEF0123456789ABCDEF0123456789"
	const pol = "11112222333344445555666677778888"
	var posts int32
	mux := http.NewServeMux()
	mux.HandleFunc("/cronometer/cronometer.nocache.js", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "function cronometer(){var a='%s';}", perm)
	})
	mux.HandleFunc("/cronometer/"+perm+".cache.js", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "x('app','%s')", pol)
	})
	mux.HandleFunc("/cronometer/app", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&posts, 1)
		fmt.Fprint(w, `//EX[2,1,["com.google.gwt.user.client.rpc.IncompatibleRemoteServiceException/3936916533","gone"],0,7]`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New(5*time.Second, &Session{UserID: "123456", Cookies: map[string]string{}, GWT: GWTInfo{Permutation: perm, PolicyHeader: pol}})
	c.BaseURL = srv.URL
	_, err := c.CallRPC(context.Background(), NewRPC("getSomethingRemoved", tString).Nonce())
	var rc *RPCChangedError
	if !errors.As(err, &rc) || rc.Method != "getSomethingRemoved" || !errors.Is(err, ErrIncompatible) {
		t.Fatalf("want RPCChangedError for getSomethingRemoved, got %v", err)
	}
	if posts != 1 {
		t.Fatalf("pinned build is current: no resend expected, got %d posts", posts)
	}
	if !strings.Contains(err.Error(), "removed or changed") || strings.Contains(err.Error(), "login") {
		t.Fatalf("message: %v", err)
	}
	// Templated reads name their method too.
	_, err = c.Call(context.Background(), "getRepeatedItems", nil)
	if !errors.As(err, &rc) || rc.Method != "getRepeatedItems" {
		t.Fatalf("template: %v", err)
	}

	// A stale pin that re-discovery fixes is not reported as removed.
	c2 := New(5*time.Second, &Session{UserID: "123456", Cookies: map[string]string{}, GWT: GWTInfo{Permutation: "00000000000000000000000000000000", PolicyHeader: "0"}})
	mux2 := http.NewServeMux()
	mux2.HandleFunc("/cronometer/cronometer.nocache.js", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "function cronometer(){var a='%s';}", perm)
	})
	mux2.HandleFunc("/cronometer/"+perm+".cache.js", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "x('app','%s')", pol)
	})
	mux2.HandleFunc("/cronometer/app", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-GWT-Permutation") != perm {
			fmt.Fprint(w, `//EX[2,1,["com.google.gwt.user.client.rpc.IncompatibleRemoteServiceException/3936916533","stale"],0,7]`)
			return
		}
		fmt.Fprint(w, `//OK[[],0,7]`)
	})
	srv2 := httptest.NewServer(mux2)
	t.Cleanup(srv2.Close)
	c2.BaseURL = srv2.URL
	if _, err := c2.CallRPC(context.Background(), NewRPC("getRepeatedItems", tString).Nonce()); err != nil {
		t.Fatalf("stale pin should be refreshed and retried: %v", err)
	}
	if c2.Session.GWT.Permutation != perm {
		t.Fatal("pin not refreshed")
	}

	// Discovery failing leaves the generic ErrIncompatible (not "removed").
	c3 := New(5*time.Second, &Session{UserID: "123456", Cookies: map[string]string{}, GWT: GWTInfo{Permutation: perm, PolicyHeader: pol}})
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cronometer/app" {
			fmt.Fprint(w, `//EX[2,1,["com.google.gwt.user.client.rpc.IncompatibleRemoteServiceException/3936916533","x"],0,7]`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv3.Close)
	c3.BaseURL = srv3.URL
	_, err = c3.CallRPC(context.Background(), NewRPC("getRepeatedItems", tString).Nonce())
	if !errors.Is(err, ErrIncompatible) || errors.As(err, &rc) {
		t.Fatalf("discovery failure: %v", err)
	}
}

func TestRemovedRPCNotInReadAllowList(t *testing.T) {
	for _, m := range ReadMethods {
		if _, gone := RemovedRPCs[m]; gone {
			t.Fatalf("%s is removed upstream but still allow-listed", m)
		}
	}
	if _, ok := ReadTemplates["getFood"]; ok {
		t.Fatal("getFood template still sent by gwt check")
	}
	c := New(time.Second, &Session{UserID: "1", Cookies: map[string]string{}})
	_, err := c.ReadRPC("getFood", map[string]string{"id": "1"})
	if err == nil || !strings.Contains(err.Error(), "/api/v3/food/") {
		t.Fatalf("getFood read: %v", err)
	}
}
