package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"

	"github.com/spf13/cobra"
)

func init() {
	registerNovelCommand(func(root *cobra.Command, flags *rootFlags) {
		addNovelCommandIfAbsent(root, newCronoAuthCmd(flags))
	})
	doctorAuthConfiguredHook = func() (bool, string) {
		path, err := cronoSessionPath()
		if err != nil {
			return false, ""
		}
		if _, err := cronometer.LoadSession(path); err != nil {
			return false, ""
		}
		return true, "session:" + path
	}
}

func newCronoAuthCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Log in to Cronometer, check the saved session, or log out",
		Long: `Cronometer has no API keys for individuals, so this CLI signs in the way the
web app does. The password is read from the environment (or stdin) only during
'auth login' and is never written anywhere. Only the resulting session cookies,
numeric user id, and GWT build pins are saved, to a 0600 file:
  ~/.config/cronometer-pp-cli/session.json`,
		RunE: parentNoSubcommandRunE(flags),
	}
	cmd.AddCommand(newCronoAuthLoginCmd(flags), newCronoAuthStatusCmd(flags), newCronoAuthLogoutCmd(flags),
		newCronoAuthMobileLoginCmd(flags), newCronoAuthMobileStatusCmd(flags), newCronoAuthKeepaliveCmd(flags))
	return cmd
}

type authStatusOut struct {
	LoggedIn       bool       `json:"logged_in"`
	Verified       *bool      `json:"verified,omitempty"`
	VerifyError    string     `json:"verify_error,omitempty"`
	Account        string     `json:"account,omitempty"`
	UserID         string     `json:"user_id,omitempty"`
	AccountTZ      string     `json:"account_tz,omitempty"`
	SessionFile    string     `json:"session_file"`
	FileMode       string     `json:"file_mode,omitempty"`
	CookieNames    []string   `json:"cookie_names,omitempty"`
	GWTPermutation string     `json:"gwt_permutation,omitempty"`
	GWTPolicy      string     `json:"gwt_policy,omitempty"`
	CreatedAt      *time.Time `json:"created_at,omitempty"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
	IdleHours      *float64   `json:"idle_hours,omitempty"`
	IdleWarning    string     `json:"idle_warning,omitempty"`
	Hint           string     `json:"hint,omitempty"`
	// Mobile is the mobile-API session (custom foods/recipes). It does not
	// change the exit code; auth keepalive exits 4 when it is dead.
	Mobile *authMobileStatus `json:"mobile,omitempty"`
}

type authMobileStatus struct {
	Present     bool       `json:"present"`
	Verified    *bool      `json:"verified,omitempty"`
	Dead        bool       `json:"dead,omitempty"`
	VerifyError string     `json:"verify_error,omitempty"`
	Account     string     `json:"account,omitempty"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	IdleHours   *float64   `json:"idle_hours,omitempty"`
	SessionFile string     `json:"session_file"`
	Next        string     `json:"next,omitempty"`
}

// mobileAuthStatus reads the saved mobile session and, unless offline,
// verifies it with one read-only get_myfoods call. A dead session is
// reported (dead=true, next=auth mobile-login), never re-logged in.
func mobileAuthStatus(cmd *cobra.Command, flags *rootFlags, offline bool) (*authMobileStatus, error) {
	sp, _, err := mobilePaths()
	if err != nil {
		return nil, err
	}
	out := &authMobileStatus{SessionFile: sp}
	ms, err := cronometer.LoadMobileSession(sp)
	if errors.Is(err, cronometer.ErrNoSession) {
		out.Next = "optional: cronometer-pp-cli auth mobile-login (needed only for custom foods/recipes)"
		return out, nil
	}
	if err != nil {
		out.VerifyError = err.Error()
		return out, nil
	}
	out.Present, out.Account = true, ms.AccountHint
	now := time.Now().UTC()
	if !ms.LastUsedAt.IsZero() {
		lu := ms.LastUsedAt
		out.LastUsedAt = &lu
	}
	out.IdleHours = idleHours(ms.LastUsedAt, now)
	if offline || dryRunOK(flags) {
		return out, nil
	}
	m := cronometer.NewMobile(flags.timeout)
	if mobileTestBaseURL != "" {
		m.BaseURL = mobileTestBaseURL
	}
	ctx, cancel := boundCtx(cmd.Context(), flags)
	defer cancel()
	_, verr := m.GetMyFoods(ctx, ms)
	ok := verr == nil
	out.Verified = &ok
	if verr != nil {
		out.VerifyError = verr.Error()
		var le *cronometer.MobileLoginError
		if errors.As(verr, &le) && le.Kind == "session" {
			out.Dead, out.Next = true, "cronometer-pp-cli auth mobile-login"
		}
		return out, nil
	}
	ms.LastUsedAt = time.Now().UTC()
	if err := cronometer.SaveMobileSession(sp, ms); err == nil {
		out.LastUsedAt = &ms.LastUsedAt
	}
	return out, nil
}

