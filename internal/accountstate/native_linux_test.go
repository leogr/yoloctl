package accountstate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/leogr/yoloctl/internal/spaceenv"
)

// parityDriver runs guest.py's run on one request with findmnt and root
// ownership substituted exactly as testdata/test_guest.py substitutes them.
// It is the oracle the native route is compared with; it runs only here.
const parityDriver = `
import importlib.util, json, os, sys
from unittest.mock import patch
sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location('guest', sys.argv[1])
guest = importlib.util.module_from_spec(spec)
spec.loader.exec_module(guest)
req = json.load(sys.stdin)
fs = req.pop('fs')
owned = []
real = os.chown
def chown(path, uid, gid, **kw):
    owned.append([path, uid, gid])
    return real(path, os.getuid(), os.getgid(), **kw)
with patch.object(guest.subprocess, 'check_output', return_value=json.dumps({'filesystems': [fs]}).encode()), \
     patch.object(guest.os, 'chown', side_effect=chown):
    try:
        out = {'ok': True, 'uuid': guest.run(req).get('uuid', '')}
    except Exception as exc:
        out = {'ok': False, 'error': type(exc).__name__ + ': ' + str(exc)}
out['owned'] = owned
print(json.dumps(out))
`

type parityFS struct {
	FSType string `json:"fstype"`
	UUID   string `json:"uuid"`
}

type parityOutcome struct {
	OK    bool     `json:"ok"`
	UUID  string   `json:"uuid"`
	Error string   `json:"error"`
	Owned [][]any  `json:"owned"`
	Tree  []string `json:"-"`
}

const parityID = "0123456789abcdef0123456789abcdef"

// parityDisk is a disposable account disk: its marker, its account-state
// directory, and that directory standing in for the live bind, as in the
// guest tests. setup then changes it for one case.
func parityDisk(t *testing.T, setup func(t *testing.T, disk string)) (disk, root string) {
	t.Helper()
	disk = t.TempDir()
	if err := os.WriteFile(filepath.Join(disk, ".yoloctl-owner"), []byte(parityID), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(disk, "account-state"), 0o700); err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(disk, "account-state")
	if setup != nil {
		setup(t, disk)
	}
	return disk, root
}

// parityTree records every entry under disk: its type, permissions, link
// target or file bytes.
func parityTree(t *testing.T, disk string) []string {
	t.Helper()
	var tree []string
	err := filepath.WalkDir(disk, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(disk, path)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		entry := fmt.Sprintf("%s %s", rel, info.Mode())
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, _ := os.Readlink(path)
			entry += " -> " + strings.TrimPrefix(target, disk)
		case info.Mode().IsRegular():
			raw, _ := os.ReadFile(path)
			entry += " " + string(raw)
		}
		tree = append(tree, entry)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func parityRequest(action, disk, root string) Request {
	return Request{Action: action, Account: "personal", Agent: "codex", Mount: disk, Root: root, ID: parityID, UUID: "native-uuid",
		UID: 1234, GID: 5678}
}

func runParityGuest(t *testing.T, req Request, mount parityFS) parityOutcome {
	t.Helper()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	doc["fs"] = mount
	body, _ = json.Marshal(doc)
	cmd := exec.CommandContext(t.Context(), "python3", "-I", "-B", "-c", parityDriver, "guest.py")
	cmd.Stdin = bytes.NewReader(body)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("guest oracle: %v: %s", err, stderr.String())
	}
	var out parityOutcome
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("guest oracle reply %q: %v", raw, err)
	}
	return out
}

