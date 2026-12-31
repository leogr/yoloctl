package vm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/processio"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// OpenShellProbe observes the selected image through the host's current
// lookup and command paths. The caller owns the upgrade and CLI remedies.
type OpenShellProbe struct {
	Instance     func(context.Context, string) (Instance, bool, error)
	Command      func(context.Context, string, ...string) *exec.Cmd
	Incompatible func(space, backend string) error
	CommandText  func([]string) string
	Upgrade      bool
}

// BeforeStart checks existing provisioning. A bundle needs a running guest.
func (p OpenShellProbe) BeforeStart(ctx context.Context, boot *spaceconfig.Bootstrap) error {
	if usesImageBundle(boot.VM.Backend) {
		return nil
	}
	return p.Check(ctx, boot)
}

// Check checks the template if present and probes a running guest. The
// caller establishes that a bundle-backed VM is running before this call.
func (p OpenShellProbe) Check(ctx context.Context, boot *spaceconfig.Bootstrap) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !usesImageBundle(boot.VM.Backend) {
		err := lima.CheckOpenShellVM(boot.Name)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		} // a fresh VM uses this build's template
		if errors.Is(err, lima.ErrOpenShellVMTooOld) {
			return p.Incompatible(boot.Name, "lima")
		}
		if err != nil {
			return err
		}
		inst, found, err := p.Instance(ctx, boot.Name)
		if err != nil || !found || inst.Status != "Running" {
			return err
		}
	}
	return p.Running(ctx, boot)
}

// Running asks the running guest for evidence, without installing anything.
func (p OpenShellProbe) Running(ctx context.Context, boot *spaceconfig.Bootstrap) error {
	if !usesImageBundle(boot.VM.Backend) {
		return p.checkRunningLimaNFT(ctx, boot)
	}
	raw, err := json.Marshal(vmwire.UnitRequest{Action: "inventory", Unit: vmwire.Unit{Name: vmwire.LegacyPortUnitPrefix}})
	if err != nil {
		return err
	}
	args := []string{"sudo", "/sbin/yoloctl-init", "unit"}
	cmd := p.Command(ctx, boot.Name, args...)
	cmd.Stdin = bytes.NewReader(raw)
	var stderr spaceOpenShellInitError
	err = processio.Capture(ctx, cmd, &stderr, false, 2*time.Minute)
	if cause := ctx.Err(); cause != nil {
		return p.contextError("check VM image OpenShell support", cause, args, stderr)
	}
	if err == nil && !stderr.overflow {
		return nil
	}
	if !stderr.overflow && strings.Contains(string(stderr.data), "invalid managed service identity") {
		if vmapi.IsLibkrun(boot.VM.Backend) {
			// An automatic recreation would keep the incompatible image.
			return fmt.Errorf("this space needs a compatible libkrun trial image. Run yoloctl space recreate %s --vm-image DIR with the image for this build", boot.Name)
		}
		return p.Incompatible(boot.Name, "firecracker")
	}
	if stderr.overflow {
		err = errors.Join(err, errors.New("guest init diagnostic exceeded capture bound"))
	}
	return fmt.Errorf("check VM image OpenShell support: %w", err)
}

// Lima may report Running even when its system provision failed. Check the
// fixed guest executable before controller/box effects, without installing it.
func (p OpenShellProbe) checkRunningLimaNFT(ctx context.Context, boot *spaceconfig.Bootstrap) error {
	const probe = "if ! test -x /usr/sbin/nft || ! /usr/sbin/nft --version >/dev/null 2>&1; then exit 78; fi"
	args := []string{"sudo", "sh", "-c", probe}
	cmd := p.Command(ctx, boot.Name, args...)
	var stderr spaceOpenShellInitError
	diagnostics, flush := Notices(&stderr).ToolCapture(ctx, cmd)
	err := processio.Capture(ctx, cmd, diagnostics, false, 2*time.Minute)
	flush()
	if cause := ctx.Err(); cause != nil {
		return p.contextError("check Lima OpenShell nft support", cause, args, stderr)
	}
	if stderr.overflow {
		return errors.Join(errors.New("guest nft diagnostic exceeded capture bound"), err)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 78 {
		return p.Incompatible(boot.Name, "lima")
	}
	if exit != nil && exit.ExitCode() == 255 { // SSH's own code: no command reaches the VM
		if p.Upgrade {
			return fmt.Errorf("The VM of space %[1]s doesn't answer. If it still doesn't in a minute and it's safe to stop all work in this space, run yoloctl space stop %[1]s && yoloctl space upgrade %[1]s", boot.Name) //nolint:staticcheck // shown to the person as written
		}
		return fmt.Errorf("The VM of space %[1]s doesn't answer. If it still doesn't in a minute, run yoloctl space stop %[1]s and then yoloctl space start %[1]s.", boot.Name) //nolint:staticcheck // shown to the person as written
	}
	if err != nil {
		return fmt.Errorf("check Lima OpenShell nft support: %w", err)
	}
	return nil
}

func (p OpenShellProbe) contextError(check string, cause error, args []string, stderr spaceOpenShellInitError) error {
	if !errors.Is(cause, context.DeadlineExceeded) {
		return fmt.Errorf("%s: %w", check, cause)
	}
	output := "no stderr output"
	switch {
	case stderr.overflow:
		output = fmt.Sprintf("stderr (first %d bytes) %q", spaceOpenShellDiagnosticLimit, stderr.data)
	case len(stderr.data) != 0:
		output = fmt.Sprintf("stderr %q", stderr.data)
	}
	return fmt.Errorf("%s: %w (guest command %s, %s)", check, cause, p.CommandText(args), output)
}

const spaceOpenShellDiagnosticLimit = 512

// Named storage avoids promoted ReaderFrom bypasses during exec's io.Copy.
type spaceOpenShellInitError struct {
	data     []byte
	overflow bool
}

func (w *spaceOpenShellInitError) Write(p []byte) (int, error) {
	n := len(p)
	keep := spaceOpenShellDiagnosticLimit - len(w.data)
	if keep > len(p) {
		keep = len(p)
	}
	w.data = append(w.data, p[:keep]...)
	if keep < n {
		w.overflow = true
	}
	return n, nil
}
