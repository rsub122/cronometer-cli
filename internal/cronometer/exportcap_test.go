package cronometer

import (
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

func testLedger(t *testing.T, now *time.Time) *ExportLedger {
	t.Helper()
	t.Setenv(ExportLimitEnv, "")
	l := NewExportLedger(t.TempDir())
	l.Now = func() time.Time { return *now }
	return l
}

func TestExportLedgerLimitReleaseAndWindow(t *testing.T) {
	now := time.Date(2030, 8, 28, 9, 0, 0, 0, time.UTC)
	l := testLedger(t, &now)
	var first func()
	for i := 0; i < DefaultExportLimit; i++ {
		rel, b, err := l.Reserve("daily-summary")
		if err != nil {
			t.Fatalf("reserve %d: %v", i, err)
		}
		if b.UsedLast24h != i+1 || b.Remaining != DefaultExportLimit-i-1 {
			t.Fatalf("reserve %d budget %+v", i, b)
		}
		if i == 0 {
			first = rel
		}
		now = now.Add(time.Minute)
	}
	_, _, err := l.Reserve("servings")
	var capErr *ExportCapError
	if !errors.As(err, &capErr) || capErr.Budget.NextFreeAt == nil {
		t.Fatalf("11th export: %v", err)
	}
	if want := time.Date(2030, 8, 29, 9, 0, 0, 0, time.UTC); !capErr.Budget.NextFreeAt.Equal(want) {
		t.Fatalf("next free at %v, want %v", capErr.Budget.NextFreeAt, want)
	}
	first() // that export never reached Cronometer
	if _, _, err := l.Reserve("servings"); err != nil {
		t.Fatalf("released slot not reusable: %v", err)
	}
	if err := l.Check(); err == nil {
		t.Fatal("Check should refuse at the limit")
	}
	// 24 h later the oldest entries age out
	now = now.Add(24*time.Hour - 5*time.Minute)
	if b := l.Status(); b.UsedLast24h != 5 || b.Remaining != 5 {
		t.Fatalf("after the window: %+v", b)
	}
	st, err := os.Stat(l.Path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("ledger mode: %v %v", st, err)
	}
}

func TestExportLedgerPauseAfterRateLimit(t *testing.T) {
	now := time.Date(2030, 8, 28, 9, 0, 0, 0, time.UTC)
	l := testLedger(t, &now)
	if _, err := l.RecordRateLimited("HTTP 429"); err != nil {
		t.Fatal(err)
	}
	_, _, err := l.Reserve("notes")
	var capErr *ExportCapError
	if !errors.As(err, &capErr) || capErr.Budget.PausedUntil == nil || capErr.Budget.Remaining != 0 {
		t.Fatalf("paused: %v", err)
	}
	now = now.Add(ExportWindow + time.Second)
	if _, _, err := l.Reserve("notes"); err != nil {
		t.Fatalf("pause should expire after 24 h: %v", err)
	}
	if b := l.Status(); b.PausedUntil != nil {
		t.Fatalf("expired pause still reported: %+v", b)
	}
}

func TestExportLimitEnv(t *testing.T) {
	for v, want := range map[string][2]any{"": {10, true}, "3": {3, true}, "off": {10, false}, "0": {10, false}, "junk": {10, true}, "-4": {10, true}} {
		t.Setenv(ExportLimitEnv, v)
		n, on := ExportLimit()
		if n != want[0] || on != want[1] {
			t.Errorf("%q: got %d %v want %v", v, n, on, want)
		}
	}
	now := time.Now()
	l := testLedger(t, &now)
	t.Setenv(ExportLimitEnv, "1")
	if _, _, err := l.Reserve("a"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Reserve("b"); err == nil {
		t.Fatal("limit 1 should refuse the second")
	}
	t.Setenv(ExportLimitEnv, "off")
	if _, b, err := l.Reserve("c"); err != nil || b.UsedLast24h != 2 {
		t.Fatalf("guard off must allow and still count: %v %+v", err, b)
	}
}

func TestExportLedgerCrossProcessNoOvershoot(t *testing.T) {
	now := time.Now()
	l := testLedger(t, &now)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// separate ledger values on the same file = separate processes
			other := &ExportLedger{Path: l.Path, Now: l.Now}
			if _, _, err := other.Reserve("daily-summary"); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != DefaultExportLimit || l.Status().UsedLast24h != DefaultExportLimit {
		t.Fatalf("%d reservations succeeded (ledger %d), want exactly %d", ok, l.Status().UsedLast24h, DefaultExportLimit)
	}
}

func TestExportLedgerCorruptFileIsEmptyNotFatal(t *testing.T) {
	now := time.Now()
	l := testLedger(t, &now)
	if err := os.WriteFile(l.Path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, b, err := l.Reserve("notes"); err != nil || b.UsedLast24h != 1 {
		t.Fatalf("corrupt ledger: %v %+v", err, b)
	}
}
