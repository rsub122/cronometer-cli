package cronometer

import (
	"testing"
	"time"
)

// Shapes captured live on 2026-10-15 from getUserFasts / getFastingStats
// against a throwaway 2030 fast (since deleted). Ids and names are synthetic.

var fastStrings = []string{
	"java.util.ArrayList/4159755760",
	"com.cronometer.shared.fasting.Fast/2657984091",
	"java.lang.Long/4227064769",
	"com.cronometer.shared.fasting.FastingRecurrance/4024870422",
	"16:8 test",
	"FREQ=DAILY",
}

func TestParseFastsLiveShape(t *testing.T) {
	// Reading order: list type, size, then per Fast (osoiosoj): Integer a,
	// String b, Long c (end), int d (id), Recurrance e, String f (name),
	// Integer g, long i (start).
	r := gwtOK(t, []string{
		"1", "2",
		// completed fast: 2030-07-14 20:00 EDT .. 2030-07-15 12:00 EDT
		"2", "0", "0", "3", `"bzKbLAA"`, "900001", "4", "0", "5", "0", `"bzG_cgA"`,
		// open-ended recurring fast starting 2030-07-01 14:00 EDT, no name
		"2", "0", "0", "0", "900002", "4", "6", "0", "0", `"byCwYUA"`,
	}, fastStrings)
	ny, _ := time.LoadLocation("America/New_York")
	now := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	got, err := ParseFasts(r, ny, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 fasts, got %+v", got)
	}
	// sorted by start: the open fast (2030-07-01) first
	o, c := got[0], got[1]
	if c.FastID != 900001 || c.Name != "16:8 test" || c.Status != "completed" || c.IsActive {
		t.Fatalf("completed fast: %+v", c)
	}
	if c.Start != "2030-07-14T20:00:00-04:00" || c.End != "2030-07-15T12:00:00-04:00" || c.DurationHours != 16 {
		t.Fatalf("completed times: %+v", c)
	}
	if c.StartMS != 1910304000000 || c.EndMS != 1910361600000 {
		t.Fatalf("completed ms: %+v", c)
	}
	if o.FastID != 900002 || o.Name != "" || o.Status != "active" || o.End != "" || !o.Recurring || o.RecurrenceRule != "FREQ=DAILY" {
		t.Fatalf("open fast: %+v", o)
	}
	if o.Start != "2030-07-01T14:00:00-04:00" {
		t.Fatalf("open start: %+v", o)
	}
	// Raw GWT long tokens must never leak into the decoded view.
	for _, f := range got {
		for _, s := range []string{f.Start, f.End, f.Name} {
			if s == "bzKbLAA" || s == "bzG_cgA" || s == "byCwYUA" {
				t.Fatalf("raw GWT long leaked: %+v", f)
			}
		}
	}
	// Before the start, the same data is upcoming.
	got, _ = ParseFasts(r, ny, time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC))
	for _, f := range got {
		if f.Status != "upcoming" {
			t.Fatalf("want upcoming before start: %+v", f)
		}
	}
}

func TestParseFastsEmpty(t *testing.T) {
	r := gwtOK(t, []string{"1", "0"}, []string{"java.util.ArrayList/4159755760"})
	got, err := ParseFasts(r, time.UTC, time.Now())
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty list: %+v %v", got, err)
	}
}

func TestParseFastingStats(t *testing.T) {
	strs := []string{"com.cronometer.shared.fasting.FastingStats/491880448"}
	// Reading order (layout iddd): completed, 7-fast avg, longest, total.
	r := gwtOK(t, []string{"1", "3", "15.25", "20.04", "46.5"}, strs)
	st, err := ParseFastingStats(r)
	if err != nil {
		t.Fatal(err)
	}
	want := FastingStats{CompletedCount: 3, SevenFastAvgHours: 15.3, LongestFastHours: 20, TotalHours: 46.5}
	if st != want {
		t.Fatalf("stats: got %+v want %+v", st, want)
	}
	// A single completed fast (count 1) used to be dropped by the old
	// heuristic, which skipped ints that looked like string-table refs.
	r = gwtOK(t, []string{"1", "1", "16", "16", "16"}, strs)
	if st, _ := ParseFastingStats(r); st.CompletedCount != 1 || st.TotalHours != 16 {
		t.Fatalf("one fast: %+v", st)
	}
	// Live empty account shape.
	r = gwtOK(t, []string{"1", "0", "0", "0", "0"}, strs)
	if st, _ := ParseFastingStats(r); st != (FastingStats{}) {
		t.Fatalf("zero stats: %+v", st)
	}
}
