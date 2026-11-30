package cronometer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The exact get_myfoods body seen on 2026-11-26 for a mobile session key
// that died after ~71 h idle. v0.4.12 called it "rejected ... the session is
// fine" (exit 5); it is a dead session (exit 4, log in again).
func TestMobileAuthenticationFailedIsDeadSession(t *testing.T) {
	m := mobileServer(t, func(b map[string]any) map[string]any {
		return map[string]any{"result": "FAIL", "error": "Authentication Failed"}
	})
	ctx := context.Background()
	s := &MobileSession{UserID: 7, SessionKey: "sk"}
	for name, call := range map[string]func() error{
		"GetMyFoods": func() error { _, err := m.GetMyFoods(ctx, s); return err },
		"MyFoods":    func() error { _, _, err := m.MyFoods(ctx, s); return err },
		"add_food": func() error {
			_, err := m.requestV2(ctx, s, "/api/v2/add_food", map[string]any{"name": "x"}, false)
			return err
		},
	} {
		err := call()
		var le *MobileLoginError
		if !errors.As(err, &le) || le.Kind != "session" {
			t.Fatalf("%s: want session MobileLoginError, got %T %v", name, err, err)
		}
		msg := err.Error()
		for _, want := range []string{"Authentication Failed", "HTTP 200", "auth mobile-login", "no longer valid"} {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: message %q lacks %q", name, msg, want)
			}
		}
		if strings.Contains(msg, "session is fine") {
			t.Errorf("%s: still says the session is fine: %q", name, msg)
		}
	}
}

func TestSessionFailReasons(t *testing.T) {
	dead := []string{"Authentication Failed", "authentication failure", "AUTH FAILED", "auth_failed", "Not authenticated", "Session expired", "Invalid key"}
	live := []string{"Food name must not be empty", "Serving size out of range", "Duplicate name"}
	for _, r := range dead {
		if !sessionFailRe.MatchString(r) {
			t.Errorf("%q should read as a dead session", r)
		}
	}
	for _, r := range live {
		if sessionFailRe.MatchString(r) {
			t.Errorf("%q should not read as a dead session", r)
		}
	}
}

// get_myfoods carries no user arguments, so any FAIL from it (even with an
// unfamiliar or missing reason) means the session is gone.
func TestMobileVerifyAnyFailIsDeadSession(t *testing.T) {
	for _, body := range []map[string]any{
		{"result": "FAIL", "error": "Something odd happened"},
		{"result": "FAIL"},
		{"result": "FAILURE", "message": "nope"},
	} {
		b := body
		m := mobileServer(t, func(map[string]any) map[string]any { return b })
		_, err := m.GetMyFoods(context.Background(), &MobileSession{UserID: 7, SessionKey: "sk"})
		var le *MobileLoginError
		if !errors.As(err, &le) || le.Kind != "session" || le.Step != "/api/v2/get_myfoods" || le.Status != 200 {
			t.Fatalf("%v: want session error at get_myfoods HTTP 200, got %T %+v", b, err, err)
		}
	}
}

func TestMobileLoginErrorCarriesStepAndStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("<html>bad gateway</html>"))
	}))
	t.Cleanup(srv.Close)
	m := NewMobile(5 * time.Second)
	m.BaseURL = srv.URL
	_, _, err := m.MobileLogin(context.Background(), "a@b.co", "pw", "")
	var le *MobileLoginError
	if !errors.As(err, &le) || le.Kind != "upstream" || le.Step != "mobile_login" || le.Status != 502 {
		t.Fatalf("got %T %+v", err, err)
	}
	if !strings.Contains(err.Error(), "[step mobile_login, HTTP 502]") {
		t.Fatalf("message lacks step/status: %q", err.Error())
	}

	bad := mobileServer(t, func(map[string]any) map[string]any {
		return map[string]any{"result": "FAIL", "error": "Invalid email or password"}
	})
	_, _, err = bad.MobileLogin(context.Background(), "a@b.co", "pw", "")
	if !errors.As(err, &le) || le.Kind != "credentials" || !strings.Contains(err.Error(), "[step mobile_login, HTTP 200]") {
		t.Fatalf("credentials error lacks step/status: %v", err)
	}
}

// proxyWith serves override for one path and forwards everything else to
// the fake Cronometer server.
func proxyWith(t *testing.T, target *httptest.Server, path string, override http.HandlerFunc) *httptest.Server {
	t.Helper()
	u, _ := url.Parse(target.URL)
	rp := httputil.NewSingleHostReverseProxy(u)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == path {
			override(w, r)
			return
		}
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestWebLoginStepErrors(t *testing.T) {
	const pw = "correct horse"
	fake := fakeCronometer(t, pw)
	defer fake.Close()
	ctx := context.Background()

	cases := []struct {
		path, step string
		status     int
		unavail    bool
	}{
		{"/login/", "login_page", 503, true},
		{"/login/", "login_page", 404, false},
		{"/login", "credentials", 500, true},
		{"/login", "credentials", 403, false},
	}
	for _, tc := range cases {
		srv := proxyWith(t, fake, tc.path, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status) })
		c := New(5*time.Second, nil)
		c.BaseURL = srv.URL
		c.Retries = 0
		_, err := c.Login(ctx, "user@example.com", pw)
		var se *LoginStepError
		if !errors.As(err, &se) || se.Step != tc.step || se.Status != tc.status {
			t.Fatalf("%s %d: got %T %v", tc.path, tc.status, err, err)
		}
		if got := errors.As(err, new(*UnavailableError)); got != tc.unavail {
			t.Errorf("%s %d: unavailable=%v, want %v (%v)", tc.path, tc.status, got, tc.unavail, err)
		}
		if strings.Contains(err.Error(), pw) || strings.Contains(err.Error(), "user@example.com") {
			t.Fatalf("credentials leaked: %v", err)
		}
	}

	// a credential rejection is still a LoginError (exit 4) and names the step
	c := New(5*time.Second, nil)
	c.BaseURL = fake.URL
	_, err := c.Login(ctx, "user@example.com", "wrong")
	var le *LoginError
	var se *LoginStepError
	if !errors.As(err, &le) || !errors.As(err, &se) || se.Step != "credentials" {
		t.Fatalf("got %T %v", err, err)
	}
}
