package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// The Manage dialog's facts, read through the same commands a person could
// run: S2's channel list, the room's status (a pending recreate) and the
// space's boxes, plus each box's declaration ID from box.run-target.

// manageChannelList is the part of `chat channel list --json` the dialog
// reads (S2's chatChannelSnapshot).
type manageChannelList struct {
	LiveAccess        bool                                 `json:"live_access"`
	DiskID            string                               `json:"disk_id"`
	Access            map[string]expandedChatChannelAccess `json:"channel_access"`
	RoomID            string                               `json:"room_id"`
	Generation        uint64                               `json:"generation"`
	Channels          []managedchat.Channel                `json:"channels"`
	ArchivedChannels  []managedchat.Channel                `json:"archived_channels"`
	EligibleOperators []string                             `json:"eligible_operators"`
	Operators         map[string][]string                  `json:"operators"`
	Identities        []managedchat.BootstrapIdentity      `json:"identities"`
	AppliedGeneration uint64                               `json:"applied_generation"`
	DefaultChannel    string                               `json:"default_channel"`
	PendingLifecycle  *struct {
		Action    string `json:"action"`
		ChannelID string `json:"channel_id"`
		Name      string `json:"name"`
	} `json:"pending_lifecycle"`
}

// manageRunTargetsFn reads declaration IDs; tests replace it.
var manageRunTargetsFn = func(ctx context.Context, space string, names []string) (runTargetReply, error) {
	return spaceRunTargetRead(space)(ctx, names)
}

// readManageSnapshot reads the facts the dialog shows.
func readManageSnapshot(ctx context.Context, space string) (*chatui.ManageSnapshot, error) {
	read := func(argv []string, into any) error {
		out, err := runManageOutputFn(ctx, append(argv, "--json", "--space", space))
		if err != nil {
			return err
		}
		if err := json.Unmarshal(out, into); err != nil {
			return fmt.Errorf("read %v: %w", argv, err)
		}
		return nil
	}
	var list manageChannelList
	if err := read([]string{"chat", "channel", "list"}, &list); err != nil {
		return nil, err
	}
	var status managedchat.Status
	if err := read([]string{"chat", "status"}, &status); err != nil {
		return nil, err
	}
	var boxes []boxStateRowJSON
	if err := read([]string{"box", "list"}, &boxes); err != nil {
		return nil, err
	}
	var names []string
	for _, b := range boxes {
		if b.Dimensions.Declaration == string(boxstate.DeclarationDeclared) {
			names = append(names, b.Name)
		}
	}
	// box.run-target takes at most runTargetBatch names a read.
	var targets []runTarget
	for start := 0; start < len(names); start += runTargetBatch {
		reply, err := manageRunTargetsFn(ctx, space, names[start:min(start+runTargetBatch, len(names))])
		if err != nil {
			return nil, err
		}
		targets = append(targets, reply.Boxes...)
	}
	return manageSnapshotOf(list, status, boxes, targets), nil
}

