package controller

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func withObservationFailSafe(t *testing.T, d time.Duration) {
	t.Helper()
	saved := recoveryObservationFailSafe
	recoveryObservationFailSafe = d
	t.Cleanup(func() { recoveryObservationFailSafe = saved })
}

func documentReceipt(name string) Receipt {
	return Receipt{ID: "proof-0123456789abcd", Verifier: VerifierAccountDocument,
		Proofs: []Proof{{Kind: DocumentAccount, Name: name, Present: true}}}
}

// The successful re-exec has no short deadline. The child may take a second
// just to exit under the race detector.
func TestVerifierFailSafeStartsAfterTheSpaceLock(t *testing.T) {
	withObservationFailSafe(t, time.Minute)
	gate := startVerifierAtMarker(t, "lockwait")
	if err := gate.conn.Close(); err != nil {
		t.Fatal(err)
	}
	<-gate.done
	got := gate.observed
	if gate.err != nil || len(got) != 1 || got[0].Name != "lockwait" || string(got[0].Data) != "observed" {
		t.Fatal("a check behind the lock wait was not observed", got, gate.err)
	}
}

func TestVerifierCancelledDuringTheLockWaitObservedNothing(t *testing.T) {
	const budget = 150 * time.Millisecond
	withObservationFailSafe(t, budget)
	gate := startVerifierAtMarker(t, "lockwait")
	gate.waitBeyondBudget(t, budget)
	gate.cancel()
	<-gate.done
	if !errors.Is(gate.err, errObservationNotStarted) || !errors.Is(gate.err, context.Canceled) {
		t.Fatal("a cancelled lock wait was reported as an observation", gate.err)
	}
}

func TestVerifierFailSafeEndsAnObservationThatHangs(t *testing.T) {
	const budget = 150 * time.Millisecond
	withObservationFailSafe(t, budget)
	path := filepath.Join(t.TempDir(), "verifier.lock")
	gate := startVerifierAtMarker(t, "observehang", path)
	gate.waitBeyondBudget(t, budget)
	released := time.Now()
	if err := gate.conn.Close(); err != nil {
		t.Fatal(err)
	}
	<-gate.done
	if gate.err == nil || !strings.Contains(gate.err.Error(), "fail-safe") || errors.Is(gate.err, errObservationNotStarted) {
		t.Fatal("a hung observation did not end at its fail-safe", gate.err)
	}
	// A timeout computed at launch and enforced only after the marker
	// would already be spent. Scheduling can only increase this interval.
	if elapsed := time.Since(released); elapsed < budget {
		t.Fatalf("marked observation got %s, want at least %s", elapsed, budget)
	}
	assertVerifierLockReleased(t, path)
}

type verifierMarkerGate struct {
	conn     net.Conn
	cancel   context.CancelFunc
	done     chan struct{}
	observed []DocumentIntent
	err      error
}

func startVerifierAtMarker(t *testing.T, name string, args ...string) *verifierMarkerGate {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	deadline, _ := ctx.Deadline()
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	withVerifierCommand(t, append([]string{"controller-internal", "verify", listener.Addr().String()}, args...)...)
	gate := &verifierMarkerGate{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(gate.done)
		gate.observed, gate.err = RunVerifier(ctx, "work", documentReceipt(name))
		_ = listener.Close()
	}()
	t.Cleanup(func() {
		cancel()
		<-gate.done
		if gate.conn != nil {
			_ = gate.conn.Close()
		}
	})
	gate.conn, err = listener.Accept()
	if err != nil {
		cancel()
		<-gate.done
		t.Fatalf("verifier never reached the lock wait: %v (verifier: %v)", err, gate.err)
	}
	return gate
}

func (g *verifierMarkerGate) waitBeyondBudget(t *testing.T, budget time.Duration) {
	t.Helper()
	// The child cannot publish its marker while the gate is held. An
	// observation timer armed before the marker would kill it here.
	select {
	case <-g.done:
		t.Fatalf("lock wait ended on the observation budget: %v", g.err)
	case <-time.After(2 * budget):
	}
}

// The fixture gets a private loopback gate as its first optional argument.
// EOF releases it to acquire its lock and publish the real marker.
func waitForTestVerifierGate() {
	if len(os.Args) < 4 {
		os.Exit(98)
	}
	gate, err := net.Dial("tcp4", os.Args[3])
	if err != nil {
		os.Exit(98)
	}
	var wait [1]byte
	_, err = gate.Read(wait[:])
	_ = gate.Close()
	if err != io.EOF {
		os.Exit(98)
	}
}

