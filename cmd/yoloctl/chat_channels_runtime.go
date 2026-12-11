package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spacelock"
)

func decodeChatChannelRequest(method string, raw []byte) (chatChannelRequest, error) {
	var input chatChannelRequest
	if len(raw) == 0 && (method == "chat.channel.list" || method == "chat.channel.catalog") {
		return input, nil
	}
	limit := 4096
	if method == "chat.channel.create" || method == "chat.channel.restore" {
		// The full room roster fits, including both 32-digit IDs per box.
		limit += managedchat.MaxMembers * 96
	}
	var fields map[string]json.RawMessage
	if len(raw) > limit || json.Unmarshal(raw, &fields) != nil || fields == nil || decodeBoundedJSON(bytes.NewReader(raw), &input, int64(limit)) != nil {
		return input, errors.New("invalid typed channel request")
	}
	var required []string
	switch method {
	case "chat.channel.list", "chat.channel.catalog":
	case "chat.channel.create":
		required = []string{"room_id", "channel", "generation", "members"}
	case "chat.channel.restore":
		required = []string{"room_id", "channel_id", "generation", "members"}
	case "chat.channel.archive":
		required = []string{"room_id", "channel_id", "generation"}
	case "chat.channel.add", "chat.channel.remove":
		required = []string{"room_id", "channel_id", "member_id", "box_id", "generation"}
	case "chat.channel.delete", "chat.channel.purge":
		required = []string{"room_id", "channel_id", "generation", "confirm"}
	default:
		return input, errors.New("unknown channel operation")
	}
	roster := method == "chat.channel.create" || method == "chat.channel.restore"
	if roster {
		if _, ok := fields["coordinator"]; ok {
			required = append(required, "coordinator")
		}
	}
	if len(fields) != len(required) {
		return input, errors.New("channel request has missing or extra fields")
	}
	for _, name := range required {
		value, present := fields[name]
		if !present || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return input, errors.New("channel request has missing or null fields")
		}
	}
	if method == "chat.channel.list" || method == "chat.channel.catalog" {
		return input, nil
	}
	if input.Generation == 0 || layout.ValidateIdentity(input.RoomID) != nil {
		return input, errors.New("channel request requires a room identity and positive generation")
	}
	if roster {
		if err := managedchat.ValidateChannelMembers(input.Members); err != nil {
			return input, err
		}
		if input.Coordinator != nil && !slices.Contains(input.Members, *input.Coordinator) {
			return input, errors.New("the coordinator must be in the selected channel roster")
		}
		if method == "chat.channel.create" {
			return input, managedchat.ValidateChannelName(input.Channel)
		}
		return input, layout.ValidateIdentity(input.ChannelID)
	}
	if method == "chat.channel.archive" {
		return input, layout.ValidateIdentity(input.ChannelID)
	}
	if method == "chat.channel.delete" || method == "chat.channel.purge" {
		if !input.Confirm {
			return input, errors.New("channel deletion requires explicit confirmation")
		}
		return input, layout.ValidateIdentity(input.ChannelID)
	}
	for _, id := range []string{input.ChannelID, input.MemberID, input.BoxID} {
		if err := layout.ValidateIdentity(id); err != nil {
			return input, err
		}
	}
	return input, nil
}

func channelSnapshot(status managedchat.Status) (chatChannelSnapshot, error) {
	if status.Room == nil {
		return chatChannelSnapshot{}, errors.New("no managed room; explicitly run chat ensure first")
	}
	header, err := chatstream.RoomHeader(status.Room)
	if err != nil {
		return chatChannelSnapshot{}, err
	}
	snapshot := channelCatalogSnapshot(status.Room, header, status.RuntimeApplied, status.Pending)
	if change := status.Room.ChannelLifecycle; status.Room.ChannelLifecyclePending && change != nil {
		snapshot.PendingLifecycle = &chatChannelPendingLifecycle{Action: change.Action, ChannelID: change.ChannelID, Name: change.Name}
	}
	if status.ServerReady && status.Server != nil && !status.Room.ChannelLifecyclePending {
		snapshot.AppliedGeneration = status.Server.AppliedGeneration
	}
	return snapshot, nil
}

