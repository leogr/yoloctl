package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/spf13/cobra"
)

func TestLiveChatChannelListCLIAtFullRoomSize(t *testing.T) {
	snapshot := chatChannelSnapshot{
		RoomID: managedchat.NewID(), DiskID: managedchat.NewID(), Generation: 9, AppliedGeneration: 9,
		LiveAccess: true, RuntimeApplied: true, ChannelAccess: make(map[string]compactChatChannelAccess),
	}
	mode, pending := managedchat.ChannelClosed, true
	status := managedchat.ChannelStatus{State: "active", Mode: &mode}
	slots := map[string]uint16{}
	for i := 0; i <= managedchat.MaxMembers; i++ {
		account := fmt.Sprintf("m%022d", i)
		name := fmt.Sprintf("worker-%04d", i)
		role := "member"
		if i == 0 {
			role = "human"
		}
		id := managedchat.NewID()
		snapshot.Identities = append(snapshot.Identities, managedchat.BootstrapIdentity{
			ID: id, BoxID: managedchat.NewID(), Name: name, Nick: name, Account: account, Role: role,
		})
		snapshot.EligibleOperators = append(snapshot.EligibleOperators, id)
		status.Grants = append(status.Grants, managedchat.ChannelGrant{Account: account, Pending: &pending})
		status.Joined = append(status.Joined, managedchat.ChannelJoined{Account: account, Sessions: 2})
		slots[account] = uint16(i)
	}
	for i := range managedchat.MaxChannels {
		channel := managedchat.Channel{ID: managedchat.NewID(), Name: fmt.Sprintf("#channel%d", i)}
		snapshot.Channels = append(snapshot.Channels, channel)
		entry, err := compactChannelAccess(status, slots)
		if err != nil {
			t.Fatal(err)
		}
		snapshot.ChannelAccess[channel.ID] = entry
	}
	before := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = before })
	reads := 0
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
			reads++
			if req.Method != "chat.channel.list" || string(req.Payload) != "{}" {
				t.Fatalf("unexpected CLI request: %s %s", req.Method, req.Payload)
			}
			return json.NewEncoder(streams.Out).Encode(snapshot)
		}}, nil
	}
	var out bytes.Buffer
	cmd := newChatChannelCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"list", "--json"})
	if err := cmd.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Access     map[string]expandedChatChannelAccess `json:"channel_access"`
		Identities []managedchat.BootstrapIdentity      `json:"identities"`
	}
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if reads != 1 || len(reply.Access) != managedchat.MaxChannels || len(reply.Identities) != managedchat.MaxMembers+1 {
		t.Fatalf("CLI dropped part of the full room: calls=%d channels=%d identities=%d", reads, len(reply.Access), len(reply.Identities))
	}
	for channel, row := range reply.Access {
		if len(row.Grants) != managedchat.MaxMembers+1 || len(row.Pending) != len(row.Grants) || len(row.Joined) != len(row.Grants) ||
			row.Joined[managedchat.MaxMembers].MemberID != snapshot.Identities[managedchat.MaxMembers].ID ||
			row.Joined[managedchat.MaxMembers].Sessions != 2 {
			t.Fatalf("channel %s access was truncated or bound to the wrong identity", channel)
		}
	}
}

func TestLiveChatChoiceOperatorsRequireChannelReadAccess(t *testing.T) {
	granted, eligible, revoked := managedchat.NewID(), managedchat.NewID(), managedchat.NewID()
	account, _ := managedchat.AuthAccount(granted)
	revokedAccount, _ := managedchat.AuthAccount(revoked)
	room := &managedchat.Room{Members: []managedchat.Member{
		{ID: granted, ChannelOperator: true},
		{ID: eligible, ChannelOperator: true},
		{ID: revoked, ChannelOperator: true, Revoked: true},
	}}
	mode := managedchat.ChannelClosed
	access := managedchat.ChannelStatus{Mode: &mode, State: "active", Grants: []managedchat.ChannelGrant{
		{Account: account}, {Account: revokedAccount},
	}}
	if got := readableChoiceOperators(room, access); len(got) != 1 {
		t.Fatalf("restricted room evidence used eligibility alone: %v", got)
	}
	mode = managedchat.ChannelOpen
	if got := readableChoiceOperators(room, access); len(got) != 2 {
		t.Fatalf("open room evidence lost a reader or included the revoked account: %v", got)
	}
}