// A verifier that ends by itself before the lock (bad input, a lock error) is
// an ordinary failure, recorded once like any other.
func TestVerifierFailingBeforeTheLockIsAnOrdinaryError(t *testing.T) {
	_, err := RunVerifier(t.Context(), "work", documentReceipt("lockfail"))
	if err == nil || errors.Is(err, errObservationNotStarted) {
		t.Fatal("a verifier failing before the lock was not an ordinary error", err)
	}
}

// Drain or controller end during the lock wait leaves the receipt eligible;
// the next pass makes exactly one real observation.
func TestRecoveryCancelledBeforeObservationLeavesTheReceiptEligible(t *testing.T) {
	s := storeServer(t)
	r, want := provenReceipt(t, s, "secret: new")
	var calls atomic.Int32
	entered := make(chan struct{}, 1)
	s.Verify = func(ctx context.Context, got Receipt) ([]DocumentIntent, error) {
		if calls.Add(1) == 1 {
			entered <- struct{}{}
			<-ctx.Done()
			return nil, errors.Join(errObservationNotStarted, ctx.Err())
		}
		return []DocumentIntent{want}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan bool, 1)
	go func() { done <- s.recoveryPass(ctx) }()
	<-entered
	cancel()
	if !<-done {
		t.Fatal("a cancelled pass reported nothing left to do")
	}
	stored, err := s.Receipts.Read(r.ID)
	if err != nil || stored.Observation != nil {
		t.Fatal("a check cancelled before observation was recorded", stored.Observation, err)
	}
	s.mu.Lock()
	pending := len(s.pendingChecks)
	s.mu.Unlock()
	if pending != 0 {
		t.Fatal("a check cancelled before observation was kept as pending")
	}
	if s.recoveryPass(t.Context()) {
		t.Fatal("the next pass did not complete")
	}
	stored, err = s.Receipts.Read(r.ID)
	if err != nil || stored.Observation == nil || calls.Load() != 2 {
		t.Fatal("the next pass did not observe once", stored.Observation, calls.Load(), err)
	}
	_ = s.recoveryPass(t.Context())
	if calls.Load() != 2 {
		t.Fatal("an observed receipt was checked again", calls.Load())
	}
}

func TestRecoveryVerifierFailingBeforeTheLockIsRecordedOnce(t *testing.T) {
	s := storeServer(t)
	r, _ := provenReceipt(t, s, "secret: new")
	var calls atomic.Int32
	s.Verify = func(context.Context, Receipt) ([]DocumentIntent, error) {
		calls.Add(1)
		return nil, errors.New("invalid verifier request")
	}
	_ = s.recoveryPass(t.Context())
	stored, err := s.Receipts.Read(r.ID)
	if err != nil || stored.Observation == nil || !strings.Contains(stored.Observation.Proof, "invalid verifier request") {
		t.Fatal("a verifier failing by itself was not recorded", stored.Observation, err)
	}
	_ = s.recoveryPass(t.Context())
	_ = s.recoveryPass(t.Context())
	if n := calls.Load(); n != 1 {
		t.Fatal("a verifier failing by itself was started again", n)
	}
}

// The pass no longer has its own 30 s budget: a long pass completes, and only
// the controller's end or Drain cancels it.
func TestRecoveryPassCarriesNoDeadlineOfItsOwn(t *testing.T) {
	s := storeServer(t)
	_, want := provenReceipt(t, s, "secret: new")
	var bounded atomic.Bool
	s.Verify = func(ctx context.Context, _ Receipt) ([]DocumentIntent, error) {
		_, ok := ctx.Deadline()
		bounded.Store(ok)
		return []DocumentIntent{want}, nil
	}
	if s.recoveryPass(context.Background()) {
		t.Fatal("the pass did not complete")
	}
	if bounded.Load() {
		t.Fatal("the check inherited a pass deadline")
	}
}

func TestRecoveryStorageVerifyEndsAtItsFailSafe(t *testing.T) {
	withObservationFailSafe(t, 150*time.Millisecond)
	s := storeServer(t)
	s.receiptFailure = errors.New("simulated receipt fsync failure")
	s.VerifyStorage = func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	start := time.Now()
	if !s.recoveryPass(context.Background()) {
		t.Fatal("a storage verify that never answered cleared the failure")
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("the storage verify was not bounded by its fail-safe", time.Since(start))
	}
}

func withVerifierCommand(t *testing.T, args ...string) {
	t.Helper()
	saved := verifierCommand
	verifierCommand = args
	t.Cleanup(func() { verifierCommand = saved })
}

