package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
)

type chatEnrollmentRequest struct {
	chatRuntimeRequest
	Review   *chatEnrollmentReview `json:"review,omitempty"`
	Channels []string              `json:"channels,omitzero"`
}

type chatEnrollmentReview struct {
	DiskID          string `json:"disk_id"`
	RoomID          string `json:"room_id"`
	BoxID           string `json:"box_id"`
	DeclarationHash string `json:"declaration_hash,omitempty"`
	MemberID        string `json:"member_id"`
}

func decodeChatEnrollment(raw []byte) (chatEnrollmentRequest, error) {
	var request chatEnrollmentRequest
	if err := decodeBoundedJSON(bytes.NewReader(raw), &request, 4096); err != nil {
		return request, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return request, errors.New("invalid managed chat enrollment")
	}
	channelKeys, reviewPresent := 0, false
	for key, raw := range fields {
		switch {
		case strings.EqualFold(key, "channels"):
			channelKeys++
			var explicit []string
			if channelKeys > 1 || json.Unmarshal(raw, &explicit) != nil || len(explicit) == 0 {
				return request, errors.New("choose at least one active channel")
			}
		case strings.EqualFold(key, "review"):
			reviewPresent = true
		}
	}
	if len(request.Channels) > managedchat.MaxChannels || (request.Review == nil && len(request.Channels) != 0) {
		return request, errors.New("invalid reviewed channel selection")
	}
	ids := make(map[string]bool, len(request.Channels))
	for _, id := range request.Channels {
		if layout.ValidateIdentity(id) != nil || ids[id] {
			return request, errors.New("use distinct active managed channels")
		}
		ids[id] = true
	}
	if reviewPresent {
		review := request.Review
		if review == nil || request.Generation == 0 || layout.ValidateIdentity(review.DiskID) != nil ||
			layout.ValidateIdentity(review.RoomID) != nil || (review.MemberID != "" && layout.ValidateIdentity(review.MemberID) != nil) ||
			(review.BoxID != "" && layout.ValidateIdentity(review.BoxID) != nil) ||
			(review.BoxID == "" && len(review.DeclarationHash) != sha256.Size*2) {
			return request, errors.New("invalid reviewed enrollment target")
		}
	}
	return request, nil
}

func enrollmentDeclarationHash(cfg *agentbox.Config) (string, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}

//nolint:staticcheck // ST1005: the approved enrollment refusal is a complete sentence.
func enrollReviewChanged() error {
	return errors.New("The target of enrollment changed. No membership was saved. Select the current box and channels again.")
}

//nolint:staticcheck // ST1005: both enrollment routes use the approved sentence.
func chatEnrollmentNeedsOperator(box string) error {
	return fmt.Errorf("Ask a space operator to choose the channels and enroll %s.", box)
}

type enrollmentInvitationTarget struct {
	ChannelID string `json:"channel_id"`
	AIRCID    string `json:"airc_id"`
	Name      string `json:"channel"`
}

type enrollmentInvitationDecision struct {
	enrollmentInvitationTarget
	channelInvitationOutcome
}

type chatEnrollmentInvitations struct {
	OperationID string                         `json:"operation_id,omitempty"`
	Proof       *channelGroupProof             `json:"proof,omitempty"`
	Completed   []enrollmentInvitationDecision `json:"completed"`
	Failed      *enrollmentInvitationDecision  `json:"failed,omitempty"`
	Unattempted []enrollmentInvitationTarget   `json:"unattempted"`
}

type preparedEnrollmentInvites struct {
	targets []enrollmentInvitationTarget
	control managedchat.Control
}

