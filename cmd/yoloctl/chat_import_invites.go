package main

import (
	"context"
	"fmt"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spacearchive"
)

// inviteImportedMembers brings imported boxes back into the channels they
// already have a grant for. It adds no grant. A stopped box finds its
// invitation at its next start.
func inviteImportedMembers(ctx context.Context, store managedchat.Store, inventory managedchat.Inventory, boxes []boxstate.Box) error {
	return spacearchive.InviteAfterChatImport(store, func() error {
		room, err := store.Load()
		if err != nil {
			return err
		}
		members := make(map[string]managedchat.Member, len(room.Members))
		for _, member := range room.Members {
			if member.Revoked || inventory.Declarations[member.Name] != member.BoxID {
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
				if _, err := mutateVerifiedChannelAccess(ctx, store, room, control, applied, channel, selected,
					managedchat.ChannelInvite, grant.Account, target); err != nil {
					return fmt.Errorf("%s: %w", channel.Name, err)
				}
			}
		}
		return nil
	})
}
