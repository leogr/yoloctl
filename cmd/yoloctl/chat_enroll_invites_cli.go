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
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/spf13/cobra"
)

func runReviewedChatEnrollment(cmd *cobra.Command, box string, selected []string) error {
	connect, _ := cmd.Flags().GetBool("connect")
	client, _ := cmd.Flags().GetString("client")
	if !connect && cmd.Flags().Changed("client") {
		return errors.New("--client requires --connect")
	}
	if connect {
		if err := validateChatParticipationRequest(chatParticipationRequest{Box: box, Client: client}); err != nil {
			return err
		}
	}
	for i, value := range selected {
		name, err := managedchat.NormalizeChannelName(value)
		if err != nil {
			return asUserError(err)
		}
		if slices.Contains(selected[:i], name) {
			return asUserError(errors.New("use distinct active managed channels"))
		}
		selected[i] = name
	}
	ctx := cmd.Context()
	target, err := controllerTargetForCommand(ctx, cmd)
	if err != nil {
		return err
	}
	var catalog chatDesiredCatalog
	if err := callChatTargetInto(ctx, target, "chat.channel.catalog", struct{}{}, &catalog, cmd.ErrOrStderr()); err != nil {
		return err
	}
	if !catalog.LiveAccess {
		if len(selected) != 0 || cmd.Flags().Changed("expect-room") {
			return errors.New("channel invitations require the matched managed chat upgrade")
		}
		return runChatEnrollCommand(cmd, box, callChatControllerInto)
	}
	if !catalog.RuntimeUnobserved {
		return errors.New("enrollment needs the current room catalog")
	}
	generation, _ := cmd.Flags().GetUint64("generation")
	expected, _ := cmd.Flags().GetUint64("expect-generation")
	if (cmd.Flags().Changed("generation") && generation != catalog.Generation) ||
		(cmd.Flags().Changed("expect-generation") && expected != catalog.Generation) {
		return asUserError(enrollReviewChanged())
	}
	view, err := readEnrollmentBox(ctx, target, box, cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	var active string
	for _, identity := range catalog.Identities {
		if !identity.Revoked && identity.Role == "member" && identity.Name == box {
			if identity.BoxID != view.Config.ID {
				return asUserError(previousEnrollmentRemedy(target.Space, box, identity.ID))
			}
			active = identity.ID
			break
		}
	}
	if view.ChatDeclared == nil {
		return errors.New("could not verify the declaration's chat feature")
	}
	if !*view.ChatDeclared {
		return missingChatFeature(target.Space, box)
	}
	fresh, _ := cmd.Flags().GetBool("expect-new-member")
	if fresh && active != "" {
		return asUserError(enrollReviewChanged())
	}
	expectations := map[string]string{"expect-box": view.Config.ID, "expect-disk": catalog.DiskID, "expect-room": catalog.RoomID}
	for flag, got := range expectations {
		if want, _ := cmd.Flags().GetString(flag); cmd.Flags().Changed(flag) && got != want {
			return asUserError(enrollReviewChanged())
		}
	}
	request := chatEnrollmentRequest{
		chatRuntimeRequest: chatRuntimeRequest{Box: box, Generation: catalog.Generation, Connect: connect},
		Review:             &chatEnrollmentReview{DiskID: catalog.DiskID, RoomID: catalog.RoomID, BoxID: view.Config.ID, MemberID: active},
	}
	if request.Review.BoxID == "" {
		request.Review.DeclarationHash, err = enrollmentDeclarationHash(view.Config)
		if err != nil {
			return err
		}
	}
	var reviewed []enrollmentInvitationTarget
	if active == "" || len(selected) != 0 {
		names := selected
		if len(selected) == 0 {
			names = []string{catalog.DefaultChannel}
		}
		for _, name := range names {
			i := slices.IndexFunc(catalog.Channels, func(ch managedchat.Channel) bool { return ch.Name == name })
			if i < 0 || managedchat.ValidateAIRCChannelID(catalog.Channels[i].AIRCID) != nil {
				return asUserError(fmt.Errorf("channel %s is not active in the verified catalog", name))
			}
			ch := catalog.Channels[i]
			reviewed = append(reviewed, enrollmentInvitationTarget{ch.ID, ch.AIRCID, ch.Name})
			if len(selected) != 0 {
				request.Channels = append(request.Channels, ch.ID)
			}
		}
		if active != "" {
			return asUserError(alreadyEnrolledInvitations(&managedchat.Room{Schema: managedchat.LiveAccessRoomSchema, Channels: catalog.Channels}, target.Space, box, request.Channels))
		}
		for flag, value := range map[string]string{"expect-channel": reviewed[0].ChannelID, "expect-airc-id": reviewed[0].AIRCID} {
			if want, _ := cmd.Flags().GetString(flag); cmd.Flags().Changed(flag) && (len(reviewed) != 1 || value != want) {
				return asUserError(enrollReviewChanged())
			}
		}
		if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "Invite %s to %s. Invitations grant access to retained history. All room accounts can read open channels.\n", box, strings.Join(names, ", ")); err != nil {
			return err
		}
	}
	id := rand.Text()
	raw, callErr := chatTargetReplyForID(ctx, target, id, "chat.enroll", request, cmd.ErrOrStderr())
	var exit *controller.ExitError
	if errors.As(callErr, &exit) && exit.State == "" && exit.Status == exitUser && len(raw) == 0 {
		return callErr
	}
	var reply chatEnrollmentReply
	readErr := decodeBoundedJSON(bytes.NewReader(raw), &reply, 2<<20)
	if readErr != nil || callErr != nil && (exit == nil || exit.State != "") || !matchesReviewedEnrollment(reply, box, target.Space, request.Review, reviewed, callErr == nil) {
		cause := errors.Join(fmt.Errorf("enrollment operation %s did not confirm the reviewed member and channels", id), callErr, readErr)
		if child, _ := cmd.Flags().GetBool("manage-access-child"); child {
			return errors.Join(cause, json.NewEncoder(cmd.OutOrStdout()).Encode(enrollmentUnresolved{
				OperationID: id, Cause: strings.ReplaceAll(cause.Error(), "\n", ". "),
			}))
		}
		if ctx.Err() != nil {
			return cause
		}
		observation, err := observeEnrollmentAfterReply(ctx, target, box, request.Review, reviewed, cmd.ErrOrStderr())
		if err != nil {
			return errors.Join(cause, currentAccessUnavailable(err))
		}
		if jsonOutput, _ := cmd.Flags().GetBool("json"); jsonOutput {
			return errors.Join(cause, json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
				OperationID string                  `json:"operation_id"`
				Current     []enrollmentObservation `json:"current_access"`
			}{id, observation}))
		}
		for _, row := range observation {
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), row.Channel); err != nil {
				return errors.Join(cause, err)
			}
			if err := printAccessObservation(cmd.OutOrStdout(), row.Access, row.MemberID); err != nil {
				return errors.Join(cause, err)
			}
		}
		return cause
	}
	if reply.Invitations != nil {
		reply.Invitations.OperationID = id
	}
	if connect && callErr == nil {
		return finishChatEnrollmentConnect(cmd, box, client, target.Space, reply, callChatControllerInto)
	}
	if jsonOutput, _ := cmd.Flags().GetBool("json"); jsonOutput {
		if connect {
			result := chatEnrollConnectResult{Enrollment: reply.Status, Invitations: reply.Invitations}
			return errors.Join(callErr, json.NewEncoder(cmd.OutOrStdout()).Encode(result))
		}
		result := struct {
			managedchat.Status
			Invitations *chatEnrollmentInvitations `json:"invitations,omitempty"`
		}{reply.Status, reply.Invitations}
		return errors.Join(callErr, json.NewEncoder(cmd.OutOrStdout()).Encode(result))
	}
	return errors.Join(callErr, writeChatStatus(cmd, reply.Status),
		printEnrollmentInvitations(cmd.OutOrStdout(), box, reply.Target.MemberID, reply.Invitations, callErr != nil))
}

