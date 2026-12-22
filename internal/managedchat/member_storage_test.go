package managedchat

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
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

// The controller stops after a re-enrolled box's folder is written and before
// the room is saved. chat ensure must still finish the room's other changes,
// and the folder waits for that box's next enrollment.
func TestRevokedCleanupLeavesAnInterruptedEnrollment(t *testing.T) {
	setup := func(t *testing.T) (Store, Inventory, *Room, Box, string) {
		t.Helper()
		s, inventory := fixture(t)
		inventory.Declarations["reviewer"] = NewID()
		room := ensure(t, s, inventory)
		coder := Box{Name: "coder", ID: inventory.Declarations["coder"]}
		room, err := s.Enroll(coder, room.Generation, inventory)
		if err != nil {
			t.Fatal(err)
		}
		if room, err = s.Revoke("coder", room.Generation, inventory); err != nil {
			t.Fatal(err)
		}
		if err := s.ClearRevokedProjections(room); err != nil {
			t.Fatal(err)
		}
		interrupted := s
		interrupted.write = func(root, rel string, raw []byte, mode os.FileMode, uid, gid int) error {
			if rel == layout.ChatManifest {
				panic("controller stopped")
			}
			return safepath.WriteFileOwned(root, rel, raw, mode, uid, gid)
		}
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("the enrollment was not interrupted")
				}
			}()
			_, _ = interrupted.Enroll(coder, room.Generation, inventory)
		}()
		if room, err = s.Load(); err != nil {
			t.Fatal(err)
		}
		return s, inventory, room, coder, filepath.Join(s.Disk, "box-data", coder.Name, MemberDataFolder, memberOwnerFile)
	}

	t.Run("unpublished owner", func(t *testing.T) {
		s, inventory, room, coder, marker := setup(t)
		before, err := os.ReadFile(marker)
		if err != nil {
			t.Fatal(err)
		}
		room, err = s.Enroll(Box{Name: "reviewer", ID: inventory.Declarations["reviewer"]}, room.Generation, inventory)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ClearRevokedProjections(room); err != nil {
			t.Fatalf("another box's enrollment and chat ensure stay blocked: %v", err)
		}
		if after, err := os.ReadFile(marker); err != nil || !bytes.Equal(after, before) {
			t.Fatalf("cleanup changed the interrupted enrollment: %s, %v", after, err)
		}
		if room, err = s.Enroll(coder, room.Generation, inventory); err != nil {
			t.Fatalf("the box cannot enroll again: %v", err)
		}
		if err := s.ClearRevokedProjections(room); err != nil {
			t.Fatal(err)
		}
		if err := s.Verify(room); err != nil {
			t.Fatal(err)
		}
	})

	// Every other marker the room does not own is still refused.
	other := func(r Room, member, box string) []byte {
		return encodeMemberOwner(&r, Member{ID: member, BoxID: box}, true)
	}
	for name, change := range map[string]func(*Room, Box) []byte{
		"malformed":              func(*Room, Box) []byte { return []byte("{}") },
		"extra field":            func(r *Room, b Box) []byte { return append(other(*r, NewID(), b.ID), ' ') },
		"another room":           func(r *Room, b Box) []byte { n := *r; n.ID = NewID(); return other(n, NewID(), b.ID) },
		"another disk":           func(r *Room, b Box) []byte { n := *r; n.DiskID = NewID(); return other(n, NewID(), b.ID) },
		"the person":             func(r *Room, b Box) []byte { return other(*r, r.Human.ID, b.ID) },
		"the server":             func(r *Room, b Box) []byte { return other(*r, r.Server.ID, b.ID) },
		"a member's other box":   func(r *Room, _ Box) []byte { return other(*r, r.Members[0].ID, NewID()) },
		"a box without a claim":  func(r *Room, _ Box) []byte { return other(*r, NewID(), NewID()) },
		"an invalid member name": func(r *Room, b Box) []byte { return other(*r, "coder", b.ID) },
	} {
		t.Run(name, func(t *testing.T) {
			s, _, room, coder, marker := setup(t)
			raw := change(room, coder)
			if err := os.WriteFile(marker, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := s.ClearRevokedProjections(room); err == nil || !strings.Contains(err.Error(), "unknown owner") {
				t.Fatalf("cleanup accepted a marker it does not own: %v", err)
			}
			if after, err := os.ReadFile(marker); err != nil || !bytes.Equal(after, raw) {
				t.Fatalf("a refused cleanup changed the marker: %s, %v", after, err)
			}
		})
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
