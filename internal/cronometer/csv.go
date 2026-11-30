package cronometer

import (
	"encoding/csv"
	"strconv"
	"strings"
	"unicode"
)

// NormalizeKey turns an export header such as "B12 (Cobalamin) (µg)" into
// "b12_cobalamin_ug" and "Energy (kcal)" into "energy_kcal".
func NormalizeKey(h string) string {
	h = strings.ReplaceAll(h, "µ", "u")
	h = strings.ReplaceAll(h, "μ", "u")
	var b strings.Builder
	lastUnderscore := true
	for _, r := range strings.ToLower(h) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if r < 128 {
				b.WriteRune(r)
				lastUnderscore = false
				continue
			}
		}
		if !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}

// textColumns are never coerced to numbers. "amount" is not listed: it is
// numeric in the biometrics export and "<qty> <unit>" text in servings, so
// it is coerced only when it parses as a number.
var textColumns = map[string]bool{
	"day": true, "date": true, "time": true, "group": true, "food_name": true,
	"category": true, "note": true, "exercise": true, "metric": true, "unit": true, "completed": true,
}

// ParseExportCSV parses a Cronometer CSV export into rows. Numeric columns
// become float64, blank cells become nil. With rawKeys the original header
// text is kept as the key.
func ParseExportCSV(text string, rawKeys bool) ([]map[string]any, []string, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	records, err := r.ReadAll()
	if err != nil {
		return nil, nil, err
	}
	if len(records) == 0 {
		return []map[string]any{}, nil, nil
	}
	header := records[0]
	keys := make([]string, len(header))
	for i, h := range header {
		if rawKeys {
			keys[i] = h
		} else {
			keys[i] = NormalizeKey(h)
		}
	}
	rows := make([]map[string]any, 0, len(records)-1)
	for _, rec := range records[1:] {
		if len(rec) == 1 && strings.TrimSpace(rec[0]) == "" {
			continue
		}
		row := make(map[string]any, len(keys))
		for i, k := range keys {
			if i >= len(rec) {
				row[k] = nil
				continue
			}
			v := strings.TrimSpace(rec[i])
			norm := NormalizeKey(header[i])
			switch {
			case v == "":
				row[k] = nil
			case norm == "completed" && (strings.EqualFold(v, "true") || strings.EqualFold(v, "false")):
				row[k] = strings.EqualFold(v, "true")
			case textColumns[norm]:
				row[k] = v
			default:
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					row[k] = f
				} else {
					row[k] = v
				}
			}
		}
		rows = append(rows, row)
	}
	return rows, keys, nil
}
