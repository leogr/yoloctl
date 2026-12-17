package openshell

import "fmt"

// NativeEffectsUncertain crosses the runtime/controller boundary when an
// external native action was not acknowledged. Current state or error text
// cannot replace the existing private effect checkpoint.
type NativeEffectsUncertain struct{ Cause error }

func (e *NativeEffectsUncertain) Error() string {
	return fmt.Sprintf("native runtime operation interrupted: %v", e.Cause)
}

func (e *NativeEffectsUncertain) Unwrap() error { return e.Cause }

// StoppedRunMountBusy marks EBUSY from unmounting a run's namespace pin or its
// directory. Both unmounts follow this call's Stop acknowledgement and a
// verified inactivity check, so the run is stopped. The unmount attempt stays
// recorded for recovery. Its text and errno are the cause's.
type StoppedRunMountBusy struct{ Cause error }

func (e *StoppedRunMountBusy) Error() string { return e.Cause.Error() }

func (e *StoppedRunMountBusy) Unwrap() error { return e.Cause }

// RemovalInventoryBound reports that one listing of a box's runtime history
// holds more names than removal reads. It is stable: a retry on the same
// version refuses the same way.
type RemovalInventoryBound struct {
	text string
}

func (e *RemovalInventoryBound) Error() string { return e.text }