func readEnrollmentBox(ctx context.Context, target controllerTarget, name string, notice io.Writer) (controllerBoxView, error) {
	req := controller.Request{ID: rand.Text(), Method: "box.inventory", Space: target.Space, Args: []string{name}, Dash: -1}
	raw := boundedBuffer{Limit: 2 << 20}
	if err := target.Call(ctx, req, controller.ClientIO{Out: &raw, Err: notice}); err != nil {
		return controllerBoxView{}, err
	}
	var rows []controllerBoxView
	if err := decodeBoundedJSON(&raw.Buffer, &rows, raw.Limit); err != nil || len(rows) != 1 || rows[0].Config == nil || rows[0].Config.Name != name {
		return controllerBoxView{}, errors.New("enrollment needs a current box declaration")
	}
	return rows[0], nil
}

func matchesReviewedEnrollment(reply chatEnrollmentReply, box, space string, review *chatEnrollmentReview,
	targets []enrollmentInvitationTarget, success bool) bool {
	member := reply.Target
	if member.Space != space || !member.matchesMembership(reply.Status.Room, box) || member.RoomID != review.RoomID ||
		member.DiskID != review.DiskID || (review.BoxID != "" && member.BoxID != review.BoxID) ||
		(review.MemberID != "" && member.MemberID != review.MemberID) {
		return false
	}
	group := reply.Invitations
	if len(targets) == 0 {
		return group == nil
	}
	return group.matches(member.MemberID, member.BoxID, box, reply.Status.Room.Generation, targets, success)
}

