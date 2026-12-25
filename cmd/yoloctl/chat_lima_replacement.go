package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// A fresh current or older Lima chat profile can have a service writer. Use
// the controller selected by the old guest, with admission drained. An older
// VM without the profile cannot have this service, so it needs no new RPC.
// For states other than Running, the existing teardown checks VM shutdown.
func quiesceLimaChatForReplacement(ctx context.Context, boot *spaceconfig.Bootstrap, notice io.Writer) (func(), error) {
	nothing := func() {}
	inst, found, err := findSpaceInstance(ctx, boot.Name)
	if err != nil || !found || inst.Status != "Running" {
		return nothing, err
	}
	check := vmhost.ShellCommand(ctx, boot.Name, "sudo", "sh", "-c", `if [ -e "$1" ] || [ -L "$1" ]; then echo present; else echo absent; fi`, "chat-profile", vmwire.LimaChatProvision)
	flush := lima.AttachDiagnosticStderr(ctx, check, notice)
	raw, err := check.Output()
	flush()
	if err != nil {
		return nothing, err
	}
	switch strings.TrimSpace(string(raw)) {
	case "absent":
		return nothing, nil
	case "present":
	default:
		return nothing, errors.New("cannot establish the old VM's chat profile")
	}
	resume := func() {
		recoverCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		inst, found, err := findSpaceInstance(recoverCtx, boot.Name)
		if err != nil || !found || inst.Status != "Running" {
			return
		}
		_ = controllerControl(recoverCtx, boot, "control.resume", notice)
	}
	if err := drainBeforeDeployment(ctx, boot, notice); err != nil {
		resume()
		return nothing, err
	}
	cmd := vmhost.ShellCommand(ctx, boot.Name, "sudo", vmwire.GuestBinary, vmwire.LimaChatCommand, "quiesce-room")
	if err := lima.RunWithDiagnosticOutput(ctx, cmd, notice); err != nil {
		resume()
		return nothing, err
	}
	return resume, nil
}

func limaChatReplacementRemedy(space string) string {
	return fmt.Sprintf("run `yoloctl space stop %[1]s`, then `yoloctl space recreate %[1]s`", space)
}

func limaChatRetirementError(ctx context.Context, space string, cause error) error {
	remedy := limaChatReplacementRemedy(space)
	if isSpaceUpgrade(ctx) {
		remedy += fmt.Sprintf(". To finish the upgrade, then run `yoloctl space upgrade %s`.", space)
	}
	return fmt.Errorf("could not retire Lima chat before replacement. Old VM retained: %w. To replace it, %s", cause, remedy)
}
