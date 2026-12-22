package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
)

const questionEnv = "YOLOCTL_TEST_QUESTION"

// askedCommand is a command that asks, on the terminal of this process.
func askedCommand(t *testing.T, scenario string) error {
	ctx, stop := commandSignalContext()
	defer stop()
	switch scenario {
	case "destroy": // asks on the host
		saveSpaceLookupFixture(t, "work")
		root := newClientRootCmd()
		root.SetArgs([]string{"space", "destroy", "work"})
		return root.ExecuteContext(ctx)
	case "recreate": // asks in the controller's worker, which gets the signal
		setupAgentStartFixture(t)
		cmd := newAgentboxRecreateCmd()
		cmd.SetArgs([]string{"coder", "--space", "default", "--no-attach"})
		return cmd.ExecuteContext(ctx)
	}
	calls, first := 0, ""
	target := controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, s controller.ClientIO) error {
		if s.In != nil { // like the real client, which still reads when its request has ended
			go func() { _, _ = io.Copy(io.Discard, s.In) }()
		}
		if calls++; calls == 1 {
			first = req.ID
			return &controller.ImageInterrupted{JobID: "job-1", Retryable: true}
		}
		return fmt.Errorf("call %d, new ID %v", calls, req.ID != first)
	}}
	cmd := newAgentboxStartCmd()
	cmd.SetContext(ctx)
	if scenario == "offered retry" { // the recreation that a start may offer first
		return sendRecreate(cmd, target, "coder", false, false, false)
	}
	if err := cmd.Flags().Set("no-attach", "true"); err != nil {
		return err
	}
	return callControllerTerminal(cmd, target, controller.Request{ID: rand.Text(), Method: "box.start", Space: "work", Args: []string{"coder"}, Flags: map[string][]string{"no-attach": {"true"}}, Dash: -1})
}

// Ctrl+C or a signal at a yes/no question ends the command there. The
// answers keep their meaning.
func TestQuestionEndsWithItsCommand(t *testing.T) {
	if scenario := os.Getenv(questionEnv); scenario != "" {
		err := askedCommand(t, scenario)
		fmt.Printf("COMMAND-ENDED: status %d: %v\n", classifyError(err), err)
		return
	}
	const interrupted = "status 2: the shared image build was interrupted (job job-1)"
	for _, tc := range []struct {
		name, scenario, keys, want string
	}{
		{"destroy, Ctrl+C", "destroy", "\x03", "status 2: context canceled"},
		{"destroy, signal", "destroy", "", "status 2: context canceled"},
		{"destroy, Enter", "destroy", "\r", "status 1: destroy declined"},
		{"box recreate, signal", "recreate", "", "status 2: context canceled"},
		{"box recreate, Enter", "recreate", "\r", "status 1: "},
		{"retry, Ctrl+C", "retry", "\x03", interrupted + "\r\ncontext canceled"},
		{"retry, signal", "retry", "", interrupted + "\r\ncontext canceled"},
		{"retry, Enter", "retry", "\r", interrupted + "\r\n"},
		{"retry, y", "retry", "y\r", "status 2: call 2, new ID true"},
		{"offered retry, Ctrl+C", "offered retry", "\x03", interrupted + "\r\ncontext canceled"},
		{"offered retry, signal", "offered retry", "", interrupted + "\r\ncontext canceled"},
		{"offered retry, y", "offered retry", "y\r", "status 2: call 2, new ID true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := startOnTerminal(t, "-test.run=^TestQuestionEndsWithItsCommand$", questionEnv+"="+tc.scenario)
			command.await("[y/N]: ")
			if tc.keys == "" {
				command.signal(syscall.SIGTERM)
			} else {
				command.press(tc.keys)
			}
			command.await("COMMAND-ENDED: ")
			command.await(tc.want)
			if strings.Count(command.shown(), "[y/N]") != 1 {
				t.Fatalf("asked again: %q", command.shown())
			}
		})
	}
}

// A question may be answered from a file, and by a pipe that stays open.
func TestQuestionReadsAnyInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "answer")
	if err := os.WriteFile(path, []byte("yes"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{path: true, os.DevNull: false} {
		in, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		if yes, err := promptYesNo(t.Context(), "", in, io.Discard); err != nil || yes != want {
			t.Errorf("%s: %v, %v", name, yes, err)
		}
		_ = in.Close()
	}
	// An answer beyond the scanner's line limit never confirms anything.
	if yes, err := promptYesNo(t.Context(), "", strings.NewReader(strings.Repeat(" ", bufio.MaxScanTokenSize)+"yes\n"), io.Discard); yes || !errors.Is(err, bufio.ErrTooLong) {
		t.Errorf("a long line: %v, %v", yes, err)
	}
	in, answer := io.Pipe()
	defer func() { _ = answer.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if yes, err := promptYesNo(ctx, "", in, io.Discard); yes || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v, %v", yes, err)
	}
	if yes, err := promptYesNo(ctx, "", strings.NewReader("y\n"), io.Discard); yes || !errors.Is(err, context.Canceled) {
		t.Errorf("a late yes: %v, %v", yes, err)
	}
}
