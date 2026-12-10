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
	if err := s.Remove("first"); err == nil {
		t.Fatal("removed a root with unverified leaf")
	}
	if err := os.Remove(filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(marker, filepath.Join(root, "files", "link")); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("first"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != "outside" {
		t.Fatalf("removal affected symlink target: %q %v", got, err)
	}
}
