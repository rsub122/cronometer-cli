package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"
)

// envDefaultMeal is the configured default for --meal on food writes
// (diary add, quick-add, repeat-items add). v0.4.12: there is no built-in
// default any more; an empty --meal used to mean wire group 1, which is
// Lunch on accounts whose DG01 is Breakfast.
const envDefaultMeal = "CRONOMETER_DEFAULT_MEAL"

// diaryLayoutMaxAge is how long a saved diary-group read is trusted before
// a write re-reads it (one authenticate call).
const diaryLayoutMaxAge = 24 * time.Hour

// mealLayout is the account's diary-group layout as writes use it.
type mealLayout struct {
	groups       []cronometer.DiaryGroup
	fromSettings bool
	device       *int
	// assumed is true when the layout could not be read (dry-run with no
	// saved read); it is only ever used to print a request, never to write.
	assumed bool
}

// accountMealLayout returns the account's diary groups. It trusts the
// session's saved read when it is fresh; otherwise it re-reads the settings
// (authenticate) and saves them. It refuses (exit 5) rather than guess when
// the settings cannot be read or carry DGnn keys it cannot parse.
func accountMealLayout(ctx context.Context, s *cronoSession, flags *rootFlags) (mealLayout, error) {
	if s == nil || s.c == nil || s.c.Session == nil {
		return mealLayout{groups: cronometer.DefaultDiaryGroups(), assumed: true}, nil
	}
	sess := s.c.Session
	stale := sess.DiaryGroupsReadAt.IsZero() || time.Since(sess.DiaryGroupsReadAt) > diaryLayoutMaxAge
	if stale {
		if flags != nil && flags.dryRun {
			if len(sess.DiaryGroups) > 0 {
				return mealLayout{groups: sess.DiaryGroups, fromSettings: true, device: sess.DeviceGroup, assumed: true}, nil
			}
			return mealLayout{groups: cronometer.DefaultDiaryGroups(), assumed: true}, nil
		}
		if ctx == nil {
			ctx = context.Background()
		}
		if _, err := s.c.DiaryGroupsLive(ctx); err != nil {
			m := mapCronoErr(err)
			if ExitCode(m) == 4 {
				return mealLayout{}, m
			}
			return mealLayout{}, apiErr(fmt.Errorf("could not read your diary groups from Cronometer, so the meal slot is unknown; refusing to write (%v)", err))
		}
	}
	if len(sess.DiaryGroupsUnreadable) > 0 {
		return mealLayout{}, apiErr(fmt.Errorf("your account's diary-group settings (%s) could not be read; refusing to guess the meal slot (run diary-groups --live, then report the output of diary-groups --raw)", strings.Join(sess.DiaryGroupsUnreadable, ", ")))
	}
	if len(sess.DiaryGroups) > 0 {
		return mealLayout{groups: sess.DiaryGroups, fromSettings: true, device: sess.DeviceGroup}, nil
	}
	return mealLayout{groups: cronometer.DefaultDiaryGroups(), device: sess.DeviceGroup}, nil
}

func normMeal(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }

func (l mealLayout) names() string {
	var parts []string
	for _, g := range l.groups {
		n := fmt.Sprintf("%s=%d", g.Name, g.WireIndex)
		if !g.Enabled {
			n += " (disabled)"
		}
		parts = append(parts, n)
	}
	return strings.Join(parts, ", ")
}

func (l mealLayout) byIndex(n int) (cronometer.DiaryGroup, bool) {
	for _, g := range l.groups {
		if g.WireIndex == n {
			return g, true
		}
	}
	return cronometer.DiaryGroup{}, false
}

// byName matches a group name ignoring case and whitespace. "none" is an
// alias for Uncategorized, resolved by name like any other group.
func (l mealLayout) byName(name string) (cronometer.DiaryGroup, error) {
	want := normMeal(name)
	if want == "none" || want == "ungrouped" {
		want = "uncategorized"
	}
	var hits []cronometer.DiaryGroup
	for _, g := range l.groups {
		if normMeal(g.Name) == want {
			hits = append(hits, g)
		}
	}
	switch len(hits) {
	case 0:
		return cronometer.DiaryGroup{}, usageErr(fmt.Errorf("unknown meal %q; your diary groups are: %s (use a name, its number, or auto; see diary-groups)", name, l.names()))
	case 1:
		return hits[0], nil
	}
	return cronometer.DiaryGroup{}, usageErr(fmt.Errorf("meal %q matches %d diary groups (%s); pass the group number instead", name, len(hits), l.names()))
}

