package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

func chatUploadsVMSentence(space string) string {
	return fmt.Sprintf("If this space has a chat room, the upgrade can change how it stores uploads and channel access. Servers without invitation support cannot open the upgraded database. To keep a copy first, use the yoloctl build selected for this space and run yoloctl space export %s FILE --stop.", space)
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
	reader, ok := ctx.Value(retainedChatInventoryKey{}).(*retainedChatReader)
	if !ok {
		return false, errors.New("space upgrade requires a retained chat reader")
	}
	snapshot, err := readRetainedChatInventory(ctx, reader, boot, false, chatDataUpgradePlan{}, cmd.ErrOrStderr())
	if err != nil {
		if haltSpaceUpgrade(err) || errors.Is(err, ctx.Err()) {
			return false, err
		}
		return false, keptSpaceUpgrade(fmt.Sprintf("Space %[1]s stays on its current build: its chat room could not be checked (%[2]s). Resolve that, then run yoloctl space upgrade %[1]s again.", space, err), false, started)
	}
	if err := requireSettledRetainedChat(space, snapshot.Room); err != nil {
		return false, err
	}
	reader.reviewed, reader.room = boot, snapshot.Room
	room := snapshot.Room
	if room == nil || !room.Prepared || !room.Enabled {
		return false, nil
	}
	if !vmhost.HasChatUpgradeTarget(boot.VM.Backend) {
		return false, keptSpaceUpgrade(fmt.Sprintf("This trial cannot upgrade the chat room in space %s, so keep using the selected trial build %s.", boot.Name, boot.Bundle), false, started)
	}
	if room.Distribution == "invites" && room.UploadIDs {
		if !vm.chatServerCurrent {
			if vm.asked {
				return false, keptSpaceUpgrade(fmt.Sprintf("Space %[1]s stays on its current build: this upgrade needs this build's VM. Run yoloctl space upgrade %[1]s in a terminal and answer yes to the VM recreation question.", space), false, started)
			}
			// The remedy refers to the comparison notice, which quiet and
			// error-only logging would otherwise have suppressed.
			if vm.comparisonNote != "" && logging.Verbosity() < prettylog.Normal {
				cliLog(slog.LevelError, logging.Host, "Space %s: %s.", space, vm.comparisonNote)
			}
			return false, keptSpaceUpgrade(fmt.Sprintf("Space %[1]s stays on its current build: could not verify the selected VM chat distribution. Resolve the VM comparison problem reported above, then run yoloctl space upgrade %[1]s again.", space), false, started)
		}
		if room.Schema < managedchat.LiveAccessRoomSchema {
			if !vm.asked {
				cliNotice(logging.Host, "%s", chatUploadsVMSentence(space))
			}
			if _, err := prepareChatDataUpgradeOnVM(cmd, boot, wasRunning); err != nil {
				if errors.Is(err, errChatDataUpgradeDeclined) {
					return false, keptSpaceUpgrade(fmt.Sprintf("Space %s stays on its current build. Run yoloctl space upgrade %s when you want to move its chat data.", space, space), true, started)
				}
				return false, err
			}
		}
		return false, nil
	}
	if room.Distribution != "predecessor" {
		return false, keptSpaceUpgrade(fmt.Sprintf("Space %[1]s stays on its current build: its chat programs reported an unknown distribution. Run yoloctl space upgrade %[1]s again.", space), false, started)
	}
	if !vm.asked {
		reason := "this space needs a chat server that supports channel invitations"
		if room.Move {
			reason = "this space's chat room moves to the VM service, which needs this build's VM"
		} else if !room.UploadIDs {
			reason = "this space's chat room has no upload IDs, which this build's chat needs"
		}
		need := spaceVMReplacementFor(boot, reason)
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

func keptSpaceUpgradeDeclined(err error) (string, bool) {
	var kept *spaceUpgradeKept
	if errors.As(err, &kept) && kept.declined && !IsUserError(err) {
		return kept.message, true
	}
	return "", false
}
