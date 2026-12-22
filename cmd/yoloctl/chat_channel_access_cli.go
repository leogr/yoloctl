package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/spf13/cobra"
)

func runChannelAccessMutation(cmd *cobra.Command, input chatChannelRequest) error {
	ctx := cmd.Context()
	target, err := controllerTargetForCommand(ctx, cmd)
	if err != nil {
		return err
	}
	method := "chat.channel." + cmd.Name()
	id := rand.Text()
	raw, callErr := chatTargetReplyForID(ctx, target, id, method, input, cmd.ErrOrStderr())
	var exit *controller.ExitError
	if errors.As(callErr, &exit) && exit.State == "" && exit.Status == exitUser && len(raw) == 0 {
		return callErr
	}
	var reply chatChannelSnapshot
	decErr := decodeBoundedJSON(bytes.NewReader(raw), &reply, 2<<20)
	valid := decErr == nil && reply.RoomID == input.RoomID && reply.DiskID == input.DiskID
	if action, access := channelAccessAction(method); access {
		change := reply.AccessChange
		valid = valid && reply.Generation == input.Generation && change != nil && change.Action == action &&
			change.ChannelID == input.ChannelID && change.AIRCID == input.AIRCID && change.MemberID == input.MemberID && change.BoxID == input.BoxID &&
			change.verifyDecision("", reply.Generation, callErr == nil) == nil
	} else {
		group := reply.AccessGroup
		valid = valid && reply.Generation == input.Generation+1 && group != nil && group.Action == cmd.Name() &&
			(input.Channel == "" || group.Name == input.Channel) && (input.ChannelID == "" || group.ChannelID == input.ChannelID) &&
			(input.AIRCID == "" || group.AIRCID == input.AIRCID)
		if valid {
			targets := make([]managedchat.ChannelMember, 0, len(input.Members))
			for _, done := range group.Completed {
				targets = append(targets, done.ChannelMember)
			}
			if group.Failed != nil {
				targets = append(targets, group.Failed.ChannelMember)
			}
			for _, remaining := range group.Unattempted {
				targets = append(targets, remaining.ChannelMember)
			}
			valid = slices.Equal(input.Members, targets) && group.valid(reply.Generation, callErr == nil)
		}
	}
	if !valid || cliUncertain(callErr) {
		cause := callErr
		if cause == nil {
			cause = fmt.Errorf("incomplete channel access result for operation %s", id)
		}
		if child, _ := cmd.Flags().GetBool("manage-access-child"); child || ctx.Err() != nil {
			return cause
		}
		current, err := observeAccessAfterReply(ctx, target, input, cmd.ErrOrStderr())
		if err != nil {
			return errors.Join(cause, currentAccessUnavailable(err))
		}
		if jsonOutput, _ := cmd.Flags().GetBool("json"); jsonOutput {
			return errors.Join(cause, json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
				Operation     string                    `json:"operation_id"`
				CurrentAccess expandedChatChannelAccess `json:"current_access"`
			}{id, current}))
		}
		return errors.Join(cause, printAccessObservation(cmd.OutOrStdout(), current, input.MemberID))
	}
	return errors.Join(callErr, printChatChannelSnapshot(cmd, reply))
}

//nolint:staticcheck // ST1005: the approved access message is a complete sentence.
func currentAccessUnavailable(cause error) error {
	return fmt.Errorf("Current access unavailable. %w", cause)
}

func observeAccessAfterReply(ctx context.Context, target controllerTarget, input chatChannelRequest, notice io.Writer) (expandedChatChannelAccess, error) {
	var snapshot chatChannelSnapshot
	if err := callChatTargetInto(ctx, target, "chat.channel.list", chatChannelRequest{}, &snapshot, notice); err != nil {
		return expandedChatChannelAccess{}, err
	}
	if !snapshot.LiveAccess || input.RoomID != snapshot.RoomID || input.DiskID != snapshot.DiskID {
		return expandedChatChannelAccess{}, errors.New("reviewed channel room or disk changed")
	}
	for _, channel := range snapshot.Channels {
		if input.ChannelID != "" && (input.ChannelID != channel.ID || input.AIRCID != channel.AIRCID) ||
			input.ChannelID == "" && (snapshot.Generation != input.Generation+1 || input.Channel != channel.Name) {
			continue
		}
		if input.MemberID != "" && !slices.ContainsFunc(snapshot.Identities, func(member managedchat.BootstrapIdentity) bool {
			return !member.Revoked && member.ID == input.MemberID && member.BoxID == input.BoxID
		}) {
			return expandedChatChannelAccess{}, errors.New("reviewed channel membership changed")
		}
		state, ok := snapshot.ChannelAccess[channel.ID]
		if !ok {
			return expandedChatChannelAccess{}, errors.New("the reviewed channel access was not observed")
		}
		if state.Unavailable != "" {
			return expandedChatChannelAccess{}, errors.New(state.Unavailable)
		}
		if state.Mode != managedchat.ChannelOpen && state.Mode != managedchat.ChannelClosed {
			return expandedChatChannelAccess{}, errors.New("the reviewed channel access was not observed")
		}
		return expandChannelAccess(state, snapshot.Identities)
	}
	return expandedChatChannelAccess{}, errors.New("reviewed channel lifecycle changed")
}

