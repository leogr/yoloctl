package managedchat

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
)

// A stopped legacy workload's old bind source can outlive its container.
func TestLegacyProjectionMovesOnceAndRetainsIdentity(t *testing.T) {
	s, inventory := fixture(t)
	room := ensure(t, s, inventory)
	room, err := s.EnableRuntime(room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	member := Member{ID: NewID(), Name: "coder", BoxID: inventory.Declarations["coder"]}
	room.Members = append(room.Members, member)
	room.enrollDefaultChannel(member.ID)
	room.Generation++
	oldRel, err := layout.ChatMemberRelative(room.ID, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.prepareMemberToken(oldRel); err != nil {
		t.Fatal(err)
	}
	if err := s.save(room); err != nil {
		t.Fatal(err)
	}
	old, token := credential(t, s, room, member.ID)
	if err := s.boxData().Ensure(member.Name, []string{ClientDataFolder}); err != nil {
		t.Fatal(err)
	}
	airc, err := layout.BoxDataLeafRelative(member.Name, ClientDataFolder)
	if err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(s.Disk, airc, "discard")
	if err := os.WriteFile(pending, []byte("discarded cursor"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.boxData().Ensure(member.Name, []string{MemberDataFolder}); err != nil {
		t.Fatal(err)
	}
	dest, err := layout.BoxDataLeafRelative(member.Name, MemberDataFolder)
	if err != nil {
		t.Fatal(err)
	}
	var conflict *MemberStorageError
	if err := s.VerifyLegacyProjectionMove(room, member); !errors.As(err, &conflict) || conflict.Member.ID != member.ID {
		t.Fatalf("preflight missed the two-present conflict: %v", err)
	}
	if _, err := s.UsesBoxData(room, member); !errors.As(err, &conflict) {
		t.Fatalf("host status would not report the conflict: %v", err)
	}
	if raw, err := os.ReadFile(old); err != nil || !bytes.Equal(raw, token) {
		t.Fatalf("preflight rewrote the old projection: %v", err)
	}
	if err := os.Remove(filepath.Join(s.Disk, dest)); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveLegacyProjection(room, member); err != nil {
		t.Fatal(err)
	}
	newTokenPath, kept := credential(t, s, room, member.ID)
	if old == newTokenPath || !bytes.Equal(kept, token) {
		t.Fatal("migration did not keep existing credential")
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old token still present: %v", err)
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatalf("first migration kept old AIRC state: %v", err)
	}
	if err := os.WriteFile(pending, []byte("new cursor"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveLegacyProjection(room, member); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(pending); err != nil || string(raw) != "new cursor" {
		t.Fatalf("retry replaced the new AIRC store: %q, %v", raw, err)
	}
	if err := safepath.PrivateDirectory(s.Disk, oldRel, s.UID, s.GID); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveLegacyProjection(room, member); err == nil {
		t.Fatal("migration quietly chose one of two projection directories")
	}
}
