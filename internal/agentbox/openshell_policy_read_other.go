//go:build !linux

package agentbox

import (
	"context"
	"errors"

	"github.com/leogr/yoloctl/internal/container"
)

// OpenShellHelperRecreateReason is a Linux VM controller read.
func (*Config) OpenShellHelperRecreateReason(context.Context, *container.Client, *container.Details) (string, error) {
	return "", errors.New("the OpenShell helper check requires the Linux VM controller")
}

func readNativeRuntimePolicy(context.Context, *container.Client, string, *container.Details) (RuntimePolicy, error) {
	return RuntimePolicy{}, errors.New("native policy reads require the Linux VM controller")
}
