package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func TestChoiceOperatorHistoryPreservesDesiredBytes(t *testing.T) {
	for _, schema2 := range []bool{false, true} {
		name := "legacy"
		if schema2 {
			name = "size-bound catalog"
		}
		t.Run(name, func(t *testing.T) {
			s, inventory, r := choiceOperatorFixture(t)
			member := r.Members[0]
			var err error
			r, err = s.SetOperators(map[string]bool{member.ID: true}, r.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			if schema2 {
				r, err = s.CreateChannel(r.ID, "#other", r.Generation, inventory)
				if err != nil {
					t.Fatal(err)
				}
			}
			manifest := filepath.Join(s.Disk, layout.ChatManifest)
			before, err := os.ReadFile(manifest)
			if err != nil {
				t.Fatal(err)
			}
			if schema2 {
				before = append(before, bytes.Repeat([]byte(" "), managedchat.MaxDocument-len(before))...)
				if err := os.WriteFile(manifest, before, 0600); err != nil {
					t.Fatal(err)
				}
			}
			s.Record = func([]byte) error { t.Fatal("history recorded a desired change"); return nil }
			channel := managedchat.LegacyChannelID(r.ID)
			scope := choiceOperatorScope{DiskID: r.DiskID, RoomID: r.ID, ChannelIDs: []string{channel}}
			if schema2 {
				scope.ChannelIDs = append(scope.ChannelIDs, r.Channels[1].ID)
			}
			check := func(want []string) {
				t.Helper()
				got, err := readChoiceOperators(s, scope)
				if err != nil || len(got.Accounts) != len(scope.ChannelIDs) || !slices.Equal(got.Accounts[channel], want) {
					t.Fatalf("scope %v history %v, want %v: %v", scope, got, want, err)
				}
				if schema2 && len(got.Accounts[r.Channels[1].ID]) != 0 {
					t.Fatalf("role crossed an ACL: %v", got)
				}
			}
			proof, err := s.Render(r)
			if err != nil {
				t.Fatal(err)
			}
			check(nil) // desired publication alone supplies no authority
			foreign := proof
			foreign.ConfigSHA256 = strings.Repeat("0", 64)
			if err := recordChoiceOperators(s, r.ID, foreign); err == nil {
				t.Fatal("an unproved configuration recorded a choice operator")
			}
			check(nil)
			if err := recordChoiceOperators(s, r.ID, proof); err != nil {
				t.Fatal(err)
			}
			account, _ := managedchat.AuthAccount(member.ID)
			check([]string{account})
			after, err := os.ReadFile(manifest)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("history changed the exact manifest", err)
			}
			s.Record = nil
			r, err = s.Revoke(member.ID, r.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.RemoveParticipantFoldersClaim(member.Name); err != nil {
				t.Fatal(err)
			}
			storage := boxdata.Storage{Disk: s.Disk, UID: s.UID, GID: s.GID}
			if err := storage.Remove(member.Name); err != nil {
				t.Fatal(err)
			}
			inventory.Declarations[member.Name] = managedchat.NewID()
			r, err = s.Enroll(managedchat.Box{Name: member.Name, ID: inventory.Declarations[member.Name]}, r.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			check([]string{account}) // revoked slot retained, replacement has no history
			if err := recordChoiceOperators(s, r.ID, proof); err == nil {
				t.Fatal("stale applied generation recorded")
			}
		})
	}
}

func TestChoiceOperatorHistoryRetriesPartialWrite(t *testing.T) {
	s, inventory, r := choiceOperatorFixture(t)
	member := r.Members[0]
	r, err := s.SetOperators(map[string]bool{member.ID: true}, r.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	r, err = s.CreateChannel(r.ID, "#build", r.Generation, inventory, managedchat.ChannelMember{MemberID: member.ID, BoxID: member.BoxID})
	if err != nil {
		t.Fatal(err)
	}
	proof, err := s.Render(r)
	if err != nil {
		t.Fatal(err)
	}
	first, second := r.Channels[0].ID, r.Channels[1].ID
	scope := choiceOperatorScope{DiskID: r.DiskID, RoomID: r.ID, ChannelIDs: []string{first, second}}
	secondPath, _ := choiceOperatorRelative(r.ID, second)
	path := filepath.Join(s.Disk, secondPath)
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := recordChoiceOperators(s, r.ID, proof); err == nil {
		t.Fatal("missing separate write error")
	}
	partial, err := readChoiceOperators(s, choiceOperatorScope{DiskID: r.DiskID, RoomID: r.ID, ChannelIDs: []string{first}})
	if err != nil || len(partial.Accounts[first]) != 1 {
		t.Fatal(partial, err)
	}
	firstPath, _ := choiceOperatorRelative(r.ID, first)
	before, err := os.Stat(filepath.Join(s.Disk, firstPath))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := recordChoiceOperators(s, r.ID, proof); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(filepath.Join(s.Disk, firstPath))
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("retry replaced the settled channel", err)
	}
	complete, err := readChoiceOperators(s, scope)
	if err != nil || len(complete.Accounts[second]) != 1 {
		t.Fatal(complete, err)
	}
	for _, request := range []choiceOperatorScope{
		{DiskID: managedchat.NewID(), RoomID: r.ID, ChannelIDs: []string{first}},
		{DiskID: r.DiskID, RoomID: managedchat.NewID(), ChannelIDs: []string{first}},
		{DiskID: r.DiskID, RoomID: r.ID, ChannelIDs: []string{managedchat.NewID()}},
		{DiskID: r.DiskID, RoomID: r.ID, ChannelIDs: []string{first, first}},
	} {
		if _, err := readChoiceOperators(s, request); err == nil {
			t.Fatal("accepted foreign scope", request)
		}
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readChoiceOperators(s, scope); err == nil {
		t.Fatal("accepted a non-private record")
	}
}

func TestChoiceOperatorHistoryFollowsChannelIncarnation(t *testing.T) {
	s, inventory, r := choiceOperatorFixture(t)
	member := r.Members[0]
	r, err := s.SetOperators(map[string]bool{member.ID: true}, r.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	selected := managedchat.ChannelMember{MemberID: member.ID, BoxID: member.BoxID}
	r, err = s.CreateChannel(r.ID, "#build", r.Generation, inventory, selected)
	if err != nil {
		t.Fatal(err)
	}
	id := r.ChannelCatalog()[1].ID
	scope := choiceOperatorScope{DiskID: r.DiskID, RoomID: r.ID, ChannelIDs: []string{id}}
	proof, err := s.Render(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := recordChoiceOperators(s, r.ID, proof); err != nil {
		t.Fatal(err)
	}
	const aircID = "5828f45c-8d70-4ecd-83e4-73a24efd1c23"
	archive := func(r *managedchat.Room) *managedchat.Room {
		t.Helper()
		archived, err := s.ArchiveChannel(r.ID, id, aircID, r.Generation, inventory)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SettleChannelLifecycle(archived); err != nil {
			t.Fatal(err)
		}
		if _, err := readChoiceOperators(s, scope); err == nil {
			t.Fatal("archived channel still readable as active")
		}
		return archived
	}
	archived := archive(r)
	restored, err := s.RestoreChannel(r.ID, id, aircID, archived.Generation, inventory, selected)
	if err != nil {
		t.Fatal(err)
	}
	proof, err = s.Render(restored)
	if err != nil {
		t.Fatal(err)
	}
	if err := recordChoiceOperators(s, r.ID, proof); err == nil {
		t.Fatal("recorded an unsettled restore")
	}
	if err := s.SettleChannelLifecycle(restored); err != nil {
		t.Fatal(err)
	}
	if err := recordChoiceOperators(s, r.ID, proof); err != nil {
		t.Fatal(err)
	}
	kept, err := readChoiceOperators(s, scope)
	if err != nil || len(kept.Accounts[id]) != 1 {
		t.Fatal("restored channel lost history", kept, err)
	}
	archived = archive(restored)
	purged, err := s.PurgeChannel(r.ID, id, aircID, archived.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SettleChannelLifecycle(purged); err != nil {
		t.Fatal(err)
	}
	replacement, err := s.CreateChannel(r.ID, "#build", purged.Generation, inventory, selected)
	if err != nil {
		t.Fatal(err)
	}
	replacementID := replacement.ChannelCatalog()[1].ID
	if replacementID == id {
		t.Fatal("purged identity was reused")
	}
	if _, err := readChoiceOperators(s, scope); err == nil {
		t.Fatal("purged identity still eligible")
	}
	scope.ChannelIDs[0] = replacementID
	got, err := readChoiceOperators(s, scope)
	if err != nil || len(got.Accounts[replacementID]) != 0 {
		t.Fatal("replacement inherited operator history", got, err)
	}
}

func choiceOperatorFixture(t *testing.T) (managedchat.Store, managedchat.Inventory, *managedchat.Room) {
	t.Helper()
	s, inventory := roomRuntimeFixture(t)
	r, err := ensureManagedRoom(s, chatRuntimeRequest{backend: managedchat.ServerBackendVM, DefaultHuman: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	inventory.Declarations["coder"] = managedchat.NewID()
	r, err = s.Enroll(managedchat.Box{Name: "coder", ID: inventory.Declarations["coder"]}, r.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	return s, inventory, r
}
