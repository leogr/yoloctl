package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spacearchive"
)

// inviteImportedMembers brings imported boxes back into the channels they
// already have a grant for. It adds no grant. A stopped box finds its
// invitation at its next start.
func inviteImportedMembers(ctx context.Context, store managedchat.Store, boxes []boxstate.Box) error {
	return spacearchive.InviteAfterChatImport(store, func() error {
		return inviteToGrantedChannels(ctx, store, boxes, nil, func(member managedchat.Member, channel string, err error) error {
			if channel == "" {
				return noteMovedInvite(store, member.ID)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", channel, err)
			}
			return nil
		})
	})
}

// movedInvitesFile lists the members whose chat data an upgrade moved and who
// are not invited back yet. Their list of joined channels was in the old
// container. A member moved earlier is not on it, so a channel a box left stays left.
const movedInvitesFile = "chat-invite-moved.json"

func movedInvites(store managedchat.Store) ([]string, error) {
	raw, err := safepath.ReadFile(filepath.Join(store.Disk, ".controller"), movedInvitesFile, managedchat.MaxDocument)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var members []string
	err = json.Unmarshal(raw, &members)
	return members, err
}

func saveMovedInvites(store managedchat.Store, members []string) error {
	raw, err := json.Marshal(members)
	if err != nil {
		return err
	}
	return safepath.WriteFile(filepath.Join(store.Disk, ".controller"), movedInvitesFile, raw, 0600)
}

// noteMovedInvite runs before the member's chat data move: after the move no
// later upgrade comes back to it.
func noteMovedInvite(store managedchat.Store, member string) error {
	members, err := movedInvites(store)
	if err != nil || slices.Contains(members, member) {
		return err
	}
	return saveMovedInvites(store, append(members, member))
}

// inviteMovedMembers invites the noted members. One that fails is named and
// stays on the note for the next chat ensure. One without a declaration, a
// membership or a grant drops off.
func inviteMovedMembers(ctx context.Context, store managedchat.Store, boxes []boxstate.Box) error {
	members, err := movedInvites(store)
	if err != nil || len(members) == 0 {
		return err
	}
	failed := []string{}
	if err := inviteToGrantedChannels(ctx, store, boxes, members, func(member managedchat.Member, channel string, err error) error {
		if err != nil {
			if channel != "" {
				cliWarn(logging.Chat, "Box %s was not invited back to %s: %v. Run yoloctl chat ensure --space %s to try again.", member.Name, channel, err, store.Space)
			}
			failed = append(failed, member.ID)
		}
		return nil
	}); err != nil {
		return err
	}
	return saveMovedInvites(store, failed)
}

// inviteToGrantedChannels invites declared members, or only the listed ones,
// to each channel they have a grant for. An error from report ends it.
// One whose settings can't be read is reported once, without a channel.
func inviteToGrantedChannels(ctx context.Context, store managedchat.Store, boxes []boxstate.Box, only []string, report func(managedchat.Member, string, error) error) error {
	room, err := store.Load()
	if err != nil {
		return err
	}
	members := make(map[string]managedchat.Member, len(room.Members))
	for _, member := range room.Members {
		at := slices.IndexFunc(boxes, func(box boxstate.Box) bool { return box.Name == member.Name })
		if at < 0 || member.Revoked || only != nil && !slices.Contains(only, member.ID) {
			continue
		}
		if err := unreadableBox(boxes, member.Name); err != nil {
			if err := report(member, "", err); err != nil {
				return err
			}
		}
		if boxes[at].Config == nil || boxes[at].Config.ID != member.BoxID {
			continue
		}
		account, err := managedchat.AuthAccount(member.ID)
		if err != nil {
			return err
		}
		members[account] = member
	}
	control, err := openChannelAccessControlFn(ctx, store.Space, room, boxes)
	if err != nil {
		return err
	}
	applied, err := verifiedChannelAccess(ctx, store, room, control)
	if err != nil {
		return err
	}
	for _, channel := range room.ChannelCatalog() {
		selected, err := observeChannelAccess(ctx, control, applied, channel)
		if err != nil {
			return fmt.Errorf("%s: %w", channel.Name, err)
		}
		for _, grant := range selected.Grants {
			member, ok := members[grant.Account]
			if !ok {
				continue
			}
			target := managedchat.ChannelMember{MemberID: member.ID, BoxID: member.BoxID}
			_, err := mutateVerifiedChannelAccess(ctx, store, room, control, applied, channel, selected,
				managedchat.ChannelInvite, grant.Account, target)
			if err := report(member, channel.Name, err); err != nil {
				return err
			}
		}
	}
	return nil
}
