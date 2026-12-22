//go:build linux && amd64

package firecracker

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSparseFormatterPreservesZeroOverwrites(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "disk-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err = f.Truncate(16 << 20); err != nil {
		t.Fatal(err)
	}
	disk := &contextDisk{File: f, ctx: context.Background()}
	if _, err = disk.WriteAt(make([]byte, 8<<20), 0); err != nil {
		t.Fatal(err)
	}
	if _, err = disk.WriteAt([]byte("metadata"), 4093); err != nil {
		t.Fatal(err)
	}
	if _, err = disk.WriteAt(make([]byte, 8), 4093); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 8192)
	if _, err = f.ReadAt(data, 0); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, make([]byte, len(data))) {
		t.Fatal("zero overwrite was discarded")
	}
}

func TestFormatWithoutHostTools(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	p := filepath.Join(t.TempDir(), "disk.ext4")
	if err := sparse(p, 64<<20); err != nil {
		t.Fatal(err)
	}
	if err := formatDisk(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if clean, err := blank(p); err != nil || clean {
		t.Fatalf("not initialized: %v %v", clean, err)
	}
	if err := formatDisk(context.Background(), p); err == nil {
		t.Fatal("reformatted an initialized disk")
	}
}

func TestBlankDiskRejectsAnyData(t *testing.T) {
	p := filepath.Join(t.TempDir(), "disk")
	if e := sparse(p, 32<<20); e != nil {
		t.Fatal(e)
	}
	ok, e := blank(p)
	if e != nil || !ok {
		t.Fatalf("sparse zero disk: %v %v", ok, e)
	}
	f, e := os.OpenFile(p, os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.WriteAt([]byte{1}, 21<<20); e != nil {
		t.Fatal(e)
	}
	_ = f.Close()
	ok, e = blank(p)
	if e != nil || ok {
		t.Fatalf("data after sparse hole: %v %v", ok, e)
	}
	if e = formatDisk(context.Background(), p); e == nil {
		t.Fatal("formatted existing data")
	}
}
func TestProcessIdentityRefusesReusedPID(t *testing.T) {
	p, e := identity(os.Getpid())
	if e != nil {
		t.Fatal(e)
	}
	live, e := p.alive()
	if e != nil || !live {
		t.Fatal("current process not live", e)
	}
	p.Start += "0"
	live, e = p.alive()
	if e != nil || live {
		t.Fatal("mismatched process accepted", e)
	}
}

// A creation refused before allocation has no disk, and a deletion cut short
// has none left. Destroy finishes both and touches no other disk; a VM record
// that still names the disk refuses either way.
func TestDeleteAccountDiskFinishesWithoutADisk(t *testing.T) {
	for _, cut := range []bool{false, true} {
		dir, c := resourceFixture(t, "dev")
		d := Driver{}
		const other = "22222222222222222222222222222222"
		if err := d.CreateAccountDisk(t.Context(), other, 1<<30); err != nil {
			t.Fatal(err)
		}
		gone, err := d.AccountDiskDir(diskID)
		if err != nil {
			t.Fatal(err)
		}
		if cut {
			if err := d.CreateAccountDisk(t.Context(), diskID, 1<<30); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(gone, dataDiskFile)); err != nil {
				t.Fatal(err)
			}
		}
		c.Spec.DiskID = diskID
		if err := WriteConfig(dir, c); err != nil {
			t.Fatal(err)
		}
		if err := d.DeleteAccountDisk(t.Context(), diskID); err == nil {
			t.Fatalf("cut=%v: deleted a disk that a VM record names", cut)
		}
		c.Spec.DiskID = other
		if err := WriteConfig(dir, c); err != nil {
			t.Fatal(err)
		}
		if err := d.DeleteAccountDisk(t.Context(), diskID); err != nil {
			t.Fatalf("cut=%v: %v", cut, err)
		}
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("cut=%v: disk directory remains: %v", cut, err)
		}
		if info, err := d.AccountDisk(t.Context(), other); err != nil || info == nil {
			t.Fatalf("cut=%v: another disk changed: %+v %v", cut, info, err)
		}
	}
}

