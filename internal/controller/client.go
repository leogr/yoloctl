package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"

	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/leogr/yoloctl/pkg/prettylog/stepview"
)

type ClientIO struct {
	In             io.Reader
	Out            io.Writer
	Err            io.Writer
	Resize         <-chan Size
	Signals        <-chan int
	View           io.ReadWriteCloser
	DialExecMirror func(context.Context) (io.ReadWriteCloser, error)
	ExecView       func(Frame) error
	// Log renders relayed structured records; nil follows Err (see
	// clientLogStreams).
	Log LogSink
	// LogError receives the first error Log returned for this call. Nil
	// writes one diagnostic line to Err instead (never through Log). Either
	// way the call's result is unchanged and later records are still tried.
	LogError func(error)
	// Observe, when set, sees every relayed record before Log renders it.
	// It changes nothing about rendering or the result.
	Observe func(slog.Record)
}

type ExitError struct {
	Status  int
	Message string
	// Rendered reports that the last explicit outcome record of this call was
	// a failed or unknown outcome the host sink accepted before this exit.
	// Step transitions never set it. Error and ExitCode are unchanged.
	Rendered bool
	// State is the controller's durable receipt state when the outcome is
	// not known ("uncertain", or "command-uncertain" for a lost exec result),
	// or "interrupted" for a box start or stop that did not finish (a plain
	// failure that holds nothing); empty for a known result. Message keeps
	// the existing wording.
	State string
	// Remedy is the typed remedy the worker's last explicit outcome record
	// named for a known failure (State empty), for example
	// "legacy-recreate"; empty otherwise. It is never parsed from text.
	Remedy string
	// Outcome is the message of that rendered failed outcome record, for a
	// known failure (State empty) with Rendered set; empty otherwise. An
	// agent session result carries its detailed diagnostic here. A
	// caller that shows the result somewhere other than the host log, such
	// as the chat's live view, says why with it. Error is unchanged.
	Outcome string
	// TriggerRefusal is supplied by the controller on the private trigger route.
	TriggerRefusal TriggerRefusal
}

// MissingBoxRemedy identifies the worker’s scoped missing-box diagnostic.
const MissingBoxRemedy = "missing-box"

// AgentSessionRemedy identifies a failed session step after a known box action.
const AgentSessionRemedy = "agent-session"

// FolderRemedy identifies what was refused for one of the box's shared folders:
// its start, or a copy from it.
const FolderRemedy = "folder"

// clientLogStreams picks where relayed records go when the caller chose no
// sink: the same place the command's stderr frames go. Process stderr gets
// the process Logger (and, with an interactive steps block, a stderr that
// writes above the block); any other writer (a buffer, a diagnostic tail,
// io.Discard) gets plain lines at the process verbosity.
func clientLogStreams(streams ClientIO) (ClientIO, *prettylog.Logger) {
	if streams.Log != nil {
		return streams, nil
	}
	if f, ok := streams.Err.(*os.File); ok && f == os.Stderr {
		streams.Log = HostLogSink()
		if v := stepview.Current(); v != nil {
			streams.Err = v.Writer(f)
		}
		return streams, nil
	}
	w := streams.Err
	if w == nil {
		w = io.Discard
	}
	l := prettylog.New(w, logging.Presentation(prettylog.Options{Format: prettylog.FormatPlain, Verbosity: logging.Verbosity(), GroupStepCompletions: true}))
	streams.Log = expandFailures(l)
	return streams, l
}

// HostLogSink is the process Logger as a relayed-record sink. Without a
// steps block (a pipe, -q, --log-level warn/error, NO_COLOR or TERM=dumb
// output) a failed step's last output lines follow its failure, as the
// block's expansion does on a terminal; at debug they are already shown.
func HostLogSink() LogSink {
	if stepview.Current() != nil {
		return logging.Logger()
	}
	return expandFailures(logging.Logger())
}

func expandFailures(l *prettylog.Logger) LogSink {
	if logging.Verbosity() >= prettylog.Trace {
		return l
	}
	return stepview.NewFailures(l)
}

func reportLogError(streams ClientIO, err error) {
	if streams.LogError != nil {
		streams.LogError(err)
		return
	}
	if streams.Err != nil {
		_, _ = fmt.Fprintf(streams.Err, "yoloctl: showing controller log records failed: %v\n", err)
	}
}

