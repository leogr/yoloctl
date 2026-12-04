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
					if err := streams.ExecView(controller.Frame{Type: "exec-out", Data: []byte{0, 255}}); err != nil {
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
				strings.Join(handled.Args, " ") != "worker execution" || !bytes.Equal(out.Bytes(), []byte{0, 255}) || !bytes.Equal(diagnostic.Bytes(), []byte{0, 254, '\n'}) {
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
		{[]string{"attach", "worker", "--exec", "now", "--new-session"}, "--exec cannot be combined with --new-session"},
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
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(slave)
	cmd.SetErr(io.Discard)
	target := controllerTarget{Call: func(_ context.Context, _ controller.Request, streams controller.ClientIO) error {
		if err := streams.ExecView(controller.Frame{Type: "exec-ready", Error: "live from attachment", PTY: true, Cols: 80, Rows: 24}); err != nil {
			return err
		}
		return streams.ExecView(controller.Frame{Type: "exec-out", Data: []byte("first live line")})
	}}
	if err := callExecAttachment(cmd, target, "worker", "execution", false); err != nil {
		t.Fatal(err)
	}
	if err := master.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	buf := make([]byte, 4096)
	for !bytes.Contains(output.Bytes(), []byte("first live line")) {
		n, err := master.Read(buf)
		output.Write(buf[:n])
		if err != nil {
			t.Fatalf("reading first exec line: %v (output %q)", err, output.Bytes())
		}
	}
	if !bytes.Contains(output.Bytes(), []byte("live from attachment")) {
		t.Fatalf("missing live indication in %q", output.Bytes())
	}
}