func TestLiveChatChannelCLIObservesOnceAfterIncompleteResult(t *testing.T) {
	const aircID = "9a96836b-d47f-41b6-9d35-384be18ba450"
	input := chatChannelRequest{
		DiskID: managedchat.NewID(), RoomID: managedchat.NewID(), Generation: 7,
		AIRCID: aircID, ChannelID: managedchat.NewID(), BoxID: managedchat.NewID(), MemberID: managedchat.NewID(),
	}
	for _, name := range []string{"lost", "missing decision", "observation failed", "known partial"} {
		t.Run(name, func(t *testing.T) {
			old := controllerTargetForCommand
			t.Cleanup(func() { controllerTargetForCommand = old })
			var calls []string
			var operation string
			controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
				return controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
					calls = append(calls, req.Method)
					if req.Method == "chat.channel.add" {
						operation = req.ID
						if name == "lost" || name == "observation failed" {
							return &controller.OutcomeUnknown{ID: req.ID, Method: req.Method, Space: req.Space, Cause: io.EOF}
						}
						change := &chatChannelAccessOutcome{ChannelID: input.ChannelID, AIRCID: input.AIRCID, MemberID: input.MemberID,
							BoxID: input.BoxID, Action: managedchat.ChannelInvite, State: "applied"}
						if name == "known partial" {
							change.State, change.Cause = "refused", "The channel is not active."
						}
						if err := json.NewEncoder(streams.Out).Encode(chatChannelSnapshot{RoomID: input.RoomID, DiskID: input.DiskID,
							Generation: input.Generation, LiveAccess: true, AccessChange: change}); err != nil {
							return err
						}
						if name == "known partial" {
							return &controller.ExitError{Status: 1, Message: change.Cause}
						}
						return nil
					}
					if name == "observation failed" {
						return errors.New("private status unavailable")
					}
					return json.NewEncoder(streams.Out).Encode(chatChannelSnapshot{
						RoomID: input.RoomID, DiskID: input.DiskID, Generation: input.Generation, LiveAccess: true,
						Channels:      []managedchat.Channel{{Name: "#build", ID: input.ChannelID, AIRCID: input.AIRCID}},
						Identities:    []managedchat.BootstrapIdentity{{ID: input.MemberID, BoxID: input.BoxID, Role: "member"}},
						ChannelAccess: map[string]compactChatChannelAccess{input.ChannelID: {Mode: managedchat.ChannelClosed, Grants: []uint16{0}}},
					})
				}}, nil
			}
			cmd := &cobra.Command{Use: "add"}
			cmd.Flags().Bool("json", false, "")
			cmd.SetContext(t.Context())
			var out bytes.Buffer
			cmd.SetOut(&out)
			err := runChannelAccessMutation(cmd, input)
			if err == nil || operation == "" {
				t.Fatalf("unproved access result was accepted: %v, %s", err, out.String())
			}
			if name == "known partial" {
				if len(calls) != 1 || !strings.Contains(out.String(), "not active") {
					t.Fatalf("known refusal was not preserved: %v, %s", calls, &out)
				}
			} else {
				if strings.Join(calls, " ") != "chat.channel.add chat.channel.list" || !strings.Contains(err.Error(), operation) {
					t.Fatalf("lost response was not observed once: %v, %v", calls, err)
				}
				if name == "observation failed" && !strings.Contains(err.Error(), "private status unavailable") {
					t.Fatalf("lost the observation error: %v", err)
				}
				if name != "observation failed" && !strings.Contains(out.String(), "Current access · Restricted\nGranted · true") {
					t.Fatalf("missing current access observation: %s", &out)
				}
			}
		})
	}
}

