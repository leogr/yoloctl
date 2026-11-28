package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// errChatAttachLookupDeadline marks a lookup that ran out of time, as opposed
// to a participant that is missing, revoked or stopped.
var errChatAttachLookupDeadline = fmt.Errorf("participant lookup deadline reached; the controller is busy, try again: %w", context.DeadlineExceeded)

// observeChatAttachTarget is the bounded preview behind a Participants click.
// It never takes the native space lock, so a lifecycle mutation or storage
// cleanup holding it cannot stall the click. The preview grants nothing:
// validateChatAttachCommand rechecks identity and start consent under the
// lock. Unavailable runtime evidence is an error, never a stopped box.
func observeChatAttachTarget(ctx context.Context, space string, store managedchat.Store, memberID string, launch bool) (managedchat.AttachTarget, error) {
	if err := checkOperatorChatRuntime(ctx, "chat.attach-target", chatRuntimeRequest{MemberID: memberID}, store); err != nil {
		return managedchat.AttachTarget{}, err
	}
	room, err := store.ReadManifestSnapshot()
	if err != nil {
		return managedchat.AttachTarget{}, err
	}
	boxes, err := newBoxStateResolver().ResolveSpace(ctx, space, boxstate.RuntimeInventory)
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = errChatAttachLookupDeadline
		}
		return managedchat.AttachTarget{}, err
	}
	if err != nil {
		return managedchat.AttachTarget{}, errors.New("runtime inventory unavailable: " + err.Error())
	}
	target, err := resolveChatAttachTarget(room, boxes, memberID)
	if err != nil {
		return managedchat.AttachTarget{}, err
	}
	// Only an action that needs launch proof (an exact-session attach) reads
	// the running box's session summary, for the same declaration: the
	// lifecycle inventory has no holder or launch. An ordinary attach keeps
	// the quick lookup, with no holder probe. An unreadable summary proves
	// none, and the exact action then refuses.
	if launch && target.State == "running" {
		if box, err := resolveChatSessionBox(ctx, space, target.Box); err == nil && box.Config != nil && box.Config.ID == target.BoxID {
			target.Generation, target.Holder = provenLaunch(box)
		}
	}
	// The room snapshot and the inventory (and summary) are separate reads;
	// publish only a target whose room, disk, human and membership did not
	// change between them, checked after the last one.
	current, err := store.ReadManifestSnapshot()
	if err != nil {
		return managedchat.AttachTarget{}, err
	}
	if !reflect.DeepEqual(room, current) {
		return managedchat.AttachTarget{}, errors.New("managed chat changed during the participant lookup; try again")
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = errChatAttachLookupDeadline
		}
		return managedchat.AttachTarget{}, err
	}
	return target, nil
}
