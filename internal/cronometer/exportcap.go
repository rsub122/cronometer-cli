package cronometer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Export allowance guard (v0.4.11). Cronometer allows about 10 data exports
// per account per day (exports made on cronometer.com count too) and answers
// HTTP 429 past that. The CLI keeps a small ledger next to the session file
// (export-ledger.json, mode 0600, never committed): a timestamp per export
// this machine made, and a 24 h pause after a 429. Every CLI and MCP process
// re-reads it under a lock file before each export, so the count is shared.

// ExportLimitEnv overrides the daily allowance (an integer), or turns the
// guard off ("off" or "0"). Exports are still recorded when it is off.
const ExportLimitEnv = "CRONOMETER_EXPORT_LIMIT"

// DefaultExportLimit is Cronometer's documented personal export allowance.
const DefaultExportLimit = 10

// ExportWindow is the rolling window the allowance is counted over, and the
// pause after a 429.
const ExportWindow = 24 * time.Hour

// LedgerFile is the ledger's file name in the config directory.
const LedgerFile = "export-ledger.json"

// ExportLedger is the cross-process export counter.
type ExportLedger struct {
	Path string
	Now  func() time.Time
}

type ledgerEntry struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	ID   string    `json:"id,omitempty"`
}

type ledgerState struct {
	Exports     []ledgerEntry `json:"exports"`
	PausedUntil *time.Time    `json:"paused_until,omitempty"`
	PauseReason string        `json:"pause_reason,omitempty"`
}

// ExportBudget is a snapshot of the allowance.
type ExportBudget struct {
	Limit        int        `json:"limit"`
	Guard        bool       `json:"guard"`
	UsedLast24h  int        `json:"used_last_24h"`
	Remaining    int        `json:"remaining"`
	PausedUntil  *time.Time `json:"paused_until"`
	PauseReason  string     `json:"pause_reason,omitempty"`
	NextFreeAt   *time.Time `json:"next_free_at"`
	LedgerPath   string     `json:"ledger_path"`
	CountsOnly   string     `json:"counts_only"`
	LastExportAt *time.Time `json:"last_export_at"`
}

// ExportCapError means the guard refused an export before it was sent.
type ExportCapError struct{ Budget ExportBudget }

func (e *ExportCapError) Error() string {
	b := e.Budget
	if b.PausedUntil != nil {
		return fmt.Sprintf("exports paused until %s: Cronometer rate-limited an export (%s); retrying early can extend the block. Commands that need no export still work (set %s=off to override)",
			b.PausedUntil.Local().Format(time.RFC3339), b.PauseReason, ExportLimitEnv)
	}
	next := ""
	if b.NextFreeAt != nil {
		next = "; next one frees up at " + b.NextFreeAt.Local().Format(time.RFC3339)
	}
	return fmt.Sprintf("export allowance used: %d of %d exports in the last 24 h from this machine%s. Cronometer allows about %d a day (website exports count too). Ranges of 90 days or less in 'nutrition daily/totals' need no export (set %s=N or off to override)",
		b.UsedLast24h, b.Limit, next, DefaultExportLimit, ExportLimitEnv)
}

// NewExportLedger returns the ledger in configDir.
func NewExportLedger(configDir string) *ExportLedger {
	return &ExportLedger{Path: filepath.Join(configDir, LedgerFile)}
}

func (l *ExportLedger) now() time.Time {
	if l.Now != nil {
		return l.Now().UTC()
	}
	return time.Now().UTC()
}

// ExportLimit reads ExportLimitEnv: (limit, guard on).
func ExportLimit() (int, bool) {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(ExportLimitEnv)))
	switch v {
	case "":
		return DefaultExportLimit, true
	case "off", "0", "false", "no":
		return DefaultExportLimit, false
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return DefaultExportLimit, true
	}
	return n, true
}