func liveAccessRoomFixture(t *testing.T, withUUID bool) (managedchat.Store, *managedchat.Room) {
	t.Helper()
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", backend: managedchat.ServerBackendVM}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	room.Channels = room.ChannelCatalog()
	room.Schema = managedchat.LiveAccessRoomSchema
	room.Channels[0].Members = nil
	if withUUID {
		room.Channels[0].AIRCID = "9a96836b-d47f-41b6-9d35-384be18ba450"
	}
	writeLiveAccessFixture(t, store, room)
	return store, room
}

func writeLiveAccessFixture(t *testing.T, store managedchat.Store, room *managedchat.Room) {
	t.Helper()
	raw, err := room.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(store.Disk, layout.ChatManifest, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLiveChatHumanStreamAndImageBindLifecycleWithoutRoster(t *testing.T) {
	store, room := liveAccessRoomFixture(t, true)
	header, err := chatstream.RoomHeader(room)
	if err != nil {
		t.Fatal(err)
	}
	origin := newChatStreamOrigin(room)
	requests := "{\"id\":\"j\",\"op\":\"join\",\"channel\":\"#space\"}\n" +
		"{\"id\":\"s\",\"op\":\"send\",\"target\":\"#space\",\"text\":\"hello\"}\n"
	var forwarded bytes.Buffer
	if err := chatstream.FilterChannels(strings.NewReader(requests), &forwarded, func(channel string) error {
		return authorizeChatStreamChannel(t.Context(), store, origin, channel)
	}, false); err != nil || strings.Count(forwarded.String(), "\n") != 2 {
		t.Fatalf("valid human JOIN and send were not forwarded: %v, %s", err, &forwarded)
	}
	image, err := chatImageIdentity(header, "#space")
	if err != nil {
		t.Fatal(err)
	}
	image.Bytes = 128
	if err := image.matchesRoom(room); err != nil {
		t.Fatal(err)
	}
	room.Channels[0].AIRCID = "865b5771-fc77-43f6-8ca6-146aec047692"
	writeLiveAccessFixture(t, store, room)
	if err := authorizeChatStreamChannel(t.Context(), store, origin, "#space"); err == nil {
		t.Fatal("an old stream selected a new server lifecycle")
	}
	if err := image.matchesRoom(room); err == nil {
		t.Fatal("an old image selected a new server lifecycle")
	}
}

func TestLiveChatServicePublicationRequiresS5AndRecordsFirstUUID(t *testing.T) {
	store, room := liveAccessRoomFixture(t, false)
	proof, err := store.Render(room)
	if err != nil {
		t.Fatal(err)
	}
	wire := func(result any) string {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"ok": true, "result": result})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw) + "\n"
	}
	applied := managedchat.Applied{
		Features:    managedchat.Features{Protocol: 1, Features: []string{"unix-listeners", "control-reload", "server-presence", "channel-add-reload", "acl-revoke"}},
		Incarnation: "live-fixture-0123456", ConfigSHA256: proof.ConfigSHA256, Generation: proof.Generation,
		Listeners: managedchat.Listeners{IRC: "unix", Artifacts: "unix"}, ConfiguredAccounts: uint64(len(proof.Accounts)),
	}
	for _, capability := range []string{"legacy", "invite-access", "control-invite-access"} {
		missing := applied
		if capability != "legacy" {
			missing.Schema = managedchat.InviteAccessSchema
			missing.Features.Features = append(slices.Clone(applied.Features.Features), capability)
		}
		control, _, _ := posterControlFixture(t, wire(missing))
		if err := recordAppliedChoiceOperators(t.Context(), control, store, room, proof, nil); err == nil {
			t.Fatalf("live service accepted %s capability fixture", capability)
		}
	}
	applied.Schema = managedchat.InviteAccessSchema
	applied.Features.Features = append(applied.Features.Features, "invite-access", "control-invite-access")
	control, _, _ := posterControlFixture(t, wire(applied), "broken\n")
	if err := recordAppliedChoiceOperators(t.Context(), control, store, room, proof, nil); err == nil {
		t.Fatal("missing initial channel proof became optional history")
	}
	mode := managedchat.ChannelOpen
	observed := managedchat.ChannelStatus{Channel: "#space", ID: "9a96836b-d47f-41b6-9d35-384be18ba450", State: "active",
		Generation: proof.Generation, Digest: proof.ConfigSHA256, Incarnation: applied.Incarnation, Mode: &mode,
		Grants: []managedchat.ChannelGrant{}, Joined: []managedchat.ChannelJoined{}}
	control, _, _ = posterControlFixture(t, wire(applied), wire(observed))
	blocked := store
	refused := errors.New("fixture UUID save was refused")
	blocked.Record = func([]byte) error { return refused }
	if err := recordAppliedChoiceOperators(t.Context(), control, blocked, room, proof, nil); !errors.Is(err, refused) {
		t.Fatalf("failed first UUID save was demoted to optional history: %v", err)
	}
	control, _, _ = posterControlFixture(t, wire(applied), wire(observed))
	if err := recordAppliedChoiceOperators(t.Context(), control, store, room, proof, nil); err != nil {
		t.Fatal(err)
	}
	current, err := store.Load()
	if err != nil || current.Channels[0].AIRCID != observed.ID || current.Generation != proof.Generation {
		t.Fatalf("first UUID was not recorded at the applied generation: %+v, %v", current, err)
	}
}

