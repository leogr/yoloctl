package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/leogr/yoloctl/internal/termio"
)

// dyingHolder is a session whose agent took over the screen and whose holder
// is gone a moment later, as after `box stop`.
func dyingHolder(t *testing.T) io.ReadWriteCloser {
	t.Helper()
	bundle, err := controller.ExecutableIdentity()
	if err != nil {
		t.Fatal(err)
	}
	state, err := json.Marshal(map[string]any{"Bundle": bundle, "Core": terminal.CoreIdentity(), "Session": "fixture", "Client": "client"})
	if err != nil {
		t.Fatal(err)
	}
	holder, client := net.Pipe()
	go func() {
		defer func() { _ = holder.Close() }()
		send := func(kind byte, p []byte) {
			_, _ = holder.Write(append(binary.BigEndian.AppendUint16([]byte{kind}, uint16(len(p))), p...))
		}
		send('h', []byte{6})
		var header [3]byte
		if _, err := io.ReadFull(holder, header[:]); err != nil { // the subscription
			return
		}
		_, _ = io.CopyN(io.Discard, holder, int64(binary.BigEndian.Uint16(header[1:])))
		go func() { _, _ = io.Copy(io.Discard, holder) }() // sizes
		send('b', state)
		send('d', []byte("\x1b[?1049h\x1b[?1004h\x1b[?1hAGENT"))
	}()
	return client
}

// `box attach --passthrough` runs in the person's own terminal, but its worker
// always counts as a TUI tab. A session that ends under it must still give the
// shell its screen back; a tab keeps the agent's last frame.
func TestPassthroughEndGivesTheShellItsScreenBack(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv(termio.ViewFDEnv, "")
	previous, previousNative, previousOut := dialSessionVMFn, nativeSessionTransportFn, os.Stdout
	nativeSessionTransportFn = func() bool { return true }
	dialSessionVMFn = func(context.Context, string, string) (io.ReadWriteCloser, error) { return dyingHolder(t), nil }
	t.Cleanup(func() {
		dialSessionVMFn, nativeSessionTransportFn, os.Stdout = previous, previousNative, previousOut
	})
	for name, tab := range map[string]string{"shell": "", "TUI tab": "1"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("YOLOCTL_TUI", tab)
			master, slave, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = master.Close(); _ = slave.Close() }()
			os.Stdout = slave
			target := controllerTarget{Space: "fixture", Call: func(ctx context.Context, req controller.Request, _ controller.ClientIO) error {
				if req.Method == "box.inspect" {
					return nil
				}
				t.Setenv("YOLOCTL_TUI", "1") // internal/controller/worker.go
				return runPreparedControllerWorker(ctx, controller.WorkerInput{Request: req}, &imageWarmState{}, func(ctx context.Context, _ controller.WorkerInput) error {
					return attachToSession(ctx, "fixture", "coder")
				})
			}}
			cmd := newAgentboxAttachCmd()
			cmd.SetIn(slave)
			cmd.SetErr(io.Discard)
			cmd.SetContext(t.Context())
			if err := cmd.Flags().Set("passthrough", "true"); err != nil {
				t.Fatal(err)
			}
			req := controller.Request{ID: "passthrough-end", Method: "box.attach", Space: "fixture", Args: []string{"coder"}, Flags: map[string][]string{}, Dash: -1}
			if err := callControllerTerminal(cmd, target, req); !errors.Is(err, session.ErrSessionClosed) {
				t.Fatal(err)
			}
			_, _ = slave.WriteString("SHELL")
			vt, err := terminal.New(24, 80, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = vt.Close() }()
			_ = master.SetReadDeadline(time.Now().Add(10 * time.Second))
			var seen bytes.Buffer
			for buf := make([]byte, 4096); !bytes.Contains(seen.Bytes(), []byte("SHELL")); {
				n, err := master.Read(buf)
				if err != nil {
					t.Fatalf("%v after %q", err, seen.String())
				}
				seen.Write(buf[:n])
			}
			_, _ = vt.Write(seen.Bytes())
			for mode, what := range map[uint16]string{1049: "alternate screen", 1004: "focus reports", 1: "application cursor keys"} {
				if left := vt.Mode(mode); left != (tab == "1") {
					t.Errorf("%s left on: %v, output %q", what, left, seen.String())
				}
			}
		})
	}
}