// lock takes an exclusive lock file next to the ledger (O_EXCL works the
// same on every OS). A lock older than 30 s is a crashed process: removed.
func (l *ExportLedger) lock() (func(), error) {
	lp := l.Path + ".lock"
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o700); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		f, err := os.OpenFile(lp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { os.Remove(lp) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if st, serr := os.Stat(lp); serr == nil && time.Since(st.ModTime()) > 30*time.Second {
			os.Remove(lp)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("export ledger is locked (%s)", lp)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (l *ExportLedger) load() ledgerState {
	var s ledgerState
	b, err := os.ReadFile(l.Path)
	if err != nil {
		return s
	}
	if json.Unmarshal(b, &s) != nil {
		return ledgerState{}
	}
	return s
}

func (l *ExportLedger) save(s ledgerState) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := l.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, l.Path)
}

// prune drops entries outside the window and an expired pause.
func (l *ExportLedger) prune(s *ledgerState, now time.Time) {
	kept := s.Exports[:0]
	for _, e := range s.Exports {
		if now.Sub(e.At) < ExportWindow && !e.At.After(now.Add(time.Minute)) {
			kept = append(kept, e)
		}
	}
	s.Exports = kept
	if s.PausedUntil != nil && !s.PausedUntil.After(now) {
		s.PausedUntil, s.PauseReason = nil, ""
	}
}

func (l *ExportLedger) budget(s ledgerState, now time.Time) ExportBudget {
	limit, guard := ExportLimit()
	b := ExportBudget{Limit: limit, Guard: guard, UsedLast24h: len(s.Exports), LedgerPath: l.Path,
		CountsOnly: "exports made by this CLI/MCP on this machine; website exports are not seen"}
	b.Remaining = limit - b.UsedLast24h
	if b.Remaining < 0 {
		b.Remaining = 0
	}
	if s.PausedUntil != nil {
		t := *s.PausedUntil
		b.PausedUntil, b.PauseReason, b.Remaining = &t, s.PauseReason, 0
	}
	if len(s.Exports) > 0 {
		last := s.Exports[len(s.Exports)-1].At
		b.LastExportAt = &last
		if b.UsedLast24h >= limit {
			// The (used-limit+1)-th oldest entry has to age out first.
			t := s.Exports[b.UsedLast24h-limit].At.Add(ExportWindow)
			b.NextFreeAt = &t
		}
	}
	return b
}

// Status reads the ledger without changing it.
func (l *ExportLedger) Status() ExportBudget {
	now := l.now()
	s := l.load()
	l.prune(&s, now)
	return l.budget(s, now)
}

// Check refuses (ExportCapError) when paused or the allowance is used up.
func (l *ExportLedger) Check() error {
	b := l.Status()
	if !b.Guard {
		return nil
	}
	if b.PausedUntil != nil || b.UsedLast24h >= b.Limit {
		return &ExportCapError{Budget: b}
	}
	return nil
}

func (l *ExportLedger) update(f func(*ledgerState, time.Time)) (ExportBudget, error) {
	unlock, err := l.lock()
	if err != nil {
		return ExportBudget{}, err
	}
	defer unlock()
	now := l.now()
	s := l.load()
	l.prune(&s, now)
	f(&s, now)
	if err := l.save(s); err != nil {
		return ExportBudget{}, err
	}
	return l.budget(s, now), nil
}

// Reserve checks the allowance and counts one export in a single locked
// step, so two processes cannot both take the last slot. Call the returned
// release when the export never reached Cronometer (network error, dead
// session) to give the slot back. Guard off: always succeeds.
func (l *ExportLedger) Reserve(kind string) (release func(), b ExportBudget, err error) {
	id := strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + strconv.Itoa(os.Getpid())
	var capErr error
	b, err = l.update(func(s *ledgerState, now time.Time) {
		cur := l.budget(*s, now)
		if cur.Guard && (cur.PausedUntil != nil || cur.UsedLast24h >= cur.Limit) {
			capErr = &ExportCapError{Budget: cur}
			return
		}
		s.Exports = append(s.Exports, ledgerEntry{At: now, Kind: kind, ID: id})
	})
	if err != nil {
		return nil, b, err
	}
	if capErr != nil {
		return nil, b, capErr
	}
	release = func() {
		_, _ = l.update(func(s *ledgerState, _ time.Time) {
			kept := s.Exports[:0]
			for _, e := range s.Exports {
				if e.ID != id {
					kept = append(kept, e)
				}
			}
			s.Exports = kept
		})
	}
	return release, b, nil
}

// RecordExport counts one export that Cronometer answered.
func (l *ExportLedger) RecordExport(kind string) (ExportBudget, error) {
	return l.update(func(s *ledgerState, now time.Time) {
		s.Exports = append(s.Exports, ledgerEntry{At: now, Kind: kind})
	})
}

// RecordRateLimited starts the 24 h pause after a 429.
func (l *ExportLedger) RecordRateLimited(reason string) (ExportBudget, error) {
	return l.update(func(s *ledgerState, now time.Time) {
		t := now.Add(ExportWindow)
		s.PausedUntil, s.PauseReason = &t, reason
	})
}