// An unexpected file beside the missing disk still refuses the deletion.
func TestDeleteAccountDiskKeepsUnexpectedFiles(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	d := Driver{}
	if err := d.CreateAccountDisk(t.Context(), diskID, 1<<30); err != nil {
		t.Fatal(err)
	}
	dir, err := d.AccountDiskDir(diskID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, dataDiskFile), filepath.Join(dir, "mine")); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteAccountDisk(t.Context(), diskID); err == nil {
		t.Fatal("deleted a directory with an unexpected file")
	}
	if _, err := os.Lstat(filepath.Join(dir, "mine")); err != nil {
		t.Fatal(err)
	}
}

// A pending grow leaves its copy of the old disk beside the disk. Destroy
// removes both, also when an earlier attempt removed the disk only.
func TestDeleteAccountDiskRemovesTheGrowCopy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(dir string) error
		refused bool
	}{
		{"disk and copy", func(dir string) error {
			return os.WriteFile(filepath.Join(dir, dataDiskBackup), []byte("copy"), 0o600)
		}, false},
		{"only the copy is left", func(dir string) error {
			return os.Rename(filepath.Join(dir, dataDiskFile), filepath.Join(dir, dataDiskBackup))
		}, false},
		{"a link in place of the copy", func(dir string) error {
			return os.Symlink(filepath.Join(filepath.Dir(dir), "keep"), filepath.Join(dir, dataDiskBackup))
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			d := Driver{}
			const other = "22222222222222222222222222222222"
			for _, id := range []string{diskID, other} {
				if err := d.CreateAccountDisk(t.Context(), id, 1<<30); err != nil {
					t.Fatal(err)
				}
			}
			dir, err := d.AccountDiskDir(diskID)
			if err != nil {
				t.Fatal(err)
			}
			keep := filepath.Join(filepath.Dir(dir), "keep")
			if err := os.WriteFile(keep, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := tc.prepare(dir); err != nil {
				t.Fatal(err)
			}
			err = d.DeleteAccountDisk(t.Context(), diskID)
			if (err != nil) != tc.refused {
				t.Fatalf("delete: %v", err)
			}
			if _, err := os.Lstat(dir); os.IsNotExist(err) == tc.refused {
				t.Fatalf("disk directory: %v", err)
			}
			if _, err := os.Lstat(keep); err != nil {
				t.Fatal(err)
			}
			if info, err := d.AccountDisk(t.Context(), other); err != nil || info == nil {
				t.Fatalf("another disk changed: %+v %v", info, err)
			}
		})
	}
}

// The early check allows the VM that the caller removes next. The deletion
// allows none, so a VM that names the disk later still keeps it.
func TestAccountDiskCheckLeavesTheFinalCheckStrict(t *testing.T) {
	dir, c := resourceFixture(t, "dev")
	d := Driver{}
	c.Spec.DiskID = diskID
	if err := WriteConfig(dir, c); err != nil {
		t.Fatal(err)
	}
	if err := d.CreateAccountDisk(t.Context(), diskID, 1<<30); err != nil {
		t.Fatal(err)
	}
	if err := d.CheckAccountDiskUnused(t.Context(), diskID, c.Name); err != nil {
		t.Fatalf("the space's own VM blocked the early check: %v", err)
	}
	if err := d.CheckAccountDiskUnused(t.Context(), diskID, "other"); err == nil {
		t.Error("another space's VM passed the early check")
	}
	if err := d.DeleteAccountDisk(t.Context(), diskID); err == nil {
		t.Error("the deletion ignored a VM that names the disk")
	}
	if info, err := d.AccountDisk(t.Context(), diskID); err != nil || info == nil {
		t.Errorf("the refused deletion removed the disk: %+v, %v", info, err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteAccountDisk(t.Context(), diskID); err != nil {
		t.Errorf("deletion without a VM: %v", err)
	}
}
