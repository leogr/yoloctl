package main

import (
	"context"
	"errors"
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
func runWithInput(t *testing.T, in *os.File, method string, args ...string) (passed bool, sent string) {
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
			if req.Method != method {
				return nil
			}
			calls++
			if method == "account.secret.set" && len(req.Payload) == 0 {
				return errors.New("the value was not captured")
			}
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
	t.Setenv("PIPED_INPUT_TEST_VALUE", "value")
	for _, tc := range []struct {
		method, args string
		reads        bool
	}{
		{"box.stop", "box stop alpha", false},
		{"box.start", "box start alpha", false},
		{"box.restart", "box restart alpha", false},
		{"box.logs", "box logs alpha", false},
		{"box.set", "box set alpha --memory 2g", false},
		{"box.destroy", "box destroy alpha", false},
		{"box.exec", "box exec alpha -- cat", true},
		{"box.attach", "box attach alpha", true},
		// These two ask, unless told not to.
		{"box.recreate", "box recreate alpha", true},
		{"box.recreate", "box recreate alpha --force=false", true},
		{"box.recreate", "box recreate alpha --force", false},
		{"account.destroy", "account destroy personal", true},
		{"account.destroy", "account destroy personal --yes=false", true},
		{"account.destroy", "account destroy personal --yes", false},
		{"account.destroy", "account destroy personal --force", false},
		{"account.secret.set", "account secret set personal KEY --from-env=PIPED_INPUT_TEST_VALUE", false},
	} {
		t.Run(tc.args, func(t *testing.T) {
			in, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = in.Close() }()
			if _, err := io.WriteString(w, list); err != nil {
				t.Fatal(err)
			}
			_ = w.Close()
			passed, sent := runWithInput(t, in, tc.method, strings.Fields(tc.args)...)
			if passed != tc.reads || tc.reads && sent != list {
				t.Fatalf("%s: input passed on %v, want %v: %q", tc.args, passed, tc.reads, sent)
			}
			if rest, err := io.ReadAll(in); err != nil || !tc.reads && string(rest) != list {
				t.Fatalf("left for the caller: %q %v", rest, err)
			}
		})
	}
}

// The host reads a secret's value; the space gets it with the request only.
func TestSecretFromAPipeIsNotSentAsInput(t *testing.T) {
	in, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	if _, err := io.WriteString(w, "value\n"); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if passed, _ := runWithInput(t, in, "account.secret.set", "account", "secret", "set", "personal", "KEY"); passed {
		t.Fatal("the input was passed on too")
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
		if passed, _ := runWithInput(t, slave, "box."+name, "box", name, "alpha"); passed {
			t.Errorf("box %s | less takes the keys", name)
		}
		os.Stdout = slave
		if passed, _ := runWithInput(t, slave, "box."+name, "box", name, "alpha"); !passed {
			t.Errorf("box %s on a terminal lost its input", name)
		}
	}
}
