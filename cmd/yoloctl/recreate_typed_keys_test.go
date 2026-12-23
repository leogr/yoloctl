package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"golang.org/x/sys/unix"
)

// The question of box recreate is answered on an ordinary terminal line. The
// keys typed after the answer, while the box is replaced, are for the session:
// it must get them as typed. Without an attach the terminal stays as it was.
func TestKeysTypedAfterTheRecreateQuestionReachTheSessionAsTyped(t *testing.T) {
	const typed = "a\x7fb\r!\n"
	for _, noAttach := range []bool{false, true} {
		name := "attach"
		if noAttach {
			name = "no attach"
		}
		t.Run(name, func(t *testing.T) {
			dir := setupAgentStartFixture(t)
			keyboard, terminal, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = keyboard.Close(); _ = terminal.Close() }()
			before, err := unix.IoctlGetTermios(int(terminal.Fd()), ioctlGetTermios)
			if err != nil {
				t.Fatal(err)
			}
			var during *unix.Termios
			oldApplier, oldStart := directRecreateApplier, startSessionWithoutAttachFn
			t.Cleanup(func() { directRecreateApplier, startSessionWithoutAttachFn = oldApplier, oldStart })
			directRecreateApplier = func(*container.Client, io.Writer) agentbox.Applier {
				return &chatMemberEventApplier{start: func(context.Context) error {
					if during, err = unix.IoctlGetTermios(int(terminal.Fd()), ioctlGetTermios); err != nil {
						return err
					}
					if _, err := keyboard.WriteString(typed); err != nil {
						return err
					}
					return os.WriteFile(filepath.Join(dir, "started"), nil, 0o600)
				}}
			}
			startSessionWithoutAttachFn = func(context.Context, *container.Client, string, string, io.Writer, bool, bool, sessionStartOptions) error {
				return nil
			}
			var got []byte
			swapAttachSeams(t, true, func(context.Context, *container.Client, string, string, io.Writer, bool, bool) error {
				for !bytes.HasSuffix(got, []byte("!\n")) {
					part := make([]byte, 64)
					n, err := terminal.Read(part)
					if err != nil {
						return err
					}
					got = append(got, part[:n]...)
				}
				return nil
			})
			if _, err := keyboard.WriteString("no\x7f\x7fy\r"); err != nil {
				t.Fatal(err)
			}
			args := []string{"coder", "--space", "default", "--no-autoupdate"}
			if noAttach {
				args = append(args, "--no-attach")
			}
			var output bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &output))
			cmd := newAgentboxRecreateCmd()
			cmd.SetContext(held(t.Context()))
			cmd.SetIn(terminal)
			cmd.SetOut(&output)
			cmd.SetErr(&output)
			cmd.SetArgs(args)
			if err := cmd.Execute(); err != nil || during == nil {
				t.Fatalf("recreate: %v\n%s", err, output.String())
			}
			if noAttach {
				if *during != *before {
					t.Fatalf("the terminal changed without an attach: %+v, before %+v", *during, *before)
				}
				return
			}
			if string(got) != typed {
				t.Errorf("typed %q while the box was replaced, the session received %q", typed, got)
			}
			if during.Lflag&unix.ISIG == 0 || during.Oflag&unix.OPOST == 0 {
				t.Error("Ctrl+C or the output's line ends were lost during the setup")
			}
		})
	}
}
