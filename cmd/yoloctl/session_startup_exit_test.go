package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/session"
)

const startupToken = "0123456789abcdef0123456789abcdef"

// startupExitEngine: the attach socket never appears and the unit is not
// active (as refusalEngine), with an optional refusal record and an
// optional tombstone (last-exit) record.
func startupExitEngine(t *testing.T, refusal, tombstone string) *container.Client {
	t.Helper()
	c, log := refusalEngine(t, refusal)
	dir := filepath.Dir(log)
	t.Setenv("TOMBSTONE_FIXTURE", filepath.Join(dir, "last-exit"))
	if tombstone != "" {
		if err := os.WriteFile(filepath.Join(dir, "last-exit"), []byte(tombstone), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$REFUSAL_LOG\"\ncase \"$*\" in\n *'sudo cat '*/refused) cat \"$REFUSAL_FIXTURE\" ;;\n *'sudo cat '*/last-exit) cat \"$TOMBSTONE_FIXTURE\" ;;\n *'sudo rm -f '*/refused) exit 0 ;;\n *) exit 97 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return c
}

func tombstoneRecord(code, token string) string {
	record := "exit_code: " + code + "\nexited_at: 2026-12-01T12:04:31Z\n"
	if token != "" {
		record += "launch_token: " + token + "\n"
	}
	return record
}

// A holder that exits 23 at startup with this launch's tombstone: the
// attach result is the session's own status 23, with one sentence, and no
// attach or second holder follows (the result is final).
func TestStartupExitReturnsTheSessionStatus(t *testing.T) {
	c := startupExitEngine(t, "", tombstoneRecord("23", startupToken))
	err := waitForAttachSocket(t.Context(), c, "coder", startupToken)
	var early *startupExitError
	if !errors.As(err, &early) || early.Status != 23 || early.Box != "coder" {
		t.Fatalf("startup exit not recognised: %v", err)
	}
	var out strings.Builder
	t.Cleanup(bindCLITestLogger(t, &out))
	result, handled := startupExitResult(err)
	var exit *session.ExitError
	if !handled || !errors.As(result, &exit) || exit.Status != 23 || classifyError(result) != 23 {
		t.Fatalf("result %v (handled %v)", result, handled)
	}
	want := "The session of coder exited with status 23 at 2026-12-01T12:04:31Z before the attach connected."
	if !strings.Contains(out.String(), want) {
		t.Fatalf("sentence missing:\n%s", out.String())
	}
}

// A proven exit 0 is success, and says so.
func TestStartupExitZeroIsSuccess(t *testing.T) {
	c := startupExitEngine(t, "", tombstoneRecord("0", startupToken))
	err := waitForAttachSocket(t.Context(), c, "coder", startupToken)
	var out strings.Builder
	t.Cleanup(bindCLITestLogger(t, &out))
	result, handled := startupExitResult(err)
	if !handled || result != nil || classifyError(result) != exitOK {
		t.Fatalf("exit 0: %v (handled %v, from %v)", result, handled, err)
	}
	if !strings.Contains(out.String(), "exited with status 0 at") {
		t.Fatalf("sentence missing:\n%s", out.String())
	}
}

// Without proof that the record is this launch's (another token, no
// record, an unreadable record, no token passed), the start fails as
// before.
func TestStartupExitNeedsThisLaunchToken(t *testing.T) {
	for label, tc := range map[string]struct{ record, token string }{
		"another token":    {tombstoneRecord("23", "ffffffffffffffffffffffffffffffff"), startupToken},
		"no token in it":   {tombstoneRecord("23", ""), startupToken},
		"no record":        {"", startupToken},
		"unreadable":       {"exit_code: [\n", startupToken},
		"no token passed":  {tombstoneRecord("23", startupToken), ""},
		"empty both sides": {tombstoneRecord("23", ""), ""},
	} {
		c := startupExitEngine(t, "", tc.record)
		err := waitForAttachSocket(t.Context(), c, "coder", tc.token)
		if err == nil || !strings.Contains(err.Error(), "session holder for coder exited during startup") {
			t.Fatalf("%s: %v", label, err)
		}
		if _, handled := startupExitResult(err); handled || classifyError(err) != exitRuntime {
			t.Fatalf("%s: treated as a session exit: %v", label, err)
		}
	}
}

// The missing-mkfifo refusal keeps its own remedy over a tombstone.
func TestStartupExitAfterTheMkfifoRefusal(t *testing.T) {
	c := startupExitEngine(t, "reason: no-mkfifo\n", tombstoneRecord("23", startupToken))
	err := waitForAttachSocket(t.Context(), c, "coder", startupToken)
	if err == nil || !strings.Contains(err.Error(), "has no mkfifo") {
		t.Fatalf("refusal lost: %v", err)
	}
	if _, handled := startupExitResult(err); handled {
		t.Fatalf("refusal treated as a session exit: %v", err)
	}
}

// The untracked start passes the holder a valid token of its own, a
// different one on each start.
func TestUntrackedStartHasItsOwnToken(t *testing.T) {
	var tokens []string
	start := func(argv []string, token string) error {
		if len(argv) != 1 || argv[0] != "bash" {
			t.Fatalf("argv %q", argv)
		}
		tokens = append(tokens, token)
		return nil
	}
	for range 2 {
		if err := startUntracked([]string{"bash"}, start); err != nil {
			t.Fatal(err)
		}
	}
	if len(tokens) != 2 || !session.ValidLaunchToken(tokens[0]) || !session.ValidLaunchToken(tokens[1]) || tokens[0] == tokens[1] {
		t.Fatalf("tokens %q", tokens)
	}
}

// Through tracked settlement (trackedLaunch.launch joins the start error
// with settle's): a successful settlement still gives the status as the
// result; a failed one stays reported and the exit still classifies as 23.
func TestStartupExitThroughTrackedSettlement(t *testing.T) {
	t.Cleanup(bindCLITestLogger(t, &strings.Builder{}))
	early := &startupExitError{Box: "coder", Status: 23}
	result, handled := startupExitResult(errors.Join(early, nil))
	if !handled || classifyError(result) != 23 || result.Error() != "session exited with status 23" {
		t.Fatalf("settled: %v (handled %v)", result, handled)
	}
	settle := errors.New("save the conversation record: disk full")
	joined := errors.Join(early, settle)
	result, handled = startupExitResult(joined)
	if !handled || classifyError(result) != 23 || !errors.Is(result, settle) {
		t.Fatalf("failed settlement: %v (handled %v)", result, handled)
	}
	zero := errors.Join(&startupExitError{Box: "coder"}, settle)
	if result, _ := startupExitResult(zero); !errors.Is(result, settle) || classifyError(result) == exitOK {
		t.Fatalf("exit 0 with a failed settlement: %v", result)
	}
}