func (group *chatEnrollmentInvitations) matches(member, boxID, box string, generation uint64, targets []enrollmentInvitationTarget, success bool) bool {
	if group == nil || (success || len(group.Completed) > 0) && !group.Proof.matches(generation) ||
		success && (group.Failed != nil || len(group.Unattempted) != 0) {
		return false
	}
	seen := make([]enrollmentInvitationTarget, 0, len(targets))
	for _, row := range group.Completed {
		if row.MemberID != member || row.BoxID != boxID || row.Box != box || !row.confirmedInvite() {
			return false
		}
		seen = append(seen, row.enrollmentInvitationTarget)
	}
	if row := group.Failed; row != nil {
		account, _ := managedchat.AuthAccount(member)
		if row.MemberID != member || row.BoxID != boxID || row.Box != box || row.Account != account ||
			row.Decision != nil || (row.State != "refused" && row.State != "unresolved") ||
			row.Observed != nil && (row.Observed.ID != row.AIRCID || row.Observed.Channel != row.Name || row.Observed.Mode == nil) {
			return false
		}
		seen = append(seen, row.enrollmentInvitationTarget)
	}
	seen = append(seen, group.Unattempted...)
	return slices.Equal(seen, targets)
}

type enrollmentUnresolved struct {
	OperationID string `json:"operation_id"`
	Cause       string `json:"cause"`
}

type enrollmentObservation struct {
	Channel  string                    `json:"channel"`
	MemberID string                    `json:"member_id"`
	Access   expandedChatChannelAccess `json:"access"`
}