func preflightEnrollmentInvites(ctx context.Context, store managedchat.Store, room *managedchat.Room, request chatEnrollmentRequest,
	inventory managedchat.Inventory, boxes []boxstate.Box) (preparedEnrollmentInvites, error) {
	var work preparedEnrollmentInvites
	review := request.Review
	if room.Schema != managedchat.LiveAccessRoomSchema {
		if review != nil {
			return work, errors.New("channel invitations require the matched managed chat upgrade")
		}
		return work, nil
	}
	name := request.Box
	member, enrolled := activeChatMember(room, name)
	declaredID, declared := inventory.Declarations[name]
	if review == nil || request.Generation != room.Generation || !declared || review.BoxID != declaredID ||
		review.RoomID != room.ID || review.DiskID != room.DiskID || review.MemberID != member.ID {
		return work, enrollReviewChanged()
	}
	cfg, err := agentbox.Load(store.Space, name)
	if err != nil {
		return work, err
	}
	if cfg.ID != review.BoxID {
		return work, enrollReviewChanged()
	}
	if enrolled && member.BoxID != cfg.ID {
		return work, previousEnrollmentRemedy(store.Space, name, member.ID)
	}
	if cfg.ID == "" {
		hash, err := enrollmentDeclarationHash(cfg)
		if err != nil || hash != review.DeclarationHash {
			return work, enrollReviewChanged()
		}
	}
	eligible, err := agentbox.DeclaresChat(cfg)
	if err != nil {
		return work, err
	}
	if !eligible {
		return work, missingChatFeature(store.Space, name)
	}
	if enrolled {
		if len(request.Channels) != 0 {
			return work, alreadyEnrolledInvitations(room, name, request.Channels)
		}
		return work, nil
	}
	if controller.TriggerProofFrom(ctx) != nil {
		// A saved creator trigger can repair its own saved enrollment. Its
		// scope is not a space operator delegation for an access decision.
		return work, chatEnrollmentNeedsOperator(name)
	}
	channels := request.Channels
	if channels == nil {
		channels = []string{room.ChannelCatalog()[0].ID}
	}
	control, err := openChannelAccessControlFn(ctx, store.Space, room, boxes)
	if err != nil {
		return work, err
	}
	applied, err := verifiedChannelAccess(ctx, store, room, control)
	if err != nil {
		return work, err
	}
	for _, id := range channels {
		channel, err := room.ActiveChannel(id)
		if err != nil {
			return work, err
		}
		if _, err := observeChannelAccess(ctx, control, applied, channel); err != nil {
			return work, err
		}
		work.targets = append(work.targets, enrollmentInvitationTarget{channel.ID, channel.AIRCID, channel.Name})
	}
	work.control = control
	return work, nil
}

//nolint:staticcheck // ST1005: the approved invitation remedy is a complete sentence.
func alreadyEnrolledInvitations(room *managedchat.Room, box string, ids []string) error {
	var remedies []error
	for _, id := range ids {
		ch, err := room.ActiveChannel(id)
		if err != nil {
			return err
		}
		remedies = append(remedies, fmt.Errorf("%s is already enrolled. To invite it, run yoloctl chat channel add %s '%s'.", box, box, ch.Name))
	}
	return errors.Join(remedies...)
}

func (work preparedEnrollmentInvites) result() *chatEnrollmentInvitations {
	if len(work.targets) == 0 {
		return nil
	}
	return &chatEnrollmentInvitations{Completed: []enrollmentInvitationDecision{}, Unattempted: slices.Clone(work.targets)}
}

func (work preparedEnrollmentInvites) apply(ctx context.Context, store managedchat.Store, room *managedchat.Room, target chatConnectTarget,
	result *chatEnrollmentInvitations) error {
	if result == nil {
		return nil
	}
	if !target.matchesMembership(room, target.Box) {
		return errors.New("saved chat membership changed before the reviewed invitations")
	}
	applied, err := verifiedChannelAccess(ctx, store, room, work.control)
	if err != nil {
		return err
	}
	result.Proof = &channelGroupProof{applied.Generation, applied.ConfigSHA256, applied.Incarnation}
	account, err := managedchat.AuthAccount(target.MemberID)
	if err != nil {
		return err
	}
	for i, destination := range work.targets {
		ch, err := room.ActiveChannel(destination.ChannelID)
		if err != nil {
			return err
		}
		if ch.AIRCID != destination.AIRCID || ch.Name != destination.Name {
			return errors.New("reviewed channel lifecycle changed before its invitation")
		}
		selected, err := observeChannelAccess(ctx, work.control, applied, ch)
		if err != nil {
			return err
		}
		member := managedchat.ChannelMember{MemberID: target.MemberID, BoxID: target.BoxID}
		outcome, err := mutateVerifiedChannelAccess(ctx, store, room, work.control, applied, ch, selected, managedchat.ChannelInvite, account, member)
		result.Unattempted = work.targets[i+1:]
		row := enrollmentInvitationDecision{
			enrollmentInvitationTarget: destination,
			channelInvitationOutcome: channelInvitationOutcome{ChannelMember: member, Box: target.Box, Account: account, State: outcome.State,
				Cause: outcome.Cause, Observed: outcome.Observed, ObservationError: outcome.ObservationError},
		}
		if err != nil {
			result.Failed = &row
			return err
		}
		decision := outcome.Decision
		row.Decision = &channelInvitationDecision{Granted: decision.Granted, Readable: decision.Readable, Pending: decision.Pending,
			Joined: decision.JoinedSessions, Kicked: decision.KickedSessions, Mode: decision.Mode}
		result.Completed = append(result.Completed, row)
	}
	return nil
}
