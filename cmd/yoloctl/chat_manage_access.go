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
	"github.com/leogr/yoloctl/internal/layout"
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

type manageManifestReceipt struct {
	Space          string                     `json:"space"`
	Box            string                     `json:"box"`
	BoxID          string                     `json:"box_id"`
	MemberID       string                     `json:"member_id,omitempty"`
	RoomID         string                     `json:"room_id,omitempty"`
	DiskID         string                     `json:"disk_id,omitempty"`
	Generation     uint64                     `json:"generation,omitempty"`
	DefaultChannel enrollmentInvitationTarget `json:"default_channel,omitzero"`
	Invitations    *chatEnrollmentInvitations `json:"invitations,omitempty"`
	Effects        *teamBoxOutcome            `json:"effects,omitempty"`
}

func runManageCreateStep(ctx context.Context, step chatui.ManageStep, space string, argv []string) (string, manageManifestReceipt, []string, string, error) {
	out, words, err := runManageJSONStep(ctx, argv)
	var receipt manageManifestReceipt
	if decodeBoundedJSON(bytes.NewReader(out), &receipt, 2<<20) != nil || receipt.Space != space || receipt.Box != step.Box || layout.ValidateIdentity(receipt.BoxID) != nil {
		if err != nil {
			return words, receipt, nil, manageOutcome(err), err
		}
		return "", receipt, nil, chatui.ManageUncertain, errors.New("box create reply did not identify the saved declaration")
	}
	if receipt.MemberID == "" {
		if err != nil {
			return words, receipt, nil, chatui.ManagePartial, err
		}
		if step.AutomaticEnrollment {
			return words, receipt, nil, chatui.ManageUncertain, errors.New("team box creation did not identify the new member")
		}
		return words, receipt, nil, chatui.ManageDone, nil
	}
	state := chatui.ManageDone
	if err != nil {
		state = chatui.ManagePartial
	}
	if layout.ValidateIdentity(receipt.MemberID) != nil || receipt.RoomID != step.Room || receipt.DiskID != step.Disk || receipt.Generation <= uint64(step.Generation) || receipt.DefaultChannel.Name != managedchat.DefaultChannel {
		return words, receipt, nil, chatui.ManageUncertain, errors.New("team box receipt named an unexpected room or member")
	}
	if receipt.Invitations == nil || !receipt.Invitations.matches(receipt.MemberID, receipt.BoxID, receipt.Box, receipt.Generation, []enrollmentInvitationTarget{receipt.DefaultChannel}, err == nil) {
		if err != nil {
			return words, receipt, nil, chatui.ManagePartial, err
		}
		return words, receipt, nil, chatui.ManageUncertain, errors.New("team box receipt did not confirm the default invitation")
	}
	var printable bytes.Buffer
	if printErr := printEnrollmentInvitations(&printable, receipt.Box, receipt.MemberID, receipt.Invitations, state == chatui.ManagePartial); printErr != nil {
		return words, receipt, nil, chatui.ManageUncertain, printErr
	}
	return words, receipt, strings.Split(strings.TrimSpace(printable.String()), "\n"), state, err
}

func runManageEnrollmentStep(ctx context.Context, step chatui.ManageStep, argv []string) (string, []string, string, error) {
	out, words, err := runManageJSONStep(ctx, append(argv, "--json", "--manage-access-child"))
	var unresolved enrollmentUnresolved
	if decodeBoundedJSON(bytes.NewReader(out), &unresolved, 2<<20) == nil &&
		unresolved.OperationID != "" && unresolved.Cause != "" {
		return unresolved.Cause, nil, chatui.ManageUncertain, errors.New(unresolved.Cause)
	}
	var response struct {
		managedchat.Status
		Invitations *chatEnrollmentInvitations `json:"invitations"`
	}
	if decodeBoundedJSON(bytes.NewReader(out), &response, 2<<20) != nil || response.Room == nil ||
		response.Room.ID != step.Room || response.Room.DiskID != step.Disk || response.Invitations == nil {
		if err != nil {
			return words, nil, manageOutcome(err), err
		}
		return "", nil, chatui.ManageUncertain, fmt.Errorf("enrollment reply did not identify the reviewed member and channel")
	}
	member, active := activeChatMember(response.Room, step.Box)
	want := enrollmentInvitationTarget{step.ChannelID, step.AccessChannelID, step.Channel}
	if !active || member.BoxID != step.BoxID {
		return "", nil, chatui.ManageUncertain, fmt.Errorf("enrollment reply named a different box declaration")
	}
	group := response.Invitations
	if !group.matches(member.ID, member.BoxID, step.Box, response.Room.Generation, []enrollmentInvitationTarget{want}, err == nil) {
		return words, nil, chatui.ManageUncertain, errors.New("enrollment reply did not confirm the reviewed invitation")
	}
	var text bytes.Buffer
	state := chatui.ManageDone
	if err != nil {
		state = chatui.ManagePartial
	}
	if printErr := printEnrollmentInvitations(&text, step.Box, member.ID, group, state == chatui.ManagePartial); printErr != nil {
		return "", nil, chatui.ManageUncertain, printErr
	}
	return words, strings.Split(strings.TrimSpace(text.String()), "\n"), state, err
}

func runManageJSONStep(ctx context.Context, argv []string) ([]byte, string, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, "", err
	}
	cmd := exec.CommandContext(ctx, self, argv...)
	cmd.Env = viewChildEnv()
	stdout := boundedBuffer{Limit: 2 << 20}
	stderr := &tailBuffer{limit: 4096}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	err = cmd.Run()
	return stdout.Bytes(), lastLine(strings.TrimSpace(stderr.String())), err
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
	if step.Kind == chatui.ManageEnroll {
		index := slices.IndexFunc(snapshot.Boxes, func(box chatui.ManagedBox) bool {
			return box.Name == step.Box && box.ID == step.BoxID && box.MemberBox == step.BoxID && box.Member != ""
		})
		if index < 0 {
			return nil, errors.New("current membership does not identify the reviewed declaration")
		}
		step.MemberID = snapshot.Boxes[index].Member
	}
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