func (l mealLayout) usable(g cronometer.DiaryGroup) (int, error) {
	if !g.Enabled {
		return 0, apiErr(fmt.Errorf("diary group %q (%d) is disabled on your account; refusing to write to it (enable it in Cronometer or pick another; see diary-groups)", g.Name, g.WireIndex))
	}
	return g.WireIndex, nil
}

// autoMealName maps a time of day to a standard meal name: 04:00-10:59
// Breakfast, 11:00-15:59 Lunch, 16:00-20:59 Dinner, otherwise Snacks.
func autoMealName(t time.Time) string {
	h := t.Hour()
	switch {
	case h >= 4 && h < 11:
		return "Breakfast"
	case h >= 11 && h < 16:
		return "Lunch"
	case h >= 16 && h < 21:
		return "Dinner"
	}
	return "Snacks"
}

// mealOpts says how an empty --meal and "auto" resolve for one command.
type mealOpts struct {
	// at is --time (HH:MM) for auto; empty means the account-local clock.
	at string
	// deviceDefault: an empty --meal means the account's device-data group
	// (DIDEVIMP), else Uncategorized (exercise and notes, as the web app).
	deviceDefault bool
}

// resolveMeal turns --meal (a group name, a wire number, or auto) into the
// wire group number for this account. It never falls back to a fixed slot.
func resolveMeal(l mealLayout, meal string, o mealOpts) (int, error) {
	meal = strings.TrimSpace(meal)
	if meal == "" && !o.deviceDefault {
		meal = strings.TrimSpace(os.Getenv(envDefaultMeal))
	}
	if meal == "" {
		if o.deviceDefault {
			if l.device != nil {
				if g, ok := l.byIndex(*l.device); ok {
					return l.usable(g)
				}
				return *l.device, nil
			}
			g, err := l.byName("Uncategorized")
			if err != nil {
				return 0, usageErr(fmt.Errorf("your account has no Uncategorized group and no device-data group setting; pass --meal (your diary groups are: %s)", l.names()))
			}
			return l.usable(g)
		}
		return 0, usageErr(fmt.Errorf("--meal is required: a diary group name, its number, or auto (your diary groups are: %s); set %s to choose a default", l.names(), envDefaultMeal))
	}
	if strings.EqualFold(meal, "auto") {
		var t time.Time
		if o.at != "" {
			pt, err := time.Parse("15:04", o.at)
			if err != nil {
				return 0, usageErr(fmt.Errorf("--time must be HH:MM (24h)"))
			}
			t = pt
		} else {
			now, err := accountNow()
			if err != nil {
				return 0, err
			}
			t = now
		}
		name := autoMealName(t)
		g, err := l.byName(name)
		if err != nil {
			return 0, usageErr(fmt.Errorf("--meal auto picked %s for %s, but %v", name, t.Format("15:04"), err))
		}
		return l.usable(g)
	}
	if n, err := strconv.Atoi(meal); err == nil {
		if n < 0 || n > 7 {
			return 0, usageErr(fmt.Errorf("--meal number must be 0-7 (your diary groups are: %s)", l.names()))
		}
		if g, ok := l.byIndex(n); ok {
			return l.usable(g)
		}
		if !l.fromSettings {
			return 0, usageErr(fmt.Errorf("--meal %d is not one of your diary groups (%s)", n, l.names()))
		}
		return n, nil
	}
	g, err := l.byName(meal)
	if err != nil {
		return 0, err
	}
	return l.usable(g)
}

// mealGroup resolves --meal for a write against the account's layout.
func mealGroup(ctx context.Context, s *cronoSession, flags *rootFlags, meal string, o mealOpts) (int, error) {
	l, err := accountMealLayout(ctx, s, flags)
	if err != nil {
		return 0, err
	}
	return resolveMeal(l, meal, o)
}
