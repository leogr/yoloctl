package container

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/leogr/yoloctl/internal/spaceconfig"
)

const realMountsEnv = "YOLOCTL_TEST_REAL_MOUNTS"

// These mounts are real, so the test needs root, as in a space's VM. It runs
// again as a process with mounts of its own and touches nothing outside them.
func TestPlacesWithRealMounts(t *testing.T) {
	if os.Getenv(realMountsEnv) != "" {
		testRealPlaces(t)
		return
	}
	if os.Getuid() != 0 {
		t.Skip("mounting needs root")
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPlacesWithRealMounts$", "-test.v")
	cmd.Env = append(os.Environ(), realMountsEnv+"=1", "XDG_CONFIG_HOME="+t.TempDir())
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNS}
	out, err := cmd.CombinedOutput()
	if errors.Is(err, syscall.EPERM) {
		t.Skip("this root may not mount")
	}
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func testRealPlaces(t *testing.T) {
	ok := func(what string, err error) bool {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v", what, err)
		}
		return err == nil
	}
	const code, app, lib, file = "/run/code", "/run/code/app", "/run/code/app/lib", "/run/code/file"
	shares := &spaceconfig.Config{Name: "work", DefaultAccount: "me", AccountDiskID: strings.Repeat("0", 31) + "1", DefaultWorkdir: code, Mounts: []spaceconfig.Mount{{Source: code, Writable: true}, {Source: lib}}}
	at := shares.GuestPath
	// /run is shared, as in Lima's VM. The VM has a folder of its own at the
	// share's name.
	if !ok("private root", unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, "")) ||
		!ok("own /run", unix.Mount("test", "/run", "tmpfs", 0, "")) ||
		!ok("shared /run", unix.Mount("", "/run", "", unix.MS_SHARED, "")) ||
		!ok("own /mnt", unix.Mount("test", "/mnt", "tmpfs", 0, "")) ||
		!ok("the VM's own folder", errors.Join(os.MkdirAll(lib, 0o755), os.WriteFile(app+"/a", []byte("the VM's own"), 0o644))) ||
		!ok("share's folder", os.MkdirAll(at(code), 0o755)) ||
		!ok("settings", shares.Save()) {
		return
	}
	c := &Client{env: "work"}
	places := []Place{{Folder: app, box: "web", number: 0}, {Folder: file, box: "web", number: 1}}
	never := func() error { t.Error("started without its share"); return nil }
	notMounted := func(share string) {
		t.Helper()
		var refused *FolderError
		if err := c.withPlaces(t.Context(), places, never); !errors.As(err, &refused) || !refused.NotLive || refused.Share != share {
			t.Errorf("without %s: %v", share, err)
		}
	}
	notMounted(code) // row 17: a folder of the VM lies there
	if !ok("share", unix.Mount("code", at(code), "tmpfs", 0, "")) || !ok("inner share's folder", os.MkdirAll(at(lib), 0o755)) {
		return
	}
	notMounted(lib) // row 18
	if !ok("inner share", unix.Mount("lib", at(lib), "tmpfs", 0, "")) ||
		!ok("file", os.WriteFile(at(app)+"/a", []byte("app"), 0o644)) ||
		!ok("inner file", os.WriteFile(at(lib)+"/b", []byte("lib"), 0o644)) ||
		!ok("single file", os.WriteFile(at(file), []byte("single"), 0o644)) ||
		!ok("only for reading", unix.Mount("", at(lib), "", unix.MS_REMOUNT|unix.MS_BIND|unix.MS_RDONLY, "")) ||
		!ok("box's folder", os.MkdirAll("/run/box", 0o755)) {
		return
	}
	reads := func(when, path, want string) {
		t.Helper()
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s: %s = %q, %v", when, path, got, err)
		}
	}
	// Nothing is left, and the person's folders are as they were.
	empty := func(when string) {
		t.Helper()
		if left, err := os.ReadDir(filepath.Join(placesRoot, "web")); err != nil || len(left) != 0 {
			t.Errorf("%s: left %v, %v", when, left, err)
		}
		if mounts, err := os.ReadFile("/proc/self/mountinfo"); err != nil || strings.Contains(string(mounts), placesRoot) {
			t.Errorf("%s: a mount is left: %v\n%s", when, err, mounts)
		}
		reads(when, at(app)+"/a", "app")
		reads(when, at(lib)+"/b", "lib")
	}

	// The box: a mount world of its own that follows /run, as nerdctl gives it.
	create, started, check, checked := make(chan struct{}), make(chan error), make(chan struct{}), make(chan struct{})
	box := func() error {
		defer close(checked)
		<-create
		err := unix.Unshare(unix.CLONE_NEWNS)
		if err == nil { // it follows, and sends nothing back
			err = unix.Mount("", "/", "", unix.MS_REC|unix.MS_SLAVE, "")
		}
		if err == nil {
			err = unix.Mount(places[0].path(), "/run/box", "", unix.MS_BIND|unix.MS_REC, "")
		}
		started <- err
		<-check
		reads("running box after the clearing", "/run/box/a", "app")
		reads("running box after the clearing", "/run/box/lib/b", "lib")
		ok("the box writes in its folder", os.WriteFile("/run/box/new", nil, 0o644))
		if err := os.WriteFile("/run/box/lib/new", nil, 0o644); !errors.Is(err, unix.EROFS) { // row 14
			t.Errorf("the box writes in the read-only share: %v", err)
		}
		return nil
	}
	go func() { _ = onOwnThread(box) }()
	if !ok("start", c.withPlaces(t.Context(), places, func() error {
		reads("start", places[0].path()+"/a", "app")
		reads("start", places[0].path()+"/lib/b", "lib")
		reads("start", places[1].path(), "single")
		close(create)
		return <-started
	})) {
		return
	}
	empty("after a start")
	close(check)
	<-checked

	// A start that was cut off left its disk.
	ok("cut-off start", mountPlaces(t.Context(), "work", places, nil))
	ok("start after it", c.withPlaces(t.Context(), places[:1], func() error {
		reads("start after a cut-off one", places[0].path()+"/lib/b", "lib")
		return nil
	}))
	empty("after a cut-off start")

	// The same, but the old disk can't be cleared and shows a folder that has been
	// moved away since. The new start lies on top of it.
	const second = "/run/code/second"
	ok("second folder", errors.Join(os.Mkdir(at(second), 0o755), os.WriteFile(at(second)+"/a", []byte("old"), 0o644)))
	again := []Place{{Folder: second, box: "web"}}
	ok("cut-off start of the second folder", mountPlaces(t.Context(), "work", again, nil))
	ok("a new second folder", errors.Join(os.Rename(at(second), at(code)+"/old"), os.Mkdir(at(second), 0o755), os.WriteFile(at(second)+"/a", []byte("new"), 0o644)))
	reads("the old disk", again[0].path()+"/a", "old")
	ClearPlacesFn = func(string) error { return unix.EBUSY }
	ok("start on top of the old disk", c.withPlaces(t.Context(), again, func() error {
		reads("start on top of the old disk", again[0].path()+"/a", "new")
		return nil
	}))
	ClearPlacesFn = clearPlaces
	ok("clearing both", clearPlaces("web"))
	empty("after both disks")
	reads("after both disks", at(code)+"/old/a", "old")
	reads("after both disks", at(second)+"/a", "new")

	// A copy beside a start sees its own places only.
	ok("start with a copy beside it", c.withPlaces(t.Context(), places[:1], func() error {
		err := fromFirstThread(func() error {
			return withOwnMounts(func() error {
				if err := mountPlaces(t.Context(), "work", places[1:], nil); err != nil {
					return err
				}
				reads("copy", places[1].path(), "single")
				if _, err := os.Lstat(places[0].path()); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("the copy sees the start's place: %v", err)
				}
				return nil
			})
		})
		reads("start after the copy", places[0].path()+"/lib/b", "lib")
		if _, err := os.Lstat(places[1].path()); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the copy's place is in the start's world: %v", err)
		}
		return err
	}))
	empty("after a copy")

	// Row 23: the name leads elsewhere by the time of the mount.
	opened, isDir, err := openFolder(t.Context(), shares, app)
	if !ok("open", err) || !ok("move", os.Rename(at(app), at(code)+"/moved")) || !ok("link", os.Symlink("/run/box", at(app))) {
		return
	}
	ok("disk", errors.Join(os.MkdirAll("/run/disk", 0o700), unix.Mount("disk", "/run/disk", "tmpfs", 0, ""), unix.Mount("", "/run/disk", "", unix.MS_PRIVATE, "")))
	ok("mount after the swap", mountOpened(opened, isDir, "/run/disk/place"))
	_ = unix.Close(opened)
	reads("after the swap", "/run/disk/place/a", "app")
	reads("after the swap", "/run/disk/place/lib/b", "lib")
	ok("clear it", unix.Unmount("/run/disk", unix.MNT_DETACH))

	// The next start refuses the link. The inner share went with its folder.
	shares.Mounts = shares.Mounts[:1]
	ok("settings", shares.Save())
	var refused *FolderError
	if err := c.withPlaces(t.Context(), places, never); !errors.As(err, &refused) || refused.Link != app || refused.Target != "/run/box" {
		t.Errorf("a link: %v", err)
	}
	if left, err := os.ReadDir(filepath.Join(placesRoot, "web")); err != nil || len(left) != 0 {
		t.Errorf("after a refusal: left %v, %v", left, err)
	}
}
