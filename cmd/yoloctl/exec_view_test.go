package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/spf13/cobra"
)

func TestExecViewRoutesBeforeManagedSetup(t *testing.T) {
	previous := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = previous })
	for _, mode := range []string{"live from attachment", "shared exec history"} {
		t.Run(mode, func(t *testing.T) {
			var handled controller.Request
			controllerTargetForCommand = func(ctx context.Context, _ *cobra.Command) (controllerTarget, error) {
				if ctx.Value(execViewTargetKey{}) == nil {
					t.Error("exec view can select a target through the managed VM compatibility offer")
				}
				return controllerTarget{Space: "selected", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
					handled = req
					if streams.In != nil {
						t.Error("read-only view exposed stdin")
					}
					if err := streams.ExecView(controller.Frame{Type: "exec-ready", Error: mode}); err != nil {
						return err
					}
					if err := streams.ExecView(controller.Frame{Type: "exec-out", Data: []byte{0, 255, '\n'}}); err != nil {
						return err
					}
					if err := streams.ExecView(controller.Frame{Type: "exec-err", Data: []byte{0, 254, '\n'}}); err != nil {
						return err
					}
					return &controller.ExitError{Status: 17}
				}}, nil
			}
			root := newClientRootCmd()
			root.SetArgs([]string{"box", "attach", "worker", "--exec", "execution"})
			root.SetIn(strings.NewReader("do not send"))
			var out, diagnostic bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&diagnostic)
			err := root.ExecuteContext(t.Context())
			var status *controller.ExitError
			if !errors.As(err, &status) || status.Status != 17 || handled.Method != controller.ExecAttachMethod || handled.Space != "selected" ||
				strings.Join(handled.Args, " ") != "worker execution" || !bytes.Equal(out.Bytes(), []byte{0, 255, '\n'}) || !bytes.Equal(diagnostic.Bytes(), []byte{0, 254, '\n'}) {
				t.Fatalf("unexpected exec view: err=%v request=%+v output=%q diagnostic=%q", err, handled, out.Bytes(), diagnostic.Bytes())
			}
		})
	}
}

func TestExecViewRefusesManagedFlagsBeforeConnecting(t *testing.T) {
	previous := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = previous })
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		t.Error("invalid attach consulted the target")
		return controllerTarget{}, errors.New("unexpected target selection")
	}
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"box", "attach", "worker", "--interactive"}, "--interactive requires --exec"},
		{[]string{"box", "attach", "worker", "--exec", "now", "--passthrough"}, "--exec cannot be combined with --passthrough"},
		{[]string{"attach", "worker", "--exec", "now", "--agent-session=new"}, "Remove --agent-session when attaching to an exec."},
		{[]string{"box", "attach", "worker", "--exec="}, "--exec requires an exec ID"},
	}
	for _, tc := range cases {
		root := newClientRootCmd()
		root.SetArgs(tc.args)
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: want %q, got %v", tc.args, tc.want, err)
		}
	}
}

// The view paints two frames into a real 24x80 PTY. A reader drains the
// master from before the first paint, because nothing else can consume an
// undrained PTY's output while the paint blocks (macOS's small PTY buffer).
// The test holds the five-second budget itself; it does not rely on read
// deadlines, which a blocking PTY descriptor may not support.
func TestExecViewPaintsFirstLiveLineOnPTY(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = slave.Close() }()
	if err := pty.Setsize(slave, &pty.Winsize{Rows: 24, Cols: 80}); err != nil {
		t.Fatal(err)
	}
	markers := []string{"live from attachment", "first live line"}
	seen := make([]chan struct{}, len(markers))
	for i := range seen {
		seen[i] = make(chan struct{})
	}
	// The reader owns output until it publishes it on exit: when the slave
	// closes, or the master on failure.
	captured := make(chan []byte, 1)
	go func() {
		var output bytes.Buffer
		buf := make([]byte, 4096)
		found := make([]bool, len(markers))
		for {
			n, err := master.Read(buf)
			output.Write(buf[:n])
			for i, m := range markers {
				if !found[i] && bytes.Contains(output.Bytes(), []byte(m)) {
					found[i] = true
					close(seen[i])
				}
			}
			if err != nil {
				captured <- output.Bytes()
				return
			}
		}
	}()
	budget := time.NewTimer(5 * time.Second)
	defer budget.Stop()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(slave)
	cmd.SetErr(io.Discard)
	target := controllerTarget{Call: func(_ context.Context, _ controller.Request, streams controller.ClientIO) error {
		if err := streams.ExecView(controller.Frame{Type: "exec-ready", Error: markers[0], PTY: true, Cols: 80, Rows: 24}); err != nil {
			return err
		}
		return streams.ExecView(controller.Frame{Type: "exec-out", Data: []byte(markers[1])})
	}}
	written := make(chan error, 1)
	go func() { written <- callExecAttachment(cmd, target, "worker", "execution", false) }()
	missing := func() []string {
		var out []string
		for i, m := range markers {
			select {
			case <-seen[i]:
			default:
				out = append(out, m)
			}
		}
		return out
	}
	// On failure, tear the PTY down so the reader and the writer return.
	fail := func(format string, args ...any) {
		t.Helper()
		cancel()
		_ = slave.Close()
		_ = master.Close()
		t.Fatalf(format, args...)
	}
	writing := true
	for i := 0; writing || i < len(seen); {
		var next <-chan struct{}
		if i < len(seen) {
			next = seen[i]
		}
		select {
		case err := <-written:
			if err != nil {
				fail("exec view: %v", err)
			}
			writing = false
		case <-next:
			i++
		case out := <-captured:
			fail("the PTY closed before the exec view finished; missing %q in %q", missing(), out)
		case <-budget.C:
			fail("after 5s: writer finished %v, missing %q", !writing, missing())
		}
	}
	// Both lines arrived and the writer finished: closing the slave ends
	// the reader, which has kept draining any teardown output.
	_ = slave.Close()
	select {
	case <-captured:
	case <-budget.C:
		fail("the PTY reader did not stop within 5s after the slave closed")
	}
}

func TestExecDisplayUsesProducerLineEndings(t *testing.T) {
	for _, tc := range []struct {
		name string
		pty  bool
		want string
	}{
		{"pipe", false, "one\ntwo\nthree"},
		{"pty", true, "one\n   two\nthree"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			master, slave, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = master.Close() }()
			defer func() { _ = slave.Close() }()
			if err := pty.Setsize(slave, &pty.Winsize{Rows: 5, Cols: 20}); err != nil {
				t.Fatal(err)
			}
			display := &execDisplay{out: slave}
			go func() { _, _ = io.Copy(io.Discard, master) }()
			defer display.close()
			if err := display.open(controller.Frame{Type: "exec-ready", PTY: tc.pty}); err != nil {
				t.Fatal(err)
			}
			// A bare LF, then CRLF split between frames.
			for _, data := range []string{"one\ntwo\r", "\nthree"} {
				if err := display.write([]byte(data)); err != nil {
					t.Fatal(err)
				}
			}
			lines, err := display.vt.Lines(false, true, 0, 3)
			if err != nil {
				t.Fatal(err)
			}
			for i := range lines {
				lines[i] = strings.TrimRight(lines[i], " ")
			}
			if got := strings.Join(lines, "\n"); got != tc.want {
				t.Fatalf("displayed %q, want %q", got, tc.want)
			}
		})
	}
}
