package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

type chatChannelGroupOutcome struct {
	OperationID string                     `json:"operation_id,omitempty"`
	Action      string                     `json:"action"`
	Name        string                     `json:"channel"`
	ChannelID   string                     `json:"channel_id,omitempty"`
	AIRCID      string                     `json:"airc_id,omitempty"`
	Proof       *channelGroupProof         `json:"proof,omitempty"`
	Completed   []channelInvitationOutcome `json:"completed"`
	Failed      *channelInvitationOutcome  `json:"failed,omitempty"`
	Unattempted []channelGroupInvitee      `json:"unattempted"`
	Cause       string                     `json:"cause,omitempty"`
}

type channelGroupProof struct {
	Generation  uint64 `json:"applied_generation"`
	Digest      string `json:"config_sha256"`
	Incarnation string `json:"incarnation"`
}

type channelGroupInvitee struct {
	managedchat.ChannelMember
	Box string `json:"box"`
}

type channelInvitationDecision struct {
	Granted  *bool                   `json:"granted"`
	Readable *bool                   `json:"readable"`
	Pending  *bool                   `json:"pending"`
	Joined   *uint64                 `json:"joined_sessions"`
	Kicked   *uint64                 `json:"kicked_sessions"`
	Mode     managedchat.ChannelMode `json:"mode"`
}

type channelInvitationOutcome struct {
	managedchat.ChannelMember
	Box              string                     `json:"box"`
	Account          string                     `json:"account"`
	Decision         *channelInvitationDecision `json:"decision,omitempty"`
	ObservationError string                     `json:"observation_error,omitempty"`
	Observed         *managedchat.ChannelStatus `json:"observed,omitempty"`
	State            string                     `json:"state"`
	Cause            string                     `json:"cause,omitempty"`
}

