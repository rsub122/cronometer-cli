package cronometer

import (
	"fmt"
	"strconv"
	"time"
)

// Read-only RPCs built with the generic writer. Parameter types and order
// come from the live web app's CronometerService proxy (deferredjs fragment
// 14 of permutation 998489BB..., 2026-10-06).

const (
	tString = "java.lang.String"
	tDay    = "com.cronometer.shared.entries.models.Day"
	tTime   = "com.cronometer.shared.entries.models.Time"

	tDayQueryType = "com.cronometer.shared.entries.DayQueryType"
)

func (c *Client) uid() int64 {
	if c.Session == nil {
		return 0
	}
	v, _ := strconv.ParseInt(c.Session.UserID, 10, 64)
	return v
}

func dayParts(t time.Time) (int, int, int) { return t.Year(), int(t.Month()), t.Day() }

// ReadRPC builds one of the allow-listed read-only calls. args: "date",
// "start", "end" (YYYY-MM-DD) and "id" (int) as needed.
func (c *Client) ReadRPC(method string, args map[string]string) (*RPC, error) {
	day := func(k string) (int, int, int, error) {
		t, err := time.Parse("2006-01-02", args[k])
		if err != nil {
			return 0, 0, 0, fmt.Errorf("%s: need YYYY-MM-DD", k)
		}
		y, m, d := dayParts(t)
		return y, m, d, nil
	}
	id := func() (int64, error) { return strconv.ParseInt(args["id"], 10, 64) }
	u := c.uid()
	switch method {
	case "getDayInfo":
		y, m, d, err := day("date")
		if err != nil {
			return nil, err
		}
		return NewRPC(method, tString, tDay, "I").Nonce().DayObj(y, m, d).Int(u), nil
	case "getServings":
		y1, m1, d1, err := day("start")
		if err != nil {
			return nil, err
		}
		y2, m2, d2, err := day("end")
		if err != nil {
			return nil, err
		}
		return NewRPC(method, tString, "I", tDay, tDay, tTime, tTime).Nonce().Int(u).DayObj(y1, m1, d1).DayObj(y2, m2, d2).Null().Null(), nil
	case "getCalendarInfo":
		y1, m1, d1, err := day("start")
		if err != nil {
			return nil, err
		}
		y2, m2, d2, err := day("end")
		if err != nil {
			return nil, err
		}
		return NewRPC(method, tString, "I", tDay, tDay).Nonce().Int(u).DayObj(y1, m1, d1).DayObj(y2, m2, d2), nil
	case "getDaysTargetTemplate":
		y, m, d, err := day("date")
		if err != nil {
			return nil, err
		}
		return NewRPC(method, tString, "I", tDay).Nonce().Int(u).DayObj(y, m, d), nil
	case "getDrinkingWater":
		return NewRPC(method, tString).Nonce(), nil
	case "findMyFoods", "getMetrics", "getCompleteUserDefaults":
		return NewRPC(method, tString, "I").Nonce().Int(u), nil
	case "getTarget", "getMacroTargetTemplate":
		n, err := id()
		if err != nil {
			return nil, fmt.Errorf("id: %w", err)
		}
		return NewRPC(method, tString, "I", "I").Nonce().Int(u).Int(n), nil
	case "getUserFastsForRange":
		y1, m1, d1, err := day("start")
		if err != nil {
			return nil, err
		}
		y2, m2, d2, err := day("end")
		if err != nil {
			return nil, err
		}
		return NewRPC(method, tString, "I", tDay, tDay).Nonce().Int(u).DayObj(y1, m1, d1).DayObj(y2, m2, d2), nil
	case "getTotalNutrients":
		// getTotalNutrients(nonce, userId, startDay, endDay, DayQueryType,
		// includeEverything, sevenDayWindow): the web app's own nutrient
		// totals for the range (DayQueryType ordinal 0 = all days). Read-only.
		y1, m1, d1, err := day("start")
		if err != nil {
			return nil, err
		}
		y2, m2, d2, err := day("end")
		if err != nil {
			return nil, err
		}
		return NewRPC(method, tString, "I", tDay, tDay, tDayQueryType, "Z", "Z").Nonce().Int(u).
			DayObj(y1, m1, d1).DayObj(y2, m2, d2).Obj(tDayQueryType, func(w *RPC) { w.Int(0) }).Bool(true).Bool(false), nil
	case "getRepeatedItems", "getUserFasts", "getFastingStats", "getAllMacroSchedules", "getMacroTargetTemplates", "getRecentBiometrics":
		return NewRPC(method, tString, "I").Nonce().Int(u), nil
	}
	if why, ok := RemovedRPCs[method]; ok {
		return nil, fmt.Errorf("%s is no longer a Cronometer RPC: %s", method, why)
	}
	return nil, fmt.Errorf("not an allow-listed read RPC: %s", method)
}

// ReadMethods is the allow-list for `gwt read`.
var ReadMethods = []string{"getDayInfo", "getServings", "getCalendarInfo", "getDaysTargetTemplate",
	"getDrinkingWater", "findMyFoods", "getMetrics", "getCompleteUserDefaults", "getTarget",
	"getMacroTargetTemplate", "getUserFastsForRange", "getRepeatedItems", "getUserFasts", "getFastingStats",
	"getAllMacroSchedules", "getMacroTargetTemplates", "getRecentBiometrics", "getTotalNutrients"}

// RemovedRPCs are CronometerService methods Cronometer has removed, with
// what replaced them. Calling one answers IncompatibleRemoteServiceException.
var RemovedRPCs = map[string]string{
	"getFood":            "removed by Cronometer around 2026-12-05; food details now come from REST GET /api/v3/food/{id} (cronometer-cli foods get <id>)",
	"getNutrientInfo":    "removed by Cronometer by 2026-12-10 (IncompatibleRemoteServiceException); only gwt read exposed it, no command used it",
	"getRecentExercises": "removed by Cronometer by 2026-12-15 (IncompatibleRemoteServiceException); only gwt read exposed it, no command used it; 'exercises' reads the exercises export",
	"deleteFood":         "dropped from Cronometer's web app build by 2026-12-31 (drift issue #2); the server still answered it then, but the web app retires foods with retireFood(nonce, foodId, 0), which foods retire / foods custom retire / recipes retire use since v0.6.7",
}
