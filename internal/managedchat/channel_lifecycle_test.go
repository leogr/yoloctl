package managedchat

import (
	"fmt"
	"slices"
	"testing"
)

func TestChannelLifecycleKeepsIdentityUntilPurge(t *testing.T) {
	s, inventory, r, _ := renderedFixture(t)
	first := r.Members[0]
	secondBoxID := NewID()
	inventory.Declarations["reviewer"] = secondBoxID
	r, err := s.Enroll(Box{Name: "reviewer", ID: secondBoxID}, r.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	second := r.Members[1]
	r, err = s.CreateChannel(r.ID, "#team", r.Generation, inventory, ChannelMember{MemberID: first.ID, BoxID: first.BoxID})
	if err != nil {
		t.Fatal(err)
	}
	active := r.Channels[1]
	if len(active.Members) != 2 || !slices.Contains(active.Members, first.ID) || slices.Contains(active.Members, second.ID) {
		t.Fatalf("create used a different ACL: %v", active.Members)
	}
	if _, err := s.CreateChannel(r.ID, active.Name, r.Generation, inventory); err == nil {
		t.Fatal("create reported success for an existing channel with a different roster")
	}
	const aircID = "5828f45c-8d70-4ecd-83e4-73a24efd1c23"
	if _, err := s.ArchiveChannel(r.ID, r.Channels[0].ID, aircID, r.Generation, inventory); err == nil {
		t.Fatal("archived the default channel")
	}
	r, err = s.ArchiveChannel(r.ID, active.ID, aircID, r.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Channels) != 1 || len(r.ArchivedChannels) != 1 || r.ArchivedChannels[0].ID != active.ID ||
		!slices.Equal(r.ArchivedChannels[0].Members, active.Members) || len(r.RemovedChannelNames()) != 0 {
		t.Fatalf("archive lost identity, roster or deletion distinction: %+v", r)
	}
	if err := s.SettleChannelLifecycle(r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateChannel(r.ID, active.Name, r.Generation, inventory); err == nil {
		t.Fatal("reused an archived name")
	}
	if _, err := s.RestoreChannel(r.ID, active.ID, "8c5c4492-c691-48a5-b79a-0913efdcd691", r.Generation, inventory); err == nil {
		t.Fatal("restored a substituted AIRC incarnation")
	}
	r, err = s.Load()
	if err != nil {
		t.Fatal(err)
	}
	next, err := r.Reidentify(NewID())
	if err != nil {
		t.Fatal(err)
	}
	if got := next.ArchivedChannels[0]; got.ID == active.ID || got.AIRCID != aircID ||
		!slices.Contains(got.Members, ImportedID(next.DiskID, first.ID)) {
		t.Fatalf("import remapped archive incorrectly: %+v", got)
	}
	r, err = s.Revoke(first.ID, r.Generation, inventory)
	if err != nil || slices.Contains(r.ArchivedChannels[0].Members, first.ID) {
		t.Fatal("revocation retained an archived enrollment", err)
	}
	if _, err := s.RestoreChannel(r.ID, active.ID, aircID, r.Generation, inventory, ChannelMember{MemberID: first.ID, BoxID: first.BoxID}); err == nil {
		t.Fatal("restored with revoked enrollment")
	}
	inventory.Declarations[second.Name] = NewID()
	if _, err := s.RestoreChannel(r.ID, active.ID, aircID, r.Generation, inventory, ChannelMember{MemberID: second.ID, BoxID: second.BoxID}); err == nil {
		t.Fatal("restored with replaced box identity")
	}
	inventory.Declarations[second.Name] = second.BoxID
	r, err = s.RestoreChannel(r.ID, active.ID, aircID, r.Generation, inventory, ChannelMember{MemberID: second.ID, BoxID: second.BoxID})
	if err != nil {
		t.Fatal(err)
	}
	if restored := r.Channels[1]; restored.ID != active.ID || len(restored.Members) != 2 || !slices.Contains(restored.Members, second.ID) ||
		len(r.ArchivedChannels) != 0 || r.ChannelLifecycle.Action != ChannelRestore {
		t.Fatalf("restore used a different identity or ACL: %+v", r)
	}
	if err := s.SettleChannelLifecycle(r); err != nil {
		t.Fatal(err)
	}
	r, err = s.ArchiveChannel(r.ID, active.ID, aircID, r.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SettleChannelLifecycle(r); err != nil {
		t.Fatal(err)
	}
	r, err = s.PurgeChannel(r.ID, active.ID, aircID, r.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.DeletedChannels) != 1 || r.DeletedChannels[0].ID != active.ID ||
		r.ChannelLifecycle.Action != ChannelPurge || len(r.RemovedChannelNames()) != 0 {
		t.Fatalf("purge lost its incarnation-specific record: %+v", r)
	}
	if _, err := s.CreateChannel(r.ID, active.Name, r.Generation, inventory); err == nil {
		t.Fatal("released a name before verifying its purge")
	}
	if err := s.SettleChannelLifecycle(r); err != nil {
		t.Fatal(err)
	}
	r, err = s.CreateChannel(r.ID, active.Name, r.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if r.Channels[1].ID == active.ID || r.ChannelLifecycle != nil || !slices.Equal(r.Channels[1].Members, []string{r.Human.ID}) {
		t.Fatalf("recreated name inherited the purged channel: %+v", r)
	}
}

func TestChannelArchivesDoNotUseTheActiveChannelLimit(t *testing.T) {
	s, inventory, r, _ := renderedFixture(t)
	for index := range MaxChannels + 1 {
		name := fmt.Sprintf("#archived-%d", index)
		aircID := fmt.Sprintf("5828f45c-8d70-4ecd-83e4-%012x", index)
		var err error
		r, err = s.CreateChannel(r.ID, name, r.Generation, inventory)
		if err != nil {
			t.Fatal(err)
		}
		r, err = s.ArchiveChannel(r.ID, r.Channels[1].ID, aircID, r.Generation, inventory)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SettleChannelLifecycle(r); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.ArchivedChannels) != MaxChannels+1 || len(r.Channels) != 1 {
		t.Fatalf("unexpected archive or active catalog size: %d / %d", len(r.ArchivedChannels), len(r.Channels))
	}
}
