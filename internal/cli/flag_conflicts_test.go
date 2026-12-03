package cli

import (
	"strings"
	"testing"
)

// Output-format flags are not mutually exclusive on the main read commands:
// when several are given one wins, silently and without an error. The order
// is --csv, then --plain, then JSON. These tests pin that behavior so a
// change to it is deliberate. (nutrition daily --format cronometer-csv is
// the one place the combination is a usage error; see nutrition_csv_test.go.)

type outputCase struct {
	name string
	args []string
}

func outputCommands(t *testing.T) []outputCase {
	t.Helper()
	seedTotalsFake(t)
	return []outputCase{
		{"nutrition daily", []string{"nutrition", "daily", "--start", "2030-08-19", "--end", "2030-08-23"}},
		{"diary-groups", []string{"diary-groups"}},
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func TestCSVAndPlainTogetherCSVWins(t *testing.T) {
	for _, c := range outputCommands(t) {
		out, errOut, code := runCLIStreams(t, append(append([]string{}, c.args...), "--csv", "--plain")...)
		if code != 0 {
			t.Fatalf("%s: exit %d: %s", c.name, code, errOut)
		}
		h := firstLine(out)
		if !strings.Contains(h, ",") || strings.Contains(h, "\t") || strings.HasPrefix(out, "[") || strings.HasPrefix(out, "{") {
			t.Errorf("%s: --csv --plain should print CSV, got %.80q", c.name, out)
		}
		// flag order does not matter
		out2, _, code2 := runCLIStreams(t, append(append([]string{}, c.args...), "--plain", "--csv")...)
		if code2 != 0 || out2 != out {
			t.Errorf("%s: --plain --csv differs from --csv --plain", c.name)
		}
	}
}

func TestPlainBeatsJSONAndCSVBeatsJSON(t *testing.T) {
	for _, c := range outputCommands(t) {
		plain, _, code := runCLIStreams(t, append(append([]string{}, c.args...), "--plain", "--json")...)
		if code != 0 || !strings.Contains(firstLine(plain), "\t") || strings.HasPrefix(plain, "[") || strings.HasPrefix(plain, "{") {
			t.Errorf("%s: --plain --json: exit %d out %.80q", c.name, code, plain)
		}
		csv, _, code := runCLIStreams(t, append(append([]string{}, c.args...), "--csv", "--json")...)
		if code != 0 || !strings.Contains(firstLine(csv), ",") || strings.HasPrefix(csv, "[") || strings.HasPrefix(csv, "{") {
			t.Errorf("%s: --csv --json: exit %d out %.80q", c.name, code, csv)
		}
		js, _, code := runCLIStreams(t, append(append([]string{}, c.args...), "--json")...)
		if code != 0 || !(strings.HasPrefix(js, "[") || strings.HasPrefix(js, "{")) {
			t.Errorf("%s: --json: exit %d out %.80q", c.name, code, js)
		}
	}
}

func TestSelectWorksWithCSVAndPlain(t *testing.T) {
	seedTotalsFake(t)
	base := []string{"nutrition", "daily", "--start", "2030-08-19", "--end", "2030-08-23", "--select", "date,energy_kcal"}
	csvOut, _, code := runCLIStreams(t, append(append([]string{}, base...), "--csv")...)
	if code != 0 || csvOut != "date,energy_kcal\n2030-08-20,1234.57\n2030-08-21,\n" {
		t.Fatalf("--csv --select: exit %d %q", code, csvOut)
	}
	plainOut, _, code := runCLIStreams(t, append(append([]string{}, base...), "--plain")...)
	if code != 0 || !strings.HasPrefix(plainOut, "date\tenergy_kcal\n2030-08-20\t1234.57\n") {
		t.Fatalf("--plain --select: exit %d %q", code, plainOut)
	}
	// --csv wins over --plain here too, and --select still applies
	both, _, code := runCLIStreams(t, append(append([]string{}, base...), "--csv", "--plain")...)
	if code != 0 || both != csvOut {
		t.Fatalf("--csv --plain --select: exit %d %q", code, both)
	}
	// and over --json
	j, _, code := runCLIStreams(t, append(append([]string{}, base...), "--csv", "--json")...)
	if code != 0 || j != csvOut {
		t.Fatalf("--csv --json --select: exit %d %q", code, j)
	}
}

func TestFormatCronometerCSVRejectsEveryOutputFlagCombination(t *testing.T) {
	f := seedTotalsFake(t)
	for _, combo := range [][]string{
		{"--csv", "--plain"}, {"--csv", "--json"}, {"--plain", "--json"}, {"--csv", "--select", "date"},
		{"--plain", "--select", "date"}, {"--json", "--select", "date"}, {"--csv", "--plain", "--json", "--select", "date"},
	} {
		args := append([]string{"nutrition", "daily", "--days", "3", "--format", "cronometer-csv"}, combo...)
		out, errOut, code := runCLIStreams(t, args...)
		if code != 2 || out != "" || !strings.Contains(errOut, "dailysummary.csv columns only") {
			t.Errorf("%v: exit %d stdout %q stderr %q", combo, code, out, errOut)
		}
	}
	if len(f.Calls) != 0 {
		t.Fatalf("usage errors must not call Cronometer: %v", f.Calls)
	}
}

func TestAgentFlagAloneIsJSONEnvelopeButYieldsToCSV(t *testing.T) {
	seedTotalsFake(t)
	args := []string{"nutrition", "daily", "--start", "2030-08-20", "--end", "2030-08-20"}
	js, _, code := runCLIStreams(t, append(append([]string{}, args...), "--agent")...)
	if code != 0 || !strings.HasPrefix(strings.TrimSpace(js), "{") {
		t.Fatalf("--agent: exit %d %.80q", code, js)
	}
	csv, _, code := runCLIStreams(t, append(append([]string{}, args...), "--agent", "--csv")...)
	if code != 0 || strings.HasPrefix(csv, "{") || !strings.Contains(firstLine(csv), ",") {
		t.Fatalf("--agent --csv: exit %d %.80q", code, csv)
	}
}
