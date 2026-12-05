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

// RemovalInventoryBound reports that one listing of a box's runtime history
// holds more names than removal reads. It is stable: a retry on the same
// version refuses the same way.
type RemovalInventoryBound struct {
	text string
}

func (e *RemovalInventoryBound) Error() string { return e.text }