func TestLiveChatChannelGroupKeepsConfirmedInvitesWithoutInventingFailedDecision(t *testing.T) {
	for _, action := range []string{"create", "restore"} {
		for _, lost := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/lost=%t", action, lost), func(t *testing.T) {
				store, room := liveAccessRoomFixture(t, true)
				channel := room.Channels[0]
				channel.Name = "#trial"
				mode := managedchat.ChannelClosed
				applied := managedchat.Applied{
					Features: managedchat.Features{Protocol: 1, Features: []string{"invite-access", "control-invite-access"}},
					Schema:   managedchat.InviteAccessSchema, Generation: room.Generation, ConfigSHA256: strings.Repeat("a", 64),
					Incarnation: "live-fixture-0123456",
				}
				selected := managedchat.ChannelStatus{Channel: channel.Name, ID: channel.AIRCID, State: "active",
					Generation: applied.Generation, Digest: applied.ConfigSHA256, Incarnation: applied.Incarnation, Mode: &mode}
				first, second, third := channelGroupInvitee{ChannelMember: managedchat.ChannelMember{MemberID: managedchat.NewID(), BoxID: managedchat.NewID()}, Box: "first"},
					channelGroupInvitee{ChannelMember: managedchat.ChannelMember{MemberID: managedchat.NewID(), BoxID: managedchat.NewID()}, Box: "second"},
					channelGroupInvitee{ChannelMember: managedchat.ChannelMember{MemberID: managedchat.NewID(), BoxID: managedchat.NewID()}, Box: "third"}
				firstAccount, _ := managedchat.AuthAccount(first.MemberID)
				secondAccount, _ := managedchat.AuthAccount(second.MemberID)
				yes, no, zero := true, false, uint64(0)
				reply := managedchat.ChannelAccessResult{Channel: channel.Name, ID: channel.AIRCID, Action: managedchat.ChannelInvite,
					Mode: mode, Generation: applied.Generation, Digest: applied.ConfigSHA256, Incarnation: applied.Incarnation,
					Account: firstAccount, Granted: &yes, Readable: &yes, Pending: &yes, JoinedSessions: &zero, KickedSessions: &zero}
				wire := func(value any) string {
					raw, err := json.Marshal(map[string]any{"ok": true, "result": value})
					if err != nil {
						t.Fatal(err)
					}
					return string(raw) + "\n"
				}
				// An unrelated grant already observed after activation does not
				// prevent inviting the selected accounts.
				selected.Grants = []managedchat.ChannelGrant{{Account: "carol", Pending: &no}}
				selected.Joined = []managedchat.ChannelJoined{}
				replies := []string{wire(reply)}
				if lost {
					observed := selected
					observed.Grants = append(slices.Clone(selected.Grants), managedchat.ChannelGrant{Account: secondAccount, Pending: &yes})
					slices.SortFunc(observed.Grants, func(a, b managedchat.ChannelGrant) int { return strings.Compare(a.Account, b.Account) })
					replies = append(replies, "", wire(observed))
				} else {
					replies = append(replies, "{\"ok\":false,\"error\":\"The account is no longer configured in this room.\",\"code\":\"INVALID_ACCOUNT\"}\n")
				}
				control, calls, _ := posterControlFixture(t, replies...)
				group := chatChannelGroupOutcome{Action: action, Name: channel.Name, AIRCID: channel.AIRCID,
					Unattempted: []channelGroupInvitee{first, second, third}}
				if err := applyGroupInvitations(t.Context(), store, room, control, applied, channel, selected, &group); err == nil {
					t.Fatal("group reported a missing second reply as success")
				}
				if len(group.Completed) != 1 || group.Completed[0].MemberID != first.MemberID || group.Failed == nil ||
					group.Failed.Decision != nil || group.Failed.MemberID != second.MemberID || len(group.Unattempted) != 1 ||
					group.Unattempted[0] != third || (group.Failed.Observed != nil) != lost {
					t.Fatalf("group did not preserve the evidence: %+v", group)
				}
				var requests []string
				for request := range calls {
					requests = append(requests, request)
				}
				if len(requests) != len(replies) || !strings.Contains(requests[0], firstAccount) ||
					!strings.Contains(requests[1], secondAccount) || (lost && !strings.Contains(requests[2], "channel_status")) {
					t.Fatalf("unexpected invitation order: %v", requests)
				}
				var text bytes.Buffer
				if err := printChannelAccessGroup(&text, &group); err != nil ||
					!strings.Contains(text.String(), "Invitations confirmed · first · #trial") ||
					!strings.Contains(text.String(), "Invitations left unsent · third · #trial") {
					t.Fatalf("partial group lost destination detail: %v, %s", err, &text)
				}
			})
		}
	}
}

