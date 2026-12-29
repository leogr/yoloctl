package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
)

type spaceVMCompatibilityError struct {
	Space, Backend string
	// OldPlaces: the VM has the shared folders at their paths on the computer,
	// as an older yoloctl put them. Only the upgrade replaces such a VM.
	OldPlaces bool
}

func (e *spaceVMCompatibilityError) command() string {
	cmd := "yoloctl space recreate " + e.Space
	if e.Backend == "firecracker" {
		cmd += " --update-vm-image"
	}
	return cmd
}
func (e *spaceVMCompatibilityError) Error() string {
	if e.OldPlaces {
		return fmt.Sprintf("Space %[1]s stays on its current build: this build keeps shared folders at other places inside the VM, so it needs a new VM. Run yoloctl space upgrade %[1]s in a terminal and answer yes to the VM recreation question.", e.Space)
	}
	return fmt.Sprintf("this space's VM was made by an older yoloctl; its OpenShell setup cannot run this build's boxes. Run `%s`, then retry this command", e.command())
}

var configuredMounts = func(space string) ([]vmhost.Mount, error) { return vmhost.New().InstanceMounts(space) }

// sharesAtOldPlaces reads what the VM boots with.
func sharesAtOldPlaces(space string) (bool, error) {
	mounts, err := configuredMounts(space)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // no VM yet
	}
	return slices.ContainsFunc(mounts, func(m vmhost.Mount) bool { return m.MountPoint == "" || m.MountPoint == m.Location }), err
}

// renewVMAtOldPlaces runs before a new build is selected and before anything is
// started. The upgrade offers the new VM, and reports whether it was made.
func renewVMAtOldPlaces(cmd *cobra.Command, boot *spaceconfig.Bootstrap) (bool, error) {
	old, err := sharesAtOldPlaces(boot.Name)
	if err != nil || !old {
		return false, err
	}
	err = asUserError(&spaceVMCompatibilityError{Space: boot.Name, Backend: boot.VM.Backend, OldPlaces: true})
	if cmd.Name() == "upgrade" {
		err = offerSpaceVMRecreate(cmd, boot, err)
	}
	return err == nil, err
}

var checkCommandVMCompatibility = checkRunningSpaceVMCompatibility
var recreateCompatibleSpace func(*cobra.Command, *spaceconfig.Bootstrap) error

// Root construction registers completion callbacks which route back here.
// Bind this execution seam after variable initialization, never as an init
// expression that closes that callback dependency cycle.
func init() { recreateCompatibleSpace = executeCompatibleSpaceRecreate }

func executeCompatibleSpaceRecreate(cmd *cobra.Command, boot *spaceconfig.Bootstrap) error {
	root := newClientRootCmd()
	root.SetIn(cmd.InOrStdin())
	root.SetOut(cmd.OutOrStdout())
	root.SetErr(cmd.ErrOrStderr())
	args := []string{"space", "recreate", boot.Name, "--force"}
	if boot.VM.Backend == "firecracker" {
		args = append(args, "--update-vm-image")
	}
	root.SetArgs(args)
	return root.ExecuteContext(cmd.Context())
}

func checkRunningSpaceVMCompatibility(ctx context.Context, boot *spaceconfig.Bootstrap) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if boot.ImageUpdate != nil {
		return pendingImageUpdate(boot)
	}
	if boot.VM.Backend != "firecracker" {
		return checkSpaceOpenShellImage(ctx, boot)
	}
	inst, found, err := findSpaceInstance(ctx, boot.Name)
	if err != nil {
		return err
	}
	if !found || inst.Status != "Running" {
		return nil
	} // box commands never boot a stopped VM
	return checkSpaceOpenShellImage(ctx, boot)
}

// The original box request has not been sent. Only a typed, read-only VM
// mismatch can offer recreation; lost replies and arbitrary errors never retry.
func ensureCommandVMCompatibility(cmd *cobra.Command, space string) error {
	_, err := prepareCommandVMCompatibility(cmd, space)
	return err
}

