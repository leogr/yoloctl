package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/chatpublish"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/termio"
)

type Size struct{ Cols, Rows uint16 }

type Streams struct {
	ExecPayload    func(Frame) error
	WorkerHandoff  workerHandoffOwner // SAME original execution owner
	PIDAnchor      WorkerPIDAnchor
	PIDAnchorCheck func(context.Context, string) error
	// NativeNonce is the original effect-gated execution's private allocator.
	// Neither a public frame nor possession of its returned identity grants it.
	NativeNonce NativeNonceCall
	// OperatorRetire retires a native operator listener for the original
	// effect-gated removal execution; see retireOperatorListener.
	OperatorRetire OperatorRetireCall
	Advisory       AdvisoryCall
	Image          ImageCall
	In             io.Reader
	Out            io.Writer
	Err            io.Writer
	Resize         <-chan Size
	Signals        <-chan int
	View           io.ReadWriteCloser
	// Log receives the worker's structured records (relayed as "log" frames).
	// Nil renders them as plain lines on Err.
	Log LogSink
	// Release marks runtime setup complete before a long-lived attachment.
	// It must be called only after the native mutation lock is released.
	// ErrClientDetached reports a completed setup whose client already left.
	Release func() error
	// BeginEffects durably records the worker's intent and permits its
	// first effect.
	BeginEffects func(context.Context, EffectIntent) error
	// RecordEvidence durably extends the receipt after permission.
	RecordEvidence EffectRecorder
	// RecordLifecycle is carried only by the original private worker stream.
	RecordLifecycle LifecycleRecorder
	// DrainDeadline bounds every client write from the given time on; the zero
	// time clears it. A worker sets it when it exits, so a client that stopped
	// reading cannot hold a finished command. Nil means no bound.
	DrainDeadline func(time.Time)
	// Exited runs once the worker process has exited, before its output is
	// joined. Nil means nothing is told.
	Exited func()
}

type Handler func(context.Context, Principal, Request, Streams) (int, error)

type Server struct {
	execs execRegistry
	// ExecTarget checks the same target authority as box.exec, under the
	// setup lock. The callback runs before the checked target is released.
	ExecTarget           func(context.Context, Principal, string, string, func(ExecTarget) error) error
	ExecSpoolDir         string
	operatorPublications operatorPublicationClaims
	// Set only from actual launch admission BEFORE workers are exposed, never
	// a process-view constructor. Immutable for this controller lifetime.
	PIDAnchor  WorkerPIDAnchor
	lockHolder *lockAdvisory
	Images     *ImageJobs
	// Agy is optional controller-owned model selection state. CaptureAgy is
	// a background listing on the exact container of a completed update, or of a
	// run whose agent reported a conversation while its account has no list.
	Agy        *modelcatalog.AgyState
	CaptureAgy func(modelcatalog.AgyInstall, container.Run)
	agyAsked   map[string]agyCapture // by box, guarded by mu
	Lifecycle  *LifecycleScheduler
	Hello      Hello
	Operations map[string]Operation
	Execute    Handler
	// PostChatSystem is send-only. Controller background producers call it
	// outside the operation path and its locks.
	PostChatSystem func(context.Context, chatpublish.SystemPost)
	chatActivity   *chatActivityQueue
	// StorageWarning is an optional statfs-only observation for an admin ping.
	StorageWarning func() string
	// CheckPrincipal validates the endpoint's runtime grant/incarnation at admission.
	CheckPrincipal func(context.Context, Principal) error
	Receipts       Receipts
	// Maintenance persists admission closure before drain is acknowledged.
	Maintenance func() error
	// ResumeAdmission durably clears maintenance after an explicit host export.
	ResumeAdmission func() error
	// Set on startup when a worker died before recording its setup/result.
	// Reads remain available so a host operator can inspect and acknowledge.
	RecoveryRequired bool
	// MutationFinished schedules disposable-storage maintenance after setup.
	MutationFinished func(string)
	// ReadFinished is told the method of each finished read, so background
	// observation can run while someone looks. It must not block.
	ReadFinished func(string)
	// DiskID binds new receipts' recovery evidence to the verified native
	// disk; empty keeps the legacy unscoped schema (tests only).
	DiskID string
	// RecoveryKey fingerprints document proofs. Without it no proof is
	// recorded, which leaves an interrupted outcome unresolved.
	RecoveryKey *RecoveryKey
	// Verify reads back the documents an unresolved receipt's proofs name,
	// through the read-only verifier worker. Nil disables proof checks.
	Verify  func(context.Context, Receipt) ([]DocumentIntent, error)
	Observe func(context.Context, Receipt) ([]BoxObservation, error)
	// VerifyStorage revalidates disk identity and the private receipt store
	// before failed receipt storage can be reconciled.
	VerifyStorage     func(context.Context) error
	legacyMaintenance func(context.Context) error

	executions map[string]*liveReceipt
	collisions map[string]receiptCollision
	historical map[string]Receipt
	mu         sync.Mutex
	draining   bool
	// drainWaiters counts the drains still waiting. drainReopenable is set
	// while the closed admission belongs to those waiting drains only: a
	// drain closed it and none has completed since. The last waiting drain
	// to end early reopens it then.
	drainWaiters    int
	drainReopenable bool
	active          int
	idle            chan struct{}
	// A failed receipt flush cannot be cleared by an in-memory acknowledgment.
	// Restart must inspect the durable records after storage has been repaired.
	receiptFailure        error
	nativeStorageFailure  error
	nativeStorageRevision uint64
	backgroundCancel      context.CancelFunc
	// changed is closed by a receipt transition that can end a reservation.
	changed chan struct{}

	// Recovery: the failure ledger, a degraded-startup repair, and the single
	// checker's wake, cancellation and progress.
	pendingChecks  map[string]pendingClosingCheck
	ledger         map[string]ledgerEntry
	startupRepair  func(context.Context) error
	recoveryWake   chan struct{}
	recoveryCancel context.CancelFunc
	recoveryIdle   chan struct{}
}

