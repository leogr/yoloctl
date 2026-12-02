package controller

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// watchSink receives one watch frame per stdout frame. With hold set, its
// first write waits until hold is closed: the client stops reading, so the
// controller's next write blocks.
type watchSink struct {
	frames chan ReceiptWatchFrame
	hold   chan struct{}
	held   atomic.Bool
}

func newWatchSink() *watchSink { return &watchSink{frames: make(chan ReceiptWatchFrame, 64)} }

func (w *watchSink) Write(p []byte) (int, error) {
	var frame ReceiptWatchFrame
	if err := json.Unmarshal(p, &frame); err != nil {
		return 0, err
	}
	w.frames <- frame
	if w.hold != nil && !w.held.Swap(true) {
		<-w.hold
	}
	return len(p), nil
}

type watchConn struct {
	client net.Conn
	served chan struct{}
	called chan error
	// writes receives one value as each controller write begins.
	writes chan struct{}
}

// observedConn reports each write the controller begins on its side.
type observedConn struct {
	net.Conn
	writes chan struct{}
}

func (c observedConn) Write(p []byte) (int, error) {
	select {
	case c.writes <- struct{}{}:
	default:
	}
	return c.Conn.Write(p)
}

func startWatch(t *testing.T, s *Server, p Principal, sink *watchSink) *watchConn {
	t.Helper()
	left, right := net.Pipe()
	ctx, cancel := context.WithCancel(t.Context())
	w := &watchConn{client: left, served: make(chan struct{}), called: make(chan error, 1), writes: make(chan struct{}, 64)}
	go func() { s.ServeConn(ctx, observedConn{right, w.writes}, p); close(w.served) }()
	go func() {
		w.called <- Call(ctx, left, hello(), request("control.receipts.watch"), ClientIO{Out: sink, Err: io.Discard})
	}()
	t.Cleanup(func() {
		cancel()
		_ = left.Close()
		<-w.served
	})
	return w
}

// nextFrame reads frames until one satisfies want.
func nextFrame(t *testing.T, sink *watchSink, what string, want func(ReceiptWatchFrame) bool) ReceiptWatchFrame {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case f := <-sink.frames:
			if want(f) {
				return f
			}
		case <-deadline:
			t.Fatal("no watch frame:", what)
			return ReceiptWatchFrame{}
		}
	}
}

