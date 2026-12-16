package main

import (
	"context"
	"fmt"

	"github.com/leogr/yoloctl/internal/managedchat"
)

type channelLifecycleProof struct {
	name string
	id   string
	old  string
	want string
}

func reconcileChatChannelLifecycle(ctx context.Context, store managedchat.Store, r *managedchat.Room, control managedchat.Control, before managedchat.Applied, proof managedchat.Rendered, explicit bool) error {
	if err := before.Require("channel-archive-reload"); err != nil {
		return fmt.Errorf("upgrade required: %w", err)
	}
	var targets []channelLifecycleProof
	for _, channel := range r.ArchivedChannels {
		targets = append(targets, channelLifecycleProof{channel.Name, channel.AIRCID, "active", "archived"})
	}
	if change := r.ChannelLifecycle; change != nil && change.Action != managedchat.ChannelArchive {
		outcome := "active"
		if change.Action == managedchat.ChannelPurge {
			outcome = "purged"
		}
		targets = append(targets, channelLifecycleProof{change.Name, change.AIRCID, "archived", outcome})
	}
	committed := before.Matches(proof) == nil
	if err := verifyChatChannelLifecycle(ctx, control, before, targets, committed || !explicit); err != nil {
		return err
	}
	if !committed {
		if err := applyChatChannelProof(ctx, control, before, proof); err != nil {
			return err
		}
		after := before
		after.Generation, after.ConfigSHA256 = proof.Generation, proof.ConfigSHA256
		if err := verifyChatChannelLifecycle(ctx, control, after, targets, true); err != nil {
			return err
		}
	}
	return recordAppliedChoiceOperators(ctx, control, store, r, proof, store.SettleChannelLifecycle(r))
}

func verifyChatChannelLifecycle(ctx context.Context, control managedchat.Control, applied managedchat.Applied, targets []channelLifecycleProof, committed bool) error {
	for _, target := range targets {
		status, err := control.ChannelStatus(ctx, target.name, applied)
		if err != nil {
			return err
		}
		if status.ID != target.id || (status.State != target.want && (committed || status.State != target.old)) {
			return fmt.Errorf("AIRC could not prove the saved channel lifecycle for %s; inspect before retrying", target.name)
		}
	}
	return nil
}
