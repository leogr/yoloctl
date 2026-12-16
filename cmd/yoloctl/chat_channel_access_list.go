package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/managedchat"
)

type chatJoinedAccountSlot struct {
	Identity uint16 `json:"identity"`
	Sessions uint64 `json:"sessions"`
}

type compactChatChannelAccess struct {
	Mode        managedchat.ChannelMode `json:"mode,omitempty"`
	Grants      []uint16                `json:"grants,omitempty"`
	Pending     []uint16                `json:"pending,omitempty"`
	Joined      []chatJoinedAccountSlot `json:"joined,omitempty"`
	Unavailable string                  `json:"unavailable,omitempty"`
}

type chatJoinedAccount struct {
	Account     string `json:"account"`
	MemberID    string `json:"member_id"`
	DisplayName string `json:"name"`
	Sessions    uint64 `json:"joined_sessions,omitempty"`
}

type expandedChatChannelAccess struct {
	Mode        managedchat.ChannelMode `json:"mode,omitempty"`
	Grants      []chatJoinedAccount     `json:"grants,omitempty"`
	Pending     []chatJoinedAccount     `json:"pending,omitempty"`
	Joined      []chatJoinedAccount     `json:"joined,omitempty"`
	Unavailable string                  `json:"unavailable,omitempty"`
}

func collectLiveChannelAccess(ctx context.Context, store managedchat.Store, room *managedchat.Room, snapshot *chatChannelSnapshot) error {
	boxes, err := newBoxStateResolver().ResolveSpace(ctx, store.Space, boxstate.RuntimeInventory)
	if err != nil {
		return err
	}
	control, err := openChannelAccessControl(ctx, store.Space, room, boxes)
	if err != nil {
		return err
	}
	applied, err := verifiedChannelAccess(ctx, store, room, control)
	if err != nil {
		return err
	}
	slots := make(map[string]uint16)
	for i, identity := range snapshot.Identities {
		if !identity.Revoked {
			slots[identity.Account] = uint16(i)
		}
	}
	snapshot.ChannelAccess = make(map[string]compactChatChannelAccess, len(snapshot.Channels))
	for _, channel := range snapshot.Channels {
		observed, err := observeChannelAccess(ctx, control, applied, channel)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			snapshot.ChannelAccess[channel.ID] = compactChatChannelAccess{Unavailable: err.Error()}
			continue
		}
		access, err := compactChannelAccess(observed, slots)
		if err != nil {
			access = compactChatChannelAccess{Unavailable: err.Error()}
		}
		snapshot.ChannelAccess[channel.ID] = access
	}
	return nil
}

func compactChannelAccess(status managedchat.ChannelStatus, slots map[string]uint16) (compactChatChannelAccess, error) {
	out := compactChatChannelAccess{Mode: *status.Mode}
	for _, grant := range status.Grants {
		slot, active := slots[grant.Account]
		if !active {
			return compactChatChannelAccess{}, errors.New("AIRC reported a grant for an account outside the verified room")
		}
		out.Grants = append(out.Grants, slot)
		if *grant.Pending {
			out.Pending = append(out.Pending, slot)
		}
	}
	for _, joined := range status.Joined {
		slot, active := slots[joined.Account]
		if !active {
			return compactChatChannelAccess{}, errors.New("AIRC reported joined sessions for an account outside the verified room")
		}
		out.Joined = append(out.Joined, chatJoinedAccountSlot{Identity: slot, Sessions: joined.Sessions})
	}
	return out, nil
}

func expandChannelAccess(access compactChatChannelAccess, identities []managedchat.BootstrapIdentity) (expandedChatChannelAccess, error) {
	item := func(slot uint16, count uint64) (chatJoinedAccount, error) {
		if int(slot) >= len(identities) || identities[slot].Revoked {
			return chatJoinedAccount{}, fmt.Errorf("invalid channel access identity slot %d", slot)
		}
		identity := identities[slot]
		return chatJoinedAccount{Account: identity.Account, MemberID: identity.ID, DisplayName: identity.Name, Sessions: count}, nil
	}
	out := expandedChatChannelAccess{Mode: access.Mode, Unavailable: access.Unavailable}
	for _, slot := range access.Grants {
		grant, err := item(slot, 0)
		if err != nil {
			return out, err
		}
		out.Grants = append(out.Grants, grant)
	}
	for _, slot := range access.Pending {
		pending, err := item(slot, 0)
		if err != nil {
			return out, err
		}
		out.Pending = append(out.Pending, pending)
	}
	for _, row := range access.Joined {
		joined, err := item(row.Identity, row.Sessions)
		if err != nil {
			return out, err
		}
		out.Joined = append(out.Joined, joined)
	}
	return out, nil
}