// Drain closes admission (persisting maintenance) and waits for active setup
// and a running recovery check until ctx ends. When the last waiting drain
// ends before draining and no drain has completed since admission closed,
// it reopens admission: the space is as before the drains. A completed
// drain, or maintenance from before (an earlier drain, the controller's
// start), keeps admission closed.
func (s *Server) Drain(ctx context.Context) error {
	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return err // the caller left before anything closed
	}
	if !s.draining {
		if s.Maintenance != nil {
			if err := s.Maintenance(); err != nil {
				s.mu.Unlock()
				return err
			}
		}
		s.draining = true
		s.drainReopenable = true
		s.notifyReceipts() // the host's activity note names maintenance
	}
	s.drainWaiters++
	if s.backgroundCancel != nil {
		s.backgroundCancel()
	}
	// A running recovery check ends before drain is acknowledged; no pass
	// starts while draining, and none reopens maintenance.
	var checking <-chan struct{}
	if s.recoveryCancel != nil {
		s.recoveryCancel()
		checking = s.recoveryIdle
	}
	idle := s.idle
	active := s.active != 0
	s.mu.Unlock()
	if checking != nil {
		select {
		case <-ctx.Done():
			return s.drainEnded(ctx.Err())
		case <-checking:
		}
	}
	if active {
		select {
		case <-ctx.Done():
			return s.drainEnded(ctx.Err())
		case <-idle:
		}
	}
	// A caller that left while the maintenance write or a wait finished gets
	// no success: nobody would go on with the closed space.
	if err := ctx.Err(); err != nil {
		return s.drainEnded(err)
	}
	s.mu.Lock()
	s.drainWaiters--
	s.drainReopenable = false // the closed space is now this caller's
	s.mu.Unlock()
	return nil
}

// drainEnded ends a drain whose caller left before it drained. The last
// waiting drain reopens admission when only waiting drains closed it; the
// operations they waited for were admitted before and go on.
func (s *Server) drainEnded(cause error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drainWaiters--
	if s.drainWaiters > 0 || !s.drainReopenable {
		return cause
	}
	if err := s.reopenLocked(); err != nil {
		return errors.Join(cause, fmt.Errorf("the controller stays in maintenance; start the space to reopen it: %w", err))
	}
	return cause
}

// Resume reopens admission without restarting workers or clearing uncertain
// receipts. It cannot override active setup or a receipt-storage failure.
func (s *Server) Resume() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.draining {
		return nil
	}
	if s.active != 0 || s.nativeStorageFailure != nil {
		return errors.New("controller cannot resume before active operations finish and native storage is verified")
	}
	return s.reopenLocked()
}

// reopenLocked durably clears maintenance and reopens admission, with s.mu
// held.
func (s *Server) reopenLocked() error {
	if !s.draining {
		return nil
	}
	if s.ResumeAdmission != nil {
		if err := s.ResumeAdmission(); err != nil {
			return err
		}
	}
	s.draining = false
	s.drainReopenable = false
	s.notifyReceipts()
	_ = s.refreshRecovery()
	// A check a drain cancelled before it started recorded nothing; its retry
	// fell inside the drain. Start a pass now so it is not left unclosed.
	s.wakeRecovery()
	return nil
}

func (s *Server) admitOperation(req Request, principal Principal, operation Operation) (func(), *Receipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.draining && !operation.Beside {
		return nil, nil, errors.New("space controller is in maintenance; start the space to reopen it")
	}
	if operation.Mutates && s.nativeStorageFailure != nil {
		return nil, nil, fmt.Errorf("native storage identity is unavailable: %w", s.nativeStorageFailure)
	}
	if !operation.Mutates {
		if s.ReadFinished == nil {
			return func() {}, nil, nil
		}
		var once sync.Once
		return func() { once.Do(func() { s.ReadFinished(req.Method) }) }, nil, nil
	}
	r, err := s.beginExecution(req, principal, operation.EffectGated)
	if err != nil {
		return nil, nil, err
	}
	if s.chatActivity != nil {
		s.executions[r.ID].activityAdmitted = s.chatActivity.finished
	}
	if s.backgroundCancel != nil {
		s.backgroundCancel() // admitted mutations take priority over GC
	}
	if s.active == 0 {
		s.idle = make(chan struct{})
	}
	s.active++
	var once sync.Once
	release := func() {
		once.Do(func() {
			s.mu.Lock()
			s.active--
			if s.active == 0 {
				close(s.idle)
			}
			s.mu.Unlock()
			if s.MutationFinished != nil {
				s.MutationFinished(req.Method)
			}
		})
	}
	return release, r, nil
}

func (s *Server) check(ctx context.Context, p Principal) error {
	if p.Trigger() {
		proof := TriggerProofFrom(ctx)
		if proof == nil || proof.Invocation == "" || proof.Principal() != p ||
			proof.DiskID != s.DiskID || proof.Generation != s.Hello.Generation || proof.Space != s.Hello.Space {
			return TriggerInvocationUnavailable
		}
	}

	if s.CheckPrincipal != nil {
		return s.CheckPrincipal(ctx, p)
	}
	if !p.Admin() {
		return errors.New("operator endpoint validation is unavailable")
	}
	return nil
}

