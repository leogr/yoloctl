package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
)

func noteMoved(t *testing.T, store managedchat.Store, members ...managedchat.Member) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(store.Disk, ".controller"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, member := range members {
		if err := noteMovedInvite(store, member.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func wantMovedInvites(t *testing.T, store managedchat.Store, want ...string) {
	t.Helper()
	if got, err := movedInvites(store); err != nil || !slices.Equal(got, want) {
		t.Fatalf("waiting for an invitation: %q, %v; want %q", got, err, want)
	}
}

// Only the boxes an upgrade moved are invited, each once. One that fails
// holds up nobody and is tried again.
func TestMovedBoxesAreInvitedOnce(t *testing.T) {
	f := newInviteFixture(t)
	out := captureNotices(t)
	room, status := controlReply(t, f.applied), controlReply(t, f.status)
	if _, err := f.run(t, inviteMovedMembers); err != nil {
		t.Fatalf("a space without moved boxes: %v", err)
	}

	order := f.grantOrder("in", "also")
	first, second := f.members[order[0]], f.members[order[1]]
	noteMoved(t, f.store, first, second, first)
	wantMovedInvites(t, f.store, first.ID, second.ID)
	requests, err := f.run(t, inviteMovedMembers, room, status, inviteRefusal, f.invited(second.Name))
	if err != nil || len(requests) != 4 {
		t.Fatalf("one refused invitation: %v, %s", err, requests)
	}
	wantMovedInvites(t, f.store, first.ID)
	want := "Box " + first.Name + " was not invited back to " + f.channel + ": fixture refusal. Run yoloctl chat ensure --space work to try again."
	if !strings.Contains(out.String(), want) {
		t.Fatalf("after one refusal:\n got %s\nwant %s", out, want)
	}

	out.Reset()
	requests, err = f.run(t, inviteMovedMembers, room, status, f.invited(first.Name))
	if err != nil || !slices.Equal(f.invitedBoxes(requests), []string{first.Name}) {
		t.Fatalf("the second try: %v, %s", err, requests)
	}
	if out.Len() != 0 {
		t.Fatalf("a message although all went well: %s", out)
	}
	wantMovedInvites(t, f.store)

	// A later upgrade moves one box. The other keeps the channels it chose.
	noteMoved(t, f.store, second)
	requests, err = f.run(t, inviteMovedMembers, room, status, f.invited(second.Name))
	if err != nil || !slices.Equal(f.invitedBoxes(requests), []string{second.Name}) {
		t.Fatalf("after a later upgrade: %v, %s", err, requests)
	}
	if _, err := f.run(t, inviteMovedMembers); err != nil {
		t.Fatalf("invited again: %v", err)
	}
}

// Nobody waits for ever: a box that can't be invited any more drops off, and
// no box gets a channel it has no access to.
func TestMovedBoxesThatCannotBeInvitedDropOff(t *testing.T) {
	f := newInviteFixture(t)
	out := captureNotices(t)
	noteMoved(t, f.store, f.members["gone"], f.members["revoked"], f.members["without"])
	requests, err := f.run(t, inviteMovedMembers, controlReply(t, f.applied), controlReply(t, f.status))
	if err != nil || len(f.invitedBoxes(requests)) != 0 {
		t.Fatalf("%v, %s", err, requests)
	}
	wantMovedInvites(t, f.store)
	if out.Len() != 0 {
		t.Fatalf("a message about nobody: %s", out)
	}
}
