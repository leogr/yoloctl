package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/spf13/cobra"
)

// chatUploadsVMSentence goes with every VM question of an upgrade: a VM
// replacement is what switches a chat room to upload IDs.
func chatUploadsVMSentence(space string) string {
	return fmt.Sprintf("If this space has a chat room, its uploads change with this VM replacement: the chat server and every box's chat client switch together, and earlier builds cannot open the room database afterwards. To keep a copy first, run yoloctl space export %s FILE --stop.", space)
}

// spaceUpgradeKept ends an upgrade before the controller update: the space
// stays on its current build. A declined question is the person's choice and
// keeps a zero exit status; any other end is a failure with one action.
type spaceUpgradeKept struct {
	message  string
	declined bool
}

func (e *spaceUpgradeKept) Error() string { return e.message }

func keptSpaceUpgrade(message string, declined, started bool) error {
	if started {
		message += " The space was started to check its chat room and is running."
	}
	kept := &spaceUpgradeKept{message: message, declined: declined}
	if declined {
		return kept
	}
	return asUserError(kept)
}

// checkSpaceUpgradeChatRoom runs when the upgrade did not replace the VM. A
// new controller would give every box it creates the new chat client while
// the old VM keeps the old server, so the update goes on only when the room's
// running server has upload IDs, or when there is no room. It reads the room
// through the controller the space is on; a stopped space is started with
// that controller first. A room without upload IDs gets the VM question here
// when none was asked; anything but yes ends the upgrade. It returns true
// when the VM was recreated with this build.
func checkSpaceUpgradeChatRoom(cmd *cobra.Command, space string, vm spaceUpgradeVMResult) (bool, error) {
	offered, err := loadRequiredSpaceBootstrap(space)
	if err != nil {
		return false, err
	}
	// A space without a VM has no old server or client to keep: the
	// upgrade creates its VM as before.
	if _, found, err := controllerSpaceLookup(cmd.Context(), space); err != nil {
		return false, err
	} else if !found {
		return false, nil
	}
	boot, wasRunning, err := prepareRetainedUpgradeVMFor(cmd, offered, "Starting space %s to check its chat room.")
	if err != nil {
		return false, err
	}
	started := !wasRunning
	ctx := cmd.Context()
	if wasRunning {
		// The first read of a space found running carries the interrupted
		// start advice, as on the accepted path.
		ctx = context.WithValue(ctx, retainedInventoryKey{}, true)
	}
	var status managedchat.Status
	if err := controllerJSON(ctx, boot, "chat.status", nil, nil, &status, cmd.ErrOrStderr()); err != nil {
		if ctx.Err() == nil && controller.RefusedAsOlder(err) {
			return false, olderChatUpgradeError(space, err)
		}
		return false, fmt.Errorf("read chat data before upgrade: %w", err)
	}
	room := status.Room
	if room == nil || !room.Prepared || !room.RuntimeEnabled {
		return false, nil
	}
	switch status.UploadIDs {
	case managedchat.UploadIDsYes:
		return false, nil
	case "", managedchat.UploadIDsNo:
		// A controller that predates upload IDs omits the field.
	case managedchat.UploadIDsUnknown:
		if room.Backend.IsService() && vm.chatServerCurrent {
			return false, nil
		}
		return false, keptSpaceUpgrade(fmt.Sprintf("Space %[1]s stays on its current build: its chat server could not be checked (%[2]s). Run yoloctl chat ensure --space %[1]s, then yoloctl space upgrade %[1]s again.", space, chatServerUnobserved(status)), false, started)
	default:
		return false, keptSpaceUpgrade(fmt.Sprintf("Space %[1]s stays on its current build: its chat server could not be checked (unrecognized upload ID state %[2]q). Run yoloctl chat ensure --space %[1]s, then yoloctl space upgrade %[1]s again.", space, status.UploadIDs), false, started)
	}
	if !vm.asked {
		need := spaceVMReplacementFor(boot, "this space's chat room has no upload IDs, which this build's chat needs")
		recreated, result, err := askSpaceUpgradeVM(cmd, boot, need, spaceUpgradeVMResult{})
		if err != nil || recreated {
			return recreated, err
		}
		vm = result
	}
	if vm.noTerminal {
		return false, keptSpaceUpgrade(fmt.Sprintf("Space %[1]s stays on its current build: this upgrade needs your answer about the VM. Run yoloctl space upgrade %[1]s in a terminal.", space), false, started)
	}
	return false, keptSpaceUpgrade(fmt.Sprintf("Space %[1]s stays on its current build: its chat room switches only together with the VM. Run yoloctl space upgrade %[1]s when you want to switch.", space), len(vm.outstanding) == 0, started)
}

// chatServerUnobserved is the cause the controller reported for a room
// whose server it could not observe.
func chatServerUnobserved(status managedchat.Status) string {
	if len(status.Pending) == 0 {
		return "the controller reported no cause"
	}
	return strings.Join(status.Pending, "; ")
}

// keptSpaceUpgradeDeclined reports a declined upgrade that ended before the
// controller update, which cliOperation shows as a notice.
func keptSpaceUpgradeDeclined(err error) (string, bool) {
	var kept *spaceUpgradeKept
	if errors.As(err, &kept) && kept.declined && !IsUserError(err) {
		return kept.message, true
	}
	return "", false
}
