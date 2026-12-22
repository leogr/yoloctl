package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/spf13/cobra"
)

// runWithInput runs a routed command and reports whether it passes its input on.
func runWithInput(t *testing.T, in *os.File, args ...string) (passed bool, sent string) {
	t.Helper()
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_TUI", "1") // no second frontend on a terminal
	t.Setenv(termio.ViewFDEnv, "")
	previous := controllerTargetForCommand
	defer func() { controllerTargetForCommand = previous }()
	calls := 0
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
			if req.Method != "box."+args[1] {
				return nil
			}
			calls++
			if passed = streams.In != nil; passed && !stdinIsTerminal(in) {
				raw, err := io.ReadAll(streams.In)
				sent = string(raw)
				return err
			}
			return nil
		}}, nil
	}
	root := newClientRootCmd()
	root.SetArgs(args)
	root.SetIn(in)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	if err := root.ExecuteContext(t.Context()); err != nil || calls != 1 {
		t.Fatalf("setup: %v after %d calls", err, calls)
	}
	return passed, sent
}

// `while read box; do yoloctl box stop "$box"; done < boxes.txt` handles every
// box: a command that never reads its input leaves the list to the loop.
func TestCommandsLeavePipedInputToTheCaller(t *testing.T) {
	const list = "beta\ngamma\n"
	for _, tc := range []struct {
		args  []string
		reads bool
	}{
		{[]string{"box", "stop", "alpha"}, false},
		{[]string{"box", "start", "alpha"}, false},
		{[]string{"box", "restart", "alpha"}, false},
		{[]string{"box", "logs", "alpha"}, false},
		{[]string{"box", "exec", "alpha", "--", "cat"}, true},
		{[]string{"box", "attach", "alpha"}, true},
		{[]string{"box", "recreate", "alpha"}, true}, // the answer to its question
	} {
		t.Run(tc.args[1], func(t *testing.T) {
			in, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = in.Close() }()
			if _, err := io.WriteString(w, list); err != nil {
				t.Fatal(err)
			}
			_ = w.Close()
			passed, sent := runWithInput(t, in, tc.args...)
			if passed != tc.reads || tc.reads && sent != list {
				t.Fatalf("%s: input passed on %v, want %v: %q", strings.Join(tc.args, " "), passed, tc.reads, sent)
			}
			if rest, err := io.ReadAll(in); err != nil || !tc.reads && string(rest) != list {
				t.Fatalf("left for the caller: %q %v", rest, err)
			}
		})
	}
}

// With `box logs coder | less` the keyboard belongs to less. A command whose
// output is the terminal too keeps its input, for an attach and for Ctrl+C.
func TestTerminalInputFollowsTheOutput(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Skipf("PTY unavailable: %v", err)
	}
	defer func() { _ = master.Close(); _ = slave.Close() }()
	output, err := os.Create(t.TempDir() + "/pager")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = output.Close() }()
	previous := os.Stdout
	defer func() { os.Stdout = previous }()
	for _, name := range []string{"stop", "start", "restart", "logs"} {
		os.Stdout = output
		if passed, _ := runWithInput(t, slave, "box", name, "alpha"); passed {
			t.Errorf("box %s | less takes the keys", name)
		}
		os.Stdout = slave
		if passed, _ := runWithInput(t, slave, "box", name, "alpha"); !passed {
			t.Errorf("box %s on a terminal lost its input", name)
		}
	}
}
