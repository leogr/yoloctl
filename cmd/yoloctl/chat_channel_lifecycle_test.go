package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
)

func TestChatChannelCreateRequiresExactRoster(t *testing.T) {
	roomID, memberID, boxID := managedchat.NewID(), managedchat.NewID(), managedchat.NewID()
	prefix := `{"room_id":"` + roomID + `","channel":"#build","generation":7`
	pair := `{"member_id":"` + memberID + `","box_id":"` + boxID + `"}`

	for _, tc := range []struct {
		name, suffix string
		valid        bool
	}{
		{name: "human-only", suffix: `,"members":[]`, valid: true},
		{name: "one member", suffix: `,"members":[` + pair + `]`, valid: true},
		{name: "missing roster"},
		{name: "null roster", suffix: `,"members":null`},
		{name: "null member", suffix: `,"members":[null]`},
		{name: "member without a box", suffix: `,"members":[{"member_id":"` + memberID + `"}]`},
		{name: "duplicate member", suffix: `,"members":[` + pair + `,` + pair + `]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeChatChannelRequest("chat.channel.create", []byte(prefix+tc.suffix+"}"))
			if (err == nil) != tc.valid {
				t.Fatalf("valid = %v, got %v", tc.valid, err)
			}
		})
	}
}

func TestChatChannelNameCompletionUsesLifecycleState(t *testing.T) {
	snapshot := chatChannelSnapshot{
		DefaultChannel: "#space",
		Channels:       []managedchat.Channel{{Name: "#space"}, {Name: "#project-active"}},
		ArchivedChannels: []managedchat.Channel{
			{Name: "#other"},
			{Name: "#project-archived"},
		},
	}
	for _, tc := range []struct {
		action, prefix, want string
	}{
		{"delete", "", "project-active"},
		{"archive", "", "project-active"},
		{"restore", "#PROJECT", "#project-archived"},
		{"purge", "project", "project-archived"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			got := chatChannelNameCandidates(snapshot, tc.action, tc.prefix)
			if !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("completion with prefix %q = %v, want %q", tc.prefix, got, tc.want)
			}
		})
	}
}

func TestChatChannelCreateBindsSelectedEnrollments(t *testing.T) {
	one := managedchat.BootstrapIdentity{Name: "one", Role: "member", ID: managedchat.NewID(), BoxID: managedchat.NewID()}
	two := managedchat.BootstrapIdentity{Name: "two", Role: "member", ID: managedchat.NewID(), BoxID: managedchat.NewID()}
	snapshot := chatChannelSnapshot{RoomID: managedchat.NewID(), Generation: 7, Identities: []managedchat.BootstrapIdentity{one, two}}
	for _, names := range [][]string{nil, {"two"}} {
		input, err := channelRequestFromSnapshot(snapshot, "create", []string{"build"}, 0, names...)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeChatChannelRequest("chat.channel.create", raw)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Members) != len(names) || got.RoomID != snapshot.RoomID || got.Generation != snapshot.Generation {
			t.Fatalf("create lost roster or room binding: %+v", got)
		}
		if len(names) == 1 && got.Members[0] != (managedchat.ChannelMember{MemberID: two.ID, BoxID: two.BoxID}) {
			t.Fatalf("create selected a different enrollment: %+v", got.Members)
		}
	}
	for _, names := range [][]string{{"one", "one"}, {"absent"}} {
		if _, err := channelRequestFromSnapshot(snapshot, "create", []string{"build"}, 0, names...); err == nil {
			t.Fatalf("accepted invalid selected boxes %q", names)
		}
	}
}

func TestChatChannelCreateProtectsDefaultRoster(t *testing.T) {
	fake := &fakeChatControl{features: slices.Clone(deleteFeatures)}
	store, inventory, room := deletableRoom(t, fake)
	var err error
	for _, name := range []string{"developer", "reviewer"} {
		id := managedchat.NewID()
		inventory.Declarations[name] = id
		room, err = store.Enroll(managedchat.Box{Name: name, ID: id}, room.Generation, inventory)
		if err != nil {
			t.Fatal(err)
		}
	}
	fake.applied, err = store.Render(room)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := channelSnapshot(chatStatusFromRoom(room))
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"#space"}
	if _, err := channelRequestFromSnapshot(snapshot, "create", args, room.Generation, "developer"); !errors.Is(err, managedchat.ErrDefaultChannelRoster) {
		t.Fatalf("CLI roster selection: %v", err)
	}
	control := fake.serve(t, store)
	input, err := channelRequestFromSnapshot(snapshot, "create", args, room.Generation)
	if err != nil {
		t.Fatal(err)
	}
	legacy := input
	for _, member := range room.Members {
		if member.Name == "developer" {
			input.Members = []managedchat.ChannelMember{{MemberID: member.ID, BoxID: member.BoxID}}
			break
		}
	}
	if len(input.Members) != 1 {
		t.Fatal("developer was not enrolled")
	}
	if changed, err := mutateChatChannels(t.Context(), "chat.channel.create", input, store, inventory, room, control); changed || !errors.Is(err, managedchat.ErrDefaultChannelRoster) {
		t.Fatalf("controller roster selection changed=%v, err=%v", changed, err)
	}
	if changed, err := mutateChatChannels(t.Context(), "chat.channel.create", legacy, store, inventory, room, control); changed || err != nil {
		t.Fatalf("legacy create changed=%v, err=%v", changed, err)
	}
	current, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	members := room.ChannelCatalog()[0].Members
	if len(members) != 3 || current.Generation != room.Generation ||
		!slices.Equal(current.ChannelCatalog()[0].Members, members) || slices.Contains(fake.callLog(), "reload") {
		t.Fatal("default roster changed")
	}
}

func TestChatChannelLifecycleRequiresCapabilityAndExactProof(t *testing.T) {
	const aircID = "5828f45c-8d70-4ecd-83e4-73a24efd1c23"
	for _, tc := range []struct {
		name      string
		supported bool
		lostAck   bool
	}{
		{name: "unsupported"},
		{name: "qualified", supported: true},
		{name: "applied but acknowledgment lost", supported: true, lostAck: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeChatControl{features: slices.Clone(deleteFeatures), channelID: aircID, channelState: "active", loseAppliedAck: tc.lostAck}
			if tc.supported {
				fake.features = append(fake.features, "channel-archive-reload")
			}
			store, inventory, room := deletableRoom(t, fake)
			control := fake.serve(t, store)
			channel := room.Channels[1]
			input := chatChannelRequest{RoomID: room.ID, ChannelID: channel.ID, Generation: room.Generation}
			changed, err := mutateChatChannels(t.Context(), "chat.channel.archive", input, store, inventory, room, control)
			if !tc.supported {
				if changed || err == nil || !slices.Equal(fake.callLog(), []string{"status"}) {
					t.Fatalf("unsupported server received an effect: changed=%v err=%v calls=%v", changed, err, fake.callLog())
				}
				return
			}
			var pending *publicationPending
			if !changed || tc.lostAck != errors.As(err, &pending) || !tc.lostAck && err != nil {
				t.Fatalf("archive result changed=%v, err=%v", changed, err)
			}
			kept, err := store.Load()
			if err != nil || len(kept.ArchivedChannels) != 1 || kept.ArchivedChannels[0].ID != channel.ID {
				t.Fatalf("archive lost its native identity: %+v, %v", kept, err)
			}
			snapshot, err := channelSnapshot(chatStatusFromRoom(kept))
			if err != nil {
				t.Fatal(err)
			}
			if tc.lostAck {
				want := chatChannelPendingLifecycle{Action: managedchat.ChannelArchive, ChannelID: channel.ID, Name: channel.Name}
				if got := snapshot.PendingLifecycle; got == nil || *got != want {
					t.Fatalf("pending archive = %+v, want %+v", got, want)
				}
			} else if snapshot.PendingLifecycle != nil {
				t.Fatalf("verified archive still pending: %+v", snapshot.PendingLifecycle)
			}
			if config := string(serverConfigBytes(t, store, kept)); !strings.Contains(config, "archived_channels") || !strings.Contains(config, aircID) {
				t.Fatalf("archive directive did not name the AIRC identity")
			}
			calls := []string{"status", "channel_status", "reload"}
			if tc.lostAck {
				if !slices.Equal(fake.callLog(), calls) {
					t.Fatal("lost acknowledgment was replayed", fake.callLog())
				}
				applied, err := control.Call(t.Context(), "status")
				if err != nil {
					t.Fatal(err)
				}
				want, err := store.Expected(kept)
				if err != nil {
					t.Fatal(err)
				}
				if err := reconcileChatChannelLifecycle(t.Context(), store, kept, control, applied, want, true); err != nil {
					t.Fatal(err)
				}
				if got := fake.callLog(); !slices.Equal(got, []string{"status", "channel_status", "reload", "status", "channel_status"}) {
					t.Fatal("explicit recovery replayed an already committed reload", got)
				}
				settled, err := store.Load()
				if err != nil || settled.ChannelLifecyclePending || settled.Generation != kept.Generation {
					t.Fatalf("recovery did not settle the same generation: %+v %v", settled, err)
				}
				return
			}
			calls = append(calls, "status", "channel_status")
			if !slices.Equal(fake.callLog(), calls) {
				t.Fatal("archive did not verify both committed outcomes", fake.callLog())
			}
			input.Generation = kept.Generation
			input.Members = []managedchat.ChannelMember{}
			changed, err = mutateChatChannels(t.Context(), "chat.channel.restore", input, store, inventory, kept, control)
			if !changed || err != nil {
				t.Fatal("restore did not apply", changed, err)
			}
			restored, err := store.Load()
			if err != nil || restored.Channels[1].ID != channel.ID || len(restored.Channels[1].Members) != 1 {
				t.Fatalf("restore changed native identity or lost exact ACL: %+v, %v", restored, err)
			}
		})
	}
}

func TestChatChannelArchiveOnlyExplicitRecoveryRunsAMissingPhase(t *testing.T) {
	fake := &fakeChatControl{
		features:     append(slices.Clone(deleteFeatures), "channel-archive-reload"),
		channelID:    "5828f45c-8d70-4ecd-83e4-73a24efd1c23",
		channelState: "active",
		loseReload:   true,
	}
	store, inventory, room := deletableRoom(t, fake)
	control := fake.serve(t, store)
	input := chatChannelRequest{RoomID: room.ID, ChannelID: room.Channels[1].ID, Generation: room.Generation}
	changed, err := mutateChatChannels(t.Context(), "chat.channel.archive", input, store, inventory, room, control)
	var pending *publicationPending
	if !changed || !errors.As(err, &pending) {
		t.Fatalf("unapplied archive did not remain pending: %v %v", changed, err)
	}
	saved, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	before, err := control.Call(t.Context(), "status")
	if err != nil {
		t.Fatal(err)
	}
	proof, err := store.Expected(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := reconcileChatChannelLifecycle(t.Context(), store, saved, control, before, proof, false); err == nil {
		t.Fatal("automatic role synchronization finished an unrelated missing lifecycle phase")
	}
	calls := fake.callLog()
	if !slices.Equal(calls, []string{"status", "channel_status", "reload", "status", "channel_status"}) {
		t.Fatal("automatic recovery attempted an effect", calls)
	}
	fake.mu.Lock()
	fake.loseReload = false
	fake.mu.Unlock()
	if err := reconcileChatChannelLifecycle(t.Context(), store, saved, control, before, proof, true); err != nil {
		t.Fatal(err)
	}
	want := append(calls, "channel_status", "reload", "status", "channel_status")
	if got := fake.callLog(); !slices.Equal(got, want) {
		t.Fatal("explicit recovery did not perform and verify the missing phase exactly once", got)
	}
	settled, err := store.Load()
	if err != nil || settled.ChannelLifecyclePending || settled.Generation != saved.Generation {
		t.Fatalf("recovery did not settle the same generation: %+v %v", settled, err)
	}
}