func TestLiveChatChannelLostWriteAndReadKeepBothCausesAndOperation(t *testing.T) {
	store, room := liveAccessRoomFixture(t, true)
	channel := room.Channels[0]
	mode := managedchat.ChannelClosed
	applied := managedchat.Applied{
		Features: managedchat.Features{Protocol: 1, Features: []string{"invite-access", "control-invite-access"}},
		Schema:   managedchat.InviteAccessSchema, Generation: room.Generation, ConfigSHA256: strings.Repeat("a", 64),
		Incarnation: "live-fixture-0123456",
	}
	selected := managedchat.ChannelStatus{Channel: channel.Name, ID: channel.AIRCID, State: "active",
		Generation: applied.Generation, Digest: applied.ConfigSHA256, Incarnation: applied.Incarnation, Mode: &mode}
	const operation = "lost-write-and-read-01"
	const readCause = "fixture read of current access failed"
	const writeCause = "invalid or incomplete bounded AIRC control reply"
	readReply := `{"ok":false,"error":"` + readCause + `","code":"CHANNEL_NOT_FOUND"}` + "\n"
	member := managedchat.ChannelMember{MemberID: managedchat.NewID(), BoxID: managedchat.NewID()}
	account, _ := managedchat.AuthAccount(member.MemberID)
	control, _, _ := posterControlFixture(t, "", readReply)
	outcome, err := mutateVerifiedChannelAccess(t.Context(), store, room, control, applied, channel, selected, managedchat.ChannelInvite, account, member)
	if err == nil || outcome == nil || outcome.Decision != nil || outcome.Observed != nil {
		t.Fatalf("unexpected single outcome: %+v, %v", outcome, err)
	}
	outcome.OperationID = operation
	var single bytes.Buffer
	if err := printChannelAccessOutcome(&single, outcome); err != nil {
		t.Fatal(err)
	}
	control, _, _ = posterControlFixture(t, "", readReply)
	group := chatChannelGroupOutcome{Action: "create", Name: channel.Name, AIRCID: channel.AIRCID, OperationID: operation,
		Unattempted: []channelGroupInvitee{{ChannelMember: member, Box: "worker"}}}
	if err := applyGroupInvitations(t.Context(), store, room, control, applied, channel, selected, &group); err == nil {
		t.Fatal("group accepted a lost reply")
	}
	var multiple bytes.Buffer
	if err := printChannelAccessGroup(&multiple, &group); err != nil {
		t.Fatal(err)
	}
	for i, output := range []string{single.String(), multiple.String()} {
		for _, required := range []string{operation, writeCause, readCause} {
			if !strings.Contains(output, required) {
				t.Errorf("printer %d lost %q in %q", i, required, output)
			}
		}
	}
}