func printAccessObservation(out io.Writer, current expandedChatChannelAccess, memberID string) error {
	if memberID == "" {
		_, err := fmt.Fprintf(out, "Current access · %s\n", accessModeTitle(current.Mode))
		return err
	}
	has := func(rows []chatJoinedAccount) bool {
		return slices.ContainsFunc(rows, func(row chatJoinedAccount) bool { return row.MemberID == memberID })
	}
	joined := uint64(0)
	for _, row := range current.Joined {
		if row.MemberID == memberID {
			joined = row.Sessions
			break
		}
	}
	_, err := fmt.Fprintf(out, "Current access · %s\nGranted · %t\nReadable · %t\nInvitation pending · %t\nJoined sessions · %d\n",
		accessModeTitle(current.Mode), has(current.Grants), current.Mode == managedchat.ChannelOpen || has(current.Grants), has(current.Pending), joined)
	return err
}

func printLiveChannelJSON(out io.Writer, snapshot chatChannelSnapshot) error {
	response := struct {
		chatChannelSnapshot
		Access map[string]expandedChatChannelAccess `json:"channel_access,omitempty"`
	}{chatChannelSnapshot: snapshot}
	if len(snapshot.ChannelAccess) != 0 {
		response.Access = make(map[string]expandedChatChannelAccess, len(snapshot.ChannelAccess))
		for id, access := range snapshot.ChannelAccess {
			expanded, err := expandChannelAccess(access, snapshot.Identities)
			if err != nil {
				return err
			}
			response.Access[id] = expanded
		}
	}
	return json.NewEncoder(out).Encode(response)
}

func printLiveChannel(out io.Writer, channel managedchat.Channel, access compactChatChannelAccess) error {
	if access.Unavailable != "" || access.Mode == "" {
		reason := access.Unavailable
		if reason == "" {
			reason = "server access was not observed"
		}
		_, err := fmt.Fprintf(out, "  %s  %s  Current access unavailable. %s\n", channel.Name, channel.ID, reason)
		return err
	}
	_, err := fmt.Fprintf(out, "  %s  %s  %s · %d grants · %d pending · %d joined accounts\n", channel.Name, channel.ID, accessModeTitle(access.Mode), len(access.Grants), len(access.Pending), len(access.Joined))
	return err
}

func printChannelAccessOutcome(out io.Writer, outcome *chatChannelAccessOutcome) error {
	if outcome.Decision == nil {
		if outcome.State == "refused" {
			_, err := fmt.Fprintln(out, outcome.Cause)
			return err
		}
		if outcome.OperationID != "" {
			if _, err := fmt.Fprintf(out, "Operation %s\n", outcome.OperationID); err != nil {
				return err
			}
		}
		if outcome.Observed == nil {
			_, err := fmt.Fprintf(out, "No reply for %s. %s\nCurrent access unavailable. %s\n", outcome.Channel, outcome.Cause, outcome.ObservationError)
			return err
		}
		account := ""
		if outcome.MemberID != "" {
			account, _ = managedchat.AuthAccount(outcome.MemberID)
		}
		if _, err := fmt.Fprintf(out, "No reply for %s. %s\n", outcome.Observed.Channel, outcome.Cause); err != nil {
			return err
		}
		return printChannelStatusObservation(out, *outcome.Observed, account)
	}
	decision := outcome.Decision
	if decision.Account != "" {
		if decision.Granted == nil || decision.Readable == nil || decision.Pending == nil || decision.JoinedSessions == nil || decision.KickedSessions == nil {
			return errors.New("channel access reply lacks the member decision")
		}
		return printAccessDecision(out, decision.Action, decision.Channel, decision.Mode, *decision.Granted, *decision.Readable,
			*decision.Pending, *decision.JoinedSessions, *decision.KickedSessions)
	}
	if _, err := fmt.Fprintf(out, "%s · %s · %s\n", decision.Action, decision.Channel, accessModeTitle(decision.Mode)); err != nil {
		return err
	}
	if decision.Action == managedchat.ChannelCloseKeepJoined {
		_, err := fmt.Fprintf(out, "New grants · %s\n", channelPreviewAccounts(decision.NewlyRetained))
		return err
	}
	return nil
}

