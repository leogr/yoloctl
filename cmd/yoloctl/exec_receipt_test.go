package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
)

func TestBoxExecRegistrationGatesCommandEffects(t *testing.T) {
	// internal/controller's real-worker exec regressions use this exact policy.
	want := controller.Operation{BoxAllowed: true, Mutates: true, EffectGated: true, Footprint: controller.FootprintBox}
	if got := controllerOperations["box.exec"]; got != want {
		t.Fatalf("box.exec policy %+v, want %+v", got, want)
	}
}

// execEndpointFixture is a confined SSH endpoint that counts commands. It
// reports exit, sends no exit status when exit is negative, or holds the
// command until its transport closes.
type execEndpointFixture struct {
	config         *ssh.ServerConfig
	commands       atomic.Int32
	lastCommand    atomic.Pointer[string]
	dials          atomic.Int32
	exit           int
	hold           bool
	running        chan struct{}
	closed         chan struct{}
	rejectSession  bool
	loseStartReply bool
}

func (f *execEndpointFixture) dial() (net.Conn, error) {
	f.dials.Add(1)
	exit, hold := f.exit, f.hold
	// SOCK_CLOEXEC is Linux-only; mark each descriptor separately.
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, err
	}
	conns := make([]net.Conn, 2)
	for i, fd := range fds {
		unix.CloseOnExec(fd)
		file := os.NewFile(uintptr(fd), "exec-endpoint")
		conns[i], err = net.FileConn(file)
		_ = file.Close()
		if err != nil {
			return nil, err
		}
	}
	go func() {
		defer func() {
			_ = conns[1].Close()
			if f.closed != nil {
				close(f.closed)
			}
		}()
		server, channels, requests, err := ssh.NewServerConn(conns[1], f.config)
		if err != nil {
			return
		}
		defer func() { _ = server.Close() }()
		go ssh.DiscardRequests(requests)
		for channel := range channels {
			if f.rejectSession {
				_ = channel.Reject(ssh.Prohibited, "session refused")
				continue
			}
			ch, requests, err := channel.Accept()
			if err != nil {
				return
			}
			for req := range requests {
				if req.Type != "exec" {
					_ = req.Reply(false, nil)
					continue
				}
				f.commands.Add(1)
				var body struct{ Command string }
				if ssh.Unmarshal(req.Payload, &body) == nil {
					f.lastCommand.Store(&body.Command)
				}
				if f.loseStartReply {
					_ = server.Close()
					return
				}
				_ = req.Reply(true, nil)
				if hold {
					close(f.running)
					_ = server.Wait()
					return
				}
				if exit >= 0 {
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(exit)}))
				}
				_ = ch.Close()
				break
			}
		}
	}()
	return conns[0], nil
}

// stubExecEndpoint routes an operator exec to fixture with no terminal input.
func stubExecEndpoint(t *testing.T, fixture *execEndpointFixture) {
	t.Helper()
	stubRunningExecTarget(t)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	fixture.config = &ssh.ServerConfig{NoClientAuth: true}
	fixture.config.AddHostKey(signer)
	stubProtectedChatServer(t, false, nil)
	previous := dialOperatorSSH
	dialOperatorSSH = func(context.Context, string) (net.Conn, error) { return fixture.dial() }
	input, closed, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = closed.Close()
	stdin := os.Stdin
	os.Stdin = input
	t.Cleanup(func() { dialOperatorSSH, os.Stdin = previous, stdin; _ = input.Close() })
}

func TestBoxExecTerminalIdentityPreservesCommand(t *testing.T) {
	const program, version = "editor's terminal $HOME", "v1 $(printf expanded)"
	identity := []string{"sh", "-c", `printf '%s|%s|%s' "$TERM_PROGRAM" "$TERM_PROGRAM_VERSION" "$1"`, "sh", "a 'quoted' argument"}
	for _, tc := range []struct {
		name, program, version string
		args                   []string
		exit                   int
		output                 string
	}{
		{"builtin/plain", "", "", []string{"command", "-v", "sh"}, 0, ""},
		{"builtin/named", program, version, []string{"command", "-v", "sh"}, 0, ""},
		{"assignment/plain", "", "", []string{"GREETING=hi", "sh", "-c", "exit 0"}, 127, ""},
		{"assignment/named", program, version, []string{"GREETING=hi", "sh", "-c", "exit 0"}, 127, ""},
		{"literal", program, version, identity, 0, program + "|" + version + "|a 'quoted' argument"},
		{"invalid", program, "invalid\n", identity, 0, "||a 'quoted' argument"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TERM_PROGRAM", tc.program)
			t.Setenv("TERM_PROGRAM_VERSION", tc.version)
			endpoint := &execEndpointFixture{}
			stubExecEndpoint(t, endpoint)
			ctx := withControllerPrincipal(t.Context(), controller.Principal{Box: "caller", Incarnation: "live"})
			ctx = context.WithValue(ctx, controllerReleaseKey{}, func() error { return nil })
			ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error { return nil })
			if err := execInAgentboxInteractive(ctx, "work", "peer", tc.args); err != nil {
				t.Fatal(err)
			}
			sent := endpoint.lastCommand.Load()
			if sent == nil || endpoint.commands.Load() != 1 {
				t.Fatal("expected one SSH command")
			}
			// Exercise the exact request in a shell without the host's variables.
			cmd := exec.Command("sh", "-c", *sent)
			cmd.Env = []string{"PATH=/usr/bin:/bin"}
			out, err := cmd.Output()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.exit {
				t.Fatalf("command %q: got %v, want exit %d", *sent, err, tc.exit)
			}
			if tc.output != "" && string(out) != tc.output {
				t.Fatalf("output %q, want %q", out, tc.output)
			}
		})
	}
}