// manageSnapshotOf joins the reads. A box is enrolled when an unrevoked
// member identity carries its name; that identity's box ID must then be the
// declaration's (the dialog refuses a mismatch). A box is a space operator
// when it is a channel operator anywhere, as S2 derives channel operators
// from that capability.
func manageSnapshotOf(list manageChannelList, status managedchat.Status, boxes []boxStateRowJSON, targets []runTarget) *chatui.ManageSnapshot {
	s := &chatui.ManageSnapshot{Room: list.RoomID, Disk: list.DiskID, LiveAccess: list.LiveAccess, Readers: map[string]string{}, Generation: int(list.Generation), Applied: int(list.AppliedGeneration)}
	if p := list.PendingLifecycle; p != nil {
		s.Pending = &chatui.ManagedPending{Action: p.Action, ChannelID: p.ChannelID, Name: p.Name}
	}
	operator := map[string]bool{}
	for _, id := range list.EligibleOperators {
		operator[id] = true
	}
	for _, ids := range list.Operators {
		for _, id := range ids {
			operator[id] = true
		}
	}
	for _, identity := range list.Identities {
		if !identity.Revoked {
			s.Readers[identity.ID] = identity.Name
		}
	}
	for _, c := range list.Channels {
		ch := chatui.ManagedChannel{ID: c.ID, Name: c.Name, AIRCID: c.AIRCID, Protected: c.Name == list.DefaultChannel || c.Name == "#space",
			Members: slices.Clone(c.Members), Operators: slices.Clone(list.Operators[c.ID])}
		if list.LiveAccess {
			ch.Operators = slices.Clone(list.EligibleOperators)
			raw, ok := list.Access[c.ID]
			access := &chatui.ManagedAccess{Mode: string(raw.Mode), Unavailable: raw.Unavailable,
				Grants: map[string]bool{}, Pending: map[string]bool{}, Joined: map[string]uint64{}}
			if !ok {
				access.Unavailable = "The channel observation was absent."
			}
			for _, row := range raw.Grants {
				access.Grants[row.MemberID] = true
			}
			for _, row := range raw.Pending {
				access.Pending[row.MemberID] = true
			}
			for _, row := range raw.Joined {
				access.Joined[row.MemberID] = row.Sessions
			}
			if access.Unavailable == "" {
				for id := range s.Readers {
					if raw.Mode == managedchat.ChannelOpen || access.Grants[id] || access.Joined[id] > 0 {
						ch.Members = append(ch.Members, id)
					}
				}
				slices.SortFunc(ch.Members, func(a, b string) int { return strings.Compare(s.Readers[a], s.Readers[b]) })
			}
			ch.Access = access
		}
		s.Channels = append(s.Channels, ch)
	}
	for _, c := range list.ArchivedChannels {
		s.Channels = append(s.Channels, chatui.ManagedChannel{ID: c.ID, Name: c.Name, AIRCID: c.AIRCID, Archived: true, Members: slices.Clone(c.Members)})
	}
	recreate := map[string]bool{}
	reasons := map[string]string{}
	for _, m := range status.Members {
		recreate[m.ID] = m.RecreatePending
		reasons[m.ID] = m.Reason
	}
	byName := map[string]runTarget{}
	for _, t := range targets {
		byName[t.Name] = t
	}
	for _, b := range boxes {
		if b.Dimensions.Declaration != string(boxstate.DeclarationDeclared) {
			continue
		}
		target := byName[b.Name]
		mb := chatui.ManagedBox{Name: b.Name, ID: target.ID, Privileged: target.Privileged, ChatEnrollReady: target.ChatEnrollReady, ChatEnrollRemedy: target.ChatEnrollCause,
			Container: b.Dimensions.Runtime != string(boxstate.RuntimeMissing),
			Running:   b.Dimensions.Runtime == string(boxstate.RuntimeRunning)}
		if target.ChatDeclared != nil && !*target.ChatDeclared {
			mb.ChatEnrollRemedy = missingChatFeature(b.Space, b.Name).Error()
		}
		for _, id := range list.Identities {
			if id.Role != "human" && !id.Revoked && id.Name == b.Name {
				mb.Member, mb.MemberBox, mb.Account = id.ID, id.BoxID, id.Account
				mb.SpaceOperator, mb.RecreatePending = operator[id.ID], recreate[id.ID]
				mb.ChatReason = reasons[id.ID]
			}
		}
		s.Boxes = append(s.Boxes, mb)
	}
	return s
}

// manageRead is the dialog's Read hook.
func manageRead(ctx context.Context, space string) func() tea.Cmd {
	return func() tea.Cmd {
		return func() tea.Msg {
			snap, err := readManageSnapshot(ctx, space)
			return chatui.ManageSnapshotMsg{Snapshot: snap, Err: err}
		}
	}
}
