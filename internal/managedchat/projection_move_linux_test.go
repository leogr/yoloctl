package managedchat

import (
	"bytes"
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
	pending := filepath.Join(s.Disk, airc, "cursor")
	if err := os.WriteFile(pending, []byte("ordinary cursor"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.boxData().Ensure(member.Name, []string{MemberDataFolder}); err != nil {
		t.Fatal(err)
	}
	dest, err := layout.BoxDataLeafRelative(member.Name, MemberDataFolder)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Disk, dest, "sentinel"), []byte("ordinary credential folder"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyLegacyFolderMoves(room, member, ParticipantFolderMoves{}); err == nil {
		t.Fatal("preflight allowed unapproved destinations")
	}
	if native, err := s.UsesBoxData(room, member); err != nil || native {
		t.Fatalf("ordinary folders changed the selected projection: %t, %v", native, err)
	}
	if raw, err := os.ReadFile(old); err != nil || !bytes.Equal(raw, token) {
		t.Fatalf("preflight rewrote the old projection: %v", err)
	}
	box := Box{Name: member.Name, ID: member.BoxID}
	moves, err := s.PreviewParticipantFolderMoves(box, false, false)
	if err != nil || moves[0].Inode == 0 || moves[1].Inode == 0 {
		t.Fatalf("expected two preservation moves: %+v, %v", moves, err)
	}
	if err := s.VerifyLegacyFolderMoves(room, member, moves); err != nil {
		t.Fatal(err)
	}
	// A repeated application uses the original inode at its approved sibling.
	if err := s.boxData().PreserveFolder(box.Name, moves[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.PreserveParticipantFolders(box.Name, moves); err != nil {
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
		t.Fatalf("first migration exposed an ordinary cursor: %v", err)
	}
	for i, file := range []struct{ name, contents string }{
		{"sentinel", "ordinary credential folder"},
		{"cursor", "ordinary cursor"},
	} {
		saved := filepath.Join(s.Disk, filepath.Dir(dest), moves[i].Saved, file.name)
		if raw, err := os.ReadFile(saved); err != nil || string(raw) != file.contents {
			t.Fatalf("preserved folder changed: %q, %v", raw, err)
		}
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
