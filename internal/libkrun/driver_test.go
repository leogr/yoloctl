//go:build libkrun && (linux || darwin)

package libkrun

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
	"golang.org/x/sys/unix"
)

func trialInstance(t *testing.T) (string, string, vmConfig) {
	t.Helper()
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	d := Driver{}
	id := strings.Repeat("a", 32)
	dir, err := d.InstanceDir("lab")
	if err != nil {
		t.Fatal(err)
	}
	disks, err := d.AccountDiskDir(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, disks} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile("testdata/image.json")
	if err != nil {
		t.Fatal(err)
	}
	var m Image
	if err = json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m.HostOS, m.HostArch, m.GuestArch = runtime.GOOS, runtime.GOARCH, runtime.GOARCH
	spec := vmapi.Spec{CPUs: 2, Memory: "4GiB", Disk: "20GiB", DiskID: id, Image: filepath.Join(dir, m.ID())}
	c := vmConfig{Schema: 1, Name: "lab", Spec: spec, UID: 1000, GID: 1000, Image: m}
	if err = writeRecord(dir, "vm.json", c); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(disks, dataDiskFile)
	for _, path := range []string{data, filepath.Join(dir, "system.ext4")} {
		if err = sparse(path, 4<<20); err != nil {
			t.Fatal(err)
		}
	}
	return dir, data, c
}

