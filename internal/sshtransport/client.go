// Package sshtransport runs bounded SSH transports without a host SSH program.
package sshtransport

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/term"
)

// Run owns conn. The caller supplies the endpoint identity and authentication;
// this layer never looks at host SSH configuration, agents, or user identities.
func Run(ctx context.Context, conn net.Conn, config *ssh.ClientConfig, command string, pty bool, stdin *os.File, stdout, stderr io.Writer) error {
	return run(ctx, conn, config, command, pty, stdin, stdout, stderr, handshakeDeadline(ctx))
}

// RunWithContextDeadline uses the caller's deadline for the SSH handshake.
// A context without a deadline can still cancel a blocked handshake.
func RunWithContextDeadline(ctx context.Context, conn net.Conn, config *ssh.ClientConfig, command string, pty bool, stdin *os.File, stdout, stderr io.Writer) error {
	deadline, _ := ctx.Deadline()
	return run(ctx, conn, config, command, pty, stdin, stdout, stderr, deadline)
}

func run(ctx context.Context, conn net.Conn, config *ssh.ClientConfig, command string, pty bool, stdin *os.File, stdout, stderr io.Writer, deadline time.Time) error {
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	client, err := handshake(conn, config, deadline)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()
	return RunClient(ctx, client, command, pty, stdin, stdout, stderr)
}

// RunClient runs one session on an already authenticated, caller-owned
// connection. Cancellation closes that connection, including a blocked channel
// open or exec request; the caller may reuse it only after a successful run.
func RunClient(ctx context.Context, client *ssh.Client, command string, pty bool, stdin *os.File, stdout, stderr io.Writer) error {
	return RunClientWithStartGate(ctx, client, command, pty, stdin, stdout, stderr, nil)
}

// RunClientWithStartGate prepares the SSH channel and terminal before calling
// beforeStart exactly once, immediately before attempting the command request.
// A failed gate sends no exec/shell request; an error after it succeeds can
// include a lost request reply and does not prove the command never ran.
func RunClientWithStartGate(ctx context.Context, client *ssh.Client, command string, pty bool, stdin *os.File, stdout, stderr io.Writer, beforeStart func() error) error {
	return RunClientObserved(ctx, client, command, pty, stdin, stdout, stderr, beforeStart, ExecObservation{})
}

// ExecObservation reports only geometry sent to SSH and an acknowledged start.
type ExecObservation struct {
	Started func(pty bool, cols, rows uint32)
	Resized func(cols, rows uint32)
}

type afterExecStart struct {
	io.Writer
	ready <-chan struct{}
}

func (w afterExecStart) Write(p []byte) (int, error) {
	<-w.ready
	return w.Writer.Write(p)
}

func RunClientObserved(ctx context.Context, client *ssh.Client, command string, pty bool, stdin *os.File, stdout, stderr io.Writer, beforeStart func() error, observation ExecObservation) error {
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stop()
	s, err := client.NewSession()
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	s.Stdout, s.Stderr = stdout, stderr
	ready := make(chan struct{})
	if observation.Started != nil {
		s.Stdout, s.Stderr = afterExecStart{stdout, ready}, afterExecStart{stderr, ready}
	}
	input, err := s.StdinPipe()
	if err != nil {
		return err
	}
	pty = pty && term.IsTerminal(int(stdin.Fd()))
	var window terminalWindow
	var geometryMu sync.Mutex
	var pending *terminalWindow
	var started bool
	if pty {
		name := os.Getenv("TERM")
		if name == "" {
			name = "xterm-256color"
		}
		if window, err = requestPTY(s, stdin, name); err != nil {
			return err
		}
		state, err := term.MakeRaw(int(stdin.Fd()))
		if err != nil {
			return err
		}
		defer func() { _ = term.Restore(int(stdin.Fd()), state) }()
		stopResize := resizeSession(s, stdin, func(cols, rows uint32) {
			if observation.Resized == nil {
				return
			}
			geometryMu.Lock()
			defer geometryMu.Unlock()
			if !started {
				pending = &terminalWindow{Cols: cols, Rows: rows}
				return
			}
			observation.Resized(cols, rows)
		})
		defer stopResize()
	}
	if beforeStart != nil {
		if err := beforeStart(); err != nil {
			return err
		}
	}
	if command == "" {
		err = s.Shell()
	} else {
		err = s.Start(command)
	}
	if err != nil {
		return err
	}
	geometryMu.Lock()
	if observation.Started != nil {
		observation.Started(pty, window.Cols, window.Rows)
	}
	if pending != nil {
		observation.Resized(pending.Cols, pending.Rows)
	}
	started = true
	close(ready)
	geometryMu.Unlock()
	// A session can finish before stdin (an interactive terminal) reaches EOF.
	// Polling a duplicated descriptor gives that copier its own cancellation.
	copyCtx, cancelInput := context.WithCancel(ctx)
	defer cancelInput()
	inputDone := make(chan struct{})
	go func() { defer close(inputDone); _ = copyInput(copyCtx, input, stdin); _ = input.Close() }()
	err = s.Wait()
	cancelInput()
	_ = s.Close()
	<-inputDone
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// Connect owns conn and returns a client for a caller that runs several
// sessions over one authenticated connection. ctx and the same ten-second
// limit as Run bound only the handshake; closing the client closes conn.
func Connect(ctx context.Context, conn net.Conn, config *ssh.ClientConfig) (*ssh.Client, error) {
	return connect(ctx, conn, config, handshakeDeadline(ctx))
}

// ConnectWithContextDeadline bounds the SSH handshake by the caller's
// context and leaves the returned connection available for later sessions.
func ConnectWithContextDeadline(ctx context.Context, conn net.Conn, config *ssh.ClientConfig) (*ssh.Client, error) {
	deadline, _ := ctx.Deadline()
	return connect(ctx, conn, config, deadline)
}

func connect(ctx context.Context, conn net.Conn, config *ssh.ClientConfig, deadline time.Time) (*ssh.Client, error) {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	client, err := handshake(conn, config, deadline)
	if !stop() && err == nil {
		_ = client.Close()
		err = ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return client, nil
}

func handshakeDeadline(ctx context.Context) time.Time {
	deadline := time.Now().Add(10 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		return d
	}
	return deadline
}

func handshake(conn net.Conn, config *ssh.ClientConfig, deadline time.Time) (*ssh.Client, error) {
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	cc, chans, reqs, err := ssh.NewClientConn(conn, "yoloctl", config)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = cc.Close()
		return nil, err
	}
	return ssh.NewClient(cc, chans, reqs), nil
}

// ExitStatus distinguishes a remote command failure from a transport failure.
func ExitStatus(err error) (int, bool) {
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		return exit.ExitStatus(), true
	}
	return 0, false
}