func newCronoAuthLoginCmd(flags *rootFlags) *cobra.Command {
	var passwordStdin bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in with CRONOMETER_USERNAME / CRONOMETER_PASSWORD and save a session",
		Example: `  CRONOMETER_USERNAME=you@example.com CRONOMETER_PASSWORD=... cronometer-pp-cli auth login
  printf '%s' "$PW" | CRONOMETER_USERNAME=you@example.com cronometer-pp-cli auth login --password-stdin`,
		Annotations: map[string]string{"mcp:hidden": "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "auth login (GET /login/, POST /login, GWT authenticate)")
			}
			username := strings.TrimSpace(os.Getenv(envUsername))
			password := os.Getenv(envPassword)
			if passwordStdin {
				pw, err := readPasswordLine(cmd.InOrStdin())
				if err != nil {
					return usageErr(err)
				}
				password = pw
			}
			if username == "" || password == "" {
				var missing []string
				if username == "" {
					missing = append(missing, envUsername)
				}
				if password == "" {
					missing = append(missing, envPassword+" (or --password-stdin)")
				}
				return authErr(fmt.Errorf("missing %s; credentials are read only at login and never stored", strings.Join(missing, " and ")))
			}
			path, err := cronoSessionPath()
			if err != nil {
				return err
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			c := cronometer.New(flags.timeout, nil)
			sess, err := c.Login(ctx, username, password)
			password = ""
			if err != nil {
				return mapCronoErr(err)
			}
			if err := cronometer.SaveSession(path, sess); err != nil {
				return configErr(fmt.Errorf("save session: %w", err))
			}
			return emitCrono(cmd, flags, authStatusOut{
				LoggedIn: true, Account: sess.AccountHint, UserID: sess.UserID, AccountTZ: accountTZName(), SessionFile: path, FileMode: "0600",
				CookieNames: sess.CookieNames(), GWTPermutation: sess.GWT.Permutation, GWTPolicy: sess.GWT.PolicyHeader,
				CreatedAt: &sess.CreatedAt, LastUsedAt: &sess.LastUsedAt,
			}, nil)
		},
	}
	cmd.Flags().BoolVar(&passwordStdin, "password-stdin", false, "Read the password from the first line of stdin instead of "+envPassword)
	return cmd
}

func readPasswordLine(r io.Reader) (string, error) {
	if f, ok := r.(*os.File); ok {
		if st, err := f.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
			return "", fmt.Errorf("--password-stdin expects a pipe or redirect, not a terminal")
		}
	}
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", fmt.Errorf("--password-stdin: no password on stdin")
	}
	return line, nil
}

