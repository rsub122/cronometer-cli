package cronometer_test

import (
	"strings"
	"testing"

	"github.com/rsub122/cronometer-pp-cli/internal/cronometer"
	"github.com/rsub122/cronometer-pp-cli/internal/cronometer/crontest"
)

// Fake values only.

func TestParseTotalNutrientsLiveShape(t *testing.T) {
	raw := crontest.TotalNutrientsResponse("2030-08-28", 3, map[int64]float64{208: 1500.126, 203: 90, -1205: 150.5})
	r, err := cronometer.DecodeResponse(raw)
	if err != nil {
		t.Fatal(err)
	}
	v, err := cronometer.DecodeValue(r)
	if err != nil {
		t.Fatal(err)
	}
	tot, err := cronometer.ParseTotalNutrients(v)
	if err != nil {
		t.Fatal(err)
	}
	if tot.Day != "2030-08-28" || tot.Servings != 3 || tot.Nutrients[208] != 1500.126 || tot.Nutrients[-1205] != 150.5 || len(tot.Nutrients) != 3 {
		t.Fatalf("parsed %+v", tot)
	}
	row := cronometer.DailySummaryRow(tot, true)
	if row["energy_kcal"] != 1500.13 || row["net_carbs_g"] != 150.5 || row["protein_g"] != 90.0 || row["completed"] != true || row["date"] != "2030-08-28" {
		t.Fatalf("row %v", row)
	}
	if v, ok := row["fat_g"]; !ok || v != nil {
		t.Fatalf("missing nutrient must be a null cell: %v %v", v, ok)
	}
}

func TestParseTotalNutrientsRejectsOtherShapes(t *testing.T) {
	for _, v := range []any{nil, "x", cronometer.Obj{Type: "com.cronometer.shared.entries.models.DayInfo"},
		cronometer.Obj{Type: "com.cronometer.shared.foods.models.NutritionReportContext", F: []any{nil, int64(1), nil, nil, nil, nil, "not a map"}}} {
		if _, err := cronometer.ParseTotalNutrients(v); err == nil {
			t.Errorf("%v: want an error, never zeros", v)
		}
	}
}

func TestDailySummaryColumnsMatchExportKeys(t *testing.T) {
	keys := cronometer.DailySummaryKeys()
	if len(keys) != 64 {
		t.Fatalf("%d columns, want the export's 64 numeric columns", len(keys))
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			t.Fatalf("duplicate key %s", k)
		}
		seen[k] = true
	}
	for _, k := range []string{"energy_kcal", "protein_g", "net_carbs_g", "carbs_g", "fat_g", "fiber_g", "sodium_mg", "water_g", "b12_cobalamin_ug", "vitamin_d_iu", "omega_3_g"} {
		if !seen[k] {
			t.Errorf("missing %s", k)
		}
	}
}

func TestGetTotalNutrientsRequestBody(t *testing.T) {
	c := cronometer.New(0, &cronometer.Session{UserID: "123456", GWT: cronometer.GWTInfo{PolicyHeader: crontest.Policy}})
	rpc, err := c.ReadRPC("getTotalNutrients", map[string]string{"start": "2030-08-28", "end": "2030-08-28"})
	if err != nil {
		t.Fatal(err)
	}
	body, err := c.RenderRPC(rpc, true)
	if err != nil {
		t.Fatal(err)
	}
	// Same parameter list and values the web app sends (checked live 2026-11-19).
	want := "getTotalNutrients|java.lang.String/2004016611|I|com.cronometer.shared.entries.models.Day/782579793|com.cronometer.shared.entries.DayQueryType/1802942352|Z|<nonce>|1|2|3|4|7|5|6|7|7|8|9|9|10|123456|7|28|8|2030|7|28|8|2030|8|0|1|0|"
	if !strings.HasSuffix(body, want) {
		t.Fatalf("body\n%s\nwant suffix\n%s", body, want)
	}
	if !cronometer.IsReadMethod("getTotalNutrients") {
		t.Fatal("getTotalNutrients must count as a read (allowed in --read-only)")
	}
}
