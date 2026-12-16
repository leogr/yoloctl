package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func openChannelAccessControl(ctx context.Context, space string, room *managedchat.Room, boxes []boxstate.Box) (managedchat.Control, error) {
	if room.Backend.IsService() {
		return chatServiceControl(ctx, space, room)
	}
	for _, box := range boxes {
		if box.Name != room.Server.Name || box.Config == nil {
			continue
		}
		if !holderUnitActiveFn(ctx, container.New(space), room.Server.Name) {
			break
		}
		control, _, err := managedServerControl(ctx, room, box.Config)
		return control, err
	}
	return managedchat.Control{}, errors.New("managed server is not running; explicitly chat ensure before changing channels")
}

func verifiedChannelAccess(ctx context.Context, store managedchat.Store, room *managedchat.Room, control managedchat.Control) (managedchat.Applied, error) {
	applied, err := control.Call(ctx, "status")
	if err != nil {
		return applied, err
	}
	if err := applied.RequireInviteAccess(); err != nil {
		return applied, err
	}
	if err := applied.Require("channel-add-reload"); err != nil {
		return applied, err
	}
	want, err := store.Expected(room)
	if err != nil {
		return applied, err
	}
	if err := applied.Matches(want); err != nil {
		return applied, fmt.Errorf("managed configuration is pending; run chat ensure before changing access: %w", err)
	}
	return applied, nil
}

func observeChannelAccess(ctx context.Context, control managedchat.Control, applied managedchat.Applied, channel managedchat.Channel) (managedchat.ChannelStatus, error) {
	status, err := control.ChannelStatus(ctx, channel.Name, applied)
	if err != nil {
		return status, err
	}
	if status.State != "active" || status.ID != channel.AIRCID {
		return status, errors.New("server channel lifecycle changed; review the channel before applying access")
	}
	return status, nil
}

type chatChannelAccessOutcome struct {
	Channel          string                           `json:"channel,omitempty"`
	OperationID      string                           `json:"operation_id,omitempty"`
	ObservationError string                           `json:"observation_error,omitempty"`
	ChannelID        string                           `json:"channel_id"`
	AIRCID           string                           `json:"airc_id"`
	MemberID         string                           `json:"member_id,omitempty"`
	BoxID            string                           `json:"box_id,omitempty"`
	Action           managedchat.ChannelAccessAction  `json:"action"`
	Decision         *managedchat.ChannelAccessResult `json:"decision,omitempty"`
	Observed         *managedchat.ChannelStatus       `json:"observed,omitempty"`
	State            string                           `json:"state"`
	Cause            string                           `json:"cause,omitempty"`
}

func (outcome *chatChannelAccessOutcome) verifyDecision(name string, generation uint64, success bool) error {
	if outcome.State == "applied" && outcome.Decision != nil && success {
		account := ""
		if outcome.MemberID != "" {
			var err error
			account, err = managedchat.AuthAccount(outcome.MemberID)
			if err != nil {
				return err
			}
		}
		return outcome.Decision.VerifyDecision(name, outcome.AIRCID, outcome.Action, account, generation)
	}
	if !success && outcome.Decision == nil && outcome.Cause != "" && (outcome.State == "refused" || outcome.State == "unresolved") {
		if outcome.Observed == nil || (outcome.State == "unresolved" && outcome.Observed.Mode != nil &&
			outcome.Observed.ID == outcome.AIRCID && outcome.Observed.Generation == generation &&
			(name == "" || outcome.Observed.Channel == name) && outcome.Observed.State == "active") {
			return nil
		}
	}
	return errors.New("channel access reply lacks a matching action outcome")
}

func channelAccessAction(method string) (managedchat.ChannelAccessAction, bool) {
	switch method {
	case "chat.channel.add":
		return managedchat.ChannelInvite, true
	case "chat.channel.remove":
		return managedchat.ChannelRemove, true
	case "chat.channel.open":
		return managedchat.ChannelOpenAccess, true
	case "chat.channel.close":
		return managedchat.ChannelCloseKeepJoined, true
	}
	return "", false
}