func channelCatalogSnapshot(r *managedchat.Room, header chatstream.Header, applied bool, pending []string) chatChannelSnapshot {
	channels := r.ChannelCatalog()
	operators := make(map[string][]string, len(channels))
	for _, channel := range channels {
		ids := []string{r.Human.ID}
		for _, member := range r.Members {
			if member.ChannelOperator && slices.Contains(channel.Members, member.ID) {
				ids = append(ids, member.ID)
			}
		}
		slices.Sort(ids)
		operators[channel.ID] = ids
	}
	return chatChannelSnapshot{RoomID: r.ID, DiskID: r.DiskID, Generation: r.Generation,
		DefaultChannel: r.Channel, Channels: channels, ArchivedChannels: header.ArchivedChannels, Operators: operators,
		DeletedChannels: slices.Clone(r.DeletedChannels), Identities: header.Identities,
		RuntimeApplied: applied, Pending: slices.Clone(pending)}
}

func runControllerChatChannels(ctx context.Context, req controller.Request, out io.Writer) (_ bool, result error) {
	if !chatChannelMethod(req.Method) {
		return false, nil
	}
	if len(req.Args) != 0 || len(req.Flags) != 0 || req.Terminal || req.View {
		return true, errors.New("managed channels accept only typed finite requests")
	}
	input, err := decodeChatChannelRequest(req.Method, req.Payload)
	if err != nil {
		return true, err
	}
	store, err := nativeChatStoreFn()
	if err != nil {
		return true, err
	}
	if req.Method == "chat.channel.catalog" {
		snapshot, err := readDesiredChatCatalog(ctx, store)
		if err != nil {
			return true, err
		}
		return true, json.NewEncoder(out).Encode(snapshot)
	}
	if req.Method == "chat.channel.list" {
		status, err := observeManagedChatCatalog(ctx, req.Space, store)
		if err != nil {
			return true, err
		}
		snapshot, err := channelSnapshot(status)
		if err != nil {
			return true, err
		}
		return true, json.NewEncoder(out).Encode(snapshot)
	}
	unlock, err := spacelock.Acquire(ctx, req.Space, true)
	if err != nil {
		return true, err
	}
	defer unlock()
	// A saved change whose publication or application is unconfirmed
	// withholds the completion checkpoint.
	publicationFailed := false
	defer completeBeforeUnlock(ctx, &result, &publicationFailed)
	// Root's core slice installs this trusted principal in the worker context.
	// Reuse its live authority check after lock wait; payload names cannot select it.
	principal := currentControllerPrincipal(ctx)
	if !principal.Admin() {
		if err := checkOperatorPrincipal(ctx, principal); err != nil {
			return true, err
		}
	}
	boxes, err := newBoxStateResolver().ResolveSpace(ctx, req.Space, boxstate.RuntimeInventory)
	if err != nil {
		return true, err
	}
	inventory, err := chatInventory(boxes)
	if err != nil {
		return true, err
	}
	if req.Method != "chat.channel.list" {
		if err := controller.BeginScopedEffects(ctx, chatIntent("")); err != nil {
			return true, err
		}
		if err := applyChatChannelChangeFn(ctx, req.Space, req.Method, input, store, inventory, boxes); err != nil {
			var pending *publicationPending
			publicationFailed = errors.As(err, &pending)
			return true, err
		}
	}
	status, err := observeManagedChat(ctx, store, boxes)
	if err != nil {
		return true, err
	}
	if err := refreshAppliedChannelRoles(store, status); err != nil {
		// The ACL is already applied and owns its own receipt. Keep the
		// separate role projection recoverable through chat ensure.
		status.Pending = append(status.Pending, "channel role delivery pending; run chat ensure: "+err.Error())
	}
	snapshot, err := channelSnapshot(status)
	if err != nil {
		return true, err
	}
	return true, json.NewEncoder(out).Encode(snapshot)
}

// applyChatChannelChangeFn is a test seam for the channel dispatcher.
var applyChatChannelChangeFn = applyChatChannelChange

