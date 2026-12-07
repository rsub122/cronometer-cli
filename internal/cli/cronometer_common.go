// Hand-authored Cronometer command layer. Registered through
// registerNovelCommand so generated files stay regenerable.

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/rsub122/cronometer-cli/internal/cliutil"
	"github.com/rsub122/cronometer-cli/internal/cronometer"

	"github.com/spf13/cobra"
)

const (
	envUsername  = "CRONOMETER_USERNAME"
	envPassword  = "CRONOMETER_PASSWORD"
	envAccountTZ = "CRONOMETER_ACCOUNT_TZ"
)

func cronoSessionPath() (string, error) {
	dir, err := cliutil.ConfigDir()
	if err != nil {
		return "", configErr(err)
	}
	return cronometer.SessionPath(dir), nil
}

// cronoSession bundles a loaded client with the path it persists to.
type cronoSession struct {
	c    *cronometer.Client
	path string
}

func openCronoSession(flags *rootFlags) (*cronoSession, error) {
	path, err := cronoSessionPath()
	if err != nil {
		return nil, err
	}
	sess, err := cronometer.LoadSession(path)
	if err != nil {
		return nil, mapCronoErr(err)
	}
	cs := &cronoSession{c: cronometer.New(flags.timeout, sess), path: path}
	cs.c.AfterCookieChange = cs.save
	cs.c.OnReadRetry = func(_ string, err error) {
		fmt.Fprintf(os.Stderr, "hint: %v; retrying this read once\n", err)
	}
	attachExportLedger(cs, flags)
	return cs, nil
}

// save persists rotated cookies / GWT info. Called after every live call so a
// server-side nonce rotation is never lost.
func (s *cronoSession) save() {
	if s == nil || s.c.Session == nil {
		return
	}
	s.c.SnapshotCookies()
	if err := cronometer.SaveSession(s.path, s.c.Session); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not update session file: %v\n", err)
	}
}

func mapCronoErr(err error) error {
	if err == nil {
		return nil
	}
	var le *cronometer.LoginError
	var rl *cronometer.RateLimitedError
	var capErr *cronometer.ExportCapError
	switch {
	case errors.As(err, &capErr):
		return rateLimitErr(err)
	case errors.As(err, &rl):
		return rateLimitErr(err)
	case errors.Is(err, cronometer.ErrNoSession):
		return authErr(fmt.Errorf("%w; run: %s=... %s=... cronometer-cli auth login", err, envUsername, envPassword))
	case errors.Is(err, cronometer.ErrNotLoggedIn):
		return authErr(fmt.Errorf("%w; run cronometer-cli auth login again", err))
	case errors.As(err, &le):
		return authErr(err)
	case errors.As(err, new(*cronometer.RPCChangedError)):
		return apiErr(fmt.Errorf("%w; upgrade cronometer-cli (a re-login will not fix this; your session was left as it is)", err))
	case errors.Is(err, cronometer.ErrIncompatible):
		return apiErr(fmt.Errorf("%w; the CLI could not confirm the live build (run cronometer-cli gwt check); if it persists, upgrade cronometer-cli", err))
	case errors.As(err, new(*cronometer.UnavailableError)):
		return apiErr(fmt.Errorf("%w. Your saved session was left as it is (no re-login needed); try again in a few minutes. Reads are retried once automatically; writes never are, so after a failed write check the day (diary day) before repeating it", err))
	case errors.Is(err, context.DeadlineExceeded):
		return apiErr(fmt.Errorf("request timed out (raise --timeout): %w", err))
	}
	var ce *cliError
	if errors.As(err, &ce) {
		return err
	}
	return apiErr(err)
}

// ---------------------------------------------------------------- account timezone

// accountLocation returns the IANA zone diary dates and relative words
// (today/yesterday) should use. CRONOMETER_ACCOUNT_TZ overrides the process
// local zone so a UTC container (or any host TZ) cannot day-shift writes.
func accountLocation() (*time.Location, error) {
	if name := strings.TrimSpace(os.Getenv(envAccountTZ)); name != "" {
		loc, err := time.LoadLocation(name)
		if err != nil {
			return nil, usageErr(fmt.Errorf("invalid %s %q: want an IANA timezone name (e.g. America/New_York)", envAccountTZ, name))
		}
		return loc, nil
	}
	return time.Local, nil
}

// accountNow is time.Now() in the account timezone (see accountLocation).
func accountNow() (time.Time, error) {
	loc, err := accountLocation()
	if err != nil {
		return time.Time{}, err
	}
	return time.Now().In(loc), nil
}

