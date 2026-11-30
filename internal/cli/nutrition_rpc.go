package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"

	"github.com/spf13/cobra"
)

// Day totals without an export (v0.4.11). Cronometer's own ChatGPT plugin
// serves daily totals for up to 90 days per request; the CLI now does the
// same from the web app's read RPC getTotalNutrients (one call per day) plus
// one getCalendarInfo for the completed / logged flags, so a "last 3 months" question
// costs 0 of the ~10 daily exports. Longer ranges, --raw-keys, and
// --source export still use the daily-summary export.

// rpcTotalsMaxDays is the most days the RPC path covers (the official
// plugin's 90-day window).
const rpcTotalsMaxDays = 90

const (
	sourceAuto   = "auto"
	sourceRPC    = "rpc"
	sourceExport = "export"
)

// addSourceFlag registers --source on a daily-totals command.
func addSourceFlag(cmd *cobra.Command, p *string) {
	cmd.Flags().StringVar(p, "source", sourceAuto, "Where day totals come from: auto (getTotalNutrients RPC for <= 90 days, else the export), rpc (never spends an export; <= 90 days), export (daily-summary export)")
}

// rangeDays counts the days in r (inclusive).
func rangeDays(r dateRange) (int, error) {
	s, err := time.Parse("2006-01-02", r.Start)
	if err != nil {
		return 0, usageErr(err)
	}
	e, err := time.Parse("2006-01-02", r.End)
	if err != nil {
		return 0, usageErr(err)
	}
	if e.Before(s) {
		return 0, usageErr(fmt.Errorf("--end %s is before --start %s", r.End, r.Start))
	}
	return int(e.Sub(s).Hours()/24) + 1, nil
}

// pickDailySource resolves --source for a range: "rpc" or "export".
func pickDailySource(source string, r dateRange, rawKeys bool) (string, error) {
	n, err := rangeDays(r)
	if err != nil {
		return "", err
	}
	switch source {
	case "", sourceAuto:
		if rawKeys || n > rpcTotalsMaxDays {
			return sourceExport, nil
		}
		return sourceRPC, nil
	case sourceRPC:
		if rawKeys {
			return "", usageErr(fmt.Errorf("--raw-keys needs the export's CSV headers; use --source export (or auto)"))
		}
		if n > rpcTotalsMaxDays {
			return "", usageErr(fmt.Errorf("--source rpc covers at most %d days (got %d); split the range or use --source export", rpcTotalsMaxDays, n))
		}
		return sourceRPC, nil
	case sourceExport:
		return sourceExport, nil
	}
	return "", usageErr(fmt.Errorf("--source must be auto, rpc or export (got %q)", source))
}

// dailySourceDryRun describes what a daily-totals read would call.
func dailySourceDryRun(src string, r dateRange) string {
	if src == sourceRPC {
		n, _ := rangeDays(r)
		return fmt.Sprintf("getCalendarInfo %s..%s + getTotalNutrients x%d (0 exports)", r.Start, r.End, n)
	}
	return fmt.Sprintf("GET /export generate=%s start=%s end=%s (1 export)", cronometer.ExportKinds["daily-summary"], r.Start, r.End)
}

// rpcCtx bounds an RPC-per-day loop: the default --timeout grows with the
// number of calls (Cronometer is paced at ~4 requests/s), an explicit one
// is kept as given.
func rpcCtx(parent context.Context, flags *rootFlags, calls int) (context.Context, context.CancelFunc) {
	if flags == nil || flags.timeout <= 0 {
		return parent, func() {}
	}
	d := flags.timeout
	if !flags.timeoutExplicit {
		d += time.Duration(calls) * 500 * time.Millisecond
	}
	return context.WithTimeout(parent, d)
}

// fetchDailyRows returns daily-summary-shaped rows (snake_case keys) for r
// from src ("rpc" or "export"). With auto, an RPC whose answer no longer
// decodes falls back to the export with a warning; session and timeout
// errors do not (an export would fail the same way).
func fetchDailyRows(cmd *cobra.Command, flags *rootFlags, r dateRange, src string, auto, rawKeys bool) ([]map[string]any, string, error) {
	if src == sourceExport {
		rows, err := fetchExportRows(cmd, flags, "daily-summary", r, rawKeys)
		return rows, sourceExport, err
	}
	rows, err := fetchRPCDailyRows(cmd, flags, r)
	if err == nil {
		if !flags.quiet {
			n, _ := rangeDays(r)
			fmt.Fprintf(cmd.ErrOrStderr(), "hint: day totals from getTotalNutrients (%d day(s), %d with food or exercise; 0 exports used)\n", n, len(rows))
		}
		return rows, sourceRPC, nil
	}
	if !auto || !rpcShapeError(err) {
		return nil, sourceRPC, err
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "warning: getTotalNutrients failed (%v); falling back to the daily-summary export (1 export)\n", err)
	rows, err = fetchExportRows(cmd, flags, "daily-summary", r, rawKeys)
	return rows, sourceExport, err
}

