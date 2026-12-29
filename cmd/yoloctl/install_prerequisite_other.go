//go:build !linux || !amd64

package main

import (
	"context"

	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// installPrerequisite is the failed host prerequisite, or "" when it holds.
func installPrerequisite(ctx context.Context) string {
	if vmhost.InspectHostTools(ctx).Limactl != "" {
		return ""
	}
	return "Lima is needed: install it and put limactl on PATH"
}
