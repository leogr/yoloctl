package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/spf13/cobra"
)

// A yes to "retry?" after an interrupted image build sends a second request.
// The session it starts still reaches the window that asked for it.
func TestImageRetryKeepsTheSessionView(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close(); _ = slave.Close() }()
	if _, err := io.WriteString(master, "y\n"); err != nil {
		t.Fatal(err)
	}
	window, view, err := termio.ViewPair()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = window.Close(); _ = view.Close() }()

	deadline := time.Now().Add(15 * time.Second)
	calls, served := 0, make(chan error, 2)
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "bundle", Space: "work", Generation: "generation"}
	target := controllerTarget{Space: "work", Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
		calls++
		client, server := net.Pipe()
		_ = server.SetDeadline(deadline)
		go func(call int) { served <- answerViewRequest(server, hello, call) }(calls)
		return controller.Call(ctx, client, hello, req, streams)
	}}
	cmd := &cobra.Command{}
	cmd.SetIn(slave)
	cmd.SetOut(slave)
	cmd.SetErr(slave)
	ended := make(chan error, 1)
	go func() {
		req := controller.Request{ID: rand.Text(), Method: "box.start", Space: "work", Args: []string{"coder"}, Dash: -1, View: true}
		ended <- callWithImageRetry(t.Context(), cmd, req, controller.ClientIO{Out: io.Discard, Err: io.Discard, View: view}, func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
			return callOnTerminal(ctx, cmd, target, req, streams, false)
		})
	}()

	_ = window.SetDeadline(deadline)
	screen := make([]byte, len("screen"))
	if _, err := io.ReadFull(window, screen); err != nil || string(screen) != "screen" {
		t.Errorf("the window got %q, %v", screen, err)
	} else if _, err := io.WriteString(window, "keys"); err != nil {
		t.Error(err)
	}
	if err := <-ended; err != nil || calls != 2 {
		t.Fatalf("%d calls: %v", calls, err)
	}
	if err := errors.Join(<-served, <-served); err != nil {
		t.Fatal(err)
	}
}

// answerViewRequest is a controller whose first image build is interrupted.
// The second request starts a session that shows a screen and wants keys.
// It hangs up when it ends, so a failure here also ends the client.
func answerViewRequest(conn net.Conn, hello controller.Hello, call int) error {
	defer func() { _ = conn.Close() }()
	wire := controller.NewWire(conn, conn)
	for _, want := range []string{"hello", "request"} {
		if f, err := wire.Read(); err != nil || f.Type != want {
			return fmt.Errorf("call %d: %s frame: %q, %v", call, want, f.Type, err)
		}
		if want == "hello" {
			if err := wire.Write(controller.Frame{Type: "hello", Hello: &hello}); err != nil {
				return err
			}
		}
	}
	if call == 1 {
		return wire.Write(controller.Frame{Type: "exit", ImageRetryJob: "job-1", Error: "interrupted"})
	}
	if err := wire.Write(controller.Frame{Type: "view", Data: []byte("screen")}); err != nil {
		return err
	}
	keys := "" // one read may bring only a part
	for keys != "keys" {
		f, err := wire.Read()
		if err != nil {
			return fmt.Errorf("the keys never came, only %q: %w", keys, err)
		}
		if f.Type == "view-input" {
			keys += string(f.Data)
		}
	}
	return wire.Write(controller.Frame{Type: "exit"})
}
