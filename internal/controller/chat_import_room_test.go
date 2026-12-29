package controller

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

func archivedRoom(backend managedchat.ServerBackend) *managedchat.Room {
	r := &managedchat.Room{Schema: 1, ID: managedchat.NewID(), DiskID: managedchat.NewID(), Channel: "#space", Generation: 3, Prepared: true, RuntimeEnabled: true,
		Server: managedchat.Box{Name: "chat", ID: agentbox.NewIdentity()}, Human: managedchat.Member{ID: managedchat.NewID(), Name: "person"}}
	if backend != "" {
		r.Channels = r.ChannelCatalog()
		r.Schema, r.Backend = 2, backend
	}
	return r
}

func archivedServer(t *testing.T, r *managedchat.Room, change func(*agentbox.Config)) []byte {
	t.Helper()
	cfg := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: r.Server.Name, ID: r.Server.ID, Space: "old", Agent: "none", Account: "none",
		Image: agentboximage.RefAgentbox, Workdir: agentbox.NewEphemeralWorkdir(), Features: []string{"yolo.chat.skill"}, SessionCommand: agentbox.ChatServerCommand()}
	if change != nil {
		change(cfg)
	}
	raw, err := strictyaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Only the verified server declaration of an archived room on its server box
// is dropped from the seed; any other box under the reserved name collides
// with the restored service and is refused with what to change.
func TestArchivedChatServerAcceptsOnlyTheVerifiedOldServer(t *testing.T) {
	legacy := archivedRoom("")
	if server, err := ArchivedChatServer(legacy, map[string][]byte{"chat": archivedServer(t, legacy, nil)}); err != nil || !server {
		t.Fatalf("verified old server: %v, %v", server, err)
	}
	if server, err := ArchivedChatServer(legacy, map[string][]byte{"other": archivedServer(t, legacy, nil)}); err != nil || server {
		t.Fatalf("no box at the reserved name: %v, %v", server, err)
	}
	service := archivedRoom(managedchat.ServerBackendVM)
	for name, tc := range map[string]struct {
		room *managedchat.Room
		raw  []byte
	}{
		"foreign workload":     {legacy, archivedServer(t, legacy, func(c *agentbox.Config) { c.SessionCommand = []string{"sh"} })},
		"another identity":     {legacy, archivedServer(t, legacy, func(c *agentbox.Config) { c.ID = agentbox.NewIdentity() })},
		"service room's name":  {service, archivedServer(t, service, nil)},
		"operator at the name": {legacy, archivedServer(t, legacy, func(c *agentbox.Config) { c.Capabilities = []string{"yolo.space.operator"} })},
	} {
		_, err := ArchivedChatServer(tc.room, map[string][]byte{"chat": tc.raw})
		if err == nil || !strings.Contains(err.Error(), "box chat uses the name the restored chat service reserves; rename or remove it before importing") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A room from either backend imports as the portable service on either
// adapter, with schema 1's channel materialized and fresh identities.
func TestImportedChatRoomIsAlwaysTheVMService(t *testing.T) {
	for _, source := range []managedchat.ServerBackend{"", managedchat.ServerBackendFirecracker, managedchat.ServerBackendVM} {
		for _, vm := range []string{"firecracker", "lima"} {
			room := archivedRoom(source)
			disk := managedchat.NewID()
			next, err := ImportedChatRoom(room, disk, vm)
			if err != nil {
				t.Fatalf("%q on %s: %v", source, vm, err)
			}
			channels := next.ChannelCatalog()
			if next.Backend != managedchat.ServerBackendVM || next.Schema != 2 || next.DiskID != disk || next.ID == room.ID ||
				next.Server.Name != room.Server.Name || next.Server.ID == room.Server.ID || len(channels) != 1 || channels[0].Name != "#space" {
				t.Fatalf("%q on %s: %+v", source, vm, next)
			}
			if room.Backend != source {
				t.Fatal("the archived room was changed")
			}
		}
	}
	for _, vm := range []string{"", "unknown"} {
		if _, err := ImportedChatRoom(archivedRoom(""), managedchat.NewID(), vm); err == nil || err.Error() != "chat import requires a selected VM backend" {
			t.Errorf("import with backend %q: %v", vm, err)
		}
	}
}