func TestLiveChatChannelGroupRetainsSavedIDWhenRoomReadFails(t *testing.T) {
	store, room := liveAccessRoomFixture(t, true)
	inventory := managedchat.Inventory{Complete: true, Declarations: map[string]string{}, Runtime: map[string]bool{}}
	var members []managedchat.ChannelMember
	for _, name := range []string{"first", "second"} {
		id := managedchat.NewID()
		inventory.Declarations[name] = id
		var err error
		room, err = store.Enroll(managedchat.Box{Name: name, ID: id}, room.Generation, inventory)
		if err != nil {
			t.Fatal(err)
		}
		member, _ := activeChatMember(room, name)
		members = append(members, managedchat.ChannelMember{MemberID: member.ID, BoxID: id})
	}
	proof, err := store.Render(room)
	if err != nil {
		t.Fatal(err)
	}
	applied := managedchat.Applied{
		Features: managedchat.Features{Protocol: 1, Features: []string{"unix-listeners", "control-reload", "server-presence",
			"channel-add-reload", "invite-access", "control-invite-access"}},
		Schema: managedchat.InviteAccessSchema, Generation: proof.Generation, ConfigSHA256: proof.ConfigSHA256,
		Incarnation: "live-fixture-0123456", Listeners: managedchat.Listeners{IRC: "unix", Artifacts: "unix"},
		ConfiguredAccounts: uint64(len(proof.Accounts)),
	}
	wire, err := json.Marshal(map[string]any{"ok": true, "result": applied})
	if err != nil {
		t.Fatal(err)
	}
	control, calls, _ := posterControlFixture(t, string(wire)+"\n", string(wire)+"\n", "")
	manifest := filepath.Join(store.Disk, layout.ChatManifest)
	peerChecks := 0
	control.VerifyPeer = func(*net.UnixConn) error {
		peerChecks++
		if peerChecks == 3 {
			return os.Rename(manifest, manifest+".held")
		}
		return nil
	}
	original := openGroupChannelAccessControl
	t.Cleanup(func() { openGroupChannelAccessControl = original })
	openGroupChannelAccessControl = func(context.Context, string, *managedchat.Room, []boxstate.Box) (managedchat.Control, error) {
		return control, nil
	}
	result, err := applyLiveChannelGroup(t.Context(), store, room, "chat.channel.create",
		chatChannelRequest{RoomID: room.ID, DiskID: room.DiskID, Generation: room.Generation, Channel: "#trial", Members: members}, inventory, nil)
	if err == nil || result.AccessGroup == nil {
		t.Fatalf("lost the saved channel after the room read failed: %+v, %v", result, err)
	}
	if err := os.Rename(manifest+".held", manifest); err != nil {
		t.Fatal(err)
	}
	saved, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	created := saved.ChannelCatalog()[1]
	group := result.AccessGroup
	receipt := group.receipt(saved.DiskID, saved.ID)
	if created.Name != "#trial" || receipt.ChannelID != created.ID || receipt.AIRCID != "" || len(receipt.Invitees) != len(members) {
		t.Fatalf("incorrect group for the saved channel: %+v, saved %+v", receipt, created)
	}
	for i, row := range receipt.Invitees {
		if row.State != "unattempted" || row.MemberID != members[i].MemberID || row.BoxID != members[i].BoxID {
			t.Fatalf("invite %d was changed: %+v", i, row)
		}
	}
	var requests []string
	for call := range calls {
		requests = append(requests, call)
	}
	if len(requests) != 3 || !strings.Contains(requests[0], `"op":"status"`) ||
		!strings.Contains(requests[1], `"op":"status"`) || !strings.Contains(requests[2], `"op":"reload"`) {
		t.Fatalf("unexpected effects: %v", requests)
	}
}
