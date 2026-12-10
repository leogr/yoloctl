package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

const chatDataUpgradeMethod = "chat.data-mount.upgrade"
const chatDataUpgradeCheckpoint = "chat-data-mount-upgrade.json"

type chatDataUpgradePlan struct {
	Room, Disk string
	Targets    []chatDataUpgradeTarget
}

type chatDataUpgradeTarget struct {
	Box, BoxID, Member string
	Container          string
	Running            bool
}

var errChatDataUpgradeDeclined = errors.New("chat data migration was declined")

func prepareChatDataUpgrade(cmd *cobra.Command, boot *spaceconfig.Bootstrap) (*chatDataUpgradePlan, error) {
	dir, err := layout.SpaceBundleDir(boot.Name)
	if err != nil {
		return nil, err
	}
	raw, err := safepath.ReadFile(dir, chatDataUpgradeCheckpoint, managedchat.MaxDocument)
	if err == nil {
		var saved chatDataUpgradePlan
		if err := decodeBoundedJSON(bytes.NewReader(raw), &saved, managedchat.MaxDocument); err != nil {
			return nil, err
		}
		if saved.Disk != boot.DiskID {
			return nil, errors.New("chat data upgrade checkpoint belongs to a different space disk")
		}
		return &saved, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	plan, err := readChatDataUpgradePlan(cmd.Context(), boot, cmd.ErrOrStderr())
	if err != nil || len(plan.Targets) == 0 {
		return nil, err
	}
	var replace, absent []string
	for _, target := range plan.Targets {
		if target.Container == "" {
			absent = append(absent, target.Box)
		} else {
			replace = append(replace, target.Box)
		}
	}
	if len(replace) != 0 {
		cliNotice(logging.Host, "Chat participant containers to replace: %s.", strings.Join(replace, ", "))
	}
	if len(absent) != 0 {
		cliNotice(logging.Host, "Chat participants already without a container: %s. They stay stopped.", strings.Join(absent, ", "))
	}
	cliNotice(logging.Host, "Replacement loses installed tools and files stored only in these containers, including local AIRC joins, cursors and pending deliveries. Reconcile outstanding deliveries before continuing. Membership, room history, host workdirs and account state stay.")
	if !spaceUpgradeVMInteractive(cmd) {
		return nil, fmt.Errorf("chat data migration needs terminal consent; run yoloctl space upgrade %s in a terminal", boot.Name)
	}
	yes, err := promptYesNo("Move the chat data and replace the listed containers once? [y/N]: ", cmd.InOrStdin(), cmd.ErrOrStderr())
	if err != nil {
		return nil, err
	}
	if !yes {
		return nil, errChatDataUpgradeDeclined
	}
	raw, err = json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	if err := safepath.WriteFile(dir, chatDataUpgradeCheckpoint, raw, 0600); err != nil {
		return nil, err
	}
	return &plan, nil
}

// These reads use the selected old controller. The last released bundle
// already exposes chat.status, box.inventory and the JSON box inspect view.
func readChatDataUpgradePlan(ctx context.Context, boot *spaceconfig.Bootstrap, notice io.Writer) (chatDataUpgradePlan, error) {
	var plan chatDataUpgradePlan
	var status managedchat.Status
	if err := controllerJSON(ctx, boot, "chat.status", nil, nil, &status, notice); err != nil {
		if controller.RefusedAsOlder(err) {
			return plan, fmt.Errorf("the selected controller cannot verify the chat data plan; upgrade %s with yoloctl v0.5.0 first", boot.Name)
		}
		return plan, err
	}
	room := status.Room
	if room == nil || !room.Prepared || !room.RuntimeEnabled {
		return plan, nil
	}
	if room.DiskID != boot.DiskID {
		return plan, errors.New("chat status belongs to a different data disk")
	}
	plan.Room, plan.Disk = room.ID, room.DiskID
	if len(room.Members) == 0 {
		return plan, nil
	}
	var inventory []controllerBoxView
	if err := controllerJSON(ctx, boot, "box.inventory", nil, nil, &inventory, notice); err != nil {
		return plan, err
	}
	mounted := make(map[string]bool)
	for _, m := range status.Members {
		mounted[m.ID] = m.BoxDataProjection
	}
	boxes := make(map[string]controllerBoxView)
	for _, entry := range inventory {
		boxes[entry.State.Name] = entry
	}
	for _, m := range room.Members {
		if m.Revoked || mounted[m.ID] {
			continue
		}
		box := boxes[m.Name]
		if box.Config == nil || box.Config.ID != m.BoxID {
			return plan, fmt.Errorf("chat member %s has no matching box declaration; run yoloctl chat revoke %s --space %s before upgrading", m.Name, m.ID, boot.Name)
		}
		target := chatDataUpgradeTarget{Box: m.Name, BoxID: m.BoxID, Member: m.ID}
		switch box.State.Runtime {
		case boxstate.RuntimeMissing:
			if box.Container != nil {
				return plan, fmt.Errorf("box %s has contradictory runtime inventory", m.Name)
			}
		case boxstate.RuntimeStopped, boxstate.RuntimeRunning:
			var inspect inspectReport
			if err := controllerJSON(ctx, boot, "box.inspect", []string{m.Name}, map[string][]string{"json": {"true"}}, &inspect, notice); err != nil {
				return plan, err
			}
			if box.Container == nil || box.Container.ID == "" || inspect.Runtime == nil || inspect.RuntimeError != "" ||
				inspect.Runtime.Labels[managedchat.RoomLabel] != room.ID || inspect.Runtime.Labels[managedchat.BoxLabel] != m.BoxID || inspect.Runtime.Labels[managedchat.MemberLabel] != m.ID {
				return plan, fmt.Errorf("box %s runtime could not be verified before chat migration", m.Name)
			}
			if inspect.Runtime.Running != (box.State.Runtime == boxstate.RuntimeRunning) {
				return plan, fmt.Errorf("box %s changed runtime state before chat migration; rerun space upgrade", m.Name)
			}
			legacy, err := layout.ChatMemberRelative(room.ID, m.ID)
			if err != nil {
				return plan, err
			}
			exact := 0
			for _, bind := range inspect.Runtime.Mounts {
				if bind.Destination != managedchat.IdentityMount {
					continue
				}
				if !bind.ReadOnly || filepath.Clean(bind.Source) != filepath.Join(layout.AccountDiskMount(room.DiskID), legacy) {
					return plan, fmt.Errorf("box %s has an unverified legacy chat bind", m.Name)
				}
				exact++
			}
			if exact != 1 {
				return plan, fmt.Errorf("box %s has unverified legacy chat binds; inspect it before upgrading", m.Name)
			}
			target.Container, target.Running = box.Container.ID, inspect.Runtime.Running
		default:
			return plan, fmt.Errorf("box %s runtime inventory is unavailable; rerun space upgrade after it can be inspected", m.Name)
		}
		plan.Targets = append(plan.Targets, target)
	}
	return plan, nil
}

func applySpaceChatDataUpgrade(cmd *cobra.Command, boot *spaceconfig.Bootstrap) error {
	plan, err := prepareChatDataUpgrade(cmd, boot)
	if err != nil || plan == nil {
		return err
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	req := controller.Request{ID: rand.Text(), Method: chatDataUpgradeMethod, Space: boot.Name, Dash: -1, Payload: raw}
	if err := callHostController(cmd.Context(), boot, req, controller.ClientIO{Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr()}); err != nil {
		return err
	}
	dir, err := layout.SpaceBundleDir(boot.Name)
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, chatDataUpgradeCheckpoint)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	cliNotice(logging.Host, "Chat data is on the native disk. Active membership and room history were kept.")
	return nil
}
