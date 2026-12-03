package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// Smoke tests for the cronometer-pp-mcp entry point. --version runs main in-process;
// everything else re-executes the test binary as the real program, so exit
// codes are the real ones. No network, no real config (HOME is a temp dir).

const smokeEnv = "CRONOMETER_CMD_SMOKE_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(smokeEnv) == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runProgram(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	home := t.TempDir()
	cmd.Env = []string{smokeEnv + "=1", "HOME=" + home, "USERPROFILE=" + home, "PATH=" + os.Getenv("PATH"), "GOCOVERDIR=" + t.TempDir()}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errb.String(), code
}

func TestVersionInProcess(t *testing.T) {
	oldArgs, oldOut := os.Args, os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Args, os.Stdout = []string{"cronometer-pp-mcp", "--version"}, w
	t.Cleanup(func() { os.Args, os.Stdout = oldArgs, oldOut })
	main()
	w.Close()
	os.Args, os.Stdout = oldArgs, oldOut
	b, _ := io.ReadAll(r)
	if !regexp.MustCompile(`^cronometer-mcp \S+\n$`).Match(b) {
		t.Fatalf("--version output %q, want \"cronometer-mcp <version>\"", b)
	}
}

func TestVersionExitsZero(t *testing.T) {
	out, errOut, code := runProgram(t, "--version")
	if code != 0 || !strings.HasPrefix(out, "cronometer-mcp ") || errOut != "" {
		t.Fatalf("exit %d out %q err %q", code, out, errOut)
	}
}

func TestHelpExitsZero(t *testing.T) {
	out, errOut, code := runProgram(t, "--help")
	all := out + errOut
	if code != 0 {
		t.Fatalf("exit %d: %s", code, all)
	}
	for _, want := range []string{"Usage of", "-read-only", "-transport"} {
		if !strings.Contains(all, want) {
			t.Errorf("--help output lacks %q:\n%s", want, all)
		}
	}
}

func TestBadArgsFailWithExit2(t *testing.T) {
	out, errOut, code := runProgram(t, "-transport", "bogus")
	if code != 2 || !strings.Contains(out+errOut, "unknown --transport") {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
}
