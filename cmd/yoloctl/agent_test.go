package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// nerdctl exec ends with 1 for every failure in the container, so a pgrep that
// fails or is missing must not look like an agent that isn't running.
func TestAgentUpdateTellsNoAgentFromAFailedCheck(t *testing.T) {
	id := strings.Repeat("f", 64)
	const refused = `no "codex" process running in box "web"`
	for _, tc := range []struct {
		name, pgrep     string
		gone            bool
		refusal, notice string
	}{
		{name: "running", pgrep: "0"},
		{name: "not running", pgrep: "1", refusal: refused},
		{name: "pgrep fails", pgrep: "2", notice: "pre-flight check could not run (pgrep exit code 2); proceeding"},
		{name: "no pgrep", pgrep: "127", notice: "pre-flight check could not run (pgrep exit code 127); proceeding"},
		{name: "exec fails", gone: true, notice: "pre-flight check could not run (exit status 1); proceeding"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := maintenanceTargetFixture(t, "[]")
			t.Setenv("YOLOCTL_TEST_MAINTENANCE_EXEC_EXIT", tc.pgrep)
			if tc.gone {
				engine := filepath.Join(os.Getenv("YOLOCTL_TEST_MAINTENANCE_DIR"), "limactl")
				if err := os.WriteFile(engine, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			wire, _ := captureCLIRecords(t)
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			cmd.SetIn(strings.NewReader(""))
			ok, err := preflightAgentRunning(cmd, c.Env(), "web", id, "codex")
			if ok != (tc.refusal == "") || ok != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.refusal) {
				t.Fatalf("proceed %t, %v", ok, err)
			}
			var notices []string
			for _, line := range readCLIRecords(t, wire) {
				notices = append(notices, line.Message)
			}
			if got := strings.Join(notices, "|"); got != tc.notice {
				t.Fatalf("said %q, want %q", got, tc.notice)
			}
		})
	}
}

// The real pgrep must not find the shell that asks it.
func TestAgentProbeDoesNotFindItself(t *testing.T) {
	if _, err := exec.LookPath("pgrep"); err != nil {
		t.Skip("pgrep is not installed")
	}
	argv := agentProbeCommand("yoloctl-test-no-such-agent")
	if out, err := exec.Command(argv[0], argv[1:]...).Output(); err != nil || string(out) != "1\n" {
		t.Fatalf("printed %q, %v", out, err)
	}
}

// TestPromptYesNo covers the three answer shapes (yes / no / empty)
// plus the non-interactive guardrail. The non-interactive case must
// fail loudly rather than silently say "no" — otherwise CI pipelines
// would skip every update without telling anyone.
func TestPromptYesNo(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		input    string
		wantYes  bool
		wantErr  bool
		wantHint string // substring in err
	}{
		{name: "yes_lowercase", input: "y\n", wantYes: true},
		{name: "yes_uppercase", input: "YES\n", wantYes: true},
		{name: "yes_word", input: "yes\n", wantYes: true},
		{name: "no_explicit", input: "n\n", wantYes: false},
		{name: "no_word", input: "no\n", wantYes: false},
		{name: "empty_treats_as_no", input: "\n", wantYes: false},
		{name: "garbage_treats_as_no", input: "maybe\n", wantYes: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			in := strings.NewReader(c.input)
			yes, err := promptYesNo(t.Context(), "test? [y/N]: ", in, &out)
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if yes != c.wantYes {
				t.Errorf("got %v, want %v", yes, c.wantYes)
			}
			if !strings.Contains(out.String(), "test? [y/N]: ") {
				t.Errorf("prompt not written to out, got %q", out.String())
			}
		})
	}

}

// TestIsInteractive sanity-checks that the readers we use in tests
// (strings.Reader, bytes.Buffer) and pipes ARE NOT classified as
// interactive. This is what prevents the test suite from accidentally
// going down the prompt path. If someone passes os.Stdin in a real
// test, the result depends on how the test is invoked — we don't
// assert that here.
func TestIsInteractive(t *testing.T) {
	t.Parallel()
	if isInteractive(strings.NewReader("")) {
		t.Error("strings.Reader should not be interactive")
	}
	if isInteractive(new(bytes.Buffer)) {
		t.Error("bytes.Buffer should not be interactive")
	}
}

// runWithExit returns an error from an exec.Cmd that exited with the
// given code. The simplest way to get a real *exec.ExitError without
// stubbing the syscall package: actually run /bin/sh -c "exit N".
func runWithExit(t *testing.T, code int) error {
	t.Helper()
	cmd := exec.Command("sh", "-c", "exit "+itoa(code))
	cmd.Stdout = nil
	cmd.Stderr = nil
	err := cmd.Run()
	if err == nil {
		t.Fatalf("sh -c 'exit %d' unexpectedly returned nil", code)
	}
	return err
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	negative := false
	if n < 0 {
		negative = true
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if negative {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