// publicationPending marks a desired change that was saved but whose private
// publication or live application did not complete. It is a known result,
// never a completed one.
type publicationPending struct{ err error }

func (e *publicationPending) Error() string { return e.err.Error() }
func (e *publicationPending) Unwrap() error { return e.err }

func applyChatChannelChange(ctx context.Context, space, method string, input chatChannelRequest, store managedchat.Store, inventory managedchat.Inventory, boxes []boxstate.Box) error {
	r, err := store.Load()
	if err != nil {
		return err
	}
	if err := agentbox.CheckChatMigration(store, r); err != nil {
		return err
	}
	if r.ID != input.RoomID || r.Generation != input.Generation || !r.RuntimeEnabled || !r.Prepared {
		return errors.New("channel room/generation changed or runtime is not prepared; inspect before retrying")
	}
	// Do not republish an old +o grant just because a new catalog is requested.
	// Core owns derivation/synchronization; a separate explicit ensure can
	// settle changed roles before this CAS action, without replaying its intent.
	wantOperators, err := desiredChatOperators(ctx, r, boxes, container.New(space).Inspect)
	if err != nil {
		return err
	}
	for _, member := range r.Members {
		if member.ChannelOperator != (!member.Revoked && wantOperators[member.ID]) {
			return errors.New("configured channel roles changed; explicitly chat ensure, then inspect the new catalog before changing access")
		}
	}
	if input.Coordinator != nil && !wantOperators[input.Coordinator.MemberID] {
		return errors.New("the selected coordinator must qualify under the existing space operator grant")
	}
	if r.Backend.IsService() {
		control, err := chatServiceControl(ctx, space, r)
		if err != nil {
			return err
		}
		_, err = mutateChatChannels(ctx, method, input, store, inventory, r, control)
		return err
	}
	var cfg *agentbox.Config
	for _, box := range boxes {
		if box.Name == r.Server.Name {
			cfg = box.Config
		}
	}
	if cfg == nil || !holderUnitActiveFn(ctx, container.New(space), r.Server.Name) {
		return errors.New("managed server is not running; explicitly chat ensure before changing channels")
	}
	control, _, err := managedServerControl(ctx, r, cfg)
	if err != nil {
		return err
	}
	changed, err := mutateChatChannels(ctx, method, input, store, inventory, r, control)
	if err != nil || !changed {
		return err
	}
	if !holderUnitActiveFn(ctx, container.New(space), r.Server.Name) {
		return errors.New("channel reload was confirmed but server holder is no longer active")
	}
	return nil
}

