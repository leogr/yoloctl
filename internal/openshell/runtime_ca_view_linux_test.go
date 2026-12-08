package openshell

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimeBoundaryCAMountpointKeepsParentPermissions(t *testing.T) {
	run, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = run.Close() }()
	before, err := run.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureBoundaryCAMountpoint(run, uint32(os.Geteuid()), uint32(os.Getegid())); err != nil {
		t.Fatal(err)
	}
	after, err := run.Stat()
	if err != nil || before.Mode() != after.Mode() {
		t.Fatal("broadened run parent", err)
	}
	entries, err := os.ReadDir(run.Name())
	if err != nil || len(entries) != 1 || entries[0].Name() != "openshell-supervisor-ca" {
		t.Fatal("unexpected run leaf", err)
	}
}

func TestRuntimeBoundaryCAMountpointRejectsSymlinkAndForeignWriter(t *testing.T) {
	for _, kind := range []string{"symlink", "writable", "file"} {
		t.Run(kind, func(t *testing.T) {
			run, err := os.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = run.Close() }()
			leaf := filepath.Join(run.Name(), "openshell-supervisor-ca")
			switch kind {
			case "symlink":
				err = os.Symlink(t.TempDir(), leaf)
			case "file":
				err = os.WriteFile(leaf, []byte("retained"), 0600)
			case "writable":
				err = os.Mkdir(leaf, 0700)
				if err == nil {
					err = os.Chmod(leaf, 0777)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := ensureBoundaryCAMountpoint(run, uint32(os.Geteuid()), uint32(os.Getegid())); err == nil {
				t.Fatal("untrusted mountpoint accepted")
			}
		})
	}
}