func TestDriverReadsNeverBoot(t *testing.T) {
	dir, _, c := trialInstance(t)
	d := Driver{}
	ctx := t.Context()
	row, found, err := d.Lookup(ctx, c.Name)
	if err != nil || !found || row.Status != "Stopped" || row.Memory != 4<<30 || row.VMType != d.Kind() {
		t.Fatalf("lookup %+v %v %v", row, found, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "runtime.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("runtime on read: %v", err)
	}
	mounts := []vmapi.Mount{{Location: t.TempDir(), MountPoint: "/workdir/project", Writable: true}}
	if err = d.SetMounts(c.Name, mounts); err != nil {
		t.Fatal(err)
	}
	if got, err := d.Mounts(c.Name); err != nil || !slices.Equal(got, mounts) {
		t.Fatalf("mounts %v %v", got, err)
	}
	if err = writeRecord(dir, "runtime.json", map[string]string{"unexpected": "field"}); err != nil {
		t.Fatal(err)
	}
	if _, err = d.List(ctx); err == nil {
		t.Fatal("broken VM missing from authoritative inventory")
	}
	rows, err := d.ListForDisplay(ctx)
	if err != nil || len(rows) != 1 || rows[0].Status != "Unavailable" || rows[0].StatusDetail == "" {
		t.Fatalf("display %v %v", rows, err)
	}
	if err = d.Delete(ctx, c.Name, false); !errors.Is(err, vmapi.ErrNotStopped) {
		t.Fatalf("delete: %v", err)
	}
}

func TestRetainUncertainLaunchAndOrphan(t *testing.T) {
	dir, data, c := trialInstance(t)
	me, err := identity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	gone := me
	gone.Start = "0"
	d := Driver{}
	ctx := t.Context()
	for _, s := range []runtimeState{
		{Helper: gone, Dir: filepath.Join(dir, "ykr-case"), LaunchPending: true},
		{Helper: gone, Dir: filepath.Join(dir, "ykr-case"), VM: me},
	} {
		if err := writeState(dir, s); err != nil {
			t.Fatal(err)
		}
		if err := d.RequireStopped(c.Name, d.Kind(), nil); err == nil {
			t.Fatal("uncertain exit counted as stopped")
		}
		if err := d.Delete(ctx, c.Name, false); !errors.Is(err, vmapi.ErrNotStopped) {
			t.Fatalf("delete: %v", err)
		}
		if err := d.DeleteAccountDisk(ctx, c.Spec.DiskID); err == nil {
			t.Fatal("removed data on uncertain exit")
		}
		if _, err := os.Stat(data); err != nil {
			t.Fatal(err)
		}
		if got, err := readState(dir); err != nil || got != s {
			t.Fatalf("lost record %+v %v", got, err)
		}
	}
}

func TestStoppedRowDoesNotReleaseChildDisk(t *testing.T) {
	dir, data, c := trialInstance(t)
	d := Driver{}
	ctx := t.Context()
	id := c.Spec.DiskID
	for _, path := range []string{data, filepath.Join(dir, "system.ext4")} {
		f, err := openLocked(path, unix.O_RDWR)
		if err != nil {
			t.Fatal(err)
		}
		// Duplicate the description as exec would, then lose the helper copy.
		fd, err := unix.Dup(int(f.Fd()))
		if err != nil {
			t.Fatal(err)
		}
		child := os.NewFile(uintptr(fd), path)
		defer func() { _ = child.Close() }()
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		if other, err := openLocked(path, unix.O_RDWR); !errors.Is(err, unix.EWOULDBLOCK) {
			if other != nil {
				_ = other.Close()
			}
			t.Fatalf("second writer: %v", err)
		}
		row, ok, err := d.Lookup(ctx, c.Name)
		if err != nil || !ok || row.Status != "Stopped" {
			t.Fatalf("row %+v %v", row, err)
		}
		if err = d.Delete(ctx, c.Name, false); !errors.Is(err, unix.EWOULDBLOCK) {
			t.Fatalf("delete with child-held %s: %v", path, err)
		}
		if err = d.DeleteAccountDisk(ctx, id); err == nil {
			t.Fatal("deleted referenced disk")
		}
		if err = child.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Delete(ctx, c.Name, false); err != nil {
		t.Fatal(err)
	}
	if err := d.RequireAccountDisk(ctx, c.Name, id); err != nil {
		t.Fatal(err)
	}
	f, err := openLocked(data, unix.O_RDWR)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.DeleteAccountDisk(ctx, id); !errors.Is(err, unix.EWOULDBLOCK) {
		t.Fatalf("disk delete while held: %v", err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if err = d.DeleteAccountDisk(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(data); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disk after removal: %v", err)
	}
}

func TestSecondOwnerCannotEditOrDelete(t *testing.T) {
	dir, _, c := trialInstance(t)
	owner, err := lockFile(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close() }()
	d := Driver{}
	if err = d.SetMounts(c.Name, nil); !errors.Is(err, vmapi.ErrNotStopped) {
		t.Fatalf("mount edit: %v", err)
	}
	if err = d.Delete(t.Context(), c.Name, false); !errors.Is(err, vmapi.ErrNotStopped) {
		t.Fatalf("delete: %v", err)
	}
}

func TestPendingInitializationRequiresBlankDisk(t *testing.T) {
	_, data, c := trialInstance(t)
	id := c.Spec.DiskID
	b := &spaceconfig.Bootstrap{DiskID: id, Initializing: true, VM: spaceconfig.VMSettings{Backend: "libkrun"}}
	if err := allowFormat(b, id); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*spaceconfig.Bootstrap){
		func(b *spaceconfig.Bootstrap) { b.Initializing = false },
		func(b *spaceconfig.Bootstrap) { b.DiskUUID = "established" },
		func(b *spaceconfig.Bootstrap) { b.DataDiskGrow = &spaceconfig.DataDiskGrow{} },
		func(b *spaceconfig.Bootstrap) { b.DiskID = "other" },
		func(b *spaceconfig.Bootstrap) { b.VM.Backend = "lima" },
	} {
		altered := *b
		change(&altered)
		if allowFormat(&altered, id) == nil {
			t.Fatal("accepted invalid initialization authority")
		}
	}
	d := Driver{}
	if blank, err := d.AccountDiskBlank(t.Context(), id); err != nil || !blank {
		t.Fatalf("blank %v %v", blank, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.AccountDiskBlank(ctx, id); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	f, err := openLocked(data, unix.O_RDWR)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err = f.WriteAt([]byte{77}, (4<<20)-1); err != nil {
		t.Fatal(err)
	}
	if err = formatDisk(t.Context(), f); err == nil || !strings.Contains(err.Error(), "nonblank") {
		t.Fatalf("nonblank disk: %v", err)
	}
	raw, err := os.ReadFile(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 4<<20 || raw[len(raw)-1] != 77 {
		t.Fatal("changed disk")
	}
	for _, b := range raw[:len(raw)-1] {
		if b != 0 {
			t.Fatal("wrote disk metadata")
		}
	}
	if err = os.Rename(data, data+".old"); err != nil {
		t.Fatal(err)
	}
	if err = sparse(data, 4<<20); err != nil {
		t.Fatal(err)
	}
	if err = checkDiskHandle(f); err == nil {
		t.Fatal("accepted a replacement file")
	}
}

// Reproduce the on-disk results of interruption without requiring reflinks
// or a hypervisor. Boot and grow use the same writable open.
func TestInterruptedGrowRecovery(t *testing.T) {
	for _, moment := range []string{"before-rename", "after-rename"} {
		t.Run(moment, func(t *testing.T) {
			for _, route := range []string{"restart", "destroy"} {
				t.Run(route, func(t *testing.T) {
					_, data, c := trialInstance(t)
					d := Driver{}
					id := c.Spec.DiskID
					dir := filepath.Dir(data)
					stage := filepath.Join(dir, dataDiskStage)
					backup := filepath.Join(dir, dataDiskBackup)
					if err := os.WriteFile(stage, []byte("copy"), 0600); err != nil {
						t.Fatal(err)
					}
					if moment == "after-rename" {
						if err := os.Truncate(stage, 4<<20); err != nil {
							t.Fatal(err)
						}
						if err := os.Rename(stage, backup); err != nil {
							t.Fatal(err)
						}
					}
					if route == "restart" {
						f, _, err := d.openDataDisk(id, unix.O_RDWR)
						if err != nil {
							t.Fatal(err)
						}
						if moment == "after-rename" {
							// A retry must reuse the published copy before extending.
							if err = cloneDataDisk(f, dir, 4<<20); err != nil {
								_ = f.Close()
								t.Fatal(err)
							}
						}
						if err = f.Close(); err != nil {
							t.Fatal(err)
						}
						if _, err = os.Lstat(stage); !errors.Is(err, os.ErrNotExist) {
							t.Fatalf("stage survived: %v", err)
						}
						got, err := os.ReadFile(backup)
						if moment == "after-rename" {
							if err != nil || len(got) != 4<<20 || string(got[:4]) != "copy" {
								t.Fatalf("published copy changed: %d bytes, %v", len(got), err)
							}
						} else if !errors.Is(err, os.ErrNotExist) {
							t.Fatalf("unpublished copy used: %v", err)
						}
					}
					if err := d.Delete(t.Context(), c.Name, false); err != nil {
						t.Fatal(err)
					}
					if err := d.DeleteAccountDisk(t.Context(), id); err != nil {
						t.Fatal(err)
					}
					if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("disk directory survived: %v", err)
					}
				})
			}
		})
	}
}

func TestInterruptedGrowLeavesForeignFiles(t *testing.T) {
	_, data, c := trialInstance(t)
	dir := filepath.Dir(data)
	other := filepath.Join(dir, ".clone-foreign")
	if err := os.WriteFile(other, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	d := Driver{}
	if err := d.Delete(t.Context(), c.Name, false); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteAccountDisk(t.Context(), c.Spec.DiskID); err == nil || !strings.Contains(err.Error(), other) {
		t.Fatalf("unidentified file: %v", err)
	}
	if got, err := os.ReadFile(other); err != nil || string(got) != "keep" {
		t.Fatalf("foreign file changed: %q %v", got, err)
	}
	if _, err := os.Stat(data); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(t.TempDir(), "kept")
	if err := os.Rename(other, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, filepath.Join(dir, dataDiskStage)); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteAccountDisk(t.Context(), c.Spec.DiskID); err == nil {
		t.Fatal("accepted a symlink as a grow stage")
	}
	if got, err := os.ReadFile(moved); err != nil || string(got) != "keep" {
		t.Fatalf("link target changed: %q %v", got, err)
	}
	if _, err := os.Stat(data); err != nil {
		t.Fatal(err)
	}
}