func newCronoAuthStatusCmd(flags *rootFlags) *cobra.Command {
	var offline, noMobile bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the saved sessions (no secrets) and verify they are still live",
		Long: `Shows the saved web session and verifies it with one read-only call, then does
the same for the mobile session (one read-only get_myfoods) when one is saved.
Nothing is re-logged in.

Exit codes follow the WEB session, which almost every command uses:
  0  web session verified, OR it could not be checked because Cronometer is
     unavailable (verified:false plus a hint that says not to re-login),
     OR --offline
  4  web session expired (run auth login again)
The mobile session is reported under "mobile" (verified, dead, verify_error,
idle_hours, next) and does not change the exit code: a dead mobile session
gives a warning on stderr and mobile.dead=true. Use 'auth keepalive', which
exits 4 when ANY saved session is dead, if a script must catch that.

--select only lists fields that are present: verify_error, hint, idle_warning
and mobile.* are omitted when empty, so selecting them on a healthy session
prints a "matched no fields" warning.`,
		Example: `  cronometer-pp-cli auth status
  cronometer-pp-cli auth status --json --select verified,mobile.verified,mobile.dead
  cronometer-pp-cli auth status --offline --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := cronoSessionPath()
			if err != nil {
				return err
			}
			out := authStatusOut{SessionFile: path}
			sess, err := cronometer.LoadSession(path)
			if errors.Is(err, cronometer.ErrNoSession) {
				out.Hint = "run: " + envUsername + "=... " + envPassword + "=... cronometer-pp-cli auth login"
				if !noMobile {
					if mst, merr := mobileAuthStatus(cmd, flags, offline); merr == nil {
						out.Mobile = mst
					}
				}
				return emitCrono(cmd, flags, out, nil)
			}
			if err != nil {
				return configErr(err)
			}
			if st, err := os.Stat(path); err == nil {
				out.FileMode = fmt.Sprintf("%04o", st.Mode().Perm())
			}
			out.LoggedIn = true
			out.Account, out.UserID = sess.AccountHint, sess.UserID
			out.AccountTZ = accountTZName()
			out.CookieNames = sess.CookieNames()
			out.GWTPermutation, out.GWTPolicy = sess.GWT.Permutation, sess.GWT.PolicyHeader
			out.CreatedAt = &sess.CreatedAt
			lastUsed := sess.LastUsedAt
			out.LastUsedAt = &lastUsed
			out.IdleHours = idleHours(lastUsed, time.Now().UTC())
			out.IdleWarning = idleWarning(lastUsed, time.Now().UTC())
			if out.IdleWarning != "" {
				fmt.Fprintln(cmd.ErrOrStderr(), "warning: "+out.IdleWarning)
			}
			var expired bool
			if !offline && !dryRunOK(flags) {
				s := &cronoSession{c: cronometer.New(flags.timeout, sess), path: path}
				s.c.AfterCookieChange = s.save
				if testBaseURL != "" {
					s.c.BaseURL = testBaseURL
					s.c.RestoreCookies()
				}
				ctx, cancel := boundCtx(cmd.Context(), flags)
				defer cancel()
				verr := s.c.Verify(ctx)
				ok := verr == nil
				out.Verified = &ok
				if verr != nil {
					out.VerifyError = verr.Error()
					if errors.Is(verr, cronometer.ErrNotLoggedIn) {
						out.Hint = "session expired; run auth login again"
						expired = true
					} else if errors.As(verr, new(*cronometer.UnavailableError)) {
						out.Hint = "Cronometer is unavailable right now; the session was not checked and may still be fine. Do not re-login; try again later"
					}
				} else {
					s.save()
				}
			}
			if !noMobile {
				mst, err := mobileAuthStatus(cmd, flags, offline)
				if err != nil {
					return err
				}
				out.Mobile = mst
				if mst.Dead {
					fmt.Fprintln(cmd.ErrOrStderr(), "warning: the saved MOBILE session is dead (custom foods/recipes will fail with exit 4); log in again with: cronometer-pp-cli auth mobile-login")
				}
			}
			if err := emitCrono(cmd, flags, out, nil); err != nil {
				return err
			}
			if expired {
				// exit 4 so scripts can tell a dead session from a live one
				return authErr(fmt.Errorf("cronometer session expired; run cronometer-pp-cli auth login again"))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&offline, "offline", false, "Only read the local session file; do not contact Cronometer")
	cmd.Flags().BoolVar(&noMobile, "no-mobile", false, "Skip the mobile session (no mobile field, no get_myfoods call)")
	return annotateRead(cmd)
}

func newCronoAuthLogoutCmd(flags *rootFlags) *cobra.Command {
	var localOnly bool
	cmd := &cobra.Command{
		Use:         "logout",
		Short:       "End the Cronometer session and delete the saved session file",
		Example:     `  cronometer-pp-cli auth logout`,
		Annotations: map[string]string{"mcp:local-write": "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := cronoSessionPath()
			if err != nil {
				return err
			}
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "auth logout (GWT logout, delete "+path+")")
			}
			result := map[string]any{"session_file": path, "server_logout": "skipped"}
			if sess, err := cronometer.LoadSession(path); err == nil && !localOnly {
				ctx, cancel := boundCtx(cmd.Context(), flags)
				defer cancel()
				if err := cronometer.New(flags.timeout, sess).Logout(ctx); err != nil {
					result["server_logout"] = "failed: " + err.Error()
				} else {
					result["server_logout"] = "ok"
				}
			}
			if err := cronometer.DeleteSession(path); err != nil {
				return configErr(err)
			}
			result["deleted"] = true
			return emitCrono(cmd, flags, result, nil)
		},
	}
	cmd.Flags().BoolVar(&localOnly, "local-only", false, "Delete the session file without calling Cronometer's logout RPC")
	return cmd
}
