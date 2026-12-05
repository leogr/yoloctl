//go:build !linux

package agentbox

import "context"

// SweepNativeIncarnations is a Linux VM controller operation.
func (a LiveApplier) SweepNativeIncarnations(context.Context) error { return nil }
