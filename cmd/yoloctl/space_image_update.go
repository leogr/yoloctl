package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
)

func recreateSpaceImage(cmd *cobra.Command, boot *spaceconfig.Bootstrap) error {
	if err := vmhost.CheckImageUpdate(boot); err != nil {
		return err
	}
	if _, err := controllerMounts(boot); err != nil {
		return err
	}
	if err := vmhost.New().RequireAccountDisk(cmd.Context(), boot.Name, boot.DiskID); err != nil {
		return err
	}
	bundle, err := controller.ExecutableIdentity()
	if err != nil {
		return err
	}
	source, _ := cmd.Flags().GetString("vm-image")
	if cmd.Flags().Changed("vm-image") && source == "" {
		return errors.New("--vm-image requires a prepared image directory")
	}
	rollback, _ := cmd.Flags().GetBool("rollback-vm-image")
	err = replaceSpaceImage(askAboutFolders(cmd), boot, source, rollback, bundle, cmd.ErrOrStderr(), imageUpdateOps{
		resolve: vmhost.ResolveImage,
		remove:  deleteSpaceRuntime,
		start: func(ctx context.Context, b *spaceconfig.Bootstrap, errw io.Writer) error {
			return startControllerSpaceImpl(ctx, b, true, nil, errw)
		},
		save:                 (*spaceconfig.Bootstrap).Save,
		recordChatRetirement: recordChatDataVMRetirement,
	})
	if err != nil {
		return err
	}
	cliInfo(logging.Host, "recreated space %s with VM image %s.", boot.Name, boot.VM.Image)
	return nil
}

// These operations are the existing verified image installer, termination-proof
// teardown, controller deployment and durable bootstrap publication. The host
// lifecycle lock spans this whole transaction. Tests inject boundary failures.
type imageUpdateOps struct {
	resolve              func(context.Context, string, string) (string, error)
	remove               func(context.Context, string, io.Writer) error
	start                func(context.Context, *spaceconfig.Bootstrap, io.Writer) error
	save                 func(*spaceconfig.Bootstrap) error
	recordChatRetirement func(context.Context, *spaceconfig.Bootstrap, io.Writer) error
}

func replaceSpaceImage(ctx context.Context, boot *spaceconfig.Bootstrap, source string, rollback bool, bundle string, errw io.Writer, op imageUpdateOps) error {
	change, err := vmhost.InspectImageUpdate(boot, source, rollback, bundle)
	if err != nil {
		return err
	}
	target, err := change.Prepare(ctx, op.resolve)
	if err != nil {
		return err
	}
	u := boot.ImageUpdate
	// A selected retry deletes no VM, and its new one may already run.
	if u == nil || rollback || u.Phase == "prepared" {
		if err := requireReplacementMounts(ctx, boot); err != nil {
			return err
		}
	}
	if err := verifyChatDataBeforeVMRemoval(ctx, boot, errw); err != nil {
		return err
	}
	if u == nil || rollback {
		u = &spaceconfig.VMImageUpdate{Previous: boot.VM.Image, Target: target, Bundle: bundle, Phase: "prepared"}
		boot.ImageUpdate = u
		if err := op.save(boot); err != nil {
			return err
		}
	}
	removed := u.Phase == "prepared"
	if removed {
		// Deletion proves the previous VM is gone before selection changes. If
		// interrupted after deletion, repeating it is safe; data disk survives.
		if err := op.remove(ctx, boot.Name, errw); err != nil {
			return fmt.Errorf("VM image update pending: %w", err)
		}
		ctx = onlyLookAtFolders(ctx)
		boot.VM.Image = u.Target
		u.Phase = "selected"
		if err := op.save(boot); err != nil {
			return err
		}
	}
	// A selected checkpoint retries boot/deployment without deleting the new VM.
	if err := op.start(ctx, boot, errw); err != nil {
		return fmt.Errorf("replacement failed; accounts/declarations retained; %w: %w", vmhost.PendingImageUpdate(boot), err)
	}
	boot.ImageUpdate = nil
	if err := op.save(boot); err != nil {
		boot.ImageUpdate = u
		return err
	}
	if removed && !rollback && op.recordChatRetirement != nil {
		return op.recordChatRetirement(ctx, boot, errw)
	}
	return nil
}

// requireReplacementMounts runs before a space is closed to delete its VM:
// without one of its folders the replacement can't boot.
func requireReplacementMounts(ctx context.Context, boot *spaceconfig.Bootstrap) error {
	if err := checkSharedFolders(ctx, boot); err != nil {
		return err
	}
	mounts, err := controllerMounts(boot)
	if err != nil {
		return err
	}
	return vmhost.CheckBootFolders(boot.VM.Backend, mounts)
}