// prepareCommandVMCompatibility reports whether the approved repair already
// deployed this build, so upgrade can continue without selecting it again.
func prepareCommandVMCompatibility(cmd *cobra.Command, space string) (bool, error) {
	boot, err := loadRequiredSpaceBootstrap(space)
	if err != nil {
		return false, err
	}
	err = checkCommandVMCompatibility(cmd.Context(), boot)
	if err == nil {
		return false, nil
	}
	if err = offerSpaceVMRecreate(cmd, boot, err); err != nil {
		return false, err
	}
	current, err := loadRequiredSpaceBootstrap(space)
	if err != nil {
		return false, err
	}
	return true, checkCommandVMCompatibility(cmd.Context(), current) // one attempt, never a prompt loop
}

// recreateSpaceForUpgrade is the upgrade's approved VM replacement, which
// also switches the chat room.
var recreateSpaceForUpgrade = recreateWithChatDataUpgrade

func offerSpaceVMRecreate(cmd *cobra.Command, boot *spaceconfig.Bootstrap, cause error) error {
	var mismatch *spaceVMCompatibilityError
	if !errors.As(cause, &mismatch) {
		return cause
	}
	if err := cmd.Context().Err(); err != nil {
		return err
	}
	if !vmRepairInteractive(cmd) {
		return cause
	}
	if cmd.Name() == "upgrade" {
		// A yes switches the chat room here, before the ordinary VM offer:
		// the person reads the one-way database warning before answering.
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), chatUploadsVMSentence(boot.Name))
	}
	reason, afterwards := "its OpenShell setup cannot run this build's boxes", ""
	if mismatch.OldPlaces {
		reason, afterwards = "this build keeps shared folders at other places inside the VM", " Start boxes afterwards."
	}
	prompt := fmt.Sprintf("This space's VM was made by an older yoloctl: %s. Recreate VM %s now? %s The requested operation then continues.%s [y/N]: ", reason, boot.Name, newVMEffects, afterwards)
	consent, err := readSpaceUpgradeConsent(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), prompt)
	if err != nil {
		return err
	}
	if consent != upgradeAccepted {
		return cause
	}
	if cmd.Name() == "upgrade" {
		var retained *bootedRetainedVMError
		return recreateSpaceForUpgrade(cmd, boot, errors.As(cause, &retained))
	}
	return recreateCompatibleSpace(cmd, boot)
}
func vmRepairInteractive(cmd *cobra.Command) bool {
	return stdinIsTerminalFn(cmd.InOrStdin()) && writerIsTerminal(cmd.ErrOrStderr())
}

func commandNeedsVMCompatibility(cmd *cobra.Command) bool {
	if flag := cmd.Flag("template"); flag != nil && flag.Value.String() != "" {
		// A reviewed template belongs to the running controller. Offer no VM
		// replacement before it has validated the bound plan.
		return false
	}
	if flag := cmd.Flag("manifest-only"); flag != nil && flag.Value.String() == "true" {
		return false
	}
	switch commandMethod(cmd) {
	case "box.create", "box.copy", "box.start", "box.restart", "box.recreate", "box.reconcile", "box.destroy":
		return true
	}
	return false
}

// vmReplacementError is for a space whose old VM is gone and whose new one
// failed. A Lima space can still select the previous build, which a plain
// start refuses. Only an upgrade has box declarations left to update.
func vmReplacementError(ctx context.Context, boot *spaceconfig.Bootstrap, cause error) error {
	if boot.VM.Backend == "firecracker" {
		return fmt.Errorf("replacement failed; persistent data retained; retry space start %s: %w", boot.Name, cause)
	}
	then := ""
	if isSpaceUpgrade(ctx) {
		then = fmt.Sprintf(", then yoloctl space upgrade %s again", boot.Name)
	}
	return fmt.Errorf("VM replacement failed. The data disk was kept. Run yoloctl space start %s --update-controller%s. Cause: %w", boot.Name, then, cause) //nolint:staticcheck // approved sentence
}
