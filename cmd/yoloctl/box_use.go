package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/leogr/yoloctl/internal/boxuse"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/muesli/cancelreader"
	"github.com/spf13/cobra"
)

// boxUseReceiptFailSafe bounds the box-use receipt drain after the frontend
// exits: the drain is detached from the frontend's cancellation, so nothing
// else can end this one wait.
var boxUseReceiptFailSafe = 2 * time.Minute

// closingView initiates graceful worker detach before closing the frontend end.
// The controller keeps draining final view bytes to obtain its operation receipt.
type closingView struct {
	io.ReadWriteCloser
	once      sync.Once
	detaching *atomic.Bool
	signals   chan<- int
}

func (v *closingView) Close() error {
	v.once.Do(func() {
		v.detaching.Store(true)
		select {
		case v.signals <- int(syscall.SIGTERM):
		default:
		}
	})
	return v.ReadWriteCloser.Close()
}

type drainingView struct {
	io.ReadWriteCloser
	detaching *atomic.Bool
}

func (v *drainingView) Write(p []byte) (int, error) {
	if v.detaching.Load() {
		return len(p), nil
	}
	n, err := v.ReadWriteCloser.Write(p)
	if err != nil && v.detaching.Load() {
		return len(p), nil
	}
	return n, err
}

// boxUseInput keeps pipe and terminal reads cancellable. Regular files,
// including Bash's larger heredocs, and the null device cannot join epoll; they
// reach EOF and are read directly within each caller's limits. The caller
// keeps the descriptor.
func boxUseInput(file *os.File) (cancelreader.CancelReader, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Mode().IsRegular() || isNullDevice(info) {
		return regularInput{file}, nil
	}
	return cancelreader.NewReader(file)
}

// isNullDevice identifies the opened descriptor itself, not its name: the null
// device opened through any path qualifies; other character devices do not.
func isNullDevice(info os.FileInfo) bool {
	if info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err == nil && null.Mode()&os.ModeCharDevice != 0 && os.SameFile(info, null)
}

// regularInput cannot interrupt a read in progress; callers still check their
// contexts. Closing it leaves the caller's file open.
type regularInput struct{ io.Reader }

func (regularInput) Cancel() bool { return false }
func (regularInput) Close() error { return nil }

// boxUseRecipeInputKey selects boxuse.RunRecipe for a private recipe
// attachment; a person's box use never sets it.
type boxUseRecipeInputKey struct{}

func boxUseRecipeInput(ctx context.Context) bool {
	private, _ := ctx.Value(boxUseRecipeInputKey{}).(bool)
	return private
}