// OutcomeRendered reports whether err is a remote exit whose outcome the
// host already rendered, so a caller does not print a second outcome line.
// Host-detected results (OutcomeUnknown, ImageInterrupted, ClientDetached)
// are never rendered remotely.
func OutcomeRendered(err error) bool {
	var exit *ExitError
	return errors.As(err, &exit) && exit.Rendered
}

func (e *ExitError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("command exited with status %d", e.Status)
}

func (e *ExitError) ExitCode() int { return e.Status }

// BeforeRequestError reports a lost connection before writing the request.
type BeforeRequestError struct{ Cause error }

func (e *BeforeRequestError) Error() string { return e.Cause.Error() }
func (e *BeforeRequestError) Unwrap() error { return e.Cause }

// OutcomeUnknown means no final receipt was received. Callers may query this
// ID over a new connection, but must never automatically repeat the operation.
type OutcomeUnknown struct {
	ID     string
	Cause  error
	Method string
	Space  string
}

func (e *OutcomeUnknown) Error() string {
	method := e.Method
	if method == "" {
		method = "request " + e.ID
	}
	space := e.Space
	if space == "" {
		space = "SPACE"
	}
	return fmt.Sprintf("interrupted: %s did not finish. On the host, inspect yoloctl space operation %s %s; do not replay it: %v", method, space, e.ID, e.Cause)
}
func (e *OutcomeUnknown) Unwrap() error { return e.Cause }