// accountTZName reports the zone name in force (env override, /etc/localtime
// IANA name when resolvable, otherwise time.Local.String()).
func accountTZName() string {
	if name := strings.TrimSpace(os.Getenv(envAccountTZ)); name != "" {
		return name
	}
	if link, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(link, "zoneinfo/"); i >= 0 {
			if z := strings.TrimPrefix(link[i+len("zoneinfo/"):], "/"); z != "" {
				return z
			}
		}
	}
	if loc := time.Local; loc != nil {
		return loc.String()
	}
	return "Local"
}

// ---------------------------------------------------------------- dates

type dateRange struct {
	Start string
	End   string
}

// dateFlags is the shared --date/--start/--end/--days set.
type dateFlags struct {
	date, start, end string
	days             int
}

func addDateFlags(cmd *cobra.Command, d *dateFlags) {
	cmd.Flags().StringVar(&d.date, "date", "", "Single day YYYY-MM-DD (default today); also accepts today/yesterday (resolved in CRONOMETER_ACCOUNT_TZ or local)")
	cmd.Flags().StringVar(&d.start, "start", "", "Range start YYYY-MM-DD (inclusive)")
	cmd.Flags().StringVar(&d.end, "end", "", "Range end YYYY-MM-DD (inclusive; default --start or today)")
	cmd.Flags().IntVar(&d.days, "days", 0, "Last N days ending today (overrides --date/--start/--end)")
}

func (d *dateFlags) resolve(now time.Time) (dateRange, error) {
	return resolveRange(d.date, d.start, d.end, d.days, now)
}

func (d *dateFlags) resolveAccount() (dateRange, error) {
	now, err := accountNow()
	if err != nil {
		return dateRange{}, err
	}
	return d.resolve(now)
}

func parseDay(s string, now time.Time) (time.Time, error) {
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "today":
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc), nil
	case "yesterday":
		y := now.AddDate(0, 0, -1)
		return time.Date(y.Year(), y.Month(), y.Day(), 0, 0, 0, 0, loc), nil
	}
	t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(s), loc)
	if err != nil {
		return time.Time{}, usageErr(fmt.Errorf("invalid date %q: want YYYY-MM-DD, today, or yesterday", s))
	}
	return t, nil
}

func resolveRange(date, start, end string, days int, now time.Time) (dateRange, error) {
	if days < 0 {
		return dateRange{}, usageErr(fmt.Errorf("--days must be positive"))
	}
	if days > 0 {
		e, _ := parseDay("today", now)
		s := e.AddDate(0, 0, -(days - 1))
		return dateRange{s.Format("2006-01-02"), e.Format("2006-01-02")}, nil
	}
	if date != "" && (start != "" || end != "") {
		return dateRange{}, usageErr(fmt.Errorf("use either --date or --start/--end, not both"))
	}
	if start == "" && end == "" {
		d, err := parseDay(date, now)
		if err != nil {
			return dateRange{}, err
		}
		return dateRange{d.Format("2006-01-02"), d.Format("2006-01-02")}, nil
	}
	if start == "" {
		start = end
	}
	s, err := parseDay(start, now)
	if err != nil {
		return dateRange{}, err
	}
	e := s
	if end != "" {
		if e, err = parseDay(end, now); err != nil {
			return dateRange{}, err
		}
	}
	if e.Before(s) {
		return dateRange{}, usageErr(fmt.Errorf("--end %s is before --start %s", e.Format("2006-01-02"), s.Format("2006-01-02")))
	}
	return dateRange{s.Format("2006-01-02"), e.Format("2006-01-02")}, nil
}

// ---------------------------------------------------------------- output

// emitCrono prints v through the generated output pipeline (--json, --csv,
// --plain, --select, --quiet, --agent envelope). defaults is the column set
// used for terminal tables and --compact when the caller gave no --select;
// the generated compact allow-list is skipped because nutrient columns are
// the payload here, not noise.
func emitCrono(cmd *cobra.Command, flags *rootFlags, v any, defaults []string) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f := *flags
	if f.selectFields == "" && len(defaults) > 0 {
		human := !f.asJSON && !f.csv && !f.plain && isTerminal(cmd.OutOrStdout())
		if f.compact || human {
			if present := presentKeys(v, defaults); len(present) > 0 {
				f.selectFields = strings.Join(present, ",")
			}
		}
	}
	f.compact = false
	return printOutputWithFlags(cmd.OutOrStdout(), data, &f)
}

func presentKeys(v any, want []string) []string {
	var sample map[string]any
	switch t := v.(type) {
	case []map[string]any:
		if len(t) == 0 {
			return nil
		}
		sample = t[0]
	case map[string]any:
		sample = t
	default:
		return want
	}
	var out []string
	for _, k := range want {
		if _, ok := sample[k]; ok {
			out = append(out, k)
		}
	}
	return out
}

func annotateRead(cmd *cobra.Command) *cobra.Command {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations["mcp:read-only"] = "true"
	return cmd
}

func stringsEqualFold(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}
