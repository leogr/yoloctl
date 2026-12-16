package managedchat

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/layout"
)

func TestParticipantStoreConvertsOnlyTheProvedExistingMember(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		name := "initial conversion"
		if interrupted {
			name = "interrupted conversion"
		}
		t.Run(name, func(t *testing.T) {
			s, inventory := fixture(t)
			r := ensure(t, s, inventory)
			r, err := s.EnableRuntime(r.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			box := Box{Name: "coder", ID: inventory.Declarations["coder"]}
			old := Member{ID: NewID(), Name: box.Name, BoxID: box.ID}
			r.Members = append(r.Members, old)
			r.enrollDefaultChannel(old.ID)
			r.Generation++
			if err := s.boxData().Ensure(box.Name, []string{MemberDataFolder, ClientDataFolder}); err != nil {
				t.Fatal(err)
			}
			memberRel, _ := layout.BoxDataLeafRelative(box.Name, MemberDataFolder)
			clientRel, _ := layout.BoxDataLeafRelative(box.Name, ClientDataFolder)
			selectorRel := filepath.Join(memberRel, ClientStoreFile)
			selector := filepath.Join(s.Disk, selectorRel)
			rootCursor := filepath.Join(s.Disk, clientRel, "cursor")
			if err := os.WriteFile(rootCursor, []byte("member A"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := s.put(filepath.Join(memberRel, memberOwnerFile), memberOwner(r, old), os.Geteuid(), os.Getegid()); err != nil {
				t.Fatal(err)
			}
			if err := s.prepareMemberToken(memberRel); err != nil {
				t.Fatal(err)
			}
			if err := s.save(r); err != nil {
				t.Fatal(err)
			}
			if interrupted {
				folders, err := s.participantFolderIdentities(box.Name)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.writeParticipantLayout(box.Name, participantLayout{
					Disk: s.DiskID, Box: box.ID, Preparing: true, ParticipantFolders: folders,
				}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.AllocationMember(box); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(selector); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("preflight wrote a selector: %v", err)
			}
			p, err := s.ParticipantProjection(box, true)
			if err != nil || p.ClientStore != ClientDataMount || p.MemberID != old.ID {
				t.Fatalf("old member's store = %+v, %v", p, err)
			}
			if _, err := s.PrepareParticipantAllocation(box, true, true); err != nil {
				t.Fatal(err)
			}
			p, err = s.ParticipantProjection(box, false)
			if err != nil || p.ClientStore != ClientDataMount {
				t.Fatalf("same member did not retain the root: %+v, %v", p, err)
			}
			r, err = s.Revoke(old.ID, r.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.ClearRevokedProjections(r); err != nil {
				t.Fatal(err)
			}
			r, err = s.Enroll(box, r.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			current := r.Members[len(r.Members)-1]
			child, err := MemberClientStore(current.ID)
			if err != nil {
				t.Fatal(err)
			}
			p, err = s.ParticipantProjection(box, false)
			if err != nil || p.MemberID == old.ID || p.ClientStore != filepath.Join(ClientDataMount, child) {
				t.Fatalf("next member's store = %+v, %v", p, err)
			}
			if err := os.Remove(selector); err != nil {
				t.Fatal(err)
			}
			_, preflightErr := s.AllocationMember(box)
			_, projectionErr := s.ParticipantProjection(box, true)
			for _, err := range []error{preflightErr, projectionErr} {
				var storage *MemberStorageError
				if !errors.As(err, &storage) || storage.Member != current {
					t.Fatalf("lost selector did not name the active member's remedy: %v", err)
				}
			}
			if _, err := os.Stat(selector); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("lost selector was recreated: %v", err)
			}
			if err := s.writeClientStore(memberRel, "root"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ParticipantProjection(box, false); err == nil {
				t.Fatal("new member accepted another member's root")
			}
			if value, err := os.ReadFile(rootCursor); err != nil || string(value) != "member A" {
				t.Fatalf("old root changed: %q, %v", value, err)
			}
		})
	}
}

func TestParticipantAllocationRepairsOnlyTheClaimedClientLeaf(t *testing.T) {
	s, inventory := fixture(t)
	box := Box{Name: "coder", ID: inventory.Declarations["coder"]}
	want, err := s.PrepareParticipantFolders(box, false, false)
	if err != nil {
		t.Fatal(err)
	}
	rel, _ := layout.BoxDataLeafRelative(box.Name, ClientDataFolder)
	leaf := filepath.Join(s.Disk, rel)
	cursor := filepath.Join(leaf, "cursor")
	if err := os.WriteFile(cursor, []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(leaf, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadParticipantFolders(box); !errors.Is(err, boxdata.ErrLeafMode) {
		t.Fatalf("strict read = %v", err)
	}
	if _, err := s.PrepareParticipantFolders(box, false, false); !errors.Is(err, boxdata.ErrLeafMode) {
		t.Fatalf("enrollment was not strict: %v", err)
	}
	if err := s.CheckParticipantAllocation(box, false, false); err != nil {
		t.Fatal(err)
	}
	if got, err := s.PrepareParticipantAllocation(box, false, false); err != nil || got != want {
		t.Fatalf("allocation = %+v, %v, want %+v", got, err, want)
	}
	if raw, err := os.ReadFile(cursor); err != nil || string(raw) != "saved" {
		t.Fatalf("recreation changed the cursor: %q, %v", raw, err)
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(leaf, s.UID+1, s.GID); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(leaf, 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PrepareParticipantAllocation(box, false, false); err == nil || errors.Is(err, boxdata.ErrLeafMode) {
			t.Fatalf("changed owner was accepted: %v", err)
		}
		if info, err := os.Stat(leaf); err != nil || info.Mode().Perm() != 0755 {
			t.Fatalf("changed owner's mode was repaired: %v, %v", info, err)
		}
	}
	if err := os.Rename(leaf, leaf+"-saved"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadParticipantFolders(box); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing leaf was treated as an absent claim: %v", err)
	}
	if err := os.Mkdir(leaf, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(leaf, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PrepareParticipantAllocation(box, false, false); err == nil || errors.Is(err, boxdata.ErrLeafMode) {
		t.Fatalf("substituted inode was accepted: %v", err)
	}
	if info, err := os.Stat(leaf); err != nil || info.Mode().Perm() != 0755 {
		t.Fatalf("substituted inode was repaired: %v, %v", info, err)
	}
}
