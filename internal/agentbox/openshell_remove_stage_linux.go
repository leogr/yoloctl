//go:build linux

package agentbox

import (
	"context"
	"errors"
	"fmt"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/openshell"
)

// describeRemovalFailure adds what happened to the box after a removal that
// failed past its admission, from a fresh look at the exact original
// container. A lost result keeps its existing handling and is returned as it
// is. Only an unambiguous running answer or the native inactive observation
// choose a remedy; every other answer, a read error included, sends the
// person to box show first with what was read.
func describeRemovalFailure(ctx context.Context, inspect func(context.Context, string) (*container.Details, error), name, cid string, failure error) error {
	if failure == nil {
		return nil
	}
	var uncertain *openshell.NativeEffectsUncertain
	if errors.As(failure, &uncertain) {
		return failure
	}
	unclear := func(reason string) error {
		return fmt.Errorf("%w. Box %s may be stopped or running; %s. yoloctl box show %s shows it; if it is stopped, yoloctl box start %s starts it again; if it is running, yoloctl box restart %s restarts it", failure, name, reason, name, name, name)
	}
	d, err := inspect(ctx, cid)
	switch {
	case err != nil:
		return unclear(fmt.Sprintf("its state could not be read (%v)", err))
	case d == nil || d.ID != cid || d.AmbiguousTaskStateObserved:
		return unclear("its state could not be confirmed")
	case d.Running:
		return fmt.Errorf("%w. Box %s is still running, without its session or port forwards; the session that was running is gone. yoloctl box restart %s restarts it", failure, name, name)
	case nativeInactiveCleanupObservation(d):
		return fmt.Errorf("%w. Box %s is stopped and was not removed. yoloctl box start %s starts it again", failure, name, name)
	default:
		return unclear("its state could not be confirmed")
	}
}