// Call relays one command. The caller owns cancellation of a blocking local
// input reader (for example a terminal). Closing the transport cancels remote
// work unless the controller already owns it: once an attach's setup effects
// are authorized, setup finishes without this client, so a timeout here is no
// proof that a launch failed. A signal forwarded before an attach hands off
// returns ClientDetached. EOF on stdin does not detach an output stream.
func Call(parent context.Context, conn io.ReadWriteCloser, hello Hello, req Request, streams ClientIO) error {
	if req.Method == "box.exec" && streams.DialExecMirror != nil {
		req.ExecMirror = true
	}
	if req.Log == "" {
		req.Log = LogSetting(logging.Verbosity())
	}
	if err := req.Validate(); err != nil {
		_ = conn.Close()
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer func() { _ = conn.Close() }()
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()
	wire := NewWire(conn, conn)
	if err := wire.Write(Frame{Type: "hello", Hello: &hello}); err != nil {
		return &BeforeRequestError{Cause: err}
	}
	first, err := wire.Read()
	if err != nil {
		return &BeforeRequestError{Cause: fmt.Errorf("controller handshake: %w", err)}
	}
	if first.Type == "exit" {
		return &ExitError{Status: first.Status, Message: first.Error, TriggerRefusal: first.TriggerRefusal}
	}
	if first.Type != "hello" || first.Hello == nil {
		return errors.New("invalid controller handshake")
	}
	if err := MatchHello(hello, *first.Hello); err != nil {
		return err
	}
	streamFailure := func(err error) error {
		if req.Method == ExecAttachMethod || req.Method == ExecListMethod {
			return fmt.Errorf("exec view connection lost: %w", err)
		}
		return &OutcomeUnknown{ID: req.ID, Cause: err, Method: req.Method, Space: req.Space}
	}
	if err := wire.Write(Frame{Type: "request", Request: &req}); err != nil {
		return streamFailure(err)
	}
	streams, localLogger := clientLogStreams(streams)
	logSink := streams.Log
	rendered, logFailed := false, false
	if localLogger != nil {
		defer func() {
			if err := localLogger.Close(); err != nil && !logFailed {
				reportLogError(streams, err)
			}
		}()
	}
	var remedy, missingBoxMessage, failedMessage string // from the last explicit outcome
	credits := make(chan struct{}, 8)
	for range cap(credits) {
		credits <- struct{}{}
	}
	viewCredits := make(chan struct{}, 8)
	for range cap(viewCredits) {
		viewCredits <- struct{}{}
	}
	if req.View {
		if streams.View == nil {
			return errors.New("missing session view channel")
		}
		defer func() { _ = streams.View.Close() }()
		go func() {
			buf := make([]byte, 32768)
			for {
				n, err := streams.View.Read(buf)
				if n > 0 {
					select {
					case <-ctx.Done():
						return
					case <-viewCredits:
					}
					if err := wire.Write(Frame{Type: "view-input", Data: buf[:n]}); err != nil {
						return
					}
				}
				if err != nil {
					return
				}
			}
		}()
	}
	var mirror *execMirror
	mirrorFinal := false
	defer func() {
		if mirror != nil {
			mirror.cancel()
		}
	}()
	var inputMu sync.Mutex
	inputEOF := false
	sendInput := func(data []byte) bool {
		select {
		case <-ctx.Done():
			return false
		case <-credits:
		}
		inputMu.Lock()
		defer inputMu.Unlock()
		if inputEOF {
			credits <- struct{}{}
			return false
		}
		return wire.Write(Frame{Type: "stdin", Data: data}) == nil
	}
	interactiveView := req.Method == ExecAttachMethod && len(req.Flags["interactive"]) == 1 && req.Flags["interactive"][0] == "true"
	viewInputCredit := make(chan struct{}, 1)
	viewInputCredit <- struct{}{}
	// Only the originating exec reports local read failures. Its single
	// reader can finish after the command exits, so neither waits for the other.
	var execInputErr chan error
	if req.Method == "box.exec" {
		execInputErr = make(chan error, 1)
	}
	startInput := func(view bool) {
		go func() {
			if streams.In != nil {
				buf := make([]byte, 32768)
				for {
					n, err := streams.In.Read(buf)
					if execInputErr != nil && err != nil && !errors.Is(err, io.EOF) {
						execInputErr <- err
					}
					if n > 0 {
						if view {
							select {
							case <-ctx.Done():
								return
							case <-viewInputCredit:
							}
							if wire.Write(Frame{Type: "stdin", Data: buf[:n]}) != nil {
								return
							}
						} else if !sendInput(buf[:n]) {
							return
						}
					}
					if err != nil {
						break
					}
					if ctx.Err() != nil {
						return
					}
				}
			}
			if !view {
				inputMu.Lock()
				inputEOF = true
				_ = wire.Write(Frame{Type: "eof"})
				inputMu.Unlock()
			}
		}()
	}
	if methodHasInput(req.Method) {
		startInput(false)
		go func() {
			sizes, signals := streams.Resize, streams.Signals
			for {
				select {
				case <-ctx.Done():
					return
				case size, ok := <-sizes:
					if !ok {
						sizes = nil
						continue
					}
					if err := wire.Write(Frame{Type: "resize", Cols: size.Cols, Rows: size.Rows}); err != nil {
						return
					}
				case sig, ok := <-signals:
					if !ok {
						signals = nil
						continue
					}
					if err := wire.Write(Frame{Type: "signal", Signal: sig}); err != nil {
						return
					}
				}
			}
		}()
	}
	for {
		f, err := wire.Read()
		if err != nil {
			return streamFailure(err)
		}
		switch f.Type {
		case "exec-offer":
			if req.Method == "box.exec" && streams.DialExecMirror != nil && mirror == nil {
				mirror = startExecMirror(ctx, streams.DialExecMirror, hello, req, f.ExecID, f.ExecToken, sendInput, func() { _ = wire.Write(Frame{Type: "exec-mirror-unavailable"}) })
			}
		case "exec-end":
			if req.Method != "box.exec" || !req.ExecMirror {
				return errors.New("unexpected exec output boundary")
			}
			if mirror != nil && !mirrorFinal {
				mirror.finish()
				mirrorFinal = true
			}
		case "exec-input-result":
			if !interactiveView {
				return errors.New("unexpected exec input result")
			}
			if f.Status != 0 {
				if streams.Err != nil {
					_, _ = fmt.Fprintln(streams.Err, f.Error)
				}
				continue
			}
			select {
			case viewInputCredit <- struct{}{}:
			default:
				return errors.New("invalid exec input flow control")
			}
		case "exec-ready", "exec-size", "exec-out", "exec-err":
			if req.Method == ExecAttachMethod {
				if streams.ExecView != nil {
					if err := streams.ExecView(f); err != nil {
						return err
					}
				}
				if f.Type == "exec-ready" && interactiveView {
					startInput(true)
				}
				continue
			}
			if req.Method != "box.exec" {
				return errors.New("unexpected exec stream")
			}
			if mirror != nil {
				mirror.capture(f)
			}
			dst := streams.Out
			if f.Type == "exec-err" {
				dst = streams.Err
			}
			if (f.Type == "exec-out" || f.Type == "exec-err") && dst != nil {
				if err := writeAll(dst, f.Data); err != nil {
					return err
				}
			}
		case "view-ready":
			select {
			case viewCredits <- struct{}{}:
			default:
				return errors.New("invalid session input flow control")
			}
		case "view":
			if !req.View || streams.View == nil {
				return errors.New("unexpected session view output")
			}
			if err := writeAll(streams.View, f.Data); err != nil {
				return err
			}
		case "input-ready":
			select {
			case credits <- struct{}{}:
			default:
				return &OutcomeUnknown{ID: req.ID, Cause: errors.New("invalid input flow control"), Method: req.Method, Space: req.Space}
			}
		case "stdout":
			if streams.Out != nil {
				if err := writeAll(streams.Out, f.Data); err != nil {
					return err
				}
			}
		case "stderr":
			if streams.Err != nil {
				if err := writeAll(streams.Err, f.Data); err != nil {
					return err
				}
			}
		case "log":
			record, err := prettylog.UnmarshalRecord(f.Data)
			if err != nil {
				return &OutcomeUnknown{ID: req.ID, Cause: errors.New("invalid controller log record"), Method: req.Method, Space: req.Space}
			}
			// Only the LAST explicit outcome counts, and only a rendered failure
			// or uncertainty: an earlier ok (or a sub-step) never hides a later
			// error exit.
			if streams.Observe != nil {
				streams.Observe(record)
			}
			handleErr := logSink.Handle(ctx, record)
			if handleErr != nil && !logFailed {
				logFailed = true
				reportLogError(streams, handleErr)
			}
			if structure := prettylog.StructureOf(record); structure.Outcome != "" {
				outcome := structure.Outcome
				rendered = handleErr == nil && (outcome == string(prettylog.OutcomeFailed) || outcome == string(prettylog.OutcomeUnknown))
				remedy, missingBoxMessage, failedMessage = "", "", ""
				if outcome == string(prettylog.OutcomeFailed) {
					remedy, failedMessage = structure.Remedy, record.Message
					if (remedy == AgentSessionRemedy || remedy == FolderRemedy) && structure.Err != "" {
						failedMessage = structure.Err
					}
					if remedy == MissingBoxRemedy {
						missingBoxMessage = record.Message
					}
				}
			}
		case "exit":
			if mirror != nil && f.State == "" {
				if !mirrorFinal {
					mirror.finish()
				}
				mirror = nil
			}
			if f.ImageRetryJob != "" {
				return &ImageInterrupted{JobID: f.ImageRetryJob, Retryable: true, Cause: errors.New(f.Error)}
			}
			if f.Status == 0 && f.Error == "" {
				select {
				case err := <-execInputErr:
					return err
				default:
					return nil
				}
			}
			if f.State != "" && f.State != "interrupted" && f.State != "uncertain" && f.State != "command-uncertain" {
				return &OutcomeUnknown{ID: req.ID, Cause: errors.New("unexpected controller result state"), Method: req.Method, Space: req.Space}
			}
			exit := &ExitError{Status: f.Status, Message: f.Error, Rendered: rendered, State: f.State}
			if f.State == "" && f.Status != 0 {
				exit.Remedy = remedy // a known failure only, never an unknown result
				exit.TriggerRefusal = f.TriggerRefusal
				if rendered {
					exit.Outcome = failedMessage
				}
				if f.Status == 1 && exit.Message == "" {
					exit.Message = missingBoxMessage
				}
			}
			return exit
		case "detached":
			return &ClientDetached{ID: req.ID, Signal: f.Signal, Owned: f.Owned}
		default:
			return &OutcomeUnknown{ID: req.ID, Cause: errors.New("unexpected controller response"), Method: req.Method, Space: req.Space}
		}
	}
}

// These administration methods answer without starting a worker or reading
// stream frames. Sending even an EOF frame leaves unread Unix-socket data at
// close, causing resets in an otherwise successful bridge. control.complete
// does run a worker and keeps the ordinary streaming path.
func methodHasInput(method string) bool {
	switch method {
	case ExecAttachMethod, ExecListMethod, "control.ping", "control.drain", "control.resume", "control.receipts", "control.receipts.watch", "control.status":
		return false
	default:
		return true
	}
}