// execReceiptServer uses the real wire, admission, receipts and production
// registry. Its trusted handler runs the shared exec path with the worker's
// gate and release seams, then reports the outcome the way the worker does.
func execReceiptServer(t *testing.T, loseLifecycle bool) *controller.Server {
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "work", Generation: "generation"}
	server := &controller.Server{Hello: hello, Receipts: controller.Receipts{Dir: t.TempDir()}, Operations: map[string]controller.Operation{
		"box.exec": controllerOperations["box.exec"], "box.create": controllerOperations["box.create"], "box.list": controllerOperations["box.list"],
	}}
	server.Execute = func(run context.Context, _ controller.Principal, req controller.Request, streams controller.Streams) (int, error) {
		switch req.Method {
		case "box.list":
			return 0, nil
		case "box.create":
			if loseLifecycle {
				// Permitted without a bounded footprint, then lost.
				if err := streams.BeginEffects(run, controller.EffectIntent{}); err != nil {
					return 2, err
				}
				return 2, &controller.WorkerInterrupted{Cause: errors.New("lifecycle worker lost after its effect")}
			}
			return 0, nil
		}
		ctx := withControllerPrincipal(run, controller.Principal{Box: "caller", Incarnation: "live"})
		ctx = controller.WithEffectGate(ctx, streams.BeginEffects)
		ctx = context.WithValue(ctx, controllerReleaseKey{}, streams.Release)
		err := execInAgentboxInteractive(ctx, "work", "peer", []string{"marker"})
		var uncertain *controller.EffectsUncertain
		if errors.As(err, &uncertain) {
			return classifyError(err), err // the worker's private uncertain checkpoint
		}
		return classifyError(err), err
	}
	return server
}

func TestExecLostResultIsQueryableWithoutFencingTheSpace(t *testing.T) {
	for _, mode := range []string{"known zero", "known nonzero", "missing exit status", "client lost"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			fixture := &execEndpointFixture{running: make(chan struct{})}
			switch mode {
			case "known nonzero":
				fixture.exit = 3
			case "missing exit status":
				fixture.exit = -1
			case "client lost":
				fixture.hold = true
			}
			stubExecEndpoint(t, fixture)
			server := execReceiptServer(t, false)
			req := controller.Request{ID: "0123456789abcdef0123456789abcdef", Method: "box.exec", Space: "work", Dash: -1}
			clientCtx, stopClient := context.WithCancel(ctx)
			defer stopClient()
			callDone := make(chan error, 1)
			go func() { callDone <- callChatImageFixture(clientCtx, ctx, server, req, nil) }()
			if mode == "client lost" {
				select {
				case <-fixture.running:
					stopClient() // the TUI closes while the command runs
				case err := <-callDone:
					t.Fatal("command ended before it was running", err)
				case <-ctx.Done():
					t.Fatal("command never started")
				}
			}
			err := <-callDone
			var exit *controller.ExitError
			var unknown *controller.OutcomeUnknown
			wantState, wantStatus := "complete", 0
			switch mode {
			case "known zero":
				if err != nil {
					t.Fatal(err)
				}
			case "known nonzero":
				wantStatus = 3
				if !errors.As(err, &exit) || exit.Status != 3 {
					t.Fatal("remote exit status was not preserved", err)
				}
			case "missing exit status":
				wantState = "interrupted"
				if !errors.As(err, &exit) || exit.Status == 0 {
					t.Fatal("missing remote status became a known success", err)
				}
			case "client lost":
				wantState = "interrupted"
				if !errors.As(err, &unknown) || unknown.ID != req.ID {
					t.Fatal("client loss reported a known result", err)
				}
			}
			receipt, err := server.Receipts.Read(req.ID)
			if err != nil || receipt.State != wantState || receipt.EffectPhase != controller.EffectStarted || server.RecoveryRequired {
				t.Fatal(receipt, server.RecoveryRequired, err)
			}
			if wantState == "complete" && receipt.Status != wantStatus {
				t.Fatal("known command status changed", receipt.Status)
			}
			if fixture.commands.Load() != 1 {
				t.Fatal("command count", fixture.commands.Load())
			}
			fixture.hold, fixture.exit = false, 0
			if err := callChatImageFixture(ctx, ctx, server, req, nil); err == nil || fixture.commands.Load() != 1 || fixture.dials.Load() != 1 {
				t.Fatal("recorded exec request ran again", err)
			}
			next := controller.Request{ID: "fedcba9876543210fedcba9876543210", Method: "box.create", Space: "work", Dash: -1}
			if err := callChatImageFixture(ctx, ctx, server, next, nil); err != nil {
				t.Fatal("unknown command result fenced a lifecycle mutation", err)
			}
			// A separate command runs without acknowledging the earlier one.
			req.ID = "00112233445566778899aabbccddeeff"
			if err := callChatImageFixture(ctx, ctx, server, req, nil); err != nil || fixture.commands.Load() != 2 {
				t.Fatal("unrelated exec was refused", err)
			}
		})
	}
}

func TestExecStillWaitsForStructuralRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	fixture := &execEndpointFixture{}
	stubExecEndpoint(t, fixture)
	server := execReceiptServer(t, true)
	create := controller.Request{ID: "fedcba9876543210fedcba9876543210", Method: "box.create", Space: "work", Dash: -1}
	_ = callChatImageFixture(ctx, ctx, server, create, nil)
	if receipt, err := server.Receipts.Read(create.ID); err != nil || receipt.State != "interrupted" || server.RecoveryRequired {
		t.Fatal(receipt, server.RecoveryRequired, err)
	}
	req := controller.Request{ID: "0123456789abcdef0123456789abcdef", Method: "box.exec", Space: "work", Dash: -1}
	if err := callChatImageFixture(ctx, ctx, server, req, nil); err != nil || fixture.dials.Load() != 1 || fixture.commands.Load() != 1 {
		t.Fatal("exec reached its endpoint behind an unreviewed lifecycle outcome", err)
	}
	list := controller.Request{ID: "00112233445566778899aabbccddeeff", Method: "box.list", Space: "work", Dash: -1}
	if err := callChatImageFixture(ctx, ctx, server, list, nil); err != nil {
		t.Fatal("reads blocked by recovery", err)
	}
}

func TestExecDeniedPermissionClosesEndpointBeforeCommand(t *testing.T) {
	fixture := &execEndpointFixture{closed: make(chan struct{})}
	stubExecEndpoint(t, fixture)
	want := errors.New("receipt could not authorize the command")
	released := false
	ctx := withControllerPrincipal(t.Context(), controller.Principal{Box: "caller", Incarnation: "live"})
	ctx = context.WithValue(ctx, spaceReleaseKey{}, func() error { released = true; return nil })
	ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error { return want })
	err := execInAgentboxInteractive(ctx, "work", "peer", []string{"true"})
	if !errors.Is(err, want) || released || fixture.commands.Load() != 0 || fixture.dials.Load() != 1 {
		t.Fatal("denied command released setup or reached its endpoint", err, released, fixture.commands.Load(), fixture.dials.Load())
	}
	select {
	case <-fixture.closed:
	case <-time.After(time.Second):
		t.Fatal("denied command leaked its authenticated endpoint")
	}
	var uncertain *controller.EffectsUncertain
	if errors.As(err, &uncertain) {
		t.Fatal("unpermitted command reported an unknown result", err)
	}
}

func TestSpaceOperationHelpNamesHostReviewPath(t *testing.T) {
	cmd := newSpaceOperationCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.Help(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"interrupted", "observation", "Nothing is replayed", "hold nothing", "Running operations"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("help lacks %q:\n%s", want, out.String())
		}
	}
}

func TestSpaceOperationHasNoAcknowledgeOptions(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // no space exists to contact
	for _, args := range [][]string{
		{"work", "--acknowledge-all"},
		{"work", "0123456789abcdef", "--acknowledge"},
	} {
		cmd := newSpaceOperationCmd()
		cmd.SetContext(t.Context())
		cmd.SetArgs(args)
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "unknown flag: "+args[len(args)-1]) {
			t.Fatal(args, err)
		}
	}
}
