package controller

import (
	"context"
	"errors"
	"testing"
)

// A drain that leaves early after an earlier drain completed keeps the space
// closed: the closed space belongs to the completed drain's caller. The later
// drain waits here for a stop admitted beside the closed space.
func TestDrainLeftAfterACompletedDrainStaysClosed(t *testing.T) {
	s, closed, reopened := drainServer(t)
	if err := s.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	release, _, err := s.admitOperation(requestN("box.stop", 11), Principal{}, Operation{Mutates: true, Beside: true})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- s.Drain(ctx) }()
	waitWaiters(t, s, 1)
	cancel()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Fatalf("later drain: %v", err)
	}
	if _, _, err := s.admit(requestN("box.start", 12), Principal{}, true); !inMaintenance(err) || *closed != 1 || *reopened != 0 {
		t.Fatalf("after the later drain left: %v, persisted %d, cleared %d", err, *closed, *reopened)
	}
}

// After a completed drain and a resume, a new drain that leaves early reopens
// the admission it closed: the completed drain no longer counts as waiting.
func TestDrainLeftAfterAResumeReopens(t *testing.T) {
	s, closed, reopened := drainServer(t)
	if err := s.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	release, _, err := s.admit(requestN("box.create", 13), Principal{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- s.Drain(ctx) }()
	waitDraining(t, s)
	cancel()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Fatalf("drain after the resume: %v", err)
	}
	if *closed != 2 || *reopened != 2 {
		t.Fatalf("maintenance persisted %d, cleared %d", *closed, *reopened)
	}
	next, _, err := s.admit(requestN("box.start", 14), Principal{}, true)
	if err != nil {
		t.Fatalf("admission after the drain left: %v", err)
	}
	next()
}
