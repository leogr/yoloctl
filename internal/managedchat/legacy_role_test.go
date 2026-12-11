package managedchat

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyRoleInstructionsAreRetired(t *testing.T) {
	store, inventory := fixture(t)
	room := ensure(t, store, inventory)
	var err error
	room, err = store.Enroll(Box{"coder", inventory.Declarations["coder"]}, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	room.Channels = room.ChannelCatalog()
	room.Schema = 2
	raw, err := room.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw[:len(raw)-1], []byte(`,"channel_roles":[{"role":{"markdown":"old instructions"}}]}`)...)
	parsed, err := Parse(raw)
	if err != nil || parsed.Members[0] != room.Members[0] || parsed.Generation != room.Generation {
		t.Fatalf("reading legacy room lost enrollment: %+v, %v", parsed, err)
	}
	saved, err := parsed.Marshal()
	if err != nil || bytes.Contains(saved, []byte(`"channel_roles"`)) {
		t.Fatalf("saving kept legacy instructions: %s (%v)", saved, err)
	}
	rel, err := store.memberRelative(room, room.Members[0])
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(rel, legacyRoleProjectionFile)
	if err := store.put(old, []byte("{}"), store.UID, store.GID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := store.RemoveLegacyRoleProjections(parsed); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(store.Disk, old)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("old role projection is still present: %v", err)
	}
	if err := store.verifyMember(room, room.Members[0]); err != nil {
		t.Fatalf("role cleanup altered the verified member: %v", err)
	}
}
