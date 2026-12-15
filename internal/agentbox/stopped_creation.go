package agentbox

import (
	"context"
	"errors"
	"time"

	"github.com/leogr/yoloctl/internal/container"
)

type stoppedCreationKey struct{}

// WithStoppedCreation selects allocation without a launch after upgrade
// consent has been checked.
func WithStoppedCreation(ctx context.Context) context.Context {
	return context.WithValue(ctx, stoppedCreationKey{}, true)
}

func StoppedCreation(ctx context.Context) bool {
	stopped, _ := ctx.Value(stoppedCreationKey{}).(bool)
	return stopped
}

func VerifyUnstartedCreation(d *container.Details, id string) error {
	if d == nil || d.ID != id || !nativeUnstartedCleanupObservation(d) {
		return errors.New("unstarted creation unexpectedly ran or lacks explicit task observation")
	}
	if d.StartedAt != "" {
		at, err := time.Parse(time.RFC3339Nano, d.StartedAt)
		if err != nil || !at.IsZero() {
			return errors.New("unstarted creation has prior launch history")
		}
	}
	return nil
}

// NativeTaskInactive reports whether inspection explicitly observed that the
// native container has no active task. The caller verifies container identity.
func NativeTaskInactive(d *container.Details) bool {
	return nativeInactiveCleanupObservation(d)
}

func nativeInactiveCleanupObservation(d *container.Details) bool {
	if d == nil || d.Running || d.PID != 0 || d.AmbiguousTaskStateObserved || !d.InactiveTaskFieldsObserved {
		return false
	}
	switch d.Status {
	case "created", "exited", "stopped":
		return true
	case "":
		return d.EmptyTaskStateObserved
	default:
		return false
	}
}

// An observation is not proof the task never ran. The fresh creator supplies
// its separate Create ACK/no-Start-attempt history before using this predicate.
func nativeUnstartedCleanupObservation(d *container.Details) bool {
	return nativeInactiveCleanupObservation(d) && (d.Status == "created" || d.Status == "" && d.EmptyTaskStateObserved)
}
