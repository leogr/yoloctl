package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func hasManageAccessReceipt(step chatui.ManageStep) bool {
	if !step.LiveAccess {
		return false
	}
	switch step.Kind {
	case chatui.ManageAdd, chatui.ManageRemove, chatui.ManageOpen, chatui.ManageClose, chatui.ManageCreateChannel, chatui.ManageRestore:
		return true
	}
	return false
}

func runManageAccessStep(ctx context.Context, step chatui.ManageStep, argv, env []string) (string, []string, string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", nil, chatui.ManageRefused, err
	}
	cmd := exec.CommandContext(ctx, self, append(argv, "--json", "--manage-access-child")...)
	cmd.Env = append(viewChildEnv(), env...)
	stdout := boundedBuffer{Limit: 2 << 20}
	stderr := &tailBuffer{limit: 4096}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	err = cmd.Run()
	words := lastLine(strings.TrimSpace(stderr.String()))
	var reply chatChannelSnapshot
	if decodeBoundedJSON(&stdout.Buffer, &reply, stdout.Limit) != nil || reply.RoomID != step.Room || reply.DiskID != step.Disk {
		if err == nil {
			err = fmt.Errorf("channel access reply was incomplete")
		} else if manageOutcome(err) == chatui.ManageRefused {
			return words, nil, chatui.ManageRefused, err
		}
		return words, nil, chatui.ManageUncertain, err
	}
	var printable bytes.Buffer
	state := chatui.ManageDone
	if group := reply.AccessGroup; group != nil {
		action := "create"
		if step.Kind == chatui.ManageRestore {
			action = "restore"
		}
		if (step.Kind != chatui.ManageCreateChannel && step.Kind != chatui.ManageRestore) || group.Action != action || !group.valid(reply.Generation, err == nil) ||
			reply.Generation != uint64(step.Generation)+1 || group.Name != step.Channel ||
			(step.ChannelID != "" && group.ChannelID != step.ChannelID) ||
			(step.AccessChannelID != "" && group.AIRCID != step.AccessChannelID) {
			return words, nil, chatui.ManageUncertain, fmt.Errorf("channel access response did not match the reviewed group")
		}
		targets := make([]chatui.ManageMemberIdentity, 0, len(step.MemberIdentities))
		for _, completed := range group.Completed {
			targets = append(targets, chatui.ManageMemberIdentity{MemberID: completed.MemberID, BoxID: completed.BoxID})
		}
		if failed := group.Failed; failed != nil {
			targets = append(targets, chatui.ManageMemberIdentity{MemberID: failed.MemberID, BoxID: failed.BoxID})
		}
		for _, unsent := range group.Unattempted {
			targets = append(targets, chatui.ManageMemberIdentity{MemberID: unsent.MemberID, BoxID: unsent.BoxID})
		}
		if !slices.Equal(targets, step.MemberIdentities) {
			return words, nil, chatui.ManageUncertain, fmt.Errorf("channel access response did not match the reviewed invitees")
		}
		if printErr := printChannelAccessGroup(&printable, group); printErr != nil {
			return words, nil, chatui.ManageUncertain, printErr
		}
		if err != nil {
			state = chatui.ManagePartial
		}
	} else if action := reply.AccessChange; action != nil {
		expected, _ := channelAccessAction("chat.channel." + step.Kind)
		if reply.Generation != uint64(step.Generation) || action.Action != expected || action.ChannelID != step.ChannelID ||
			action.AIRCID != step.AccessChannelID || action.MemberID != step.MemberID ||
			(step.MemberID != "" && action.BoxID != step.BoxID) ||
			action.verifyDecision(step.Channel, reply.Generation, err == nil) != nil {
			return words, nil, chatui.ManageUncertain, fmt.Errorf("channel access response did not match the reviewed action")
		}
		if printErr := printChannelAccessOutcome(&printable, action); printErr != nil {
			return words, nil, chatui.ManageUncertain, printErr
		}
		if action.State == "refused" {
			state = chatui.ManageServerRefused
		} else if action.State != "applied" || err != nil {
			state = chatui.ManagePartial
		}
	} else {
		return words, nil, chatui.ManageUncertain, fmt.Errorf("channel access reply lacked an outcome")
	}
	return words, strings.Split(strings.TrimSpace(printable.String()), "\n"), state, err
}

func observeManageAccessResult(step chatui.ManageStep, snapshot *chatui.ManageSnapshot) ([]string, error) {
	if snapshot == nil || !snapshot.LiveAccess || snapshot.Disk != step.Disk || snapshot.Room != step.Room {
		return nil, fmt.Errorf("channel room identity changed; review the catalog again")
	}
	var channel *chatui.ManagedChannel
	for i, entry := range snapshot.Channels {
		if entry.Archived || entry.Name != step.Channel {
			continue
		}
		if step.ChannelID != "" && (entry.ID != step.ChannelID || entry.AIRCID != step.AccessChannelID) ||
			step.ChannelID == "" && snapshot.Generation != step.Generation+1 {
			break
		}
		channel = &snapshot.Channels[i]
		break
	}
	if channel == nil || channel.Access == nil {
		return nil, fmt.Errorf("channel identity changed; review the catalog again")
	}
	access := channel.Access
	if access.Unavailable != "" {
		return nil, errors.New(access.Unavailable)
	}
	mode := managedchat.ChannelMode(access.Mode)
	if mode != managedchat.ChannelClosed && mode != managedchat.ChannelOpen {
		return nil, errors.New("the reviewed channel access was not observed")
	}
	lines := []string{"Current access · " + accessModeTitle(mode)}
	if step.MemberID == "" {
		return lines, nil
	}
	if !slices.ContainsFunc(snapshot.Boxes, func(box chatui.ManagedBox) bool {
		return box.Member == step.MemberID && box.MemberBox == step.BoxID
	}) {
		return nil, errors.New("reviewed channel membership changed")
	}
	granted := access.Grants[step.MemberID]
	return append(lines, fmt.Sprintf("Granted · %t", granted), fmt.Sprintf("Readable · %t", granted || mode == managedchat.ChannelOpen),
		fmt.Sprintf("Invitation pending · %t", access.Pending[step.MemberID]),
		fmt.Sprintf("Joined sessions · %d", access.Joined[step.MemberID])), nil
}
