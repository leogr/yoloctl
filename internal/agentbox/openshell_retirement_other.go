//go:build !linux

package agentbox

import (
	"context"

	"github.com/leogr/yoloctl/internal/container"
)

// nativeRetiredRun exists only on the Linux VM controller, which alone stops
// native runs.
type nativeRetiredRun struct{}

// CheckRestartTarget has nothing to compare: no stop here completes a native
// retirement.
func CheckRestartTarget(context.Context, string, string, *container.Details, bool) error { return nil }