func runParityNative(t *testing.T, req Request, mount parityFS) parityOutcome {
	t.Helper()
	oldMount, oldChown := nativeMountedExt4At, nativeChown
	t.Cleanup(func() { nativeMountedExt4At, nativeChown = oldMount, oldChown })
	nativeMountedExt4At = func(int, string) (string, error) {
		if mount.FSType != "ext4" || mount.UUID == "" {
			return "", errNativeNotExt4
		}
		return mount.UUID, nil
	}
	var out parityOutcome
	nativeChown = func(fd int, name string, uid, gid, flags int) error {
		out.Owned = append(out.Owned, []any{name, float64(uid), float64(gid)})
		return unix.Fchownat(fd, name, os.Getuid(), os.Getgid(), flags)
	}
	result, err := executeNative(t.Context(), req)
	out.OK, out.UUID = err == nil, result.UUID
	if err != nil {
		out.Error = err.Error()
	}
	return out
}

// The native verify and mkdir give guest.py's outcome on the same disk:
// success and UUID or failure, the same tree afterwards, and the same
// ownership requested for what they create.
func TestNativeAccountStorageMatchesTheGuestHelper(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("the guest helper oracle needs python3")
	}
	ext4 := parityFS{FSType: "ext4", UUID: "native-uuid"}
	symlink := func(name, target string) func(*testing.T, string) {
		return func(t *testing.T, disk string) {
			if err := os.Symlink(filepath.Join(disk, target), filepath.Join(disk, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	mkdirs := func(mode os.FileMode, names ...string) func(*testing.T, string) {
		return func(t *testing.T, disk string) {
			for _, name := range names {
				if err := os.Mkdir(filepath.Join(disk, name), mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(filepath.Join(disk, name), mode); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	write := func(name, content string) func(*testing.T, string) {
		return func(t *testing.T, disk string) {
			if err := os.WriteFile(filepath.Join(disk, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	remove := func(name string) func(*testing.T, string) {
		return func(t *testing.T, disk string) {
			if err := os.RemoveAll(filepath.Join(disk, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	both := func(steps ...func(*testing.T, string)) func(*testing.T, string) {
		return func(t *testing.T, disk string) {
			for _, step := range steps {
				step(t, disk)
			}
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(*testing.T, string)
		mount parityFS
		root  string // the public root, relative to the disk; default account-state
		edit  func(*Request)
	}{
		{name: "matching disk", mount: ext4},
		{name: "existing account and leaf keep mode and contents", mount: ext4,
			setup: both(mkdirs(0o755, "account-state/personal", "account-state/personal/codex"), write("account-state/personal/codex/auth.json", "keep"))},
		{name: "missing leaf", mount: ext4, setup: mkdirs(0o750, "account-state/personal")},
		{name: "no agent", mount: ext4, edit: func(r *Request) { r.Agent = "" }},
		{name: "invalid account", mount: ext4, edit: func(r *Request) { r.Account = "" }},
		{name: "wrong uuid", mount: parityFS{FSType: "ext4", UUID: "other-uuid"}},
		{name: "not ext4", mount: parityFS{FSType: "9p", UUID: "native-uuid"}},
		{name: "no filesystem uuid", mount: parityFS{FSType: "ext4"}},
		{name: "another space's marker", mount: ext4, setup: write(".yoloctl-owner", strings.Repeat("b", 32))},
		{name: "marker with more bytes", mount: ext4, setup: write(".yoloctl-owner", parityID+"\n")},
		{name: "missing marker", mount: ext4, setup: remove(".yoloctl-owner")},
		{name: "symlinked marker", mount: ext4, setup: both(remove(".yoloctl-owner"), write("elsewhere", parityID), symlink(".yoloctl-owner", "elsewhere"))},
		{name: "marker is a fifo", mount: ext4, setup: both(remove(".yoloctl-owner"), func(t *testing.T, disk string) {
			if err := unix.Mkfifo(filepath.Join(disk, ".yoloctl-owner"), 0o600); err != nil {
				t.Fatal(err)
			}
		})},
		{name: "missing account-state", mount: ext4, root: "elsewhere", setup: both(remove("account-state"), mkdirs(0o700, "elsewhere"))},
		{name: "symlinked account-state", mount: ext4, root: "elsewhere",
			setup: both(remove("account-state"), mkdirs(0o700, "elsewhere"), symlink("account-state", "elsewhere"))},
		{name: "absent live bind", mount: ext4, root: "missing-bind"},
		{name: "another directory as the bind", mount: ext4, root: "empty-fallback", setup: mkdirs(0o700, "empty-fallback")},
		{name: "symlinked account", mount: ext4, setup: both(mkdirs(0o700, "outside"), symlink("account-state/personal", "outside"))},
		{name: "symlinked leaf", mount: ext4, setup: both(mkdirs(0o700, "outside", "account-state/personal"), symlink("account-state/personal/codex", "outside"))},
		{name: "account is a file", mount: ext4, setup: write("account-state/personal", "x")},
		{name: "leaf is a file", mount: ext4, setup: both(mkdirs(0o700, "account-state/personal"), write("account-state/personal/codex", "x"))},
	} {
		for _, action := range []string{"verify", "mkdir"} {
			t.Run(tc.name+"/"+action, func(t *testing.T) {
				run := func(native bool) parityOutcome {
					disk, root := parityDisk(t, tc.setup)
					if tc.root != "" {
						root = filepath.Join(disk, tc.root)
					}
					req := parityRequest(action, disk, root)
					if tc.edit != nil {
						tc.edit(&req)
					}
					var out parityOutcome
					if native {
						out = runParityNative(t, req, tc.mount)
					} else {
						out = runParityGuest(t, req, tc.mount)
					}
					out.Tree = parityTree(t, disk)
					return out
				}
				guest, native := run(false), run(true)
				if guest.OK != native.OK || guest.UUID != native.UUID || !slices.Equal(guest.Tree, native.Tree) ||
					fmt.Sprint(guest.Owned) != fmt.Sprint(native.Owned) {
					t.Fatalf("guest helper: ok %t uuid %q %s owned %v tree %q\nnative:       ok %t uuid %q %s owned %v tree %q",
						guest.OK, guest.UUID, guest.Error, guest.Owned, guest.Tree, native.OK, native.UUID, native.Error, native.Owned, native.Tree)
				}
			})
		}
	}
}

// A storage read that stalls releases its caller when the caller's context
// ends, and nothing is created after that.
func TestNativeAccountStorageReleasesItsCaller(t *testing.T) {
	disk, root := parityDisk(t, nil)
	stalled, release := make(chan struct{}), make(chan struct{})
	oldMount := nativeMountedExt4At
	t.Cleanup(func() { nativeMountedExt4At = oldMount })
	nativeMountedExt4At = func(int, string) (string, error) {
		close(stalled)
		<-release
		return "native-uuid", nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := executeNative(ctx, parityRequest("mkdir", disk, root))
		done <- err
	}()
	<-stalled
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("a canceled call returned", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a stalled storage read held its caller after cancellation")
	}
	close(release)
	// A caller gone before the creation step leaves the disk as it was.
	nativeMountedExt4At = func(int, string) (string, error) { return "native-uuid", nil }
	before := parityTree(t, disk)
	if _, err := runNative(ctx, parityRequest("mkdir", disk, root), &nativeCall{}); !errors.Is(err, context.Canceled) {
		t.Fatal("a mkdir for a caller that left returned", err)
	}
	if after := parityTree(t, disk); !slices.Equal(before, after) {
		t.Fatalf("created after its caller left: %q -> %q", before, after)
	}
	if _, err := executeNative(ctx, parityRequest("verify", disk, root)); !errors.Is(err, context.Canceled) {
		t.Fatal("an ended context started a storage read", err)
	}
}

// Inside the native controller, verify and mkdir take the native route and
// select no guest command; every other action, and every call outside the
// controller, keeps the guest helper.
func TestNativeControllerRoutesOnlyVerifyAndMkdir(t *testing.T) {
	const child = "YOLOCTL_TEST_NATIVE_ACCOUNT_ROUTE"
	selected := 0
	old := accountStateCommand
	t.Cleanup(func() { accountStateCommand = old })
	accountStateCommand = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		selected++
		return exec.CommandContext(ctx, "false")
	}
	id := strings.Repeat("a", 32)
	if os.Getenv(child) == "" {
		if _, err := ExecuteForDisk(t.Context(), "fixture", id, "uuid", 1000, 1000, Request{Action: "mkdir", Account: "personal", Agent: "codex"}); err == nil || selected != 1 {
			t.Fatalf("a host mkdir left the guest helper: %v after %d commands", err, selected)
		}
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNativeControllerRoutesOnlyVerifyAndMkdir$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native route fixture failed: %v\n%s", err, out)
		}
		return
	}
	err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: "fixture", DiskID: id, DiskUUID: "uuid",
		DiskMount: "/mnt/native", ConfigDir: "/mnt/native/config", CatalogDir: spaceenv.CatalogRoot,
		HostConfigRoot: "/home/developer/.config/yoloctl", UID: 1000, GID: 1000, Bundle: "bundle", Generation: "generation",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		req    Request
		prefix string
	}{
		{Request{Action: "verify"}, "space fixture native account verification: account storage operation failed: open account disk: "},
		{Request{Action: "mkdir", Account: "personal", Agent: "codex"}, "space fixture native account state: account storage operation failed: open account disk: "},
	} {
		// The fixture has no account disk: the native route reports the
		// missing mount itself, without a guest command.
		if _, err := ExecuteForDisk(t.Context(), "fixture", id, "uuid", 1000, 1000, tc.req); err == nil || !strings.HasPrefix(err.Error(), tc.prefix) || selected != 0 {
			t.Fatalf("%s: %v after %d guest commands", tc.req.Action, err, selected)
		}
	}
	if _, err := ExecuteForDisk(t.Context(), "fixture", id, "uuid", 1000, 1000, Request{Action: "list", Account: "personal"}); err == nil || selected != 1 {
		t.Fatalf("list left the guest helper: %v after %d commands", err, selected)
	}
	// Another space is refused before any disk I/O, as the command route
	// refuses it.
	opened := false
	oldMount := nativeMountedExt4At
	t.Cleanup(func() { nativeMountedExt4At = oldMount })
	nativeMountedExt4At = func(int, string) (string, error) { opened = true; return "uuid", nil }
	for _, action := range []string{"verify", "mkdir"} {
		_, err := ExecuteForDisk(t.Context(), "other", id, "uuid", 1000, 1000, Request{Action: action, Account: "personal", Agent: "codex"})
		if err == nil || !strings.Contains(err.Error(), `controller is scoped to space "fixture", not "other"`) || opened || selected != 1 {
			t.Fatalf("%s for another space: %v (disk read %t, %d guest commands)", action, err, opened, selected)
		}
	}
}

// The mount check reads the kernel's own entry for the opened directory. A
// mount that is not ext4, or a directory on the enclosing filesystem that is
// not itself the mountpoint, is refused before any device is opened.
func TestNativeMountCheckUsesTheOpenedMount(t *testing.T) {
	proc, err := unix.Open("/proc", nativeDirFlags, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(proc) }()
	var sx unix.Statx_t
	if err := unix.Statx(proc, "", unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, &sx); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	if entry, ok, err := findNativeMount(raw, sx.Mnt_id); err != nil || !ok || entry.point != "/proc" || entry.fstype != "proc" {
		t.Fatalf("/proc read as %+v (found %t, %v)", entry, ok, err)
	}
	for _, dir := range []string{"/proc", t.TempDir()} {
		fd, err := unix.Open(dir, nativeDirFlags, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = mountedExt4UUID(fd, dir)
		_ = unix.Close(fd)
		if !errors.Is(err, errNativeNotExt4) {
			t.Fatalf("%s: %v", dir, err)
		}
	}
}

// The mounted device is found by its kernel name in sysfs, never by the
// mount's source alias, and must be a block device with the mount's number.
func TestNativeMountCheckFindsTheDeviceThroughSysfs(t *testing.T) {
	base := t.TempDir()
	mount := filepath.Join(base, "with space")
	if err := os.Mkdir(mount, 0o700); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(mount, nativeDirFlags, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(fd) }()
	var sx unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, &sx); err != nil {
		t.Fatal(err)
	}
	sys, dev := filepath.Join(base, "sys"), filepath.Join(base, "dev")
	for _, dir := range []string{filepath.Join(sys, "7:3"), dev} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	oldInfo, oldSys, oldDev := nativeMountInfo, nativeSysBlockRoot, nativeDeviceRoot
	t.Cleanup(func() { nativeMountInfo, nativeSysBlockRoot, nativeDeviceRoot = oldInfo, oldSys, oldDev })
	nativeMountInfo, nativeSysBlockRoot, nativeDeviceRoot = filepath.Join(base, "mountinfo"), sys, dev
	escaped := strings.ReplaceAll(mount, " ", `\040`)
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	entry := func(fstype string) string {
		return fmt.Sprintf("1 1 0:1 / / rw - overlay overlay rw\n%d 1 7:3 / %s rw,noatime shared:5 - %s /dev/disk/by-label/alias rw\n", sx.Mnt_id, escaped, fstype)
	}
	write(filepath.Join(dev, "fake0"), "not a device")
	if err := os.Symlink(filepath.Join(dev, "fake0"), filepath.Join(dev, "linked0")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, fstype, uevent, want string
	}{
		{name: "ext3", fstype: "ext3", uevent: "DEVNAME=fake0\n", want: errNativeNotExt4.Error()},
		{name: "no sysfs entry", fstype: "ext4", want: "find account disk device"},
		{name: "no kernel name", fstype: "ext4", uevent: "MAJOR=7\nMINOR=3\n", want: "no usable kernel name"},
		{name: "escaping kernel name", fstype: "ext4", uevent: "DEVNAME=../mountinfo\n", want: "no usable kernel name"},
		{name: "not a block device", fstype: "ext4", uevent: "MAJOR=7\nMINOR=3\nDEVNAME=fake0\nDEVTYPE=disk\n", want: "does not match its mount"},
		{name: "a link", fstype: "ext4", uevent: "DEVNAME=linked0\n", want: "open account disk device"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(nativeMountInfo, entry(tc.fstype))
			uevent := filepath.Join(sys, "7:3", "uevent")
			_ = os.Remove(uevent)
			if tc.uevent != "" {
				write(uevent, tc.uevent)
			}
			if _, err := mountedExt4UUID(fd, mount); err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "by-label") {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// lateCancel is a context whose cancellation shows only in Err: its Done
// never fires, so a call's ready result is always what its select receives.
type lateCancel struct {
	context.Context
	canceled atomic.Bool
}

func (c *lateCancel) Done() <-chan struct{} { return nil }
func (c *lateCancel) Err() error {
	if c.canceled.Load() {
		return context.Canceled
	}
	return nil
}

// A context that ended by the time the result is ready discards the result,
// as the guest verifier's transport discards its identity; nothing is
// created.
func TestNativeResultAfterCancellationIsDiscarded(t *testing.T) {
	oldMount := nativeMountedExt4At
	t.Cleanup(func() { nativeMountedExt4At = oldMount })
	for _, action := range []string{"verify", "mkdir"} {
		t.Run(action, func(t *testing.T) {
			disk, root := parityDisk(t, nil)
			before := parityTree(t, disk)
			ctx := &lateCancel{Context: t.Context()}
			nativeMountedExt4At = func(int, string) (string, error) {
				ctx.canceled.Store(true)
				return "native-uuid", nil
			}
			result, err := executeNative(ctx, parityRequest(action, disk, root))
			if !errors.Is(err, context.Canceled) || result.UUID != "" {
				t.Fatalf("result %+v, err %v", result, err)
			}
			if after := parityTree(t, disk); !slices.Equal(before, after) {
				t.Fatalf("created after its caller left: %q -> %q", before, after)
			}
		})
	}
}

// A creation already under way ends before its call returns, even when the
// caller's context ends meanwhile; the leaf after it is not started.
func TestNativeMkdirFinishesWithinItsCall(t *testing.T) {
	disk, root := parityDisk(t, nil)
	oldMount, oldChown := nativeMountedExt4At, nativeChown
	t.Cleanup(func() { nativeMountedExt4At, nativeChown = oldMount, oldChown })
	nativeMountedExt4At = func(int, string) (string, error) { return "native-uuid", nil }
	entered, release := make(chan struct{}), make(chan struct{})
	var owned []string
	finished := false
	nativeChown = func(fd int, name string, uid, gid, flags int) error {
		owned = append(owned, name)
		if name == "personal" {
			close(entered)
			<-release
		}
		err := unix.Fchownat(fd, name, os.Getuid(), os.Getgid(), flags)
		finished = name == "personal"
		return err
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := executeNative(ctx, parityRequest("mkdir", disk, root))
		done <- err
	}()
	<-entered
	cancel()
	select {
	case err := <-done:
		t.Fatal("returned while its account creation was under way", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := <-done; !errors.Is(err, context.Canceled) || !finished || !slices.Equal(owned, []string{"personal"}) {
		t.Fatalf("err %v, account owned before return %t, ownership %q", err, finished, owned)
	}
	if info, err := os.Lstat(filepath.Join(root, "personal")); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatal("the account creation did not complete", info, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "personal", "codex")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a leaf was started after the caller left", err)
	}
}

// A superblock whose UUID was cleared (mkfs.ext4 -U clear) gives no identity,
// as blkid and findmnt report none; any other UUID is read as is.
func TestNativeExt4UUIDRefusesAClearedUUID(t *testing.T) {
	superblock := func(uuid [16]byte) *bytes.Reader {
		image := make([]byte, 2048)
		image[1024+0x38], image[1024+0x39] = 0x53, 0xEF
		copy(image[1024+0x68:], uuid[:])
		return bytes.NewReader(image)
	}
	if _, err := ext4UUID(superblock([16]byte{})); !errors.Is(err, errNativeNotExt4) {
		t.Fatal("a cleared UUID was accepted", err)
	}
	if got, err := ext4UUID(superblock([16]byte{0xde, 0xad, 15: 0x01})); err != nil || got != "dead0000-0000-0000-0000-000000000001" {
		t.Fatal(got, err)
	}
	mkfs, err := exec.LookPath("mkfs.ext4")
	if err != nil {
		t.Log("mkfs.ext4 unavailable: real images not checked")
		return
	}
	for _, tc := range []struct{ flag, want string }{{"clear", ""}, {"1b4e28ba-2fa1-11d2-883f-0016d3cca427", "1b4e28ba-2fa1-11d2-883f-0016d3cca427"}} {
		image := filepath.Join(t.TempDir(), "disk.img")
		if err := os.WriteFile(image, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(image, 8<<20); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.CommandContext(t.Context(), mkfs, "-q", "-F", "-U", tc.flag, image).CombinedOutput(); err != nil {
			t.Fatalf("mkfs.ext4: %v: %s", err, out)
		}
		f, err := os.Open(image)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ext4UUID(f)
		_ = f.Close()
		if tc.want == "" && !errors.Is(err, errNativeNotExt4) || tc.want != "" && (err != nil || got != tc.want) {
			t.Fatalf("-U %s: %q, %v", tc.flag, got, err)
		}
	}
}
