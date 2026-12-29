package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"syscall"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/spf13/cobra"
)

type spaceUpgradeKey struct{}
type upgradeVMSelectionKey struct{}
type retainedInventoryKey struct{}

func isSpaceUpgrade(ctx context.Context) bool {
	return ctx.Value(spaceUpgradeKey{}) != nil
}

func validateUpgradeVMSelection(offered, current *spaceconfig.Bootstrap) error {
	if current.ImageUpdate != nil {
		return vmhost.PendingImageUpdate(current)
	}
	if !sameUpgradeVMSelection(offered, current) {
		return fmt.Errorf("the selected VM or controller changed during consent. Run yoloctl space upgrade %s again", current.Name)
	}
	if current.Initializing || current.Import != nil || current.DiskUUID == "" || current.Bundle == "" || current.Generation == "" {
		return fmt.Errorf("space %[1]s has an incomplete deployment. Run yoloctl space start %[1]s to resume setup before upgrading", current.Name)
	}
	return nil
}

func sameUpgradeVMSelection(a, b *spaceconfig.Bootstrap) bool {
	return a.DiskID == b.DiskID && a.DiskUUID == b.DiskUUID &&
		a.VM.Backend == b.VM.Backend && a.VM.LimaHome == b.VM.LimaHome &&
		a.VM.Image == b.VM.Image && a.Bundle == b.Bundle && a.Generation == b.Generation
}

// Start only the retained stopped VM. The controller used for inspection
// belongs to that VM, and even a matching invoking build leaves it selected.
func prepareRetainedUpgradeVM(cmd *cobra.Command, offered *spaceconfig.Bootstrap) (*spaceconfig.Bootstrap, bool, error) {
	return prepareRetainedUpgradeVMFor(cmd, offered, "Starting space %s to check chat data before VM replacement.")
}

// prepareRetainedUpgradeVMFor is prepareRetainedUpgradeVM with the notice
// shown when it starts a stopped space (one %s for the space).
func prepareRetainedUpgradeVMFor(cmd *cobra.Command, offered *spaceconfig.Bootstrap, starting string) (*spaceconfig.Bootstrap, bool, error) {
	release, err := lockHostLifecycle(cmd, offered.Name)
	if err != nil {
		return nil, false, err
	}
	defer release()
	ctx := cmd.Context()
	boot, err := loadRequiredSpaceBootstrap(offered.Name)
	if err != nil {
		return nil, false, err
	}
	if err := validateUpgradeVMSelection(offered, boot); err != nil {
		return nil, false, err
	}
	if err := validateInstancePaths(boot.VM.Backend, boot.Name); err != nil {
		return nil, false, asUserError(err)
	}
	inst, found, err := controllerSpaceLookup(ctx, boot.Name)
	if err != nil {
		return nil, false, err
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, fmt.Errorf("space %s has no retained VM to inspect. Restore the retained VM before retrying the upgrade", boot.Name)
	}
	switch inst.Status {
	case "Running":
		return boot, true, nil
	case "Paused":
		if inst.StatusDetail != "" {
			return nil, false, asUserError(errors.New(inst.StatusDetail))
		}
	case "Stopped":
		vm := newDeploymentVM()
		if err := vm.RequireAccountDisk(ctx, boot.Name, boot.DiskID); err != nil {
			return nil, false, err
		}
		if err := checkSharedFolders(askAboutFolders(cmd), boot); err != nil {
			return nil, false, err
		}
		cliNotice(logging.Host, starting, boot.Name)
		if reader, _ := ctx.Value(retainedChatInventoryKey{}).(*retainedChatReader); reader != nil {
			reader.started = true
		}
		mounts, err := controllerMounts(boot)
		if err != nil {
			return nil, false, err
		}
		if old, err := sharesAtOldPlaces(boot.Name); err != nil {
			return nil, false, err
		} else if old {
			// The space's own controller and containers still need the shares there.
			for i := range mounts {
				if slices.ContainsFunc(boot.Mounts, func(m spaceconfig.Mount) bool { return m.Source == mounts[i].Location }) {
					mounts[i].MountPoint = ""
				}
			}
		}
		if err := deploymentBoot(vm).StartRetained(ctx, boot, mounts); err != nil {
			return nil, false, fmt.Errorf("start retained VM to check chat data: %w", err)
		}
		if err := deployRetainedUpgradeController(ctx, boot, cmd.ErrOrStderr()); err != nil {
			return nil, false, err
		}
		return boot, false, nil
	}
	return nil, false, fmt.Errorf("cannot inspect space %s while its VM reports %q. Check yoloctl space show %s before upgrading", boot.Name, inst.Status, boot.Name)
}

