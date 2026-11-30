package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rsub122/cronometer-pp-cli/internal/cliutil"
	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"
)

func TestAuthKeepaliveBothLive(t *testing.T) {
	setupMobile(t)
	out, code := runCLI(t, "auth", "keepalive", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var got keepaliveOut
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !got.OK || got.Web == nil || !got.Web.Present || got.Web.Verified == nil || !*got.Web.Verified ||
		got.Mobile == nil || !got.Mobile.Present || got.Mobile.Verified == nil || !*got.Mobile.Verified {
		t.Fatalf("unexpected: %s", out)
	}
	dir, _ := cliutil.ConfigDir()
	ms, err := cronometer.LoadMobileSession(cronometer.MobileSessionPath(dir))
	if err != nil || time.Since(ms.LastUsedAt) > time.Minute {
		t.Fatalf("mobile last_used_at not refreshed: %v %v", ms, err)
	}
	if strings.Contains(out, "fake-key") {
		t.Fatal("session key leaked")
	}
}

func TestAuthKeepaliveOnlyWebNoMobile(t *testing.T) {
	setupFake(t)
	out, code := runCLI(t, "auth", "keepalive", "--only", "web", "--json")
	if code != 0 || strings.Contains(out, `"mobile"`) {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestAuthKeepaliveNoSessions(t *testing.T) {
	t.Setenv("CRONOMETER_HOME", t.TempDir())
	out, code := runCLI(t, "auth", "keepalive", "--json")
	if code != 0 || !strings.Contains(out, `"present": false`) || !strings.Contains(out, "auth mobile-login") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestAuthKeepaliveDeadWebExit4(t *testing.T) {
	setupFake(t)
	path, _ := cronoSessionPath()
	s, _ := cronometer.LoadSession(path)
	for k := range s.Cookies {
		if k == "sesnonce" {
			s.Cookies[k] = "stale"
		}
	}
	if err := cronometer.SaveSession(path, s); err != nil {
		t.Fatal(err)
	}
	out, code := runCLI(t, "auth", "keepalive", "--only", "web", "--json")
	if code != 4 || !strings.Contains(out, `"ok": false`) {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestAuthKeepaliveBadOnly(t *testing.T) {
	t.Setenv("CRONOMETER_HOME", t.TempDir())
	if _, code := runCLI(t, "auth", "keepalive", "--only", "both"); code != 2 {
		t.Fatalf("exit %d", code)
	}
}

func TestIdleWarning(t *testing.T) {
	now := time.Now().UTC()
	if w := idleWarning(now.Add(-2*time.Hour), now); w != "" {
		t.Fatalf("unexpected warning %q", w)
	}
	if w := idleWarning(now.Add(-100*time.Hour), now); !strings.Contains(w, "auth keepalive") {
		t.Fatalf("want keepalive hint, got %q", w)
	}
	if idleHours(time.Time{}, now) != nil {
		t.Fatal("zero time should give nil")
	}
}