func callControllerBoxUse(cmd *cobra.Command, target controllerTarget, req controller.Request) error {
	if req.Method != "box.attach" {
		return asUserError(errors.New("--box-use requires box attach"))
	}
	if !target.Operator {
		prefs, err := config.LoadTUI()
		if err != nil {
			return err
		}
		req.Session = &controller.SessionPreferences{RingBytes: prefs.Session.RingBufferBytes, TitleTemplate: prefs.GetBoxTitleTemplate(), AgentIcons: prefs.AgentIconGlyphs(), Terminal: termio.CurrentTerminalIdentity()}
	}
	local, remote, err := termio.ViewPair()
	if err != nil {
		return err
	}
	defer func() { _ = local.Close(); _ = remote.Close() }()
	// A private recipe attachment writes its input on the view itself and
	// leaves command stdin empty (boxuse.RunRecipe).
	private := boxUseRecipeInput(cmd.Context())
	input, send := io.Pipe()
	defer func() { _ = input.Close(); _ = send.Close() }()
	var commandInput io.Reader = input
	if private {
		commandInput = nil
	}
	signals := make(chan int, 1)
	var detaching atomic.Bool
	view := &closingView{ReadWriteCloser: local, detaching: &detaching, signals: signals}
	// Finish the receipt even when the caller cancels its frontend. The drain
	// after the frontend exits has one fail-safe; failure remains explicit and
	// is never replayed.
	ctx, cancel := context.WithCancel(context.WithoutCancel(cmd.Context()))
	defer cancel()
	frontendInput := cmd.InOrStdin()
	if f, ok := frontendInput.(*os.File); ok {
		reader, err := boxUseInput(f)
		if err != nil {
			cancel()
			return err
		}
		defer func() { reader.Cancel(); _ = reader.Close() }()
		frontendInput = reader
	}
	done := make(chan error, 1)
	req.View, req.Terminal, req.Term = true, false, "xterm-256color"
	var early startupExitRecords
	go func() {
		err := target.Call(ctx, req, controller.ClientIO{In: commandInput, Out: cmd.ErrOrStderr(), Err: cmd.ErrOrStderr(),
			View: &drainingView{ReadWriteCloser: remote, detaching: &detaching}, Signals: signals, Log: boxUseLogSink(cmd.Context()), Observe: early.observe})
		_ = input.Close()
		_ = remote.Close()
		done <- err
	}()
	// Unblock an input write under PTY/controller backpressure on cancellation.
	stop := context.AfterFunc(cmd.Context(), func() { _ = send.Close(); _ = view.Close() })
	defer stop()
	var frontErr error
	if private {
		frontErr = boxuse.RunRecipe(cmd.Context(), view, frontendInput, cmd.OutOrStdout())
	} else {
		frontErr = boxuse.Run(cmd.Context(), view, frontendInput, cmd.OutOrStdout(), send)
	}
	_ = view.Close()
	_ = send.Close()
	var remoteErr error
	select {
	case remoteErr = <-done:
	case <-time.After(boxUseReceiptFailSafe):
		cancel()
		select {
		case remoteErr = <-done:
		case <-time.After(time.Second):
			return &controller.OutcomeUnknown{ID: req.ID, Cause: errors.New("timed out draining box-use operation receipt"), Method: req.Method, Space: req.Space}
		}
	}
	var unknown *controller.OutcomeUnknown
	if errors.As(remoteErr, &unknown) {
		return remoteErr
	}
	var detached *controller.ClientDetached
	if errors.As(remoteErr, &detached) {
		return reportClientDetached(cmd, req, remoteErr)
	}
	if errors.Is(frontErr, context.Canceled) {
		return nil
	}
	if frontErr != nil {
		// A session that exited before the attach connected never sends a
		// first frame: the worker's recorded status is the result.
		if early.seen() && errors.Is(frontErr, session.ErrHandshake) && errors.Is(frontErr, io.EOF) {
			return remoteErr
		}
		var remote *controller.ExitError
		// An empty view before the first holder frame can be explained by
		// the controller call failing or an exit whose reason was already shown.
		// A partial first frame stays an error of its own.
		if remoteErr != nil && errors.Is(frontErr, session.ErrHandshake) && errors.Is(frontErr, io.EOF) &&
			(!errors.As(remoteErr, &remote) || remote.Rendered) {
			return remoteErr
		}
		if errors.As(remoteErr, &remote) && remote.Message != "" {
			if knownMissingBoxExit(remoteErr) != nil && !errors.Is(frontErr, io.EOF) {
				return settleMissingBoxStream(errors.Join(remoteErr, frontErr), remote, nil)
			}
			return remoteErr
		}
		return frontErr
	}
	// A frontend-requested detach can race the worker's view EOF. Its final
	// known status is consumed above; it does not mean the agent exited.
	return nil
}

// startupExitRecords notices the worker's record of a session that exited
// before its attach connected (StartupExitKey).
type startupExitRecords struct{ found atomic.Bool }

func (r *startupExitRecords) observe(rec slog.Record) {
	rec.Attrs(func(a slog.Attr) bool {
		if a.Key == StartupExitKey {
			r.found.Store(true)
			return false
		}
		return true
	})
}

func (r *startupExitRecords) seen() bool { return r.found.Load() }