// rpcShapeError reports whether err means "the RPC answered but in a shape
// we cannot read" (worth an export fallback), not a session/limit/timeout.
func rpcShapeError(err error) bool {
	var ce *cliError
	if errors.As(err, &ce) {
		return ce.code == 5 && !errors.Is(err, context.DeadlineExceeded)
	}
	return false
}

// fetchRPCDailyRows reads [r.Start, r.End] with getCalendarInfo once and
// getTotalNutrients per logged day. Like the daily-summary export, a day has
// a row when food or exercise is logged; other days are left out (and cost
// no call when the calendar says so).
func fetchRPCDailyRows(cmd *cobra.Command, flags *rootFlags, r dateRange) ([]map[string]any, error) {
	days, err := dupesDays(r)
	if err != nil {
		return nil, err
	}
	s, err := openWriteSession(flags) // a plain session; the name is historical (test base URL)
	if err != nil {
		return nil, err
	}
	defer s.save()
	ctx, cancel := rpcCtx(cmd.Context(), flags, len(days)+1)
	defer cancel()
	cal, err := s.c.CalendarDays(ctx, days[0], days[len(days)-1])
	if err != nil {
		return nil, mapCronoErr(err)
	}
	rows := []map[string]any{}
	if len(cal) == 0 {
		// getCalendarInfo lists no days when nothing at all is logged in the
		// range (live 2026-11-19). Confirm with one range call (its serving
		// count is the range's sum) before reading every day.
		t, err := s.c.TotalNutrientsRange(ctx, days[0], days[len(days)-1])
		if err != nil {
			return nil, mapCronoErr(err)
		}
		if t.Servings == 0 {
			return rows, nil
		}
	}
	for _, d := range days {
		c := cal[d.String()]
		if len(cal) > 0 && !c.Food && !c.Exercise {
			continue // the calendar says nothing is logged: no call
		}
		t, err := s.c.TotalNutrients(ctx, d)
		if err != nil {
			return nil, mapCronoErr(fmt.Errorf("%s: %w", d, err))
		}
		if !cronometer.InDailySummary(t, c) {
			continue
		}
		t.Day = d.String()
		rows = append(rows, cronometer.DailySummaryRow(t, c.Completed))
	}
	sort.Slice(rows, func(i, j int) bool { return fmt.Sprint(rows[i]["date"]) < fmt.Sprint(rows[j]["date"]) })
	return rows, nil
}

// ------------------------------------------------------------ export budget

// exportHint prints the allowance after an export (stderr; "warning:" when
// two or fewer are left, so MCP clients see it).
func exportHint(w io.Writer, b cronometer.ExportBudget) {
	if !b.Guard {
		fmt.Fprintf(w, "hint: export recorded (%d in the last 24 h on this machine; guard off via %s)\n", b.UsedLast24h, cronometer.ExportLimitEnv)
		return
	}
	level := "hint"
	if b.Remaining <= 2 {
		level = "warning"
	}
	fmt.Fprintf(w, "%s: Cronometer export allowance: %d of %d used in the last 24 h on this machine, %d left\n", level, b.UsedLast24h, b.Limit, b.Remaining)
}

func attachExportLedger(cs *cronoSession, flags *rootFlags) {
	cs.c.ExportLedger = cronometer.NewExportLedger(filepath.Dir(cs.path))
	cs.c.AfterExport = func(b cronometer.ExportBudget) {
		if flags == nil || !flags.quiet {
			exportHint(os.Stderr, b)
		}
	}
}

func newExportBudgetCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "budget",
		Short: "How many of Cronometer's ~10 daily exports this machine has left (no network call)",
		Long: `Reads the local export ledger (export-ledger.json next to the session file).
Every export the CLI or MCP server makes is counted there across processes;
at the limit (default 10 per rolling 24 h, CRONOMETER_EXPORT_LIMIT=N to
change, =off to disable) export-backed commands refuse with exit 7 before
calling Cronometer. After Cronometer answers an export with HTTP 429, exports
pause for 24 h. Exports made on cronometer.com are not seen by the ledger.

Commands that need no export: nutrition daily/totals/remaining/vs-targets
for ranges of 90 days or less (getTotalNutrients), diary day, water show,
targets, fasts, foods.`,
		Example: `  cronometer-pp-cli export budget
  cronometer-pp-cli export budget --json --select remaining,next_free_at`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := cronoSessionPath()
			if err != nil {
				return err
			}
			b := cronometer.NewExportLedger(filepath.Dir(path)).Status()
			return emitCrono(cmd, flags, b, []string{"limit", "used_last_24h", "remaining", "paused_until", "next_free_at"})
		},
	}
	return annotateRead(cmd)
}
