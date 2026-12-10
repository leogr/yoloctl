package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/trigger"
	"github.com/leogr/yoloctl/internal/workercheckpoint"
)

func TestLifecycleFactsWaitForReleaseAndDeduplicateExactStops(t *testing.T) {
	dispatched := make(chan LifecycleFact, 3)
	scheduler := NewLifecycleScheduler(t.Context(), func(_ context.Context, fact LifecycleFact) {
		dispatched <- fact
	})
	t.Cleanup(scheduler.Close)
	s := &Server{Hello: Hello{Space: "dev"}, DiskID: "disk", Lifecycle: scheduler}
	normal := s.lifecycleFacts("stop-normal")
	beside := s.lifecycleFacts("stop-beside")

	fact := LifecycleFact{
		Event: BoxStopped, DiskID: "disk", Space: "dev",
		Box: "writer", DeclarationID: "decl", State: "stopped",
		Entries: trigger.List{{Name: "stop", On: trigger.BoxStopped}},
	}
	fact.Run.ID, fact.Run.StartedAt, fact.Run.PID = strings.Repeat("a", 64), "run-one", 42
	if err := normal.record(t.Context(), fact); err != nil {
		t.Fatal(err)
	}
	if err := beside.record(t.Context(), fact); err != nil {
		t.Fatal(err)
	}
	if got := len(dispatched); got != 0 {
		t.Fatalf("dispatched %d before release", got)
	}
	beside.release()
	if got := <-dispatched; got.Origin != "stop-beside" {
		t.Fatalf("origin = %q", got.Origin)
	}
	normal.release()

	later := s.lifecycleFacts("stop-later")
	fact.Run.StartedAt = "run-two"
	if err := later.record(t.Context(), fact); err != nil {
		t.Fatal(err)
	}
	later.release()
	if got := <-dispatched; got.Origin != "stop-later" || got.Run != fact.Run {
		t.Fatalf("duplicate or misbound stop: %+v", got)
	}
}

func TestLifecycleCheckpointDispatchesAfterOriginRelease(t *testing.T) {
	for _, attaches := range []bool{false, true} {
		name, method := "ordinary completion", "box.start"
		if attaches {
			name, method = "open viewer", "box.attach"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req := request(method)
			s := &Server{
				Hello: hello(), DiskID: testDisk, Receipts: Receipts{t.TempDir()},
				Operations: map[string]Operation{method: {Mutates: true, EffectGated: true, OwnedSetup: attaches}},
			}
			dispatched := make(chan LifecycleFact, 1)
			s.Lifecycle = NewLifecycleScheduler(ctx, func(ctx context.Context, fact LifecycleFact) {
				s.mu.Lock()
				active := s.active
				s.mu.Unlock()
				if active != 0 {
					t.Errorf("origin still active when dispatch began: %d", active)
				}
				// Exercise a child admission while the origin has not
				// necessarily returned its final response.
				child := req
				child.ID += "-child"
				release, _, err := s.admitOperation(child, Principal{}, Operation{Mutates: true})
				if err != nil {
					t.Errorf("child admission: %v", err)
				} else {
					release()
				}
				select {
				case dispatched <- fact:
				case <-ctx.Done():
				}
			})
			defer s.Lifecycle.Close()
			workerDone := make(chan struct{})
			var viewerFact LifecycleFact
			s.Execute = func(ctx context.Context, _ Principal, _ Request, streams Streams) (int, error) {
				defer close(workerDone)
				parent, child, err := termio.ViewPair()
				if err != nil {
					return 2, err
				}
				defer func() { _ = parent.Close() }()
				checkpoints := NewWorkerCheckpoints(child)
				defer func() { _ = checkpoints.Close() }()
				finished := make(chan error, 1)
				go func() { finished <- serveWorkerCheckpoints(ctx, parent, streams) }()
				checkpoints.Gate()
				fact := LifecycleFact{
					Event: BoxStarted, DiskID: testDisk, Space: req.Space, Box: "writer",
					DeclarationID: "declaration", State: "running",
					Entries: trigger.List{{Name: "start", On: trigger.BoxStarted}},
					Run:     container.Run{ID: strings.Repeat("a", 64), StartedAt: "run-one", PID: 42},
				}
				if err := checkpoints.RecordLifecycle(ctx, fact); !errors.Is(err, workercheckpoint.ErrRefused) {
					return 2, fmt.Errorf("unpermitted checkpoint: %v", err)
				}
				if err := checkpoints.BeginEffects(ctx, EffectIntent{}); err != nil {
					return 2, err
				}
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				if err := checkpoints.RecordLifecycle(cancelled, fact); !errors.Is(err, context.Canceled) {
					return 2, fmt.Errorf("cancelled observation: %v", err)
				}
				bad := fact
				bad.DiskID = "another-disk"
				if err := checkpoints.RecordLifecycle(ctx, bad); err != nil {
					return 2, err
				}
				if err := checkpoints.RecordLifecycle(ctx, fact); err != nil {
					return 2, err
				}
				select {
				case <-dispatched:
					return 2, errors.New("event dispatched before release")
				default:
				}
				if attaches {
					if err := checkpoints.Release(); err != nil {
						return 2, err
					}
					select {
					case viewerFact = <-dispatched:
					case <-ctx.Done():
						return 2, ctx.Err()
					}
				}
				finishErr := checkpoints.Finish()
				_ = checkpoints.Close()
				return 0, errors.Join(finishErr, <-finished)
			}
			if err := invoke(t, s, req, nil, io.Discard, io.Discard); err != nil {
				t.Fatal(err)
			}
			<-workerDone
			if !attaches {
				select {
				case viewerFact = <-dispatched:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			if viewerFact.Origin != req.ID || viewerFact.Event != BoxStarted || viewerFact.DiskID != testDisk {
				t.Fatalf("unexpected event %+v", viewerFact)
			}
		})
	}
}
