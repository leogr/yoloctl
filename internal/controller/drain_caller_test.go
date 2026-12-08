package controller

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

// drainServer is a server whose maintenance hooks count their calls.
func drainServer(t *testing.T) (s *Server, closed, reopened *int) {
	t.Helper()
	closed, reopened = new(int), new(int)
	s = &Server{Hello: hello(), Receipts: Receipts{t.TempDir()}}
	s.Maintenance = func() error { *closed++; return nil }
	s.ResumeAdmission = func() error { *reopened++; return nil }
	return s, closed, reopened
}

// requestN is request with its own ID: a request ID is admitted once.
func requestN(method string, n int) Request {
	r := request(method)
	r.ID = fmt.Sprintf("test-request-%010d", n)
	return r
}

// waitDraining waits until a drain started in another goroutine has closed
// admission.
func waitDraining(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		draining := s.draining
		s.mu.Unlock()
		if draining {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the drain did not close admission")
		}
		time.Sleep(time.Millisecond)
	}
}

func inMaintenance(err error) bool {
	return err != nil && strings.Contains(err.Error(), "in maintenance")
}

// A drain whose caller ends the wait reopens the admission it closed: the
// operation it waited for goes on, and new operations are admitted as before
// the drain.
func TestDrainEndedEarlyReopensAdmission(t *testing.T) {
	s, closed, reopened := drainServer(t)
	release, _, err := s.admit(request("box.create"), Principal{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- s.Drain(ctx) }()
	waitDraining(t, s)
	if _, _, err := s.admit(requestN("box.start", 1), Principal{}, true); !inMaintenance(err) {
		t.Fatalf("admission while draining: %v", err)
	}
	cancel()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Fatalf("drain ended by its caller: %v", err)
	}
	if *closed != 1 || *reopened != 1 {
		t.Fatalf("maintenance persisted %d, cleared %d", *closed, *reopened)
	}
	next, _, err := s.admit(requestN("box.start", 2), Principal{}, true)
	if err != nil {
		t.Fatalf("admission after the drain ended: %v", err)
	}
	next()
}

// A drain that found admission already closed (an earlier drain, or the
// startup drain of a controller in maintenance) leaves it closed.
func TestDrainKeepsAnEarlierMaintenance(t *testing.T) {
	s, closed, reopened := drainServer(t)
	release, _, err := s.admit(request("box.create"), Principal{}, true)
	if err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() { first <- s.Drain(t.Context()) }()
	waitDraining(t, s)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if err := s.Drain(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second drain: %v", err)
	}
	if _, _, err := s.admit(requestN("box.start", 3), Principal{}, true); !inMaintenance(err) {
		t.Fatalf("the second drain reopened the first one's maintenance: %v", err)
	}
	if *closed != 1 || *reopened != 0 {
		t.Fatalf("maintenance persisted %d, cleared %d", *closed, *reopened)
	}
	release()
	if err := <-first; err != nil {
		t.Fatalf("first drain: %v", err)
	}
}

// control.drain waits as long as its client does: past the opening
// exchange's fail-safe, until the client leaves. Then admission is open.
func TestControlDrainEndsWhenTheClientLeaves(t *testing.T) {
	old := controllerFailSafe
	controllerFailSafe = 50 * time.Millisecond
	t.Cleanup(func() { controllerFailSafe = old })
	s, _, reopened := drainServer(t)
	release, _, err := s.admit(request("box.create"), Principal{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	client, server := net.Pipe()
	served := make(chan struct{})
	go func() { s.ServeConn(t.Context(), server, Principal{}); close(served) }()
	wire := NewWire(client, client)
	h := hello()
	if err := wire.Write(Frame{Type: "hello", Hello: &h}); err != nil {
		t.Fatal(err)
	}
	if f, err := wire.Read(); err != nil || f.Type != "hello" {
		t.Fatalf("handshake: %+v %v", f, err)
	}
	req := request("control.drain")
	if err := wire.Write(Frame{Type: "request", Request: &req}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-served:
		t.Fatal("the drain ended while its client waited")
	case <-time.After(4 * controllerFailSafe):
	}
	_ = client.Close()
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("the drain did not end when its client left")
	}
	if *reopened != 1 {
		t.Fatalf("maintenance cleared %d times", *reopened)
	}
	next, _, err := s.admit(requestN("box.start", 4), Principal{}, true)
	if err != nil {
		t.Fatalf("admission after the client left: %v", err)
	}
	next()
}

// A drain that completes keeps admission closed until an explicit resume.
func TestControlDrainThatCompletesStaysClosed(t *testing.T) {
	s, _, reopened := drainServer(t)
	release, _, err := s.admit(request("box.create"), Principal{}, true)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- invoke(t, s, request("control.drain"), nil, nil, nil) }()
	time.Sleep(20 * time.Millisecond)
	release()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.admit(requestN("box.start", 5), Principal{}, true); !inMaintenance(err) || *reopened != 0 {
		t.Fatalf("after a completed drain: %v, cleared %d", err, *reopened)
	}
}

