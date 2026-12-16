package managedchat

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
)

func TestEnrollmentPreservesFoldersAndIsolatesSuccessiveClientStores(t *testing.T) {
	s, inventory := fixture(t)
	room := ensure(t, s, inventory)
	box := Box{Name: "coder", ID: inventory.Declarations["coder"]}
	initial, err := s.PrepareParticipantFolders(box, false, false)
	if err != nil {
		t.Fatal(err)
	}
	room, err = s.Enroll(box, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	first := room.Members[0]
	token, secret := credential(t, s, room, first.ID)
	leaf, _ := layout.BoxDataLeafRelative(box.Name, MemberDataFolder)
	state, err := s.readClientStore(leaf, first.ID)
	if err != nil || len(state)+1+32+len("/client.sock") != 99 {
		t.Fatal("selected client store exceeds the socket path budget", state, err)
	}
	store := filepath.Join(s.Disk, "box-data", box.Name, ClientDataFolder, filepath.Base(state))
	if err := os.Mkdir(store, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "client-history"), []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	room, err = s.Enroll(box, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	_, repeated := credential(t, s, room, first.ID)
	if !bytes.Equal(secret, repeated) {
		t.Fatal("repeated enrollment replaced active credentials")
	}
	room, err = s.Revoke(first.ID, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ClearRevokedProjections(room); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(filepath.Dir(token)); err != nil || len(entries) != 0 {
		t.Fatal("confirmed revoke left credentials visible", entries, err)
	}
	room, err = s.Enroll(box, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	next := room.Members[1]
	nextState, err := s.readClientStore(leaf, next.ID)
	if err != nil || state == nextState {
		t.Fatal("new membership reused the old client store", state, nextState, err)
	}
	if err := os.WriteFile(filepath.Join(store, "late"), []byte("old client"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(store), filepath.Base(nextState))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("late old write reached the new store", err)
	}
	if err := s.ClearRevokedProjections(room); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(room); err != nil {
		t.Fatal("stale revoke cleared a later enrollment", err)
	}
	if now, err := s.ReadParticipantFolders(box); err != nil || now != initial {
		t.Fatal("membership changed the bound folder identities", initial, now, err)
	}
}

func TestEnrollmentRejectsSubstitutedChatFolder(t *testing.T) {
	s, inventory := fixture(t)
	room := ensure(t, s, inventory)
	box := Box{Name: "coder", ID: inventory.Declarations["coder"]}
	if _, err := s.PrepareParticipantFolders(box, false, false); err != nil {
		t.Fatal(err)
	}
	relative, err := layout.BoxDataLeafRelative(box.Name, ClientDataFolder)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Disk, relative)
	if err := os.Rename(path, path+"-original"); err != nil {
		t.Fatal(err)
	}
	if err := s.boxData().Ensure(box.Name, []string{ClientDataFolder}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enroll(box, room.Generation, inventory); err == nil || !strings.Contains(err.Error(), "folder identity changed") {
		t.Fatalf("enrollment accepted a substituted folder: %v", err)
	}
	current, err := s.Load()
	if err != nil || current.Generation != room.Generation || len(current.Members) != 0 {
		t.Fatalf("refused enrollment changed the ledger: %v", err)
	}
}

func TestRevokedCleanupSkipsOrdinaryDataAfterNameReuse(t *testing.T) {
	s, inventory := fixture(t)
	room := ensure(t, s, inventory)
	box := Box{Name: "coder", ID: inventory.Declarations["coder"]}
	room, err := s.Enroll(box, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	room, err = s.Revoke(room.Members[0].ID, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.boxData().Remove(box.Name); err != nil {
		t.Fatal(err)
	}
	inventory.Declarations[box.Name] = NewID()
	if err := s.boxData().Ensure(box.Name, []string{MemberDataFolder}); err != nil {
		t.Fatal(err)
	}
	leaf := filepath.Join(s.Disk, "box-data", box.Name, MemberDataFolder)
	file := filepath.Join(leaf, "ordinary")
	if err := os.WriteFile(file, []byte("new owner's data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(leaf, 0755); err != nil {
		t.Fatal(err)
	}
	inventory.Declarations["reviewer"] = NewID()
	room, err = s.Enroll(Box{Name: "reviewer", ID: inventory.Declarations["reviewer"]}, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ClearRevokedProjections(room); err != nil {
		t.Fatalf("historical revoke blocked an unrelated membership operation: %v", err)
	}
	if raw, err := os.ReadFile(file); err != nil || string(raw) != "new owner's data" {
		t.Fatalf("cleanup touched ordinary data: %q, %v", raw, err)
	}
}

func TestFailedEnrollmentClearsUnpublishedBindBeforeRetry(t *testing.T) {
	s, inventory := fixture(t)
	room := ensure(t, s, inventory)
	room, err := s.EnableRuntime(room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	box := Box{Name: "coder", ID: inventory.Declarations["coder"]}
	refused := errors.New("before room publication")
	failing := s
	failing.Record = func([]byte) error { return refused }
	if _, err := failing.Enroll(box, room.Generation, inventory); !errors.Is(err, refused) {
		t.Fatalf("enrollment did not return the publication failure: %v", err)
	}
	if projection, err := s.Projection(box); err != nil || projection != nil {
		t.Fatalf("failed enrollment was selected for a start: %+v, %v", projection, err)
	}
	if err := s.boxData().Ensure(box.Name, []string{MemberDataFolder, ClientDataFolder}); err != nil {
		t.Fatal(err)
	}
	leaf := filepath.Join(s.Disk, "box-data", box.Name, MemberDataFolder)
	if entries, err := os.ReadDir(leaf); err != nil || len(entries) != 0 {
		t.Fatalf("ordinary bind would expose unpublished enrollment files: %v, %v", entries, err)
	}
	room, err = s.Enroll(box, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(room); err != nil {
		t.Fatal(err)
	}
	if projection, err := s.Projection(box); err != nil || projection == nil || projection.MemberMount != MemberDataMount {
		t.Fatalf("retry did not publish the enrolled member: %+v, %v", projection, err)
	}
}

func TestRevokeByIDSavesOneBeforeVerifyingOtherMissingMembers(t *testing.T) {
	s, inventory := fixture(t)
	s.Space = "demo"
	room := ensure(t, s, inventory)
	room, err := s.EnableRuntime(room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	inventory.Declarations["reviewer"] = NewID()
	inventory.Declarations["observer"] = NewID()
	for _, name := range []string{"coder", "reviewer", "observer"} {
		room, err = s.Enroll(Box{Name: name, ID: inventory.Declarations[name]}, room.Generation, inventory)
		if err != nil {
			t.Fatal(err)
		}
	}
	a, b, c := room.Members[0], room.Members[1], room.Members[2]
	_, observerToken := credential(t, s, room, c.ID)
	blockedSave := errors.New("fixture failure before the desired revoke")
	failing := s
	failing.Record = func([]byte) error { return blockedSave }
	if _, err := failing.Revoke(a.ID, room.Generation, inventory); !errors.Is(err, blockedSave) {
		t.Fatalf("fixture did not block the first desired revoke: %v", err)
	}
	if err := s.boxData().Remove(a.Name); err != nil {
		t.Fatal(err)
	}
	delete(inventory.Declarations, a.Name)
	if _, err := s.Revoke(b.ID, room.Generation, inventory); err == nil {
		t.Fatal("ordinary revoke bypassed a missing credential of another active member")
	}
	if err := s.boxData().Remove(b.Name); err != nil {
		t.Fatal(err)
	}
	delete(inventory.Declarations, b.Name)

	room, err = s.RevokeByID(a.ID, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if !room.Members[0].Revoked || room.Members[1].Revoked || room.Members[2].Revoked {
		t.Fatal("exact-ID recovery changed the wrong set of members")
	}
	var next *MemberStorageError
	if _, err = s.Render(room); !errors.As(err, &next) || next.Member.ID != b.ID || !strings.Contains(err.Error(), "yoloctl chat revoke "+b.ID+" --space demo") {
		t.Fatalf("publication did not report the next damaged member: %v", err)
	}
	room, err = s.RevokeByID(b.ID, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Render(room); err != nil {
		t.Fatal(err)
	}
	if _, secret := credential(t, s, room, c.ID); !bytes.Equal(secret, observerToken) {
		t.Fatal("repair rotated the remaining active member's credential")
	}
}
