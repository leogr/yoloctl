package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

type spaceVMCompatibilityError struct{ Space, Backend string }

func (e *spaceVMCompatibilityError) command() string {
	cmd := "yoloctl space recreate " + e.Space
	if e.Backend == "firecracker" {
		cmd += " --update-vm-image"
	}
	return cmd
}
func (e *spaceVMCompatibilityError) Error() string {
	return fmt.Sprintf("this space's VM was made by an older yoloctl; its OpenShell setup cannot run this build's boxes. Run `%s`, then retry this command", e.command())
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
	prompt := fmt.Sprintf("This space's VM was made by an older yoloctl: its OpenShell setup cannot run this build's boxes. Recreate VM %s now? Accounts, box settings and host workdirs are kept; running boxes and sessions stop, and ephemeral workdirs are lost. The requested operation then continues. [y/N]: ", boot.Name)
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