func deployRetainedUpgradeController(ctx context.Context, boot *spaceconfig.Bootstrap, errw io.Writer) error {
	if err := validateUpgradeVMSelection(boot, boot); err != nil {
		return err
	}
	root, err := controllerConfigRoot()
	if err != nil {
		return err
	}
	identity, err := controller.ExecutableIdentity()
	if err != nil {
		return err
	}
	if boot.Bundle == identity {
		// The chat check needs the chat an interrupted deployment left pending.
		err = vmhost.ProvisionChat(ctx, boot, func() error { return nil }, errw)
	}
	if err == nil {
		err = deployInitializedController(ctx, boot, root, nil, errw)
	}
	if err != nil {
		if ctx.Err() == nil && controller.RefusedAsOlder(err) {
			return olderChatUpgradeError(boot.Name, err)
		}
		err = observeSpaceUpgradeFailure(ctx, boot, err, false)
		if ctx.Err() == nil && !haltSpaceUpgrade(err) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			if retainedCompanionMissing(ctx, boot) {
				return fmt.Errorf("the compatible VM lacks its controller companion. Run yoloctl space start %s --update-controller: %w", boot.Name, err)
			}
			if retainedCompanionDiffers(ctx, boot) {
				return fmt.Errorf("An earlier upgrade of space %[1]s was interrupted, and its VM already has another yoloctl build. Run yoloctl space start %[1]s --update-controller, then yoloctl space upgrade %[1]s again.", boot.Name) //nolint:staticcheck // approved sentence
			}
		}
		return fmt.Errorf("bring the selected controller online to check chat data: %w", err)
	}
	return nil
}

// Only the guest can distinguish a missing companion from a failed attempt
// to reach it. This check is used on a retained deployment failure, never on
// a connection failure to a controller the upgrade found running.
func retainedCompanionMissing(ctx context.Context, boot *spaceconfig.Bootstrap) bool {
	probe, cancel := context.WithTimeout(ctx, vmapi.GuestProbeTimeout)
	defer cancel()
	cmd := vmhost.ShellCommand(probe, boot.Name, "sudo", "sh", "-c",
		"test ! -e \"$1\" && test ! -L \"$1\"", "selected-controller", session.VMBinaryPath)
	cmd.Stderr = io.Discard
	if cmd.Run() != nil {
		return false
	}
	state := vmhost.Connect(boot.Name).ControllerService(probe, "state")
	state.Stderr = io.Discard
	raw, err := state.Output()
	return err == nil && probe.Err() == nil && strings.TrimSpace(string(raw)) == "inactive" &&
		checkSpaceOpenShellImage(probe, boot) == nil
}

// retainedCompanionDiffers reports a VM with the program of another build than
// the space selects: an interrupted upgrade installed it and didn't get to
// save its selection.
func retainedCompanionDiffers(ctx context.Context, boot *spaceconfig.Bootstrap) bool {
	probe, cancel := context.WithTimeout(ctx, vmapi.GuestProbeTimeout)
	defer cancel()
	raw, err := readInstalledUpgradeVersion(probe, boot, io.Discard)
	if err != nil {
		return false
	}
	var installed upgradeSourceVersion
	return json.Unmarshal(raw, &installed) == nil && installed.Bundle != "" && installed.Bundle != boot.Bundle
}