func (proof *channelGroupProof) matches(generation uint64) bool {
	return proof != nil && generation != 0 && proof.Generation == generation &&
		chatstream.ValidArtifactHash(proof.Digest) && len(proof.Incarnation) >= 16 && len(proof.Incarnation) <= 80 &&
		strings.IndexFunc(proof.Incarnation, func(ch rune) bool {
			return ch != '-' && (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9')
		}) == -1
}

func (row channelInvitationOutcome) confirmedInvite() bool {
	account, _ := managedchat.AuthAccount(row.MemberID)
	d := row.Decision
	return account != "" && row.Account == account && row.State == "applied" && d != nil &&
		d.Granted != nil && *d.Granted && d.Readable != nil && *d.Readable &&
		d.Pending != nil && d.Joined != nil && d.Kicked != nil && *d.Kicked == 0 &&
		(d.Mode == managedchat.ChannelOpen || d.Mode == managedchat.ChannelClosed)
}

func (group chatChannelGroupOutcome) valid(generation uint64, success bool) bool {
	if (success || len(group.Completed) > 0) && (!group.Proof.matches(generation) ||
		layout.ValidateIdentity(group.ChannelID) != nil || managedchat.ValidateAIRCChannelID(group.AIRCID) != nil) {
		return false
	}
	if success && (group.Failed != nil || len(group.Unattempted) != 0) {
		return false
	}
	for _, row := range group.Completed {
		if !row.confirmedInvite() {
			return false
		}
	}
	if failed := group.Failed; failed != nil {
		return failed.Decision == nil && (failed.State == "refused" || failed.State == "unresolved") &&
			(failed.Observed == nil || failed.Observed.Mode != nil && failed.Observed.ID == group.AIRCID && failed.Observed.Channel == group.Name)
	}
	return true
}

var openGroupChannelAccessControl = openChannelAccessControl

func applyLiveChannelGroup(ctx context.Context, store managedchat.Store, room *managedchat.Room, method string, input chatChannelRequest, inventory managedchat.Inventory, boxes []boxstate.Box) (chatChannelSnapshot, error) {
	var snapshot chatChannelSnapshot
	if err := agentbox.CheckChatMigration(store, room); err != nil {
		return snapshot, err
	}
	if room.DiskID != input.DiskID || room.ID != input.RoomID || room.Generation != input.Generation || !room.Prepared || !room.RuntimeEnabled {
		return snapshot, errors.New("channel room, disk or generation changed; review the catalog before applying")
	}
	if err := checkChatChannelRoles(ctx, store.Space, input, room, boxes); err != nil {
		return snapshot, err
	}
	group := chatChannelGroupOutcome{Action: "create", Name: input.Channel, Completed: []channelInvitationOutcome{}, Unattempted: []channelGroupInvitee{}}
	for _, selected := range input.Members {
		member, err := room.RevokeTarget(selected.MemberID)
		if err != nil || member.Revoked || member.BoxID != selected.BoxID || inventory.Declarations[member.Name] != selected.BoxID {
			return snapshot, errors.New("reviewed channel invitee no longer has the selected enrollment and declaration")
		}
		group.Unattempted = append(group.Unattempted, channelGroupInvitee{ChannelMember: selected, Box: member.Name})
	}
	if method == "chat.channel.create" {
		if slices.ContainsFunc(room.ChannelCatalog(), func(ch managedchat.Channel) bool { return ch.Name == input.Channel }) {
			return snapshot, errors.New("channel is already active; use chat channel add for an explicit invitation")
		}
	} else {
		group.Action, group.ChannelID, group.AIRCID = "restore", input.ChannelID, input.AIRCID
		for _, archived := range room.ArchivedChannels {
			if archived.ID == input.ChannelID && archived.AIRCID == input.AIRCID {
				group.Name = archived.Name
				break
			}
		}
		if group.Name == "" {
			return snapshot, errors.New("archived channel lifecycle changed; review it before restoring")
		}
	}
	control, err := openGroupChannelAccessControl(ctx, store.Space, room, boxes)
	if err != nil {
		return snapshot, err
	}
	if _, err := verifiedChannelAccess(ctx, store, room, control); err != nil {
		return snapshot, err
	}
	saved, err := saveAndApplyChatChannels(ctx, method, input, store, inventory, room, control)
	if saved == nil {
		return snapshot, err
	}
	snapshot = chatChannelSnapshot{RoomID: room.ID, DiskID: room.DiskID, Generation: room.Generation + 1, LiveAccess: true, AccessGroup: &group}
	if err != nil {
		group.Cause = err.Error()
	}
	for _, active := range saved.ChannelCatalog() {
		if active.Name == group.Name && (group.ChannelID == "" || active.ID == group.ChannelID) {
			group.ChannelID = active.ID
			break
		}
	}
	if err != nil {
		return snapshot, err
	}
	next, readErr := store.Load()
	if readErr != nil {
		group.Cause = readErr.Error()
		return snapshot, readErr
	}
	channel, channelErr := next.ActiveChannel(group.ChannelID)
	if channelErr != nil || next.Generation != snapshot.Generation {
		return snapshot, errors.New("channel publication did not preserve the reviewed identity")
	}
	applied, err := verifiedChannelAccess(ctx, store, next, control)
	if err != nil {
		group.Cause = err.Error()
		return snapshot, err
	}
	selected, err := control.ChannelStatus(ctx, channel.Name, applied)
	if err != nil {
		group.Cause = err.Error()
		return snapshot, err
	}
	if selected.State != "active" || selected.Mode == nil ||
		(channel.AIRCID != "" && selected.ID != channel.AIRCID) || (group.AIRCID != "" && selected.ID != group.AIRCID) {
		err := errors.New("server did not prove the reviewed channel lifecycle")
		group.Cause = err.Error()
		return snapshot, err
	}

	if _, err := store.RecordChannelLifecycleIDs(next, []managedchat.ChannelStatus{selected}); err != nil {
		group.Cause = err.Error()
		return snapshot, err
	}
	group.AIRCID = selected.ID
	group.Proof = &channelGroupProof{applied.Generation, applied.ConfigSHA256, applied.Incarnation}
	snapshot.RuntimeApplied, snapshot.AppliedGeneration = true, applied.Generation
	channel.AIRCID = selected.ID
	return snapshot, applyGroupInvitations(ctx, store, next, control, applied, channel, selected, &group)
}

func applyGroupInvitations(ctx context.Context, store managedchat.Store, room *managedchat.Room, control managedchat.Control,
	applied managedchat.Applied, channel managedchat.Channel, selected managedchat.ChannelStatus, group *chatChannelGroupOutcome) error {
	invitees := group.Unattempted
	for i, target := range invitees {
		account, _ := managedchat.AuthAccount(target.MemberID)
		step := cliStep(ctx, "Invite "+target.Box+" to "+channel.Name, prettylog.Actor(logging.Chat),
			slog.String("channel_id", channel.ID), slog.String("airc_id", channel.AIRCID), slog.String("member_id", target.MemberID), slog.String("box_id", target.BoxID))
		appliedAccess, err := mutateVerifiedChannelAccess(ctx, store, room, control, applied, channel, selected, managedchat.ChannelInvite, account, target.ChannelMember)
		outcome := channelInvitationOutcome{ChannelMember: target.ChannelMember, Box: target.Box, Account: account, State: appliedAccess.State,
			Cause: appliedAccess.Cause, Observed: appliedAccess.Observed, ObservationError: appliedAccess.ObservationError}
		group.Unattempted = invitees[i+1:]
		if err != nil {
			group.Failed = &outcome
			cliEndStep(step, err)
			for _, pending := range group.Unattempted {
				cliInfo(logging.Chat, "Invitations left unsent · %s · %s (%s, %s)", pending.Box, group.Name, pending.MemberID, group.AIRCID)
			}
			return err
		}
		decision := appliedAccess.Decision
		outcome.Decision = &channelInvitationDecision{Granted: decision.Granted, Readable: decision.Readable, Pending: decision.Pending,
			Joined: decision.JoinedSessions, Kicked: decision.KickedSessions, Mode: decision.Mode}
		cliEndStep(step, nil)
		cliInfo(logging.Chat, "Invitations confirmed · %s · %s · Granted · %t · Readable · %t · Invitation pending · %t · Joined sessions · %d · Sessions removed · %d",
			target.Box, group.Name, *outcome.Decision.Granted, *outcome.Decision.Readable, *outcome.Decision.Pending, *outcome.Decision.Joined, *outcome.Decision.Kicked)
		group.Completed = append(group.Completed, outcome)
	}
	return nil
}

func printChannelAccessGroup(out io.Writer, group *chatChannelGroupOutcome) error {
	if group.Proof != nil {
		if _, err := fmt.Fprintf(out, "%s · %s\n", group.Action, group.Name); err != nil {
			return err
		}
	}
	for _, row := range group.Completed {
		if _, err := fmt.Fprintf(out, "Invitations confirmed · %s · %s\n", row.Box, group.Name); err != nil {
			return err
		}
		decision := row.Decision
		if err := printAccessDecision(out, managedchat.ChannelInvite, group.Name, decision.Mode, *decision.Granted,
			*decision.Readable, *decision.Pending, *decision.Joined, *decision.Kicked); err != nil {
			return err
		}
	}
	if row := group.Failed; row != nil {
		if row.State == "unresolved" && group.OperationID != "" {
			if _, err := fmt.Fprintf(out, "Operation %s\n", group.OperationID); err != nil {
				return err
			}
		}
		if err := printInvitationFailure(out, row.Box, group.Name, row.State, row.Cause); err != nil {
			return err
		}
		if row.Observed != nil {
			if err := printChannelStatusObservation(out, *row.Observed, row.Account); err != nil {
				return err
			}
		} else if row.ObservationError != "" {
			if _, err := fmt.Fprintf(out, "Current access unavailable. %s\n", row.ObservationError); err != nil {
				return err
			}
		}
	}
	if len(group.Unattempted) > 0 {
		names := make([]string, 0, len(group.Unattempted))
		for _, invitee := range group.Unattempted {
			names = append(names, invitee.Box+" · "+group.Name)
		}
		if _, err := fmt.Fprintf(out, "Invitations left unsent · %s\n", strings.Join(names, ", ")); err != nil {
			return err
		}
	}
	if group.Cause != "" {
		_, err := fmt.Fprintln(out, group.Cause)
		return err
	}
	return nil
}

func printInvitationFailure(out io.Writer, box, channel, state, cause string) error {
	if state == "refused" {
		_, err := fmt.Fprintf(out, "%s · Invitation refused · %s. %s\n", box, channel, cause)
		return err
	}
	_, err := fmt.Fprintf(out, "%s · No reply for %s. %s\n", box, channel, cause)
	return err
}

func (group chatChannelGroupOutcome) receipt(disk, room string) controller.ChatAccessProgress {
	progress := controller.ChatAccessProgress{DiskID: disk, RoomID: room, Channel: group.Name,
		ChannelID: group.ChannelID, AIRCID: group.AIRCID}
	for _, row := range group.Completed {
		progress.Invitees = append(progress.Invitees, controller.ChatInvitationRecord{Box: row.Box,
			BoxID: row.BoxID, MemberID: row.MemberID, State: "confirmed", Pending: row.Decision.Pending, Joined: row.Decision.Joined})
	}
	if row := group.Failed; row != nil {
		progress.Invitees = append(progress.Invitees, controller.ChatInvitationRecord{Box: row.Box,
			BoxID: row.BoxID, MemberID: row.MemberID, State: row.State})
	}
	for _, row := range group.Unattempted {
		progress.Invitees = append(progress.Invitees, controller.ChatInvitationRecord{Box: row.Box,
			BoxID: row.BoxID, MemberID: row.MemberID, State: "unattempted"})
	}
	return progress
}
