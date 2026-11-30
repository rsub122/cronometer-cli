package cli

import (
	"testing"

	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"
	"github.com/rsub122/cronometer-pp-cli/internal/cronometer/crontest"
)

// Fake data only.
func TestSumWaterAndSplit(t *testing.T) {
	es := []cronometer.Obj{
		fakeServing(t, "2030-08-14", 0, crontest.WaterID, 1, 500, "W1"),
		fakeServing(t, "2030-08-14", 1, crontest.BananaID, 41, 118, "B1"),
		fakeServing(t, "2030-08-14", 0, crontest.WaterID, 1, 250, "W2"),
	}
	got := sumWater(es, crontest.WaterID)
	if got[0] != 750 || got[1] != 2 {
		t.Fatalf("sumWater = %v", got)
	}
	rows := []map[string]any{
		{"date": "2030-08-14", "water_g": 855.42},
		{"date": "2030-08-15", "water_g": float64(0)},
		{"date": "2030-08-16"},
	}
	addWaterSplit(rows, map[string][2]float64{"2030-08-14": {500, 1}})
	if rows[0]["water_logged_g"] != 500.0 || rows[0]["water_from_food_g"] != 355.42 || rows[0]["water_logged_entries"] != 1 {
		t.Fatalf("row0 %v", rows[0])
	}
	if rows[1]["water_logged_g"] != 0.0 || rows[1]["water_from_food_g"] != 0.0 {
		t.Fatalf("row1 %v", rows[1])
	}
	if rows[2]["water_from_food_g"] != nil {
		t.Fatalf("no water_g must give null from-food: %v", rows[2])
	}
}
