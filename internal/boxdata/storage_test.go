package boxdata

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func testStorage(t *testing.T) Storage {
	t.Helper()
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid = 1000
	}
	if gid == 0 {
		gid = 1000
	}
	return Storage{Disk: t.TempDir(), UID: uid, GID: gid}
}

func TestBoxDataKeepsInactiveLeavesAndIsolatesBoxes(t *testing.T) {
	s := testStorage(t)
	for _, name := range []string{"first", "second"} {
		if err := s.Ensure(name, []string{"files", "other"}); err != nil {
			t.Fatal(err)
		}
	}
	first := filepath.Join(s.Disk, "box-data", "first", "files", "saved")
	if err := os.WriteFile(first, []byte("first only"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure("first", []string{"other"}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(first); err != nil || string(got) != "first only" {
		t.Fatalf("inactive file %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(s.Disk, "box-data", "second", "files", "saved")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the other box saw the file: %v", err)
	}
	if err := s.Verify("first", []string{"files"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("first"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("inactive file survived removal: %v", err)
	}
	if err := s.Verify("second", []string{"files", "other"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("first"); err != nil {
		t.Fatal(err)
	}
}

func TestBoxDataRejectsLinkedRootsAndLeaves(t *testing.T) {
	s := testStorage(t)
	outside := t.TempDir()
	marker := filepath.Join(outside, "saved")
	if err := os.WriteFile(marker, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Disk, "box-data")
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure("first", []string{"files"}); err == nil {
		t.Fatal("accepted substituted data root")
	}
	if err := s.Remove("first"); err == nil {
		t.Fatal("removed through substituted data root")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure("first", []string{"files"}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(path, "first")
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify("first", []string{"linked"}); err == nil {
		t.Fatal("accepted substituted leaf")
	}
	if err := os.Symlink(marker, filepath.Join(root, "files", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(path, "substitute")); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("substitute"); err == nil {
		t.Fatal("removed through a substituted box root")
	}
	if err := s.Remove("first"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != "outside" {
		t.Fatalf("removal affected symlink target: %q %v", got, err)
	}
}

func TestBoxDataDestroyAcceptsChangedModesInInactiveLeaves(t *testing.T) {
	s := testStorage(t)
	for _, box := range []string{"first", "second"} {
		if err := s.Ensure(box, []string{"active", "inactive"}); err != nil {
			t.Fatal(err)
		}
	}
	inactive := filepath.Join(s.Disk, "box-data", "first", "inactive")
	if err := os.Chmod(inactive, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inactive, "data"), []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(s.Disk, "box-data", "second", "active", "retained")
	if err := os.WriteFile(second, []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure("first", []string{"active"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("first"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(inactive); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("inactive directory remained after destroy: %v", err)
	}
	if got, err := os.ReadFile(second); err != nil || string(got) != "second" {
		t.Fatalf("another box's data changed: %q, %v", got, err)
	}
}

func TestBoxDataEnsureRepairsModeAfterVerifyingLeafOwner(t *testing.T) {
	s := testStorage(t)
	if err := s.Ensure("first", []string{"files"}); err != nil {
		t.Fatal(err)
	}
	leaf := filepath.Join(s.Disk, "box-data", "first", "files")
	saved := filepath.Join(leaf, "data")
	if err := os.WriteFile(saved, []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(leaf, 0755); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify("first", []string{"files"}); !errors.Is(err, ErrLeafMode) {
		t.Fatalf("read-only verification did not report the changed mode: %v", err)
	}
	if err := s.Ensure("first", []string{"files"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify("first", []string{"files"}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(saved); err != nil || string(got) != "retained" {
		t.Fatalf("repair changed the data: %q, %v", got, err)
	}
}

// CheckRemove refuses for exactly the folders that Remove refuses, and it
// changes nothing. The workload's own changes to a leaf are no damage.
func TestBoxDataCheckRemoveFindsWhatRemoveRefuses(t *testing.T) {
	s := testStorage(t)
	if err := s.CheckRemove("first"); err != nil {
		t.Fatalf("no box data at all: %v", err)
	}
	if err := s.Ensure("first", []string{"files"}); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(s.Disk, resetStageName, "first")
	if err := os.MkdirAll(staged, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(s.Disk, "box-data", "first", "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, box := range []string{"first", "without-data"} {
		if err := s.CheckRemove(box); err != nil {
			t.Fatalf("%s: %v", box, err)
		}
	}
	for _, folder := range []string{"box-data", "box-data/first", resetStageName, resetStageName + "/first"} {
		name := filepath.Join(s.Disk, folder)
		if err := os.Chmod(name, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := s.CheckRemove("first"); !errors.Is(err, errDirectoryMode) {
			t.Errorf("%s with mode 0755: %v", folder, err)
		}
		if info, err := os.Stat(name); err != nil || info.Mode().Perm() != 0o755 {
			t.Errorf("the check changed %s: %v, %v", folder, info, err)
		}
		if err := os.Chmod(name, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Remove("first"); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{filepath.Join(s.Disk, "box-data", "first"), staged} {
		if _, err := os.Lstat(gone); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s remained: %v", gone, err)
		}
	}
	damaged := s
	damaged.Disk = filepath.Join(s.Disk, "absent")
	if err := damaged.CheckRemove("first"); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing data disk: %v", err)
	}
}
