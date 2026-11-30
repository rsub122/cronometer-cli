package cli

import (
	"errors"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"

	"github.com/spf13/cobra"
)

// idleWarnAfter is when auth status starts warning about an idle web
// session. Cronometer does not publish a session lifetime; the saved
// session here expired after about a week without use (last used Nov 2,
// dead Nov 9), so warn well before that.
const idleWarnAfter = 72 * time.Hour

func idleHours(last time.Time, now time.Time) *float64 {
	if last.IsZero() {
		return nil
	}
	h := math.Round(now.Sub(last).Hours()*10) / 10
	return &h
}

func idleWarning(last time.Time, now time.Time) string {
	if last.IsZero() || now.Sub(last) < idleWarnAfter {
		return ""
	}
	return fmt.Sprintf("session idle %.1f days; Cronometer has expired sessions after about a week idle. Run 'cronometer-pp-cli auth keepalive' on a schedule (for example daily) to keep it alive", now.Sub(last).Hours()/24)
}

type keepaliveSession struct {
	Present     bool       `json:"present"`
	Verified    *bool      `json:"verified,omitempty"`
	Error       string     `json:"error,omitempty"`
	IdleHours   *float64   `json:"idle_hours_before,omitempty"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	SessionFile string     `json:"session_file"`
	Next        string     `json:"next,omitempty"`
}

type keepaliveOut struct {
	OK     bool              `json:"ok"`
	Web    *keepaliveSession `json:"web,omitempty"`
	Mobile *keepaliveSession `json:"mobile,omitempty"`
}

func newCronoAuthKeepaliveCmd(flags *rootFlags) *cobra.Command {
	var only string
	cmd := &cobra.Command{
		Use:   "keepalive",
		Short: "Ping each saved session with one read-only call so it does not expire idle",
		Long: `Sends one read-only request per saved session (web: mint and discard an export
token; mobile: get_myfoods) and saves any rotated cookies. Nothing in the diary
changes and no credentials are needed or read. Run it on a timer: a mobile
session has died after ~71 h idle and a web session after about a week, so
every 12-24 h is enough. cron:

  0 9,21 * * * cronometer-pp-cli auth keepalive --json >>"$HOME/.local/state/cronometer-keepalive.log" 2>&1

(systemd user timer or launchd StartInterval work the same way; see README).

A dead session cannot be revived: keepalive never re-logs in, it reports
next=auth login / auth mobile-login. A mobile get_myfoods result=FAIL (for
example "Authentication Failed") or HTTP 401/403 counts as dead.

Exit 0 when every saved session is live (or there are none), 4 when a saved
session is dead and needs a fresh login, 5 on a network or server error
(Cronometer unavailable; no re-login needed).`,
		Example: `  cronometer-pp-cli auth keepalive
  cronometer-pp-cli auth keepalive --only web --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if only != "" && only != "web" && only != "mobile" {
				return usageErr(fmt.Errorf("--only must be web or mobile, got %q", only))
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "auth keepalive (web generateAuthorizationToken, mobile get_myfoods; read-only)")
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			now := time.Now().UTC()
			out := keepaliveOut{OK: true}
			var dead, failed bool

			if only != "mobile" {
				path, err := cronoSessionPath()
				if err != nil {
					return err
				}
				ws := &keepaliveSession{SessionFile: path}
				out.Web = ws
				sess, err := cronometer.LoadSession(path)
				switch {
				case errors.Is(err, cronometer.ErrNoSession):
					ws.Next = "cronometer-pp-cli auth login"
				case err != nil:
					return configErr(err)
				default:
					ws.Present = true
					ws.IdleHours = idleHours(sess.LastUsedAt, now)
					s := &cronoSession{c: cronometer.New(flags.timeout, sess), path: path}
					s.c.AfterCookieChange = s.save
					if testBaseURL != "" {
						s.c.BaseURL = testBaseURL
						s.c.RestoreCookies()
					}
					verr := s.c.Verify(ctx)
					ok := verr == nil
					ws.Verified = &ok
					if verr != nil {
						ws.Error = verr.Error()
						if errors.Is(verr, cronometer.ErrNotLoggedIn) {
							ws.Next, dead = "cronometer-pp-cli auth login", true
						} else {
							if errors.As(verr, new(*cronometer.UnavailableError)) {
								ws.Next = "Cronometer unavailable; retry later (no re-login needed)"
							}
							failed = true
						}
					} else {
						s.c.Session.LastUsedAt = time.Now().UTC()
						s.save()
						ws.LastUsedAt = &s.c.Session.LastUsedAt
					}
				}
			}

			if only != "web" {
				sessPath, _, err := mobilePaths()
				if err != nil {
					return err
				}
				ms := &keepaliveSession{SessionFile: sessPath}
				out.Mobile = ms
				msess, err := cronometer.LoadMobileSession(sessPath)
				if err != nil {
					if !errors.Is(err, cronometer.ErrNoSession) {
						return configErr(err)
					}
					ms.Next = "cronometer-pp-cli auth mobile-login"
				} else {
					ms.Present = true
					ms.IdleHours = idleHours(msess.LastUsedAt, now)
					m := cronometer.NewMobile(flags.timeout)
					if mobileTestBaseURL != "" {
						m.BaseURL = mobileTestBaseURL
					}
					_, verr := m.GetMyFoods(ctx, msess)
					ok := verr == nil
					ms.Verified = &ok
					var le *cronometer.MobileLoginError
					if verr != nil {
						ms.Error = verr.Error()
						if errors.As(verr, &le) && le.Kind == "session" {
							ms.Next, dead = "cronometer-pp-cli auth mobile-login", true
						} else {
							failed = true
						}
					} else {
						msess.LastUsedAt = time.Now().UTC()
						if err := cronometer.SaveMobileSession(sessPath, msess); err != nil {
							fmt.Fprintf(os.Stderr, "warning: could not update mobile session file: %v\n", err)
						}
						ms.LastUsedAt = &msess.LastUsedAt
					}
				}
			}

			out.OK = !dead && !failed
			if err := emitCrono(cmd, flags, out, nil); err != nil {
				return err
			}
			if dead {
				return authErr(fmt.Errorf("a saved Cronometer session is dead; keepalive cannot revive it, log in again"))
			}
			if failed {
				return apiErr(fmt.Errorf("keepalive could not reach Cronometer for every saved session; see the error fields"))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&only, "only", "", "Ping only one session: web or mobile")
	return annotateRead(cmd)
}