func olderChatUpgradeError(space string, err error) error {
	return fmt.Errorf("the selected controller cannot verify the chat data plan. Upgrade %s with yoloctl v0.5.0 first: %w", space, err)
}

// upgradeConnectionAdvice ends the upgrade with what to do. It has no cause
// when the advice says it all.
type upgradeConnectionAdvice struct {
	advice string
	cause  error
}

func (e *upgradeConnectionAdvice) Error() string {
	if e.cause == nil {
		return e.advice
	}
	return e.advice + " (" + e.cause.Error() + ")"
}
func (e *upgradeConnectionAdvice) Unwrap() error { return e.cause }

func haltSpaceUpgrade(err error) bool {
	var advice *upgradeConnectionAdvice
	return cliUncertain(err) || errors.As(err, &advice)
}

func spaceUpgradeRequestError(ctx context.Context, boot *spaceconfig.Bootstrap, req controller.Request, err error) error {
	if !isSpaceUpgrade(ctx) {
		return err
	}
	operation, registered := controllerOperations[req.Method]
	read := registered && !operation.Mutates
	var lost *controller.OutcomeUnknown
	if read && errors.As(err, &lost) && lost.ID == req.ID && lost.Method == req.Method && lost.Space == req.Space {
		// The transport shares this error with mutations. Read-only calls
		// have no operation receipt, so retain the request identity and cause.
		failure := fmt.Errorf("controller read %s (request %s) lost its reply: %w", lost.Method, lost.ID, lost.Cause)
		return observeSpaceUpgradeFailure(ctx, boot, failure, false)
	}
	return spaceUpgradeConnectionError(ctx, boot, err, read)
}

func spaceUpgradeConnectionError(ctx context.Context, boot *spaceconfig.Bootstrap, err error, read bool) error {
	if err == nil || !isSpaceUpgrade(ctx) {
		return err
	}
	var before *controller.BeforeRequestError
	beforeRequest := errors.As(err, &before)
	if !beforeRequest && (!read || !controllerReadLost(err)) && ctx.Err() == nil {
		return err
	}
	firstInventory, _ := ctx.Value(retainedInventoryKey{}).(bool)
	interruptedStart := beforeRequest && firstInventory &&
		(controllerReadLost(err) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET))
	return observeSpaceUpgradeFailure(ctx, boot, err, interruptedStart)
}

func observeSpaceUpgradeFailure(ctx context.Context, boot *spaceconfig.Bootstrap, err error, interruptedStart bool) error {
	if haltSpaceUpgrade(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if cause := ctx.Err(); cause != nil {
		return errors.Join(cause, err)
	}
	status, current := lookupSpaceStateOnDisk(ctx, boot.Name, boot.DiskID)
	if cause := ctx.Err(); cause != nil {
		return errors.Join(cause, err)
	}
	if current == nil {
		return err
	}
	if current.ImageUpdate != nil {
		return &upgradeConnectionAdvice{advice: vmhost.PendingImageUpdate(current).Error(), cause: err}
	}
	if !sameUpgradeVMSelection(boot, current) {
		return err
	}
	switch status {
	case "Stopped":
		return &upgradeConnectionAdvice{advice: fmt.Sprintf("Space %[1]s stopped during upgrade. Run yoloctl space upgrade %[1]s again.", boot.Name), cause: err}
	case "Running":
		if interruptedStart {
			return &upgradeConnectionAdvice{
				advice: fmt.Sprintf("If startup was interrupted before the controller started, stop the space once and run a fresh upgrade. Stopping ends any running work. Do this only when it is safe: yoloctl space stop %[1]s && yoloctl space upgrade %[1]s", boot.Name),
				cause:  err,
			}
		}
	}
	return err
}
