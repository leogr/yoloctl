package controller

import (
	"context"
	"errors"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// ChatAccessProgress is the bounded observation of a channel lifecycle and
// its invitations. No raw request, output, credential or diagnostic is kept.
type ChatAccessProgress struct {
	RoomID    string                 `json:"room_id"`
	DiskID    string                 `json:"disk_id"`
	Channel   string                 `json:"channel"`
	ChannelID string                 `json:"channel_id,omitempty"`
	AIRCID    string                 `json:"airc_id,omitempty"`
	Invitees  []ChatInvitationRecord `json:"invitees"`
}

type ChatInvitationRecord struct {
	Box      string  `json:"box"`
	BoxID    string  `json:"box_id"`
	MemberID string  `json:"member_id"`
	State    string  `json:"state"`
	Pending  *bool   `json:"pending,omitempty"`
	Joined   *uint64 `json:"joined_sessions,omitempty"`
}

// RecordChatAccessProgress is best-effort receipt evidence. A recording fault
// never authorizes or refuses a channel effect or replaces its result.
func RecordChatAccessProgress(ctx context.Context, progress ChatAccessProgress) {
	if channel, ok := effectRecorder(ctx).(*WorkerCheckpoints); ok {
		_, _ = channel.Advisory(ctx, AdvisoryNotice{Action: "chat-access-progress", ChatAccess: &progress})
	}
}

func (s *Server) recordChatAccessProgress(receipt *Receipt, progress *ChatAccessProgress) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if receipt == nil || progress == nil || receipt.EffectPhase != EffectStarted || receipt.Completion != nil ||
		(receipt.Method != "chat.channel.create" && receipt.Method != "chat.channel.restore") ||
		receipt.DiskID != progress.DiskID || layout.ValidateIdentity(progress.RoomID) != nil ||
		managedchat.ValidateChannelName(progress.Channel) != nil ||
		(progress.ChannelID != "" && layout.ValidateIdentity(progress.ChannelID) != nil) ||
		(progress.AIRCID != "" && managedchat.ValidateAIRCChannelID(progress.AIRCID) != nil) {
		return errors.New("invalid channel access operation record")
	}
	if len(progress.Invitees) > managedchat.MaxMembers {
		return errors.New("invalid channel access operation invitee count")
	}
	members := make(map[string]bool, len(progress.Invitees))
	for _, invitee := range progress.Invitees {
		if layout.ValidateName("box", invitee.Box) != nil || layout.ValidateIdentity(invitee.BoxID) != nil ||
			layout.ValidateIdentity(invitee.MemberID) != nil || members[invitee.MemberID] {
			return errors.New("invalid channel access operation invitee")
		}
		switch invitee.State {
		case "confirmed":
			if invitee.Pending == nil || invitee.Joined == nil {
				return errors.New("confirmed invitation is missing its decision")
			}
		case "refused", "unresolved", "unattempted":
			if invitee.Pending != nil || invitee.Joined != nil {
				return errors.New("unconfirmed invitation includes a decision")
			}
		default:
			return errors.New("invalid channel access operation invitee state")
		}
		members[invitee.MemberID] = true
	}
	updated := *receipt
	updated.ChatAccess = progress
	return s.persistExecution(updated, false)
}
