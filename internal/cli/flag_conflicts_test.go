package cli

import (
	"strings"
	"testing"
)

// --json, --csv and --plain are mutually exclusive: giving two or more is a
// usage error (exit 2, one-line message naming the flags) before any network
// call. --select and --agent still combine with a single format.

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

func TestConflictingOutputFlagsExit2(t *testing.T) {
	f := seedTotalsFake(t)
	cases := []struct {
		flags []string
		msg   string
	}{
		{[]string{"--csv", "--plain"}, "--csv and --plain cannot be used together"},
		{[]string{"--plain", "--csv"}, "--csv and --plain cannot be used together"},
		{[]string{"--csv", "--json"}, "--json and --csv cannot be used together"},
		{[]string{"--plain", "--json"}, "--json and --plain cannot be used together"},
		{[]string{"--json", "--csv", "--plain"}, "--json and --csv and --plain cannot be used together"},
		{[]string{"--agent", "--json", "--csv"}, "--json and --csv cannot be used together"},
		{[]string{"--csv", "--plain", "--select", "date"}, "--csv and --plain cannot be used together"},
	}
	for _, c := range outputCommands(t) {
		for _, tc := range cases {
			out, errOut, code := runCLIStreams(t, append(append([]string{}, c.args...), tc.flags...)...)
			if code != 2 || out != "" || !strings.Contains(errOut, tc.msg) {
				t.Errorf("%s %v: exit %d stdout %q stderr %q", c.name, tc.flags, code, out, errOut)
			}
		}
	}
	if len(f.Calls) != 0 {
		t.Fatalf("usage errors must not call Cronometer: %v", f.Calls)
	}
}

func TestSingleOutputFlagStillWorks(t *testing.T) {
	for _, c := range outputCommands(t) {
		csv, _, code := runCLIStreams(t, append(append([]string{}, c.args...), "--csv")...)
		if code != 0 || !strings.Contains(firstLine(csv), ",") || strings.HasPrefix(csv, "{") {
			t.Errorf("%s: --csv: exit %d out %.80q", c.name, code, csv)
		}
		plain, _, code := runCLIStreams(t, append(append([]string{}, c.args...), "--plain")...)
		if code != 0 || !strings.Contains(firstLine(plain), "\t") {
			t.Errorf("%s: --plain: exit %d out %.80q", c.name, code, plain)
		}
		js, _, code := runCLIStreams(t, append(append([]string{}, c.args...), "--json")...)
		if code != 0 || !(strings.HasPrefix(js, "[") || strings.HasPrefix(js, "{")) {
			t.Errorf("%s: --json: exit %d out %.80q", c.name, code, js)
		}
	}
}

func TestSelectWorksWithEachFormat(t *testing.T) {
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
	js, _, code := runCLIStreams(t, append(append([]string{}, base...), "--json")...)
	if code != 0 || !strings.Contains(js, "energy_kcal") {
		t.Fatalf("--json --select: exit %d %q", code, js)
	}
}

func TestExportFormatConflicts(t *testing.T) {
	f := seedTotalsFake(t)
	for _, extra := range [][]string{{"--format", "json", "--csv"}, {"--format", "json", "--plain"}, {"--format", "csv", "--json"}} {
		out, errOut, code := runCLIStreams(t, append([]string{"export", "daily-summary", "--days", "3"}, extra...)...)
		if code != 2 || out != "" || !strings.Contains(errOut, "cannot be combined") {
			t.Errorf("%v: exit %d stdout %q stderr %q", extra, code, out, errOut)
		}
	}
	if len(f.Calls) != 0 {
		t.Fatalf("usage errors must not call Cronometer: %v", f.Calls)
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
		if code != 2 || out != "" || !strings.Contains(errOut, "cannot be used together") && !strings.Contains(errOut, "dailysummary.csv columns only") {
			t.Errorf("%v: exit %d stdout %q stderr %q", combo, code, out, errOut)
		}
	}
	if len(f.Calls) != 0 {
		t.Fatalf("usage errors must not call Cronometer: %v", f.Calls)
	}
}

func TestAgentFlagAloneIsJSONEnvelopeAndYieldsToCSV(t *testing.T) {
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
