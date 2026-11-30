package cronometer

import (
	"fmt"
	"sort"
	"time"
)

// Fast is one decoded fasting record (getUserFasts / getUserFastsForRange).
// Times come from GWT longs (base64 epoch millis) and are rendered RFC3339
// in the caller's location.
type Fast struct {
	FastID         int64   `json:"fast_id"`
	Name           string  `json:"name"`
	Status         string  `json:"status"` // active | upcoming | completed
	Start          string  `json:"start"`
	End            string  `json:"end,omitempty"` // empty = open-ended
	StartMS        int64   `json:"start_ms"`
	EndMS          int64   `json:"end_ms,omitempty"`
	DurationHours  float64 `json:"duration_hours,omitempty"` // planned/actual length when End is set
	ElapsedHours   float64 `json:"elapsed_hours,omitempty"`  // active fasts only
	IsActive       bool    `json:"is_active"`
	Recurring      bool    `json:"recurring"`
	RecurrenceRule string  `json:"recurrence_rule,omitempty"`
}

// longMS reads a GWT long that may be a boxed java.lang.Long, a base64 wire
// string, or a plain number. ok is false for null.
func longMS(v any) (int64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case int64:
		return x, true
	case float64:
		return int64(x), true
	case string:
		if x == "" {
			return 0, false
		}
		n, err := DecodeLong(x)
		if err != nil {
			return 0, false
		}
		return n, true
	case Obj:
		if len(x.F) > 0 {
			return longMS(x.F[0])
		}
	}
	return 0, false
}

func roundHours(ms int64) float64 { return round1(float64(ms) / 3600000) }

func round1(f float64) float64 {
	if f < 0 {
		return -float64(int64(-f*10+0.5)) / 10
	}
	return float64(int64(f*10+0.5)) / 10
}

// DecodeFast turns a decoded com.cronometer.shared.fasting.Fast into a Fast.
// Status follows the web app: active when start <= now < end (or no end),
// upcoming when start is in the future, completed otherwise.
func DecodeFast(o Obj, loc *time.Location, now time.Time) Fast {
	if loc == nil {
		loc = time.Local
	}
	start, _ := longMS(o.Field(7))
	end, hasEnd := longMS(o.Field(2))
	f := Fast{FastID: FastID(o), Name: FastName(o), StartMS: start,
		Start: time.UnixMilli(start).In(loc).Format(time.RFC3339)}
	if hasEnd {
		f.EndMS = end
		f.End = time.UnixMilli(end).In(loc).Format(time.RFC3339)
		if end > start {
			f.DurationHours = roundHours(end - start)
		}
	}
	nowMS := now.UnixMilli()
	switch {
	case start > nowMS:
		f.Status = "upcoming"
	case !hasEnd || nowMS < end:
		f.Status = "active"
		f.IsActive = true
		f.ElapsedHours = roundHours(nowMS - start)
	default:
		f.Status = "completed"
	}
	if rec, ok := o.ObjAt(4); ok {
		if rule := rec.Str(0); rule != "" {
			f.Recurring, f.RecurrenceRule = true, rule
		}
	}
	return f
}

// DecodeFasts decodes a list of Fast objects, sorted by start time.
func DecodeFasts(objs []Obj, loc *time.Location, now time.Time) []Fast {
	out := make([]Fast, 0, len(objs))
	for _, o := range objs {
		if o.Short() != "Fast" {
			continue
		}
		out = append(out, DecodeFast(o, loc, now))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartMS < out[j].StartMS })
	return out
}

// ParseFasts decodes a getUserFasts / getUserFastsForRange response.
func ParseFasts(r *Response, loc *time.Location, now time.Time) ([]Fast, error) {
	v, err := DecodeValue(r)
	if err != nil {
		return nil, fmt.Errorf("decode fasts: %w", err)
	}
	if v == nil {
		return []Fast{}, nil
	}
	if _, ok := v.([]any); !ok {
		return nil, fmt.Errorf("decode fasts: unexpected value %T", v)
	}
	return DecodeFasts(objList(v), loc, now), nil
}

// FastView is DecodeFast in the process-local zone at the current time.
func FastView(o Obj) Fast { return DecodeFast(o, time.Local, time.Now()) }

// FastingStats is the getFastingStats aggregate. Field roles come from the web
// app's fasting card (layout iddd): a = completed fasts, b = 7-fast average,
// c = longest fast, d = total time fasting (hours). Cronometer computes these
// server-side over completed fasts only; upcoming (future) fasts don't count.
type FastingStats struct {
	CompletedCount    int64   `json:"completed_count"`
	LongestFastHours  float64 `json:"longest_fast_hours"`
	TotalHours        float64 `json:"total_hours"`
	SevenFastAvgHours float64 `json:"seven_fast_avg_hours"`
}

// ParseFastingStats decodes a getFastingStats response.
func ParseFastingStats(r *Response) (FastingStats, error) {
	v, err := DecodeValue(r)
	if err != nil {
		return FastingStats{}, fmt.Errorf("decode fasting stats: %w", err)
	}
	if v == nil {
		return FastingStats{}, nil
	}
	o, ok := v.(Obj)
	if !ok || o.Short() != "FastingStats" {
		return FastingStats{}, fmt.Errorf("decode fasting stats: unexpected value %T", v)
	}
	return FastingStats{
		CompletedCount:    o.Int(0),
		SevenFastAvgHours: round1(o.Float(1)),
		LongestFastHours:  round1(o.Float(2)),
		TotalHours:        round1(o.Float(3)),
	}, nil
}