// watchIdle returns once the watch has taken its frame after the last change
// and waits for the next one: a change made now wakes it only through its
// own signal, never through a wake still pending from an earlier change.
func watchIdle(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		s.mu.Lock()
		waiting := s.changed != nil
		s.mu.Unlock()
		if waiting {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the watch never went back to waiting")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func watched(f ReceiptWatchFrame, id string) (WatchedOperation, bool) {
	for _, op := range f.Operations {
		if op.ID == id {
			return op, true
		}
	}
	return WatchedOperation{}, false
}

// gatedStarts runs each box.start through two barriers: before it asks for
// effect permission, and after it has it.
type gatedStarts struct{ before, after map[string]chan struct{} }

func newGatedStarts(s *Server, ids ...string) gatedStarts {
	g := gatedStarts{before: map[string]chan struct{}{}, after: map[string]chan struct{}{}}
	for _, id := range ids {
		g.before[id], g.after[id] = make(chan struct{}), make(chan struct{})
	}
	s.Execute = func(ctx context.Context, _ Principal, req Request, streams Streams) (int, error) {
		<-g.before[req.ID]
		if err := streams.BeginEffects(ctx, scopeIntent(writes(box("box-"+req.ID[len(req.ID)-1:])))); err != nil {
			return 2, err
		}
		<-g.after[req.ID]
		return 0, nil
	}
	return g
}

func runStart(t *testing.T, s *Server, id string) <-chan error {
	t.Helper()
	req := request("box.start")
	req.ID = id
	done := make(chan error, 1)
	go func() {
		left, right := net.Pipe()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		served := make(chan struct{})
		go func() { s.ServeConn(ctx, right, Principal{}); close(served) }()
		err := Call(ctx, left, hello(), req, ClientIO{Out: io.Discard, Err: io.Discard})
		<-served
		done <- err
	}()
	return done
}

func TestReceiptWatchWritesTheListThenEachChange(t *testing.T) {
	s := storeServer(t)
	id := "watch-request-0123456789-a"
	g := newGatedStarts(s, id)
	sink := newWatchSink()
	startWatch(t, s, Principal{}, sink)
	first := nextFrame(t, sink, "the empty list", func(f ReceiptWatchFrame) bool { return true })
	if len(first.Operations) != 0 || !first.HistoryComplete || first.Note != "" {
		t.Fatalf("first frame %+v", first)
	}
	done := runStart(t, s, id)
	nextFrame(t, sink, "admission", func(f ReceiptWatchFrame) bool {
		op, ok := watched(f, id)
		return ok && op.State == "pending" && op.EffectPhase == EffectWaiting
	})
	close(g.before[id])
	nextFrame(t, sink, "effect permission", func(f ReceiptWatchFrame) bool {
		op, ok := watched(f, id)
		return ok && op.State == "pending" && op.EffectPhase == EffectStarted
	})
	close(g.after[id])
	end := nextFrame(t, sink, "the end", func(f ReceiptWatchFrame) bool {
		op, ok := watched(f, id)
		return ok && op.State == "complete"
	})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	op, _ := watched(end, id)
	if op.Status != 0 || op.Explanation != "Finished successfully." || op.Source == "" {
		t.Fatalf("ended operation %+v", op)
	}
	for _, private := range []string{"fingerprint", "key_id"} {
		raw, _ := json.Marshal(end)
		if strings.Contains(string(raw), private) {
			t.Fatal("watch frame carries proof material", private)
		}
	}
}

func TestReceiptWatchFollowsImageJobStages(t *testing.T) {
	m, b := newJobs(t, 2)
	sink := newWatchSink()
	startWatch(t, m.server, Principal{}, sink)
	nextFrame(t, sink, "the empty list", func(f ReceiptWatchFrame) bool { return len(f.Operations) == 0 })
	image := func(stage string, done bool) func(ReceiptWatchFrame) bool {
		return func(f ReceiptWatchFrame) bool {
			for _, op := range f.Operations {
				if op.Method == "image.job" && op.Image != nil && op.Image.Stage == stage && (op.State == "complete") == done {
					return true
				}
			}
			return false
		}
	}
	atPreflight, proceed := make(chan struct{}), make(chan struct{})
	m.backend = &checkedPreflight{jobBackend: b, check: func() error {
		close(atPreflight)
		<-proceed
		return nil
	}}
	result := acquire(m, t.Context(), recipe("watch"))
	take(t, atPreflight)
	nextFrame(t, sink, "the admitted job", image("preflight", false))
	watchIdle(t, m.server)
	close(proceed)
	take(t, b.started) // the job saved its build stage, then started building
	nextFrame(t, sink, "the build stage", image("build", false))
	b.release <- struct{}{}
	got := take(t, result)
	if got.err != nil {
		t.Fatal(got.err)
	}
	nextFrame(t, sink, "the built image", image("build", true))
	got.image.Release()
	nextFrame(t, sink, "the released slot", func(f ReceiptWatchFrame) bool {
		for _, op := range f.Operations {
			if op.Method == "image.job" && op.Image != nil && !op.Image.ReleasedAt.IsZero() {
				return true
			}
		}
		return false
	})
}

// A change made while the controller is blocked writing the previous frame
// still reaches the client, with no further activity to wake the watch.
func TestReceiptWatchDeliversAChangeMadeDuringABlockedWrite(t *testing.T) {
	s := storeServer(t)
	a, b := "watch-request-0123456789-a", "watch-request-0123456789-b"
	g := newGatedStarts(s, a, b)
	close(g.before[a])
	close(g.before[b])
	doneA, doneB := runStart(t, s, a), runStart(t, s, b)
	for _, id := range []string{a, b} {
		deadline := time.Now().Add(10 * time.Second)
		for {
			s.mu.Lock()
			e := s.executions[id]
			started := e != nil && e.receipt.EffectPhase == EffectStarted
			s.mu.Unlock()
			if started {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("operation never started", id)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	sink := newWatchSink()
	sink.hold = make(chan struct{})
	w := startWatch(t, s, Principal{}, sink)
	nextFrame(t, sink, "both running", func(f ReceiptWatchFrame) bool { return len(f.Operations) == 2 })
	// The client now reads nothing more. A's end is the next frame, which
	// the controller takes and then blocks writing.
	for len(w.writes) > 0 {
		<-w.writes
	}
	close(g.after[a])
	if err := <-doneA; err != nil {
		t.Fatal(err)
	}
	select {
	case <-w.writes:
	case <-time.After(10 * time.Second):
		t.Fatal("the watch never wrote the frame after A's end")
	}
	close(g.after[b]) // B ends during that blocked write
	if err := <-doneB; err != nil {
		t.Fatal(err)
	}
	close(sink.hold)
	nextFrame(t, sink, "B's end", func(f ReceiptWatchFrame) bool {
		opB, ok := watched(f, b)
		return ok && opB.State == "complete"
	})
}

func TestReceiptWatchFollowsHistoryAvailability(t *testing.T) {
	s := storeServer(t)
	old := seedReceipt(t, s, "watch-old-0123456789abcd", "pending", writes(box("old")), func(r *Receipt) { r.EffectPhase = EffectWaiting })
	sink := newWatchSink()
	startWatch(t, s, Principal{}, sink)
	nextFrame(t, sink, "the earlier run's open record", func(f ReceiptWatchFrame) bool {
		op, ok := watched(f, old.ID)
		return ok && op.State == "pending"
	})
	watchIdle(t, s)
	if _, err := s.RecoverReceipts(); err != nil {
		t.Fatal(err)
	}
	closed := nextFrame(t, sink, "its interrupted close", func(f ReceiptWatchFrame) bool {
		op, ok := watched(f, old.ID)
		return ok && op.State != "pending"
	})
	if op, _ := watched(closed, old.ID); op.Explanation == "" {
		t.Fatalf("closed record has no explanation: %+v", op)
	}

	watchIdle(t, s)
	restore := breakStore(t, s.Receipts.Dir)
	id := "watch-request-0123456789-m"
	s.Execute = func(ctx context.Context, _ Principal, _ Request, streams Streams) (int, error) {
		return 0, streams.BeginEffects(ctx, scopeIntent(writes(box("box-m"))))
	}
	if err := <-runStart(t, s, id); err != nil {
		t.Fatal(err)
	}
	broken := nextFrame(t, sink, "a record kept in memory", func(f ReceiptWatchFrame) bool {
		op, ok := watched(f, id)
		return ok && op.State == "complete" && !f.HistoryComplete
	})
	if !strings.Contains(broken.Note, "storage repair") {
		t.Fatalf("host note %q", broken.Note)
	}
	watchIdle(t, s)
	restore()
	if s.recoveryPass(t.Context()) {
		t.Fatal("repaired storage asked for a retry")
	}
	nextFrame(t, sink, "the repaired history", func(f ReceiptWatchFrame) bool {
		op, ok := watched(f, id)
		return ok && op.State == "complete" && f.HistoryComplete
	})

	watchIdle(t, s)
	s.mu.Lock()
	s.noteNativeStorageFailure(errors.New("native UUID verification failed"))
	s.mu.Unlock()
	nextFrame(t, sink, "unavailable native storage", func(f ReceiptWatchFrame) bool { return !f.HistoryComplete })
	s.VerifyStorage = func(context.Context) error { return nil }
	watchIdle(t, s)
	if err := s.repairStorage(t.Context()); err != nil {
		t.Fatal(err)
	}
	nextFrame(t, sink, "verified native storage", func(f ReceiptWatchFrame) bool {
		_, ok := watched(f, id)
		return ok && f.HistoryComplete
	})
}

func TestReceiptWatchEndsWithItsClientAndNeverHoldsDrain(t *testing.T) {
	s := storeServer(t)
	sink := newWatchSink()
	w := startWatch(t, s, Principal{}, sink)
	nextFrame(t, sink, "the empty list", func(f ReceiptWatchFrame) bool { return true })
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := s.Drain(ctx); err != nil {
		t.Fatal("an idle watch held the drain:", err)
	}
	nextFrame(t, sink, "the maintenance note", func(f ReceiptWatchFrame) bool { return strings.Contains(f.Note, "maintenance") })
	if err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	nextFrame(t, sink, "the end of maintenance", func(f ReceiptWatchFrame) bool { return !strings.Contains(f.Note, "maintenance") })
	_ = w.client.Close() // the client leaves while the watch is idle
	select {
	case <-w.served:
	case <-time.After(10 * time.Second):
		t.Fatal("the watch outlived its client")
	}
}

func TestReceiptWatchOperatorSeesWhatTheHostSees(t *testing.T) {
	s := storeServer(t)
	host := seedReceipt(t, s, "watch-host-0123456789abcd", "complete", writes(box("web")), nil)
	operator := Principal{Box: "op", Incarnation: "container-1"}
	var refuse atomic.Bool
	s.CheckPrincipal = func(_ context.Context, p Principal) error {
		if !p.Admin() && refuse.Load() {
			return errors.New("box operator denied: grant revoked")
		}
		return nil
	}
	s.receiptFailure = errors.New("record store unavailable") // a host note exists
	sink := newWatchSink()
	startWatch(t, s, operator, sink)
	f := nextFrame(t, sink, "the operator's list", func(f ReceiptWatchFrame) bool { return true })
	op, ok := watched(f, host.ID)
	if !ok || op.Principal != (Principal{}) {
		t.Fatalf("the operator does not see the host's record: %+v", f)
	}
	if !strings.Contains(f.Note, "storage repair") || op.Explanation != "Finished successfully." {
		t.Fatalf("the operator's frame differs from the host's: %q %q", f.Note, op.Explanation)
	}

	refuse.Store(true)
	left, right := net.Pipe()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	go s.ServeConn(ctx, right, operator)
	refused := newWatchSink()
	if err := Call(ctx, left, hello(), request("control.receipts.watch"), ClientIO{Out: refused, Err: io.Discard}); err == nil || len(refused.frames) != 0 {
		t.Fatal("a refused operator watched", err)
	}

	refuse.Store(false)
	left, right = net.Pipe()
	go s.ServeConn(ctx, right, operator)
	if err := Call(ctx, left, hello(), request("control.receipts"), ClientIO{Out: io.Discard, Err: io.Discard}); err == nil {
		t.Fatal("control.receipts is no longer host-only")
	}
}

func TestReceiptWatchOmitsOrphanCountAndStillChecksInventory(t *testing.T) {
	jobs, backend := newJobs(t, 1)
	backend.ignoreCancellation = true
	defer func() { backend.release <- struct{}{} }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pending := acquire(jobs, ctx, recipe("activity-orphan"))
	take(t, backend.started)
	cancel()
	take(t, pending)

	s := jobs.server
	s.mu.Lock()
	defer s.mu.Unlock()
	const orphanCount = "1 abandoned image attempt(s)"
	if frame := s.watchFrame(); !frame.HistoryComplete || strings.Contains(frame.Note, orphanCount) {
		t.Fatalf("watch frame with readable orphan inventory: %+v", frame)
	}
	if _, summary, err := s.receiptList(true); err != nil || !strings.Contains(summary, orphanCount) {
		t.Fatalf("explicit list summary = %q, err = %v", summary, err)
	}
	bad := filepath.Join(s.Receipts.Dir, "image-orphans", "invalid-entry")
	if err := os.WriteFile(bad, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if frame := s.watchFrame(); frame.HistoryComplete {
		t.Fatalf("watch treated unreadable orphan inventory as complete: %+v", frame)
	}
	if _, _, err := s.receiptList(true); err == nil {
		t.Fatal("explicit list ignored an unreadable orphan inventory")
	}
}
