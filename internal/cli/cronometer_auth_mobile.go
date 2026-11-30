package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/rsub122/cronometer-pp-cli/internal/cliutil"
	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"

	"github.com/spf13/cobra"
)

type mobileLoginOut struct {
	State         string     `json:"state"` // logged_out | code_required | logged_in | dead
	Account       string     `json:"account,omitempty"`
	UserID        int64      `json:"user_id,omitempty"`
	ServerMessage string     `json:"server_message,omitempty"`
	ServerFields  []string   `json:"server_fields,omitempty"`
	PendingFile   string     `json:"pending_file,omitempty"`
	SessionFile   string     `json:"session_file,omitempty"`
	FileMode      string     `json:"file_mode,omitempty"`
	RequestedAt   *time.Time `json:"requested_at,omitempty"`
	LocalExpiry   *time.Time `json:"local_pending_expiry,omitempty"`
	Verified      *bool      `json:"verified,omitempty"`
	VerifyNote    string     `json:"verify_note,omitempty"`
	Next          string     `json:"next,omitempty"`
}

func mobilePaths() (session, pending string, err error) {
	dir, err := cliutil.ConfigDir()
	if err != nil {
		return "", "", configErr(err)
	}
	return cronometer.MobileSessionPath(dir), cronometer.MobilePendingPath(dir), nil
}

func newCronoAuthMobileLoginCmd(flags *rootFlags) *cobra.Command {
	var code string
	var noVerify bool
	cmd := &cobra.Command{
		Use:   "mobile-login",
		Short: "Two-step sign-in to Cronometer's mobile API (needed for custom food/recipe writes)",
		Long: `Signs in to mobile.cronometer.com the way the Android app does. Credentials
come only from CRONOMETER_USERNAME / CRONOMETER_PASSWORD and are never written
anywhere. The web session (session.json) is not touched.

Step 1: cronometer-pp-cli auth mobile-login
  If Cronometer asks for a one-time code, a pending file (no secrets) is saved:
  ~/.config/cronometer-pp-cli/mobile-login-pending.json (0600)
Step 2: cronometer-pp-cli auth mobile-login --code 123456
  Re-sends the login with the code from a new process and saves
  ~/.config/cronometer-pp-cli/mobile-session.json (0600).`,
		Example: `  cronometer-pp-cli auth mobile-login
  cronometer-pp-cli auth mobile-login --code 123456`,
		Annotations: map[string]string{"mcp:hidden": "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRunOK(flags) {
				return writeDryRun(cmd.OutOrStdout(), flags, "auth mobile-login (POST mobile.cronometer.com/api/v2/login)")
			}
			username := strings.TrimSpace(os.Getenv(envUsername))
			password := os.Getenv(envPassword)
			if username == "" || password == "" {
				return authErr(fmt.Errorf("missing %s and/or %s; credentials are read only at login and never stored", envUsername, envPassword))
			}
			sessPath, pendPath, err := mobilePaths()
			if err != nil {
				return err
			}
			code = strings.TrimSpace(code)
			if code != "" {
				ch, err := cronometer.LoadMobileChallenge(pendPath)
				if err != nil {
					return usageErr(fmt.Errorf("no pending mobile login (%s); run auth mobile-login without --code first", pendPath))
				}
				if time.Now().After(ch.ExpiresAt) {
					return usageErr(fmt.Errorf("pending mobile login from %s is stale; run auth mobile-login again to get a new code", ch.RequestedAt.Format(time.RFC3339)))
				}
			}
			ctx, cancel := boundCtx(cmd.Context(), flags)
			defer cancel()
			m := cronometer.NewMobile(flags.timeout)
			sess, ch, lerr := m.MobileLogin(ctx, username, password, code)
			password = ""
			if errors.Is(lerr, cronometer.ErrSecondFactor) && ch != nil {
				if err := cronometer.SaveMobileChallenge(pendPath, ch); err != nil {
					return configErr(fmt.Errorf("save pending login: %w", err))
				}
				return emitCrono(cmd, flags, mobileLoginOut{
					State: "code_required", Account: ch.AccountHint, ServerMessage: ch.ServerMessage, ServerFields: ch.ServerFields,
					PendingFile: pendPath, FileMode: "0600", RequestedAt: &ch.RequestedAt, LocalExpiry: &ch.ExpiresAt,
					Next: "cronometer-pp-cli auth mobile-login --code <CODE>",
				}, nil)
			}
			if lerr != nil {
				return authErr(lerr)
			}
			if err := cronometer.SaveMobileSession(sessPath, sess); err != nil {
				return configErr(fmt.Errorf("save mobile session: %w", err))
			}
			_ = os.Remove(pendPath)
			out := mobileLoginOut{State: "logged_in", Account: sess.AccountHint, UserID: sess.UserID, SessionFile: sessPath, FileMode: "0600"}
			if !noVerify {
				data, verr := m.GetMyFoods(ctx, sess)
				ok := verr == nil
				out.Verified = &ok
				if verr != nil {
					out.VerifyNote = verr.Error()
				} else {
					out.VerifyNote = "get_myfoods (read-only) ok; response keys: " + strings.Join(mobileKeys(data), ",")
				}
			}
			return emitCrono(cmd, flags, out, nil)
		},
	}
	cmd.Flags().StringVar(&code, "code", "", "One-time code from Cronometer (step 2)")
	cmd.Flags().BoolVar(&noVerify, "no-verify", false, "Skip the read-only get_myfoods check after login")
	return cmd
}

func newCronoAuthMobileStatusCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mobile-status",
		Short: "Show the mobile session (no secrets) and verify it with a read-only call",
		Long: `Shows the saved mobile session and verifies it with one read-only get_myfoods
call. state is logged_out, code_required, logged_in or dead. Exit 4 when the
saved session is dead (any result=FAIL from get_myfoods, e.g. "Authentication
Failed", or HTTP 401/403); log in again with auth mobile-login. Nothing is
re-logged in automatically.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			sessPath, pendPath, err := mobilePaths()
			if err != nil {
				return err
			}
			sess, err := cronometer.LoadMobileSession(sessPath)
			if err != nil {
				out := mobileLoginOut{State: "logged_out", SessionFile: sessPath}
				if ch, cerr := cronometer.LoadMobileChallenge(pendPath); cerr == nil {
					out.State, out.Account, out.ServerMessage = "code_required", ch.AccountHint, ch.ServerMessage
					out.PendingFile, out.RequestedAt, out.LocalExpiry = pendPath, &ch.RequestedAt, &ch.ExpiresAt
					out.Next = "cronometer-pp-cli auth mobile-login --code <CODE>"
				} else {
					out.Next = "cronometer-pp-cli auth mobile-login"
				}
				return emitCrono(cmd, flags, out, nil)
			}
			out := mobileLoginOut{State: "logged_in", Account: sess.AccountHint, UserID: sess.UserID, SessionFile: sessPath, FileMode: "0600"}
			var dead bool
			if !dryRunOK(flags) {
				ctx, cancel := boundCtx(cmd.Context(), flags)
				defer cancel()
				m := cronometer.NewMobile(flags.timeout)
				if mobileTestBaseURL != "" {
					m.BaseURL = mobileTestBaseURL
				}
				_, verr := m.GetMyFoods(ctx, sess)
				ok := verr == nil
				out.Verified = &ok
				if verr != nil {
					out.VerifyNote = verr.Error()
					var le *cronometer.MobileLoginError
					if errors.As(verr, &le) && le.Kind == "session" {
						out.State, out.Next, dead = "dead", "cronometer-pp-cli auth mobile-login", true
					}
				}
			}
			if err := emitCrono(cmd, flags, out, nil); err != nil {
				return err
			}
			if dead {
				// exit 4, like auth status for a dead web session
				return authErr(fmt.Errorf("the saved mobile session is no longer valid; log in again with: cronometer-pp-cli auth mobile-login"))
			}
			return nil
		},
	}
	return annotateRead(cmd)
}

func mobileKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sortStringsCLI(out)
	return out
}

func sortStringsCLI(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