// A caller that leaves while the drain writes its maintenance file (an idle
// space: nothing to wait for) gets no success, and admission reopens.
func TestDrainCancelledDuringItsMaintenanceWriteReopens(t *testing.T) {
	s, closed, reopened := drainServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	s.Maintenance = func() error {
		*closed++
		cancel() // the caller leaves while the write is in progress
		return nil
	}
	if err := s.Drain(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("drain whose caller left during the write: %v", err)
	}
	if *closed != 1 || *reopened != 1 {
		t.Fatalf("maintenance persisted %d, cleared %d", *closed, *reopened)
	}
	next, _, err := s.admit(requestN("box.start", 6), Principal{}, true)
	if err != nil {
		t.Fatalf("admission after the drain ended: %v", err)
	}
	next()
}

// A drain whose caller already left closes nothing, and an earlier
// maintenance stays closed.
func TestDrainWithAGoneCallerChangesNothing(t *testing.T) {
	s, closed, reopened := drainServer(t)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Drain(gone); !errors.Is(err, context.Canceled) || *closed != 0 {
		t.Fatalf("drain with a gone caller: %v, persisted %d", err, *closed)
	}
	if err := s.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Drain(gone); !errors.Is(err, context.Canceled) {
		t.Fatalf("second drain with a gone caller: %v", err)
	}
	if _, _, err := s.admit(requestN("box.start", 7), Principal{}, true); !inMaintenance(err) || *closed != 1 || *reopened != 0 {
		t.Fatalf("earlier maintenance: %v, persisted %d, cleared %d", err, *closed, *reopened)
	}
}

// The drain that closed admission leaves while a second drain still waits:
// admission stays closed, so the second caller is never told the space is
// drained while new operations are admitted (archyFable's r1 review).
func TestFirstDrainLeavesWhileASecondWaits(t *testing.T) {
	s, closed, reopened := drainServer(t)
	release, _, err := s.admit(request("box.create"), Principal{}, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx1, cancel1 := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() { first <- s.Drain(ctx1) }()
	waitDraining(t, s)
	second := make(chan error, 1)
	go func() { second <- s.Drain(t.Context()) }()
	waitWaiters(t, s, 2)
	cancel1()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("first drain: %v", err)
	}
	if _, _, err := s.admit(requestN("box.start", 8), Principal{}, true); !inMaintenance(err) {
		t.Fatalf("admission while the second drain waits: %v", err)
	}
	// Resume never reopens while an operation still runs.
	if err := s.Resume(); err == nil {
		t.Fatal("resume reopened admission while an operation runs")
	}
	release()
	select {
	case err := <-second:
		if err != nil {
			t.Fatalf("second drain: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second drain did not end")
	}
	if _, _, err := s.admit(requestN("box.start", 9), Principal{}, true); !inMaintenance(err) || *closed != 1 || *reopened != 0 {
		t.Fatalf("after the second drain completed: %v, persisted %d, cleared %d", err, *closed, *reopened)
	}
}

// When both waiting drains leave, the last one reopens admission.
func TestLastWaitingDrainToLeaveReopens(t *testing.T) {
	s, _, reopened := drainServer(t)
	release, _, err := s.admit(request("box.create"), Principal{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx1, cancel1 := context.WithCancel(t.Context())
	ctx2, cancel2 := context.WithCancel(t.Context())
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- s.Drain(ctx1) }()
	waitDraining(t, s)
	go func() { second <- s.Drain(ctx2) }()
	waitWaiters(t, s, 2)
	cancel2()
	<-second
	if *reopened != 0 {
		t.Fatal("a drain reopened while another still waits")
	}
	cancel1()
	<-first
	if *reopened != 1 {
		t.Fatalf("the last drain to leave cleared maintenance %d times", *reopened)
	}
	next, _, err := s.admit(requestN("box.start", 10), Principal{}, true)
	if err != nil {
		t.Fatalf("admission after both drains left: %v", err)
	}
	next()
}

func waitWaiters(t *testing.T, s *Server, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		waiting := s.drainWaiters
		s.mu.Unlock()
		if waiting == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d drains waiting, want %d", waiting, n)
		}
		time.Sleep(time.Millisecond)
	}
}

func (s *Server) admit(req Request, principal Principal, mutates bool) (func(), *Receipt, error) {
	return s.admitOperation(req, principal, Operation{Mutates: mutates})
}
