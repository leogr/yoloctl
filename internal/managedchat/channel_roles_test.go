package managedchat

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/layout"
)

func TestChannelRolesStayPrivateAndReidentify(t *testing.T) {
	store, inv := fixture(t)
	room := ensure(t, store, inv)
	room, err := store.EnableRuntime(room.Generation, inv)
	if err != nil {
		t.Fatal(err)
	}
	inv.Declarations["peer"] = NewID()
	for _, name := range []string{"coder", "peer"} {
		room, err = store.Enroll(Box{Name: name, ID: inv.Declarations[name]}, room.Generation, inv)
		if err != nil {
			t.Fatal(err)
		}
	}
	coder, peer := room.Members[0], room.Members[1]
	room, err = store.CreateChannel(room.ID, "#parser", room.Generation, inv)
	if err != nil {
		t.Fatal(err)
	}
	defaultChannel, parser := room.Channels[0], room.Channels[1]
	room, err = store.SetChannelMember(room.ID, parser.ID, peer.ID, peer.BoxID, false, room.Generation, inv)
	if err != nil {
		t.Fatal(err)
	}
	room, err = store.SetChannelMember(room.ID, parser.ID, coder.ID, coder.BoxID, true, room.Generation, inv)
	if err != nil {
		t.Fatal(err)
	}
	gen := room.Generation
	roleA, err := boxrole.New("user/developer", []byte("Developer\n"))
	if err != nil {
		t.Fatal(err)
	}
	roleB, err := boxrole.New("user/reviewer", []byte("Reviewer\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetChannelRole(room.ID, gen, parser.ID, peer.ID, peer.BoxID, roleB); err == nil {
		t.Fatal("role assigned outside the applied channel roster")
	}
	if _, err := store.SetChannelRole(room.ID, gen, parser.ID, coder.ID, peer.BoxID, roleB); err == nil {
		t.Fatal("a replaced declaration received another box's role")
	}
	for _, entry := range []struct {
		channel string
		role    *boxrole.Snapshot
	}{{defaultChannel.ID, roleA}, {parser.ID, roleB}} {
		room, err = store.SetChannelRole(room.ID, gen, entry.channel, coder.ID, coder.BoxID, entry.role)
		if err != nil || room.Generation != gen {
			t.Fatalf("role write changed ACL generation or refused valid pre-start membership: %v", err)
		}
	}
	dir, _ := layout.ChatMemberRelative(room.ID, coder.ID)
	file := filepath.Join(store.Disk, dir, ChannelRolesFile)
	writeErr := errors.New("fixture delivery failure")
	broken := store
	broken.write = func(string, string, []byte, fs.FileMode, int, int) error { return writeErr }
	if err := broken.PublishChannelRoles(room.ID, gen); !errors.Is(err, writeErr) {
		t.Fatalf("failed delivery: %v", err)
	}
	if saved, err := store.Load(); err != nil || len(saved.ChannelRoles) != 2 {
		t.Fatalf("failed delivery lost the saved assignments: %v", err)
	}
	if err := store.PublishChannelRoles(room.ID, gen-1); err == nil {
		t.Fatal("an older applied generation published a role")
	}
	if err := store.PublishChannelRoles(room.ID, gen); err != nil {
		t.Fatal(err)
	}
	read := func() memberRoleProjection {
		t.Helper()
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var projection memberRoleProjection
		if err := json.Unmarshal(raw, &projection); err != nil {
			t.Fatal(err)
		}
		return projection
	}
	projection := read()
	if projection.MemberID != coder.ID || projection.BoxID != coder.BoxID || len(projection.Roles) != 2 ||
		projection.Roles[0].Role != *roleA || projection.Roles[1].Role != *roleB {
		t.Fatalf("bad member projection: %+v", projection)
	}
	peerDir, _ := layout.ChatMemberRelative(room.ID, peer.ID)
	if _, err := os.Stat(filepath.Join(store.Disk, peerDir, ChannelRolesFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("peer received a role projection: %v", err)
	}
	destination := NewID()
	imported, err := room.Reidentify(destination)
	if err != nil {
		t.Fatal(err)
	}
	for _, assignment := range room.ChannelRoles {
		got := imported.ChannelRole(ImportedID(destination, assignment.ChannelID), ImportedID(destination, coder.ID), ImportedID(destination, coder.BoxID))
		if got == nil || *got != assignment.Role {
			t.Fatalf("import lost frozen role or target mapping: %+v", got)
		}
	}
	room, err = store.SetChannelMember(room.ID, parser.ID, coder.ID, coder.BoxID, false, gen, inv)
	if err != nil {
		t.Fatal(err)
	}
	if len(room.ChannelRoles) != 1 || room.ChannelRole(parser.ID, coder.ID, coder.BoxID) != nil {
		t.Fatalf("ACL removal retained a reusable assignment: %+v", room.ChannelRoles)
	}
	if err := store.PublishChannelRoles(room.ID, room.Generation); err != nil {
		t.Fatal(err)
	}
	if after := read(); len(after.Roles) != 1 || after.Roles[0].Role != *roleA {
		t.Fatalf("ACL removal changed the wrong delivery: %+v", after)
	}
}