func observeEnrollmentAfterReply(ctx context.Context, target controllerTarget, box string, review *chatEnrollmentReview,
	destinations []enrollmentInvitationTarget, notice io.Writer) ([]enrollmentObservation, error) {
	var snapshot chatChannelSnapshot
	if err := callChatTargetInto(ctx, target, "chat.channel.list", chatChannelRequest{}, &snapshot, notice); err != nil {
		return nil, err
	}
	if !snapshot.LiveAccess || review.DiskID != snapshot.DiskID || review.RoomID != snapshot.RoomID {
		return nil, errors.New("reviewed channel room or disk changed")
	}
	idx := slices.IndexFunc(snapshot.Identities, func(member managedchat.BootstrapIdentity) bool {
		return member.Role == "member" && !member.Revoked && member.Name == box
	})
	if idx < 0 {
		return nil, fmt.Errorf("no active enrollment for %s in the reviewed room", box)
	}
	member := snapshot.Identities[idx]
	if review.BoxID == "" || member.BoxID != review.BoxID || review.MemberID != "" && member.ID != review.MemberID {
		return nil, errors.New("current membership does not identify the reviewed declaration")
	}
	if len(destinations) == 0 {
		return nil, fmt.Errorf("%s is currently enrolled as %s", box, member.ID)
	}
	var rows []enrollmentObservation
	for _, destination := range destinations {
		i := slices.IndexFunc(snapshot.Channels, func(channel managedchat.Channel) bool {
			return channel.ID == destination.ChannelID && channel.AIRCID == destination.AIRCID && channel.Name == destination.Name
		})
		if i < 0 {
			return nil, errors.New("channel identity changed; review the catalog again")
		}
		state, ok := snapshot.ChannelAccess[destination.ChannelID]
		if state.Unavailable != "" {
			return nil, errors.New(state.Unavailable)
		}
		if !ok || (state.Mode != managedchat.ChannelOpen && state.Mode != managedchat.ChannelClosed) {
			return nil, fmt.Errorf("the reviewed access for %s was not observed", destination.Name)
		}
		access, err := expandChannelAccess(state, snapshot.Identities)
		if err != nil {
			return nil, err
		}
		rows = append(rows, enrollmentObservation{Channel: destination.Name, MemberID: member.ID, Access: access})
	}
	return rows, nil
}

func printEnrollmentInvitations(out io.Writer, box, member string, group *chatEnrollmentInvitations, partial bool) error {
	if group == nil {
		return nil
	}
	if partial {
		if _, err := fmt.Fprintf(out, "%s is enrolled as %s.\n", box, member); err != nil {
			return err
		}
	}
	if len(group.Completed) != 0 {
		names := make([]string, 0, len(group.Completed))
		for _, row := range group.Completed {
			names = append(names, row.Name)
		}
		if _, err := fmt.Fprintf(out, "Invitations confirmed · %s\n", strings.Join(names, ", ")); err != nil {
			return err
		}
	}
	for _, row := range group.Completed {
		decision := row.Decision
		if err := printAccessDecision(out, managedchat.ChannelInvite, row.Name, decision.Mode, *decision.Granted,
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
		var err error
		if row.State == "refused" {
			_, err = fmt.Fprintf(out, "Invitation refused · %s. %s\n", row.Name, row.Cause)
		} else {
			_, err = fmt.Fprintf(out, "No reply for %s. %s\n", row.Name, row.Cause)
		}
		if err != nil {
			return err
		}
		if observed := row.Observed; observed != nil {
			if err := printChannelStatusObservation(out, *observed, row.Account); err != nil {
				return err
			}
		} else if row.ObservationError != "" {
			if _, err := fmt.Fprintf(out, "Current access unavailable. %s\n", row.ObservationError); err != nil {
				return err
			}
		}
	}
	if len(group.Unattempted) != 0 {
		names := make([]string, 0, len(group.Unattempted))
		for _, row := range group.Unattempted {
			names = append(names, row.Name)
		}
		_, err := fmt.Fprintf(out, "Invitations left unsent · %s\n", strings.Join(names, ", "))
		return err
	}
	return nil
}

func completeEnrollmentChannel(cmd *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
	ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
	defer cancel()
	var catalog chatDesiredCatalog
	if err := callChatControllerInto(ctx, cmd, "chat.channel.catalog", struct{}{}, &catalog); err != nil {
		return nil, cobra.ShellCompDirectiveError | cobra.ShellCompDirectiveNoFileComp
	}
	out := chatChannelNameCandidates(chatChannelSnapshot{Channels: catalog.Channels}, "invite", prefix)
	return out, cobra.ShellCompDirectiveNoFileComp
}