// mutateChatChannels preflights the running server's capability and exact
// current proof, saves the desired change, publishes it and applies one
// reload. It reports whether the desired generation changed.
func mutateChatChannels(ctx context.Context, method string, input chatChannelRequest, store managedchat.Store, inventory managedchat.Inventory, r *managedchat.Room, control managedchat.Control) (bool, error) {
	before, err := control.Call(ctx, "status")
	if err != nil {
		return false, err
	}
	if err := before.Require("channel-add-reload"); err != nil {
		return false, err
	}
	// An older server cannot purge a deleted channel's data; no restart would.
	if method == "chat.channel.delete" {
		if err := before.Require("channel-delete-reload"); err != nil {
			return false, fmt.Errorf("upgrade required: %w", err)
		}
	}
	lifecycle := method == "chat.channel.archive" || method == "chat.channel.restore" || method == "chat.channel.purge"
	if lifecycle {
		if err := before.Require("channel-archive-reload"); err != nil {
			return false, fmt.Errorf("upgrade required: %w", err)
		}
	}
	oldProof, err := store.Expected(r)
	if err != nil {
		return false, err
	}
	if err := before.Matches(oldProof); err != nil {
		return false, fmt.Errorf("existing managed configuration is pending; explicitly ensure before changing channels: %w", err)
	}
	if r.ChannelLifecyclePending {
		return false, errors.New("channel lifecycle application is pending; inspect the room and use explicit chat ensure to reconcile it")
	}
	var next *managedchat.Room
	var observed managedchat.ChannelStatus
	if lifecycle {
		name, id, state, err := targetChannelLifecycle(r, method, input.ChannelID)
		if err != nil {
			return false, err
		}
		observed, err = control.ChannelStatus(ctx, name, before)
		if err != nil {
			return false, err
		}
		if observed.State != state || (id != "" && observed.ID != id) {
			return false, errors.New("server channel lifecycle or incarnation changed; inspect it again")
		}
	}
	switch method {
	case "chat.channel.create":
		next, err = store.CreateChannel(input.RoomID, input.Channel, input.Generation, inventory, input.Members...)
	case "chat.channel.archive":
		next, err = store.ArchiveChannel(input.RoomID, input.ChannelID, observed.ID, input.Generation, inventory)
	case "chat.channel.restore":
		next, err = store.RestoreChannel(input.RoomID, input.ChannelID, observed.ID, input.Generation, inventory, input.Members...)
	case "chat.channel.purge":
		next, err = store.PurgeChannel(input.RoomID, input.ChannelID, observed.ID, input.Generation, inventory)
	case "chat.channel.delete":
		next, err = store.DeleteChannel(input.RoomID, input.ChannelID, input.Generation, inventory)
	default:
		next, err = store.SetChannelMember(input.RoomID, input.ChannelID, input.MemberID, input.BoxID, method == "chat.channel.add", input.Generation, inventory)
	}
	if err != nil {
		return false, err
	}
	if next.Generation == r.Generation {
		return false, nil // checked no-op: no publication, reload, join or migration
	}
	proof, err := store.Render(next)
	if err != nil {
		return true, &publicationPending{fmt.Errorf("desired channel access saved; private publication pending: %w", err)}
	}
	if err := applyChatChannelProof(ctx, control, before, proof); err != nil {
		return true, &publicationPending{fmt.Errorf("desired channel access saved; application unconfirmed, inspect before explicit recovery: %w", err)}
	}
	if lifecycle {
		expected := before
		expected.Generation, expected.ConfigSHA256 = proof.Generation, proof.ConfigSHA256
		after, err := control.ChannelStatus(ctx, observed.Channel, expected)
		want := map[string]string{"chat.channel.archive": "archived", "chat.channel.restore": "active", "chat.channel.purge": "purged"}
		if err != nil {
			return true, &publicationPending{fmt.Errorf("desired channel lifecycle saved; outcome unconfirmed: %w", err)}
		}
		if after.ID != observed.ID || after.State != want[method] {
			return true, &publicationPending{errors.New("desired channel lifecycle saved; server did not prove the same incarnation and requested state")}
		}
		if err := store.SettleChannelLifecycle(next); err != nil {
			return true, &publicationPending{fmt.Errorf("desired channel lifecycle applied; durable verification pending: %w", err)}
		}
	}
	return true, recordAppliedChoiceOperators(store, next, proof, nil)
}

func targetChannelLifecycle(r *managedchat.Room, method, id string) (name, aircID, state string, err error) {
	if method == "chat.channel.archive" {
		for _, channel := range r.ChannelCatalog() {
			if channel.ID == id && channel.Name != managedchat.DefaultChannel {
				return channel.Name, "", "active", nil
			}
		}
	} else {
		for _, channel := range r.ArchivedChannels {
			if channel.ID == id {
				return channel.Name, channel.AIRCID, "archived", nil
			}
		}
	}
	return "", "", "", errors.New("channel identity is not in the required lifecycle state")
}

// One reload only. The old verified peer closure remains attached to every
// connection; a missing acknowledgment is returned even if later status might
// prove application. Status inspection and interrupted-receipt recovery are explicit.
func applyChatChannelProof(ctx context.Context, control managedchat.Control, before managedchat.Applied, proof managedchat.Rendered) error {
	ack, err := callChatRoleControl(ctx, control, "reload")
	if err != nil {
		return err
	}
	if err := ack.MatchesReload(proof, before); err != nil {
		return err
	}
	after, err := callChatRoleControl(ctx, control, "status")
	if err != nil {
		return err
	}
	return after.MatchesIncarnation(proof, before)
}