func printAccessDecision(out io.Writer, action managedchat.ChannelAccessAction, channel string, mode managedchat.ChannelMode,
	granted, readable, pending bool, joined, kicked uint64) error {
	_, err := fmt.Fprintf(out, "%s · %s · %s\nGranted · %t\nReadable · %t\nInvitation pending · %t\nJoined sessions · %d\nSessions removed · %d\n",
		action, channel, accessModeTitle(mode), granted, readable, pending, joined, kicked)
	return err
}

func printChannelStatusObservation(out io.Writer, observed managedchat.ChannelStatus, account string) error {
	if observed.Mode == nil {
		return errors.New("channel access reply lacks the observed mode")
	}
	state := expandedChatChannelAccess{Mode: *observed.Mode}
	for _, grant := range observed.Grants {
		if grant.Account == account {
			state.Grants = append(state.Grants, chatJoinedAccount{MemberID: account})
			if grant.Pending != nil && *grant.Pending {
				state.Pending = append(state.Pending, chatJoinedAccount{MemberID: account})
			}
		}
	}
	for _, joined := range observed.Joined {
		if joined.Account == account {
			state.Joined = append(state.Joined, chatJoinedAccount{MemberID: account, Sessions: joined.Sessions})
		}
	}
	return printAccessObservation(out, state, account)
}

func accessModeTitle(mode managedchat.ChannelMode) string {
	if mode == managedchat.ChannelOpen {
		return "Open"
	}
	return "Restricted"
}

func channelPreviewAccounts(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

func confirmChannelModeChange(cmd *cobra.Command, snapshot chatChannelSnapshot, input chatChannelRequest) (bool, error) {
	if reviewed, _ := cmd.Flags().GetBool("confirmed-access"); reviewed {
		for _, flag := range []string{"expect-disk", "expect-room", "expect-channel", "expect-airc-id", "expect-generation"} {
			if !cmd.Flags().Changed(flag) {
				return false, asUserError(errors.New("a confirmed channel action needs the reviewed disk, room, channel, lifecycle and generation"))
			}
		}
		return true, nil
	}
	if !stdinIsTerminalFn(cmd.InOrStdin()) {
		return false, asUserError(errors.New("review the access change in a terminal or in Manage"))
	}
	access, ok := snapshot.ChannelAccess[input.ChannelID]
	if !ok || access.Mode == "" {
		return false, asUserError(fmt.Errorf("channel access could not be verified before reviewing its mode: %s", access.Unavailable))
	}
	var selected string
	for _, channel := range snapshot.Channels {
		if channel.ID == input.ChannelID {
			selected = channel.Name
			break
		}
	}
	grants := make(map[uint16]bool, len(access.Grants))
	var granted, joined, joinedNames, remaining []string
	for _, index := range access.Grants {
		if int(index) >= len(snapshot.Identities) || snapshot.Identities[index].Revoked {
			return false, errors.New("channel preview contains an invalid grant identity")
		}
		grants[index] = true
		granted = append(granted, snapshot.Identities[index].Name)
	}
	present := make(map[uint16]bool, len(access.Joined))
	for _, row := range access.Joined {
		if int(row.Identity) >= len(snapshot.Identities) || snapshot.Identities[row.Identity].Revoked {
			return false, errors.New("channel preview contains an invalid joined identity")
		}
		if grants[row.Identity] {
			continue
		}
		present[row.Identity] = true
		name := snapshot.Identities[row.Identity].Name
		joined = append(joined, fmt.Sprintf("%s (%d sessions)", name, row.Sessions))
		joinedNames = append(joinedNames, name)
	}
	if access.Mode == managedchat.ChannelOpen {
		for i, identity := range snapshot.Identities {
			if !identity.Revoked && !grants[uint16(i)] && !present[uint16(i)] {
				remaining = append(remaining, identity.Name)
			}
		}
	}
	notice := cmd.ErrOrStderr()
	closing := cmd.Name() == "close"
	for _, line := range chatui.ChannelModePreview(selected, closing, granted, joined, joinedNames, remaining) {
		if _, err := fmt.Fprintln(notice, line); err != nil {
			return false, err
		}
	}
	prompt := fmt.Sprintf("Open %s to the room? [y/N] ", selected)
	if closing {
		prompt = fmt.Sprintf("Close %s and keep joined accounts? [y/N] ", selected)
	}
	choice, err := readSpaceUpgradeConsent(cmd.Context(), cmd.InOrStdin(), notice, prompt)
	return choice == upgradeAccepted, err
}
