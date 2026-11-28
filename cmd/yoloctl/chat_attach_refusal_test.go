package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

// exactRefusalController is a real controller server and client whose
// worker refuses an exact attach to a replaced holder through the worker's
// own refusal handling.
func exactRefusalController(t *testing.T) func(context.Context, controller.Request, controller.ClientIO) error {
	t.Helper()
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "dev", Generation: "gen"}
	server := controller.Server{Hello: hello, Operations: controllerOperations, Receipts: controller.Receipts{Dir: t.TempDir()}}
	server.Execute = func(ctx context.Context, _ controller.Principal, req controller.Request, streams controller.Streams) (int, error) {
		current := boxstate.Box{Name: "qa", Runtime: boxstate.RuntimeRunning}
		current.Session.State = boxstate.SessionRunning
		current.Session.Holder = "new-holder"
		e := validateChatAttachSession([]boxstate.Box{current}, "qa", 1, "old-holder")
		if !errors.Is(e, errChatSessionChanged) {
			return 2, errors.New("fixture did not reach the old-holder refusal")
		}
		var wire bytes.Buffer
		log := prettylog.New(&wire, prettylog.Options{Format: prettylog.FormatWire, Verbosity: prettylog.Normal})
		e = finishMissingBoxWorker(log, e)
		if err := log.Close(); err != nil {
			return 2, err
		}
		for _, rec := range readCLIRecords(t, &wire) {
			if err := streams.Log.Handle(ctx, rec); err != nil {
				return 2, err
			}
		}
		return controllerInternalStatus(streams.Err, e), nil
	}
	call := func(ctx context.Context, req controller.Request, cio controller.ClientIO) error {
		a, b := net.Pipe()
		done := make(chan struct{})
		go func() { defer close(done); server.ServeConn(ctx, b, controller.Principal{}) }()
		err := controller.Call(ctx, a, hello, req, cio)
		<-done
		return err
	}
	return call
}

// An exact attach to a replaced holder, through the worker's refusal
// handling, a real controller server and client, box use and the CLI
// renderer: the person sees the refusal once, exit 2, no handshake line.
func TestExactRefusalShowsOnceThroughTheController(t *testing.T) {
	call := exactRefusalController(t)
	var out, diag bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(&out)
	cmd.SetErr(&diag)
	var shown strings.Builder
	restore := bindCLITestLogger(t, &shown)
	e := callControllerBoxUse(cmd, controllerTarget{Operator: true, Call: call}, controller.Request{ID: "old-holder-qa-exact-12", Method: "box.attach", Space: "dev", Args: []string{"qa"}})
	renderLoggedCLIError(e)
	restore()
	all := diag.String() + shown.String()
	if classifyError(e) != 2 || strings.Count(all, errChatSessionChanged.Error()) != 1 || strings.Contains(all, "handshake") || strings.Contains(all, "Error:") {
		t.Fatalf("exit=%d err=%v stderr=%q shown=%q", classifyError(e), e, diag.String(), shown.String())
	}
}

// The same refusal reaching the chat's live view: the view ends with the
// controller's sentence, not with the bare exit status.
func TestExactRefusalNamesItselfInTheLiveView(t *testing.T) {
	cmd := &cobra.Command{}
	var frames []chatui.PeekFrameMsg
	cio := &chatViewIO{frame: func(f chatui.PeekFrameMsg) { frames = append(frames, f) }, inputs: make(chan []byte), replica: &liveReplica{}}
	cmd.SetContext(context.WithValue(t.Context(), chatViewIOKey{}, cio))
	e := callControllerChatView(cmd, controllerTarget{Operator: true, Call: exactRefusalController(t)}, controller.Request{ID: "old-holder-qa-exact-12", Method: "box.attach", Space: "dev", Args: []string{"qa"}})
	if e == nil || e.Error() != errChatSessionChanged.Error() || len(frames) != 0 {
		t.Fatalf("live view ended with %v (want %q), frames %d", e, errChatSessionChanged.Error(), len(frames))
	}
}

// A partial first frame is an error of its own, even beside a controller
// exit already shown.
func TestPartialFirstFrameStaysAnError(t *testing.T) {
	call := func(ctx context.Context, req controller.Request, cio controller.ClientIO) error {
		if _, e := cio.View.Write([]byte{'H'}); e != nil {
			return e
		}
		return &controller.ExitError{Status: 1, Message: missingDevBox, Remedy: controller.MissingBoxRemedy, Rendered: true}
	}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	e := callControllerBoxUse(cmd, controllerTarget{Operator: true, Call: call}, controller.Request{Method: "box.attach", Space: "dev", Args: []string{"qa"}, ID: "truncated-qa"})
	if !errors.Is(e, io.ErrUnexpectedEOF) || controller.OutcomeRendered(e) {
		t.Fatalf("partial first frame lost: %v rendered %v", e, controller.OutcomeRendered(e))
	}
}
