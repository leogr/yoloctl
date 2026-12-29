package main

import (
	"context"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

var spaceOpenShellInitCommand = vmhost.ShellCommand
var spaceOpenShellInstance = findSpaceInstance

func spaceImageProbe(ctx context.Context) vmhost.OpenShellProbe {
	return vmhost.OpenShellProbe{
		Instance: spaceOpenShellInstance,
		Command:  spaceOpenShellInitCommand,
		Incompatible: func(space, backend string) error {
			return asUserError(&spaceVMCompatibilityError{Space: space, Backend: backend})
		},
		CommandText: remoteCommandString,
		Upgrade:     isSpaceUpgrade(ctx),
	}
}

func checkSpaceOpenShellImage(ctx context.Context, boot *spaceconfig.Bootstrap) error {
	return spaceImageProbe(ctx).Check(ctx, boot)
}