// ServeConn accepts one request per connection. The principal comes from the
// listener provisioned by infrastructure, never from wire input.
func (s *Server) ServeConn(parent context.Context, conn net.Conn, principal Principal) {
	defer func() { _ = conn.Close() }()
	// connCtx is the public client's lifetime. An admitted worker runs under
	// a separate execution context so an owned setup can outlive its client.
	connCtx, cancelConn := context.WithCancel(parent)
	defer cancelConn()
	closed := make(chan struct{})
	defer close(closed)
	go func() {
		select {
		case <-connCtx.Done():
			_ = conn.Close()
		case <-closed:
		}
	}()
	wire := NewWire(conn, conn)
	// Each single wait of the opening exchange has its own fail-safe: a slow
	// client finishes, a silent one is dropped. An exit frame written here
	// gets the same bound.
	readFrame := func() (Frame, error) {
		_ = conn.SetReadDeadline(time.Now().Add(controllerFailSafe))
		return wire.Read()
	}
	writeFrame := func(f Frame) error {
		_ = conn.SetWriteDeadline(time.Now().Add(controllerFailSafe))
		return wire.Write(f)
	}
	fail := func(err error) {
		exit := Frame{Type: "exit", Status: 2, Error: err.Error()}
		if principal.Trigger() {
			exit.TriggerRefusal = TriggerRefusalFrom(err)
		}
		_ = writeFrame(exit)
	}
	frame, err := readFrame()
	if err != nil {
		return
	}
	if frame.Type != "hello" || frame.Hello == nil {
		fail(errors.New("controller handshake required"))
		return
	}
	if err := MatchHello(*frame.Hello, s.Hello); err != nil {
		fail(err)
		return
	}
	if err := s.check(connCtx, principal); err != nil {
		fail(err)
		return
	}
	if err := writeFrame(Frame{Type: "hello", Hello: &s.Hello}); err != nil {
		return
	}
	frame, err = readFrame()
	if err != nil {
		return
	}
	if frame.Type != "request" || frame.Request == nil {
		fail(errors.New("controller request required"))
		return
	}
	req := *frame.Request
	if err := req.Validate(); err != nil {
		fail(err)
		return
	}
	if req.Space != s.Hello.Space {
		fail(errors.New("request targets a different space"))
		return
	}
	if principal.Trigger() {
		if strings.HasPrefix(req.Method, "control.") && req.Method != "control.status" {
			fail(errors.New("saved triggers can only read their own operation receipts"))
			return
		}
		if err := s.check(connCtx, principal); err != nil {
			fail(err)
			return
		}
	}
	_ = conn.SetDeadline(time.Time{})
	// Control methods cannot execute arbitrary workers.
	switch req.Method {
	case "control.ping":
		if !principal.Admin() {
			fail(errors.New("box operator cannot query controller administration"))
			return
		}
		s.mu.Lock()
		drained := s.draining
		receiptFailure := s.receiptFailure
		nativeFailure := s.nativeStorageFailure
		s.mu.Unlock()
		if nativeFailure != nil {
			_ = wire.Write(Frame{Type: "stderr", Data: []byte(fmt.Sprintf("Native storage identity is unavailable: %v\n", nativeFailure))})
		}
		// A read-only controller is serving: reads work and it reconciles
		// its receipt storage by itself. Restarting it is never required.
		if receiptFailure != nil && !drained {
			_ = wire.Write(Frame{Type: "stderr", Data: []byte(fmt.Sprintf("Space %s controller is recording operations in memory until receipt storage recovers: %v\n", s.Hello.Space, receiptFailure))})
		}
		if drained {
			fail(errors.New(InMaintenance))
			return
		}
		if values := req.Flags[StorageWarningFlag]; len(values) == 1 && values[0] == "true" && s.StorageWarning != nil {
			raw, _ := json.Marshal(s.StorageWarning())
			_ = wire.Write(Frame{Type: "stdout", Data: raw})
		}
		_ = wire.Write(Frame{Type: "exit"})
		return
	case "control.resume":
		if !principal.Admin() {
			fail(errors.New("box operator cannot resume a space"))
			return
		}
		if err := s.Resume(); err != nil {
			fail(err)
			return
		}
		_ = wire.Write(Frame{Type: "exit"})
		return
	case "control.drain":
		if !principal.Admin() {
			fail(errors.New("box operator cannot drain a space"))
			return
		}
		// The drain is its caller's wait and has no bound of its own. The
		// client sends nothing after this request (methodHasInput), so a
		// frame or EOF here is the client leaving: Ctrl+C or its own budget.
		go func() {
			_, _ = wire.Read()
			cancelConn()
		}()
		if err := s.Drain(connCtx); err != nil {
			fail(err)
			return
		}
		_ = wire.Write(Frame{Type: "exit"})
		return
	case "control.receipts":
		if !principal.Admin() {
			fail(errors.New("only host administration can list operation receipts"))
			return
		}
		s.mu.Lock()
		all, summary, historyErr := s.receiptList(true)
		s.mu.Unlock()
		raw, _ := json.Marshal(all)
		_ = wire.Write(Frame{Type: "stdout", Data: append(raw, '\n')})
		if summary != "" {
			_ = wire.Write(Frame{Type: "stderr", Data: []byte(summary)})
		}
		if historyErr != nil {
			fail(fmt.Errorf("durable operation history is unavailable; only known memory records are shown: %w", historyErr))
			return
		}
		_ = wire.Write(Frame{Type: "exit"})
		return
	case "control.receipts.watch":
		// The handshake checked an operator box's live grant; the request is
		// for this space. Both the host and that box watch its activity.
		s.watchReceipts(connCtx, cancelConn, wire)
		return

	case "control.status":
		var query struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(req.Payload, &query); err != nil {
			fail(errors.New("invalid outcome query"))
			return
		}
		s.mu.Lock()
		view, err := s.operationView(query.ID, principal)
		s.mu.Unlock()
		if err != nil {
			fail(err)
			return
		}
		raw, _ := json.Marshal(view)
		_ = wire.Write(Frame{Type: "stdout", Data: append(raw, '\n')})
		if view.NotStored {
			text := "No result was recorded for the later execution under this ID; its result is in the controller log. Any historical record shown is an earlier, unrelated use of the ID.\n"
			if view.Source == "history-only" {
				text = "Only earlier, unrelated history is available for this ID; no current result is available to this principal.\n"
			} else if view.State == "pending" {
				text = "This live execution uses an ID with earlier, unrelated history; its receipt stays in memory and will not replace that history.\n"
			}
			_ = wire.Write(Frame{Type: "stderr", Data: []byte(text)})
		} else if principal.Admin() {
			if text := s.explainOutcome(view.Receipt); text != "" {
				_ = wire.Write(Frame{Type: "stderr", Data: []byte(text)})
			}
		}
		_ = wire.Write(Frame{Type: "exit"})
		return

	}
	if err := Authorize(principal, req, s.Hello.Space, s.Operations); err != nil {
		fail(err)
		return
	}
	if req.Method == "box.attach" && (len(req.Flags["exec"]) != 0 || len(req.Flags["interactive"]) != 0) {
		fail(errors.New("exec attachment must use the dedicated controller request"))
		return
	}
	operation := s.Operations[req.Method]
	release, receipt, err := s.admitOperation(req, principal, operation)
	if err != nil {
		fail(err)
		return
	}
	if receipt != nil {
		s.linkTriggerChild(TriggerProofFrom(parent), *receipt)
	}
	lifecycle := s.lifecycleFacts(req.ID)
	var captures []agyCapture
	releaseAgyCaptures := func() {
		for _, capture := range captures {
			s.CaptureAgy(capture.install, capture.run)
		}
		captures = nil
	}
	defer func() {
		release()
		lifecycle.release()
		releaseAgyCaptures()
	}()
	switch req.Method {
	case ExecAttachMethod, ExecListMethod, execMirrorMethod:
		s.serveExecControl(connCtx, conn, wire, principal, req)
		return
	}
	// The worker follows execCtx only. Before an owned setup is authorized,
	// and for every other operation, the client's departure cancels it.
	execCtx, cancelExec := context.WithCancel(parent)
	defer cancelExec()
	output := &clientOutput{onDetach: cancelConn}
	var exec *execRun
	var execPayload func(Frame) error
	if req.Method == "box.exec" && req.ExecMirror {
		exec = s.execs.prepare(connCtx, req, principal)
		if exec != nil {
			defer s.execs.remove(exec)
			defer exec.finish(Frame{Type: "exit", Status: 2, State: "interrupted", Error: "exec ended without a final result"})
			_ = wire.Write(Frame{Type: "exec-offer", ExecID: exec.info.ID, ExecToken: exec.token})
		}
		execPayload = func(f Frame) error {
			switch f.Type {
			case "exec-start":
				if exec != nil && f.ExecTarget != nil {
					exec.start(*f.ExecTarget, f.PTY, Size{f.Cols, f.Rows})
				}
				if !f.PTY {
					return nil
				}
				f = Frame{Type: "exec-size", Cols: f.Cols, Rows: f.Rows}
			case "exec-diagnostic":
				f.Type = "stderr"
				if req.Terminal {
					f.Type = "stdout"
					f.Data = bytes.ReplaceAll(f.Data, []byte("\n"), []byte("\r\n"))
				}
			case "exec-out", "exec-err", "exec-size":
			default:
				return errors.New("invalid worker exec payload")
			}
			return wire.Write(f)
		}
	}
	owner := newSetupOwner(operation.OwnedSetup, connCtx, cancelExec, output)
	go func() {
		select {
		case <-connCtx.Done():
			owner.detach()
		case <-closed:
		}
	}()
	input, inputWriter := io.Pipe()
	defer func() { _ = input.Close() }()
	defer func() { _ = inputWriter.Close() }()
	var view, viewWorker *os.File
	var viewIncoming chan Frame
	if req.View {
		view, viewWorker, err = termio.ViewPair()
		if err != nil {
			fail(err)
			return
		}
		defer func() { _ = view.Close() }()
		defer func() { _ = viewWorker.Close() }()
		viewIncoming = make(chan Frame, 8)
		go func() { <-execCtx.Done(); _ = view.Close(); _ = viewWorker.Close() }()
		go func() {
			// An owned setup holds client input until handoff; a detached
			// client's queued bytes are discarded.
			select {
			case <-owner.released:
			case <-connCtx.Done():
				return
			}
			for {
				select {
				case <-connCtx.Done():
					return
				case f := <-viewIncoming:
					if err := writeAll(view, f.Data); err != nil {
						cancelConn()
						return
					}
					if err := wire.Write(Frame{Type: "view-ready"}); err != nil {
						cancelConn()
						return
					}
				}
			}
		}()
	}
	sizes := make(chan Size, 1)
	signals := make(chan int, 4)
	incoming := make(chan Frame, 9) // eight credited data frames plus EOF
	go func() {
		<-connCtx.Done()
		_ = inputWriter.CloseWithError(connCtx.Err())
	}()
	go func() {
		select {
		case <-owner.released:
		case <-connCtx.Done():
			return
		}
		for {
			select {
			case <-connCtx.Done():
				return
			case f := <-incoming:
				if f.Type == "eof" {
					_ = inputWriter.Close()
					return
				}
				if _, err := inputWriter.Write(f.Data); err != nil {
					return
				}
				if err := wire.Write(Frame{Type: "input-ready"}); err != nil {
					cancelConn()
					return
				}
			}
		}
	}()
	// Bound unread stdin without allowing it to block cancellation or resize.
	// A client flooding input to a command that never reads it is disconnected.
	// Malformed frames detach the client; only the owner decides the worker.
	go func() {
		defer cancelConn()
		for {
			f, err := wire.Read()
			if err != nil {
				return
			}
			switch f.Type {
			case "exec-mirror-unavailable":
				if exec == nil {
					return
				}
				exec.mirrorUnavailable()
			case "view-input":
				if !req.View || len(f.Data) > 32768 {
					return
				}
				select {
				case viewIncoming <- f:
				default:
					return
				}
			case "stdin", "eof":
				if len(f.Data) > 65536 {
					return
				}
				select {
				case incoming <- f:
				default:
					return
				}
			case "resize":
				select {
				case <-sizes:
				default:
				}
				select {
				case sizes <- Size{f.Cols, f.Rows}:
				default:
				}
			case "signal":
				if f.Signal != 1 && f.Signal != 2 && f.Signal != 3 && f.Signal != 15 {
					return
				}
				if forward, owned := owner.signal(f.Signal); !forward {
					// Before handoff a signal ends the client, never the setup.
					_ = wire.Write(Frame{Type: "detached", Signal: f.Signal, Owned: owned})
					return
				}
				select {
				case signals <- f.Signal:
				default:
				}
			case "cancel":
				return
			default:
				return
			}
		}
	}()
	var recordLifecycle LifecycleRecorder
	if s.Lifecycle != nil {
		recordLifecycle = lifecycle.record
	}
	setupDone := func() error {
		attached, err := owner.handoff(func() error {
			if receipt == nil || !setupThenAttach(req.Method) {
				return nil
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.nativeStorageFailure != nil {
				return &EffectsUncertain{Cause: s.nativeStorageFailure}
			}
			if e := s.executions[receipt.ID]; e == nil || e.receipt != receipt || e.settled {
				return errors.New("original live setup receipt is unavailable")
			}
			receipt.SetupComplete = true
			err := s.persistExecution(*receipt, false)
			s.record(*receipt, err, false, false, "")
			if err != nil {
				return err
			}
			s.notifyReceipts()
			return nil
		})
		if err != nil {
			cancelExec()
		}
		release()
		if err == nil {
			lifecycle.release()
			releaseAgyCaptures()
			if !attached {
				err = ErrClientDetached
			}
		} else {
			lifecycle.facts = nil
		}
		return err
	}
	var viewDone chan struct{}
	if req.View {
		viewDone = make(chan struct{})
		go func() {
			defer close(viewDone)
			_, _ = io.Copy(clientSink{frameWriter{wire, "view"}, output}, view)
		}()
	}
	var imageProgressOutput *imageProgress
	defer func() { imageProgressOutput.finish() }()
	var beginEffects func(context.Context, EffectIntent) error
	if receipt != nil && operation.EffectGated {
		beginEffects = func(effectCtx context.Context, intent EffectIntent) error {
			beforeEffectGate(connCtx)
			scope := intent.Scope
			if receipt.ProofVersion == 0 {
				scope = nil // a legacy receipt's footprint is the whole space
			}
			// Waiting happens outside the setup owner, so a departing client
			// still cancels a gate that has not been granted. A stop beside
			// other operations never waits for them.
			if !operation.Beside {
				if err := s.awaitReservations(effectCtx, receipt.ID, scope); err != nil {
					return err
				}
			}
			err := owner.authorize(effectCtx, func() error {
				s.mu.Lock()
				defer s.mu.Unlock()
				if s.nativeStorageFailure != nil {
					return &EffectsUncertain{Cause: s.nativeStorageFailure}
				}
				if e := s.executions[receipt.ID]; e == nil || e.receipt != receipt || e.settled {
					return errors.New("original live effect receipt is unavailable")
				}
				if receipt.EffectPhase != EffectWaiting {
					return errors.New("operation effects were already authorized")
				}
				if intent.Scope != nil && !intent.Scope.Global {
					if err := operation.Footprint.allows(intent.Scope.Writes); err != nil {
						return err
					}
				}
				// The second, authoritative check: a hold created while this
				// worker waited for its lock still refuses an intersecting
				// effect.
				current := s.loadHolds(receipt.ID)
				if operation.Beside {
					current = current.unresolvedOnly()
				}
				if resources, held, _ := current.conflict(scope); len(held) != 0 {
					return heldError(s.Hello.Space, principal.Admin(), resources, held)
				}
				next := *receipt
				// Scope and verifier are durable in the same update that
				// grants permission; a legacy receipt records neither.
				if next.ProofVersion > 0 {
					next.Scope, next.Verifier = intent.Scope, intent.Verifier
					next.ProofVersion = intent.Scope.proofVersion()
				}
				next.EffectPhase = EffectStarted
				if err := s.persistExecution(next, false); err != nil {
					// Invalid live ownership denies permission; recording
					// failures are retained by persistExecution and do not reach here.
					s.record(*receipt, err, false, false, "")
					return err
				}
				*receipt = next
				return nil
			})
			if err == nil {
				beforeEffectPermit(connCtx)
			}
			return err
		}
	}
	var evidence EffectRecorder
	if receipt != nil {
		evidence = &receiptEvidence{server: s, receipt: receipt, footprint: operation.Footprint, admin: principal.Admin()}
	}
	// Each execution owns its interests until its apply/worker ends.
	pins := map[string]*RetainedImage{}
	lastImageDigest := ""
	defer func() {
		for _, p := range pins {
			p.Release()
		}
	}()
	defer s.clearAdvisory(req.ID)
	advisoryCall := func(ctx context.Context, n AdvisoryNotice) (AdvisoryReply, error) {
		if n.Action == "chat-access-progress" {
			return AdvisoryReply{}, s.recordChatAccessProgress(receipt, n.ChatAccess)
		}
		if n.Action == "exec-list" && req.Method == "box.session" && len(req.Args) == 1 {
			return AdvisoryReply{Execs: s.execs.list(req.Args[0], n.ExecTarget)}, nil
		}
		reply, err := s.advisory(ctx, req, n)
		if n.Action == "acquired" && lastImageDigest != "" {
			s.mu.Lock()
			if s.lockHolder != nil && s.lockHolder.owner == req.ID {
				s.lockHolder.summary = boundedImageSummary(s.lockHolder.summary, PinnedImage{Digest: lastImageDigest})
			}
			s.mu.Unlock()
		}
		return reply, err
	}
	var imageInterrupted *ImageInterrupted
	var imagePublicationError error
	imageCall := func(ctx context.Context, r ImageRequest) (ImageReply, error) {
		if r.Agy != nil {
			if s.Agy == nil {
				return ImageReply{}, nil
			}
			target := *r.Agy
			switch r.Action {
			case "agy-selection":
				installed, models := s.Agy.Selection(target)
				// The account can sign in after the installation's listing.
				if run := r.AgyRun; s.CaptureAgy != nil && len(models) == 0 && installed.Version != "" &&
					run != nil && run.ID == installed.Container && run.StartedAt != "" &&
					s.firstAgyReport(agyCapture{install: installed, run: *run}) {
					s.CaptureAgy(installed, *run)
				}
				return ImageReply{Agy: &installed, AgyCatalog: models}, nil
			case "agy-forget-account":
				if req.Method != "account.destroy" || !operation.Mutates {
					return ImageReply{}, errors.New("retiring agy catalogs requires account destroy")
				}
				if err := layout.ValidateName("account", target.Account); err != nil {
					return ImageReply{}, err
				}
				return ImageReply{}, s.Agy.ForgetAccount(target.Account)
			case "agy-install":
				if !operation.Mutates {
					return ImageReply{}, errors.New("agy installation requires a mutation")
				}
				if err := layout.ValidateName("box", target.Box); err != nil {
					return ImageReply{}, err
				}
				installed, err := s.Agy.Install(target)
				if err != nil {
					return ImageReply{}, err
				}
				if run := r.AgyRun; s.CaptureAgy != nil && installed.Version != "" &&
					run != nil && run.ID == installed.Container && run.StartedAt != "" {
					captures = append(captures, agyCapture{install: installed, run: *run})
				}
				return ImageReply{Agy: &installed}, nil
			default:
				return ImageReply{}, errors.New("unknown agy model selection action")
			}
		}
		if s.Images == nil {
			return ImageReply{}, errors.New("controller image jobs unavailable")
		}
		service, ok := s.Images.backend.(ImageService)
		if !ok {
			return ImageReply{}, errors.New("controller image service unavailable")
		}
		switch r.Action {
		case "prepared":
			// The driver calls this only outside native apply guards. Draining here
			// must never migrate into BeginEffects, which runs while guards are held.
			imageProgressOutput.prepared()
			imageProgressOutput = nil
			return ImageReply{}, nil
		case "preparing":
			if err := ValidatePublicImageReference(r.Reference); err != nil {
				return ImageReply{}, err
			}
			if r.Box != "" {
				if err := layout.ValidateName("box", r.Box); err != nil {
					return ImageReply{}, err
				}
			}
			features, err := progressFeatures(r.Features, r.MoreFeatures)
			if err != nil {
				return ImageReply{}, err
			}
			if imageProgressOutput == nil {
				imageProgressOutput = newImageProgress(connCtx, clientSink{frameWriter{wire, "log"}, output})
			}
			image := r.Reference + features
			description, subject := r.Reference, "Image "+r.Reference
			if r.Box != "" {
				description += " for box " + r.Box
				subject = "Image for box " + r.Box
			}
			description += features
			imageProgressOutput.preparing(description, image, subject, features)
			return ImageReply{}, nil
		case "check-desired":
			resource := Resource{Kind: ResourceImages, Name: r.Reference}
			if err := resource.validate(); err != nil {
				return ImageReply{}, err
			}
			scope := &Scope{Reads: []Resource{resource}}
			if req.Method == "image.pull" || req.Method == "image.refresh" {
				scope = &Scope{Writes: []Resource{{Kind: ResourceImages}}}
			}
			s.mu.Lock()
			h := s.loadHolds(req.ID)
			var err error
			if resources, held, _ := h.conflict(scope); len(held) != 0 {
				err = heldError(s.Hello.Space, principal.Admin(), resources, held)
			}
			s.mu.Unlock()
			return ImageReply{}, err
		case "resolve-local":
			return s.localImageRead(ctx, owner, r, nil)
		case "resolve":
			resolve := service.Resolve
			if r.Remote {
				resolve = service.ResolveRemote
			}
			d, p, e := resolve(ctx, r.Reference)
			return ImageReply{Digest: d, Platform: p}, e
		case "acquire":
			s.mu.Lock()
			canPrepare := receipt != nil && receipt.EffectPhase == EffectWaiting
			s.mu.Unlock()
			if !canPrepare {
				return ImageReply{}, errors.New("image preparation must precede apply")
			}
			progress := imageProgressOutput
			p, e := s.Images.acquireWithProgress(ctx, r.Recipe, summaryForRequest(req), func(wait ImageWait) {
				progress.note(strings.TrimRight(wait.String(), "\n"))
			}, progress)
			if e != nil {
				var interrupted *ImageInterrupted
				if errors.As(e, &interrupted) && interrupted.Retryable {
					imageInterrupted = interrupted
				}
				return ImageReply{}, e
			}
			pins[p.JobID] = p
			lastImageDigest = p.Digest
			return ImageReply{Pin: p.PinnedImage}, nil
		case "validate":
			p := pins[r.JobID]
			if p == nil {
				return ImageReply{}, errors.New("execution does not own this image")
			}
			return s.localImageRead(ctx, owner, r, p)
		case "publish":
			p := pins[r.JobID]
			if p == nil {
				return ImageReply{}, errors.New("execution does not own this image")
			}
			s.mu.Lock()
			allowed := receipt != nil && receipt.EffectPhase == EffectStarted && receipt.Completion == nil
			if allowed {
				allowed = receipt.Scope == nil || receipt.Scope.Global || containsResource(receipt.Scope.Writes, Resource{Kind: ResourceImages, Name: r.Reference})
			}
			s.mu.Unlock()
			if !allowed {
				return ImageReply{}, errors.New("image publication lacks apply permission")
			}
			if err := service.Publish(ctx, p.PinnedImage, r.Reference); err != nil {
				imagePublicationError = &EffectsUncertain{Cause: err}
				return ImageReply{}, imagePublicationError
			}
			return ImageReply{}, nil
		default:
			return ImageReply{}, errors.New("unsupported private image operation")
		}
	}
	nativeNonces := s.newNativeNonceOwner(execCtx, principal, req, receipt, operation)
	defer nativeNonces.close()
	var nativeNonceCall NativeNonceCall
	var operatorRetire OperatorRetireCall
	var pidAnchor WorkerPIDAnchor
	var pidAnchorCheck func(context.Context, string) error
	var workerHandoff workerHandoffOwner
	if nativeNonces != nil {
		nativeNonceCall = nativeNonces.allocate
		operatorRetire = func(ctx context.Context, box, incarnation string) error {
			return nativeNonces.retireOperatorListener(ctx, box, incarnation, conn, nil)
		}
		pidAnchor = nativeNonces.pidAnchor
		workerHandoff = newNativeWorkerHandoffOwner(nativeNonces)
		if workerHandoff != nil {
			defer func() { _ = workerHandoff.Close() }()
			pidAnchorCheck = workerHandoff.CheckPIDAnchor
		} else {
			pidAnchorCheck = func(context.Context, string) error { return errors.New("original worker handoff unavailable") }
		}
	}
	// Only a cancellation that preceded the worker's exit interrupts its known
	// result. A client that leaves while the finished output is still being
	// delivered cancels the connection afterwards and changes nothing.
	workerExited, cancelledBeforeExit := false, false
	status, runErr := s.Execute(execCtx, principal, req, Streams{
		WorkerHandoff: workerHandoff,
		ExecPayload:   execPayload,
		In:            input, Out: clientSink{frameWriter{wire, "stdout"}, output}, Err: clientSink{frameWriter{wire, "stderr"}, output},
		Log:    frameLog{clientSink{frameWriter{wire, "log"}, output}},
		Resize: sizes, Signals: signals, Release: setupDone, View: viewWorker,
		BeginEffects: beginEffects, RecordEvidence: evidence, RecordLifecycle: recordLifecycle, Image: imageCall, Advisory: advisoryCall, NativeNonce: nativeNonceCall, OperatorRetire: operatorRetire,
		PIDAnchor: pidAnchor, PIDAnchorCheck: pidAnchorCheck,
		DrainDeadline: func(t time.Time) { _ = conn.SetWriteDeadline(t) },
		Exited: func() {
			workerExited, cancelledBeforeExit = true, execCtx.Err() != nil
			if exec != nil {
				s.execs.remove(exec)
			}
		},
	})
	if exec != nil {
		s.execs.remove(exec)
	}
	// The output joins have ended. Give the client the final byte boundary
	// while the usual receipt is finalized. Neither side waits on the mirror.
	if exec != nil && connCtx.Err() == nil {
		_ = wire.Write(Frame{Type: "exec-end"})
	}
	nativeNonces.close() // actual Execute/RunWorker has ended: no retained allocation grant
	imageProgressOutput.finish()
	imageProgressOutput = nil
	if req.View {
		_ = viewWorker.Close()
		<-viewDone
	}
	if imagePublicationError != nil {
		runErr = errors.Join(runErr, imagePublicationError)
	}
	if runErr != nil && status == 0 {
		status = 2
	}
	if receipt != nil {
		detached, signal := owner.outcome()
		s.mu.Lock()
		receipt.Status, receipt.Finished = status, time.Now().UTC()
		receipt.State = "complete"
		receipt.ClientDetached = detached
		if signal != 0 {
			receipt.DetachSignal = SignalName(signal)
		}
		// The execution outcome decides; a departed client alone never does.
		var interrupted *WorkerInterrupted
		var uncertain *EffectsUncertain
		if imagePublicationError != nil {
			// A lost publication reply makes any recorded completion uncertain.
			// The live receipt is read under s.mu, so it is cleared under it.
			receipt.Completion = nil
		}
		if errors.Is(runErr, errUncertainAfterCompletion) {
			// A contradicted checkpoint proves nothing.
			receipt.Completion = nil
		}
		cancelled := execCtx.Err() != nil
		if workerExited {
			cancelled = cancelledBeforeExit
		}
		lostResult := cancelled || errors.As(runErr, &interrupted) || errors.As(runErr, &uncertain)
		if lostResult {
			receipt.interrupt()
		}

		live := s.executions[receipt.ID]
		saveErr := s.persistExecution(*receipt, true)
		s.record(*receipt, saveErr, true, false, "")
		if saveErr == nil && receipt.State != "uncertain" {
			_ = s.refreshRecovery()
		}
		if receipt.State == "interrupted" {
			s.wakeRecovery()
		}
		s.notifyReceipts()
		if live != nil {
			s.finishChatActivity(*receipt, live.activityAdmitted, lostResult, saveErr == nil)
		}
		// Late publication/checking may update the memory record after its
		// worker ends. The reply uses this finalization snapshot, never that
		// concurrently maintained live pointer.
		finalSnapshot := *receipt
		receipt = &finalSnapshot
		s.mu.Unlock()
		if saveErr != nil {
			fail(fmt.Errorf("operation %s ended but its receipt could not be flushed: %w", req.ID, saveErr))
			return
		}
	}
	exit := Frame{Type: "exit", Status: status}
	if receipt != nil && (receipt.State == "interrupted" || receipt.State == "uncertain" || receipt.State == "command-uncertain") {
		exit.State = receipt.State
		if status == 0 {
			status = 2
			exit.Status = status
		}
		exit.Error = receipt.interruptionText(s.Hello.Space)
		if runErr != nil {
			exit.Error += "; " + runErr.Error()
		}
	}
	if imageInterrupted != nil && receipt != nil && receipt.EffectPhase == EffectWaiting && (receipt.State == "complete" || receipt.Recovery != nil && receipt.Recovery.Disposition == DispositionNotApplied) && execCtx.Err() == nil {
		exit.ImageRetryJob = imageInterrupted.JobID
	}
	if runErr != nil && exit.Error == "" {
		exit.Error = runErr.Error()
		if principal.Trigger() {
			exit.TriggerRefusal = TriggerRefusalFrom(runErr)
		}
	}

	if exec != nil {
		exec.finish(exit)
	}
	_ = writeFrame(exit)
}

// receiptEvidence extends one admitted receipt after its effect permission.
// Each update is durable before the worker is acknowledged; a failed flush
// is a receipt-storage failure and the worker must not perform
// the effect it announced.
type receiptEvidence struct {
	server    *Server
	receipt   *Receipt
	footprint Footprint
	admin     bool
}

func (e *receiptEvidence) update(change func(*Receipt) error) error {
	s := e.server
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nativeStorageFailure != nil {
		return &EffectsUncertain{Cause: s.nativeStorageFailure}
	}
	if live := s.executions[e.receipt.ID]; live == nil || live.receipt != e.receipt || live.settled {
		return errors.New("original live evidence receipt is unavailable")
	}
	if e.receipt.ProofVersion == 0 || e.receipt.EffectPhase == EffectWaiting || e.receipt.Completion != nil {
		return errors.New("operation evidence is recorded only after permission and before completion")
	}
	next := *e.receipt
	next.Scope = cloneScope(next.Scope)
	next.Proofs = append([]Proof(nil), next.Proofs...)
	if err := change(&next); err != nil {
		return err
	}
	if err := next.validateEvidence(); err != nil {
		return err
	}
	if err := s.persistExecution(next, false); err != nil {
		s.record(*e.receipt, err, false, false, "")
		return err
	}
	s.record(next, nil, false, false, "")
	*e.receipt = next
	s.notifyReceipts()
	return nil
}

func (e *receiptEvidence) ExpandEffects(_ context.Context, writes []Resource) error {
	return e.update(func(r *Receipt) error {
		if len(writes) == 0 {
			return errors.New("an operation scope expansion names no resource")
		}
		if err := e.footprint.allows(writes); err != nil {
			return err
		}
		if r.Scope == nil || r.Scope.Global {
			return nil // already the whole space
		}
		current := e.server.loadHolds(r.ID)
		if resources, held, _ := current.conflict(&Scope{Writes: writes}); len(held) != 0 {
			return heldError(e.server.Hello.Space, e.admin, resources, held)
		}
		for _, w := range writes {
			if err := w.validate(); err != nil {
				return err
			}
			if !containsResource(r.Scope.Writes, w) {
				r.Scope.Writes = append(r.Scope.Writes, w)
			}
		}
		if version := r.Scope.proofVersion(); version > r.ProofVersion {
			if len(r.Proofs) != 0 {
				return errors.New("cannot change a document proof schema after recording proofs")
			}
			r.ProofVersion = version
		}
		return nil
	})
}

func (e *receiptEvidence) RecordDocument(_ context.Context, d DocumentIntent) error {
	return e.update(func(r *Receipt) error {
		if err := d.validate(r.Verifier); err != nil {
			return err
		}
		key := e.server.RecoveryKey
		if key == nil {
			return errors.New("controller recovery key is unavailable")
		}
		if len(r.Proofs) >= maxProofs {
			return errors.New("operation proofs exceed their limit")
		}
		r.Proofs = append(r.Proofs, key.proofVersion(r.ProofVersion, r.DiskID, r.ID, r.Verifier, d))
		return nil
	})
}

func (e *receiptEvidence) CompleteEffects(_ context.Context, status int) error {
	return e.update(func(r *Receipt) error {
		r.Completion = &Completion{Status: status, At: time.Now().UTC()}
		return nil
	})
}

func cloneScope(s *Scope) *Scope {
	if s == nil {
		return nil
	}
	return &Scope{Global: s.Global, Writes: append([]Resource(nil), s.Writes...), Reads: append([]Resource(nil), s.Reads...)}
}

func containsResource(list []Resource, r Resource) bool {
	for _, item := range list {
		if item == r {
			return true
		}
	}
	return false
}

// Test seams around the effect gate; production leaves them empty.
var (
	beforeEffectGate   = func(context.Context) {}
	beforeEffectPermit = func(context.Context) {}
)

func setupThenAttach(method string) bool {
	return ManagedSessionMethod(method) || method == "chat.stream"
}

// ManagedSessionMethod identifies setup operations that may attach to a holder.
func ManagedSessionMethod(method string) bool {
	switch method {
	case "box.create", "box.copy", "box.start", "box.restart", "box.recreate", "box.attach":
		return true
	default:
		return false
	}
}

type frameWriter struct {
	wire *Wire
	kind string
}

func (w frameWriter) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		n := min(len(p), 32768)
		if err := w.wire.Write(Frame{Type: w.kind, Data: p[:n]}); err != nil {
			return total, err
		}
		total += n
		p = p[n:]
	}
	return total, nil
}

// Listen creates a socket in an infrastructure-owned directory. Removing only
// an old socket is safe after the controller's singleton lock is acquired.
func Listen(path string, mode os.FileMode) (net.Listener, error) {
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("controller endpoint path is not a socket")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, mode); err != nil {
		_ = listener.Close()
		return nil, err
	}
	return listener, nil
}