// Cancelled before it read its input: the input write breaks, and still
// nothing was observed, so the receipt's one observation is not consumed.
func TestVerifierCancelledBeforeReadingItsInputObservedNothing(t *testing.T) {
	withVerifierCommand(t, "controller-internal", "verify-closeinput")
	withObservationFailSafe(t, time.Hour)
	ctx, cancel := context.WithCancel(t.Context())
	saved := verifierStarted
	t.Cleanup(func() { verifierStarted = saved })
	// The verifier closes its input at once; the pass is cancelled before the
	// parent writes it, so that write breaks.
	verifierStarted = func() { time.Sleep(300 * time.Millisecond); cancel(); time.Sleep(300 * time.Millisecond) }
	_, err := RunVerifier(ctx, "work", documentReceipt("personal"))
	if !errors.Is(err, errObservationNotStarted) {
		t.Fatal("a cancelled verifier whose input broke was reported as an observation", err)
	}
}

// A verifier that fails by itself before its input or the lock is an ordinary
// error, recorded once, never "not started".
func TestVerifierFailingBeforeItsInputIsAnOrdinaryError(t *testing.T) {
	withVerifierCommand(t, "controller-internal", "verify-exitearly")
	_, err := RunVerifier(t.Context(), "work", documentReceipt("personal"))
	if err == nil || errors.Is(err, errObservationNotStarted) {
		t.Fatal("an independent pre-marker failure was not an ordinary error", err)
	}
}

// A result over the bound while the verifier is still writing: the verifier is
// ended and reaped at once, well within the fail-safe, and its lock is free.
func TestVerifierOversizedResultEndsTheWriterAndReleasesItsLock(t *testing.T) {
	withObservationFailSafe(t, time.Hour)
	// RunVerifier supplies a sanitized environment. Pass the exact fixture
	// path to the child, even when its default temp directory differs.
	path := filepath.Join(t.TempDir(), "verifier.lock")
	withVerifierCommand(t, "controller-internal", "verify", path)
	start := time.Now()
	_, err := RunVerifier(t.Context(), "work", documentReceipt("oversize"))
	if err == nil || !strings.Contains(err.Error(), "exceeds its limit") {
		t.Fatal("an oversized result was not refused", err)
	}
	if time.Since(start) > 20*time.Second {
		t.Fatal("the writing verifier was not ended before reaping", time.Since(start))
	}
	assertVerifierLockReleased(t, path)
}

func assertVerifierLockReleased(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal("the verifier's lock was still held after it returned", err)
	}
}

// A resume after a drain starts a recovery pass: a check the drain cancelled
// before it began recorded nothing, and its backoff retry fell inside the drain.
func TestResumeAfterDrainWakesRecovery(t *testing.T) {
	s := &Server{draining: true, recoveryWake: make(chan struct{}, 1)}
	if err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.recoveryWake:
	default:
		t.Fatal("resume did not wake recovery")
	}
}

// The running scheduler across a drain longer than its first retry: the check
// the drain cancelled before observation records nothing, no pass observes
// while draining, and the resume starts the pass that records exactly one
// observation.
func TestRecoverySchedulerObservesOnceAfterADrainSpansItsRetry(t *testing.T) {
	oldBackoff := recoveryBackoff
	recoveryBackoff = []time.Duration{100 * time.Millisecond}
	t.Cleanup(func() { recoveryBackoff = oldBackoff })
	s := storeServer(t)
	r, want := provenReceipt(t, s, "secret: new")
	var calls atomic.Int32
	entered := make(chan struct{}, 1)
	s.Verify = func(ctx context.Context, got Receipt) ([]DocumentIntent, error) {
		if calls.Add(1) == 1 {
			entered <- struct{}{}
			<-ctx.Done()
			return nil, errors.Join(errObservationNotStarted, ctx.Err())
		}
		return []DocumentIntent{want}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go s.RunRecovery(ctx)
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the scheduler never started its first check")
	}
	if err := s.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // longer than the first retry
	if calls.Load() != 1 {
		t.Fatal("a pass observed during the drain", calls.Load())
	}
	if stored, err := s.Receipts.Read(r.ID); err != nil || stored.Observation != nil {
		t.Fatal("the cancelled check was recorded", stored.Observation, err)
	}
	if err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if stored, err := s.Receipts.Read(r.ID); err == nil && stored.Observation != nil {
			if calls.Load() != 2 {
				t.Fatal("the resume observed more than once", calls.Load())
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no observation after the resume", calls.Load())
}
