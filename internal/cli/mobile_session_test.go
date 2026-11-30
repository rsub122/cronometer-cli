package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// authFailedBody is the get_myfoods answer seen on 2026-11-26 for a mobile
// session that died after ~71 h idle.
var authFailedBody = map[string]any{"result": "FAIL", "error": "Authentication Failed"}

func TestKeepaliveDeadMobileAuthFailedExit4(t *testing.T) {
	fm := setupMobile(t)
	fm.failMyFoods = authFailedBody
	out, code := runCLI(t, "auth", "keepalive", "--json")
	if code != 4 {
		t.Fatalf("want exit 4 for a dead mobile session, got %d: %s", code, out)
	}
	if strings.Contains(out, "session is fine") || !strings.Contains(out, "auth mobile-login") || !strings.Contains(out, "Authentication Failed") {
		t.Fatalf("unexpected output: %s", out)
	}
	stdout, _, _ := runCLIStreams(t, "auth", "keepalive", "--json")
	var got keepaliveOut
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}
	if got.OK || got.Web == nil || got.Web.Verified == nil || !*got.Web.Verified ||
		got.Mobile == nil || got.Mobile.Verified == nil || *got.Mobile.Verified || got.Mobile.Next != "cronometer-pp-cli auth mobile-login" {
		t.Fatalf("unexpected: %s", stdout)
	}
}

func TestAuthStatusShowsMobile(t *testing.T) {
	fm := setupMobile(t)
	stdout, stderr, code := runCLIStreams(t, "auth", "status", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, stdout, stderr)
	}
	var got authStatusOut
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}
	if got.Mobile == nil || !got.Mobile.Present || got.Mobile.Verified == nil || !*got.Mobile.Verified || got.Mobile.Dead || got.Mobile.LastUsedAt == nil {
		t.Fatalf("mobile not reported as verified: %s", stdout)
	}
	if strings.Contains(stdout, "fake-key") {
		t.Fatal("mobile session key leaked")
	}
	if fm.myFoodsHits != 1 {
		t.Fatalf("want 1 get_myfoods call, got %d", fm.myFoodsHits)
	}

	// --offline: reported from the file, no call
	stdout, _, code = runCLIStreams(t, "auth", "status", "--offline", "--json")
	if code != 0 || fm.myFoodsHits != 1 || !strings.Contains(stdout, `"mobile"`) || strings.Contains(stdout, `"dead"`) {
		t.Fatalf("offline: exit %d hits %d: %s", code, fm.myFoodsHits, stdout)
	}
	// --no-mobile: no mobile field, no call
	stdout, _, code = runCLIStreams(t, "auth", "status", "--no-mobile", "--json")
	if code != 0 || fm.myFoodsHits != 1 || strings.Contains(stdout, `"mobile"`) {
		t.Fatalf("no-mobile: exit %d hits %d: %s", code, fm.myFoodsHits, stdout)
	}
}

func TestAuthStatusDeadMobileWarnsExit0(t *testing.T) {
	fm := setupMobile(t)
	fm.failMyFoods = authFailedBody
	stdout, stderr, code := runCLIStreams(t, "auth", "status", "--json")
	if code != 0 {
		t.Fatalf("web is live, want exit 0 (mobile does not set the exit code), got %d: %s %s", code, stdout, stderr)
	}
	var got authStatusOut
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}
	if got.Verified == nil || !*got.Verified || got.Mobile == nil || !got.Mobile.Dead || got.Mobile.Verified == nil || *got.Mobile.Verified ||
		got.Mobile.Next != "cronometer-pp-cli auth mobile-login" || !strings.Contains(got.Mobile.VerifyError, "Authentication Failed") {
		t.Fatalf("unexpected: %s", stdout)
	}
	if !strings.Contains(stderr, "MOBILE session is dead") {
		t.Fatalf("no stderr warning: %q", stderr)
	}
	sel, _, code := runCLIStreams(t, "auth", "status", "--json", "--select", "verified,mobile.verified,mobile.dead")
	if code != 0 || !strings.Contains(sel, `"dead": true`) {
		t.Fatalf("--select mobile.*: exit %d: %s", code, sel)
	}
}

func TestAuthStatusNoMobileSession(t *testing.T) {
	setupFake(t)
	stdout, _, code := runCLIStreams(t, "auth", "status", "--json")
	if code != 0 || !strings.Contains(stdout, `"present": false`) || !strings.Contains(stdout, "auth mobile-login") {
		t.Fatalf("exit %d: %s", code, stdout)
	}
}

func TestMobileStatusDeadExit4(t *testing.T) {
	fm := setupMobile(t)
	fm.failMyFoods = authFailedBody
	out, code := runCLI(t, "auth", "mobile-status", "--json")
	if code != 4 || !strings.Contains(out, `"state": "dead"`) || !strings.Contains(out, "auth mobile-login") {
		t.Fatalf("exit %d: %s", code, out)
	}
	fm.failMyFoods = nil
	out, code = runCLI(t, "auth", "mobile-status", "--json")
	if code != 0 || !strings.Contains(out, `"state": "logged_in"`) || !strings.Contains(out, `"verified": true`) {
		t.Fatalf("live: exit %d: %s", code, out)
	}
}

// A mobile-path command (custom foods list) must also say "log in again"
// with exit 4, not "rejected ... the session is fine" with exit 5.
func TestCustomListDeadMobileExit4(t *testing.T) {
	fm := setupMobile(t)
	fm.failMyFoods = authFailedBody
	out, code := runCLI(t, "foods", "custom", "list", "--json")
	if code != 4 || strings.Contains(out, "session is fine") || !strings.Contains(out, "auth mobile-login") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

// Documented contract: during an outage auth status exits 0 with
// verified:false and a "do not re-login" hint (not exit 5), while auth
// keepalive exits 5.
func TestAuthStatusOutageExit0VerifiedFalse(t *testing.T) {
	setupFake(t)
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(down.Close)
	testBaseURL = down.URL
	stdout, stderr, code := runCLIStreams(t, "auth", "status", "--no-mobile", "--json")
	if code != 0 {
		t.Fatalf("want exit 0 during an outage, got %d: %s %s", code, stdout, stderr)
	}
	var got authStatusOut
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}
	if got.Verified == nil || *got.Verified || !strings.Contains(got.Hint, "Do not re-login") {
		t.Fatalf("unexpected: %s", stdout)
	}
	if _, code := runCLI(t, "auth", "keepalive", "--only", "web", "--json"); code != 5 {
		t.Fatalf("keepalive during an outage: want exit 5, got %d", code)
	}
}
