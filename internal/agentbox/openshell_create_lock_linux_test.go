package agentbox

import (
	"context"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/spacelock"
)

// F13 (archyNino r1 (4)): a create holds the space's exclusive operation
// lock from its reservation to its engine create and beyond, so the box
// folder it reserved has its container before any other sweep runs. A
// competing destroy's sweep waits for the lock and runs only after the
// create has finished. No new lock: the one every box mutation takes.
func TestNativeCreateHoldsTheSpaceLockAcrossReserveAndCreateWhileASweepWaits(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	reserved, proceed, created, finished := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	createDone := make(chan error, 1)
	go func() {
		unlock, err := spacelock.Acquire(context.Background(), "work", true)
		if err != nil {
			createDone <- err
			return
		}
		defer unlock()
		var events []string
		actions := nativeTransactionFixture(&events, "", nil)
		reserve := actions.reserve
		actions.reserve = func(ctx context.Context) error {
			close(reserved)
			<-proceed
			return reserve(ctx)
		}
		engine := actions.create
		actions.create = func(ctx context.Context) (string, error) {
			defer close(created)
			return engine(ctx)
		}
		forwards := actions.forwards
		actions.forwards = func(ctx context.Context) error {
			defer close(finished)
			return forwards(ctx)
		}
		createDone <- completeNativeContainerCreation(context.Background(), actions)
	}()
	<-reserved
	waiting := make(chan struct{})
	swept := make(chan bool, 1)
	go func() {
		unlock, err := spacelock.AcquireWithWait(t.Context(), "work", true, func() { close(waiting) })
		if err != nil {
			swept <- false
			return
		}
		defer unlock()
		_ = runNativeSweep(t.Context(), nativeSweepReads{
			list:   func(context.Context) ([]container.Container, error) { return nil, nil },
			mounts: func(context.Context) ([]container.NativeMountEntry, error) { return nil, nil },
			sweep: func(context.Context, openshell.NativeIncarnationReferences) error {
				select {
				case <-created:
				default:
					t.Error("the sweep ran between the reservation and the engine create")
				}
				select {
				case <-finished:
				default:
					t.Error("the sweep ran before the create finished")
				}
				return nil
			},
		})
		swept <- true
	}()
	<-waiting // the sweep is waiting while the create sits at its reservation
	close(proceed)
	if err := <-createDone; err != nil {
		t.Fatal(err)
	}
	if !<-swept {
		t.Fatal("the competing sweep did not run after the create")
	}
}