// applyLiveChannelAccess runs under the room's write admission. The current
// catalog and server must still prove the identities selected by the caller.
func applyLiveChannelAccess(ctx context.Context, store managedchat.Store, room *managedchat.Room, method string, input chatChannelRequest, inventory managedchat.Inventory, boxes []boxstate.Box) (*chatChannelAccessOutcome, error) {
	if err := agentbox.CheckChatMigration(store, room); err != nil {
		return nil, err
	}
	if room.DiskID != input.DiskID || room.ID != input.RoomID || room.Generation != input.Generation ||
		!room.Prepared || !room.RuntimeEnabled || room.ChannelLifecyclePending {
		return nil, errors.New("channel room or generation changed; review the current channel before applying access")
	}
	channel, err := room.ActiveChannel(input.ChannelID)
	if err != nil {
		return nil, err
	}
	if channel.AIRCID == "" || input.AIRCID != channel.AIRCID {
		return nil, errors.New("channel lifecycle identity changed; review the current channel before applying access")
	}
	action, _ := channelAccessAction(method)
	var account string
	if action == managedchat.ChannelInvite || action == managedchat.ChannelRemove {
		member, err := room.RevokeTarget(input.MemberID)
		if err != nil || member.Revoked || member.BoxID != input.BoxID ||
			action == managedchat.ChannelInvite && inventory.Declarations[member.Name] != member.BoxID {
			return nil, errors.New("channel access requires the reviewed active member and box identity")
		}
		account, err = managedchat.AuthAccount(member.ID)
		if err != nil {
			return nil, err
		}
	}
	control, err := openChannelAccessControl(ctx, store.Space, room, boxes)
	if err != nil {
		return nil, err
	}
	applied, err := verifiedChannelAccess(ctx, store, room, control)
	if err != nil {
		return nil, err
	}
	selected, err := observeChannelAccess(ctx, control, applied, channel)
	if err != nil {
		return nil, err
	}
	return mutateVerifiedChannelAccess(ctx, store, room, control, applied, channel, selected, action, account,
		managedchat.ChannelMember{MemberID: input.MemberID, BoxID: input.BoxID})
}

func mutateVerifiedChannelAccess(ctx context.Context, store managedchat.Store, room *managedchat.Room, control managedchat.Control,
	applied managedchat.Applied, channel managedchat.Channel, selected managedchat.ChannelStatus, action managedchat.ChannelAccessAction,
	account string, target managedchat.ChannelMember) (*chatChannelAccessOutcome, error) {
	outcome := &chatChannelAccessOutcome{Channel: channel.Name, ChannelID: channel.ID, AIRCID: channel.AIRCID, MemberID: target.MemberID, BoxID: target.BoxID, Action: action}
	decision, err := control.ChannelAccess(ctx, selected, action, account, applied)
	if err == nil {
		outcome.Decision, outcome.State = &decision, "applied"
		if hasChoiceOperators(room) {
			current, err := observeChannelAccess(ctx, control, applied, channel)
			if err == nil {
				err = recordObservedChoiceOperators(store, room, channel.ID, current)
			}
			if err != nil {
				cliInfo(logging.Chat, "Channel access applied; choice operator history could not be saved: %v. Run chat ensure to record current access.", err)
			}
		}
		return outcome, nil
	}
	var refused *managedchat.ControlRefusal
	if errors.As(err, &refused) {
		outcome.State, outcome.Cause = "refused", refused.Error()
		return outcome, err
	}
	outcome.State, outcome.Cause = "unresolved", err.Error()
	observed, readErr := observeChannelAccess(ctx, control, applied, channel)
	if readErr != nil {
		outcome.ObservationError = readErr.Error()
		return outcome, errors.Join(err, readErr)
	}
	outcome.Observed = &observed
	return outcome, err
}
