package container

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/leogr/yoloctl/internal/devcontainer"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// sharedFolders is what stands on the computer: /code is shared, /code/lib in it
// for reading only, and /other. The names stand below a temporary folder, and
// the test says which of the shares the VM has got.
type sharedFolders struct {
	t *testing.T
	// root is above the folders' names on the computer, and vm above their
	// places. The VM has other folders at those names.
	root, vm string
	shares   *spaceconfig.Config
	absent   map[string]bool
}

func newSharedFolders(t *testing.T) *sharedFolders {
	f := &sharedFolders{t: t, root: resolvedTempDir(t), vm: resolvedTempDir(t), absent: map[string]bool{}}
	place := vmapi.SharePlace
	t.Cleanup(func() { vmapi.SharePlace = place })
	vmapi.SharePlace = func(share string) string { return f.vm + strings.TrimPrefix(share, f.root) }
	f.shares = &spaceconfig.Config{Mounts: []spaceconfig.Mount{
		{Source: f.root + "/code", Writable: true}, {Source: f.root + "/code/lib"}, {Source: f.root + "/other", Writable: true},
	}}
	for _, folder := range []string{"/code/app", "/code/real", "/code/lib/x", "/other/x", "/private/app"} {
		f.do(os.MkdirAll(f.vm+folder, 0o755))
		f.do(os.WriteFile(f.vm+folder+"/name", []byte(folder), 0o644))
		f.do(os.MkdirAll(f.root+folder, 0o755))
		f.do(os.WriteFile(f.root+folder+"/name", []byte("the VM's own"), 0o644))
	}
	real := isMounted
	t.Cleanup(func() { isMounted = real })
	isMounted = func(_ context.Context, fd int) (bool, error) {
		path, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd))
		f.do(err)
		return !f.absent[strings.TrimPrefix(path, f.vm)], nil
	}
	return f
}

func (f *sharedFolders) do(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

// link replaces name by a symlink. A target that begins with ROOT is absolute.
func (f *sharedFolders) link(name, target string) {
	f.t.Helper()
	f.do(os.RemoveAll(f.vm + name))
	f.do(os.Symlink(strings.Replace(target, "ROOT", f.root, 1), f.vm+name))
}

// opened returns which folder a box gets that works in folder, or why it gets
// none, without the temporary folder's name.
func (f *sharedFolders) opened(folder string) string {
	f.t.Helper()
	fd, _, err := openFolder(f.t.Context(), f.shares, f.root+folder)
	if err != nil {
		var refused *FolderError
		if !errors.As(err, &refused) {
			f.t.Fatalf("%s: %v", folder, err)
		}
		what := "gone " + refused.Path
		if refused.Link != "" {
			what = "link " + refused.Link + " to " + refused.Target + " out of " + refused.Share
		}
		if refused.NotLive {
			what = "not mounted " + refused.Share
		}
		return strings.ReplaceAll(what, f.root, "")
	}
	defer func() { _ = unix.Close(fd) }()
	return f.shown(fd)
}

// shown reads through what was opened, not through a path.
func (f *sharedFolders) shown(fd int) string {
	f.t.Helper()
	name, err := os.ReadFile(fmt.Sprintf("/proc/self/fd/%d/name", fd))
	if errors.Is(err, unix.ENOTDIR) {
		name, err = os.ReadFile(fmt.Sprintf("/proc/self/fd/%d", fd))
	}
	f.do(err)
	return string(name)
}

// The numbers are the rows of the design's table: what stands on the computer,
// and which folder the box then gets.
func TestWhichFolderABoxGets(t *testing.T) {
	for _, test := range []struct {
		row, folder string
		change      func(f *sharedFolders)
		want        string
	}{
		{"1 a real folder", "/code/app", nil, "/code/app"},
		{"1 the share itself", "/code", func(f *sharedFolders) { f.do(os.WriteFile(f.vm+"/code/name", []byte("the share"), 0o644)) }, "the share"},
		{"2 moved away, a new one in its place", "/code/app", func(f *sharedFolders) {
			f.do(os.Rename(f.vm+"/code/app", f.vm+"/code/old"))
			f.do(os.Mkdir(f.vm+"/code/app", 0o755))
			f.do(os.WriteFile(f.vm+"/code/app/name", []byte("new"), 0o644))
		}, "new"},
		{"4 a relative symlink inside the share", "/code/app", func(f *sharedFolders) { f.link("/code/app", "real") }, "/code/real"},
		{"5 an absolute one, inside", "/code/app", func(f *sharedFolders) { f.link("/code/app", "ROOT/code/real") }, "link /code/app to /code/real out of /code"},
		{"6 into another share", "/code/app", func(f *sharedFolders) { f.link("/code/app", "ROOT/other/x") }, "link /code/app to /other/x out of /code"},
		{"6 the same, relative", "/code/app", func(f *sharedFolders) { f.link("/code/app", "../other/x") }, "link /code/app to /other/x out of /code"},
		{"7 out of all shares", "/code/app", func(f *sharedFolders) { f.link("/code/app", "ROOT/private/app") }, "link /code/app to /private/app out of /code"},
		{"7 out and back in", "/code/app", func(f *sharedFolders) { f.link("/code/app", "../code/real") }, "link /code/app to /code/real out of /code"},
		{"7 to nothing", "/code/app", func(f *sharedFolders) { f.link("/code/app", "nowhere") }, "gone /code/nowhere"},
		{"7 in a circle", "/code/app", func(f *sharedFolders) { f.link("/code/app", "app") }, "link /code/app to /code/app out of /code"},
		{"8 further up, relative", "/code/up/app", func(f *sharedFolders) {
			f.link("/code/up", ".")
		}, "/code/app"},
		{"8 further up, absolute", "/code/up/app", func(f *sharedFolders) { f.link("/code/up", "ROOT/private") }, "link /code/up to /private out of /code"},
		{"8 a good one, then one that leads out", "/code/up/app", func(f *sharedFolders) {
			f.link("/code/up", ".")
			f.link("/code/app", "ROOT/private/app")
		}, "link /code/up/app to /private/app out of /code"},
		{"10 a file", "/code/app/name", nil, "/code/app"},
		{"10 a file replaced by a new one", "/code/app/name", func(f *sharedFolders) {
			f.do(os.WriteFile(f.vm+"/code/app/new", []byte("new"), 0o644))
			f.do(os.Rename(f.vm+"/code/app/new", f.vm+"/code/app/name"))
		}, "new"},
		{"15 a relative symlink into the share inside", "/code/app", func(f *sharedFolders) { f.link("/code/app", "lib/x") }, "/code/lib/x"},
		{"17 the box's own share isn't mounted", "/code/app", func(f *sharedFolders) { f.absent["/code"] = true }, "not mounted /code"},
		{"17 nor is it there", "/other/x", func(f *sharedFolders) { f.do(os.RemoveAll(f.vm + "/other")) }, "not mounted /other"},
		{"17 a symlink in the share's place", "/other/x", func(f *sharedFolders) { f.link("/other", "ROOT/private") }, "not mounted /other"},
		{"18 the share inside isn't mounted", "/code/app", func(f *sharedFolders) { f.absent["/code/lib"] = true }, "not mounted /code/lib"},
		{"18 nor is it there", "/code/app", func(f *sharedFolders) { f.do(os.RemoveAll(f.vm + "/code/lib")) }, "not mounted /code/lib"},
		{"18 the box is on the share inside, the one around it isn't asked", "/code/lib/x", func(f *sharedFolders) { f.absent["/code"] = true }, "/code/lib/x"},
		{"18 another share isn't asked", "/code/app", func(f *sharedFolders) { f.absent["/other"] = true }, "/code/app"},
		{"19 the folder is gone", "/code/app", func(f *sharedFolders) { f.do(os.RemoveAll(f.vm + "/code/app")) }, "gone /code/app"},
		{"19 a file is gone", "/code/app/name", func(f *sharedFolders) { f.do(os.Remove(f.vm + "/code/app/name")) }, "gone /code/app/name"},
		{"19 a file where a folder was", "/code/app/name/x", nil, "gone /code/app/name/x"},
	} {
		t.Run(test.row, func(t *testing.T) {
			f := newSharedFolders(t)
			if test.change != nil {
				test.change(f)
			}
			if got := f.opened(test.folder); got != test.want {
				t.Errorf("the box gets %q, want %q", got, test.want)
			}
			if err := checkFolder(t.Context(), f.shares, f.root+test.folder, false); (err != nil) != strings.Contains(test.want, " /") {
				t.Errorf("asked beforehand: %v", err)
			}
		})
	}
	if _, _, err := openFolder(t.Context(), newSharedFolders(t).shares, "/not/shared"); err == nil || errors.As(err, new(*FolderError)) {
		t.Errorf("a folder that isn't shared: %v", err)
	}
}

// The ports of a box come from a devcontainer.json that is opened like its folders.
func TestDevcontainerBehindASymlink(t *testing.T) {
	const beside = 3000
	for name, test := range map[string]struct {
		change func(f *sharedFolders)
		port   int
	}{
		"its folder, inside the share": {func(f *sharedFolders) { f.link("/code/app/.devcontainer", "../real/.devcontainer") }, 5173},
		"the file, inside the share": {func(f *sharedFolders) {
			f.link("/code/app/.devcontainer.json", "../real/.devcontainer/devcontainer.json")
		}, 5173},
		"the box's folder, inside the share": {func(f *sharedFolders) { f.link("/code/app", "real") }, 5173},
		"an absolute one":                    {func(f *sharedFolders) { f.link("/code/app/.devcontainer", "ROOT/code/real/.devcontainer") }, beside},
		"out of the share":                   {func(f *sharedFolders) { f.link("/code/app/.devcontainer", "../../other/x/.devcontainer") }, beside},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSharedFolders(t)
			for file, port := range map[string]int{"/code/app/.devcontainer.json": beside, "/code/real/.devcontainer/devcontainer.json": 5173, "/other/x/.devcontainer/devcontainer.json": 6666} {
				f.do(os.MkdirAll(filepath.Dir(f.vm+file), 0o755))
				f.do(os.WriteFile(f.vm+file, fmt.Appendf(nil, `{"forwardPorts": [%d]}`, port), 0o644))
			}
			test.change(f)
			got, err := devcontainer.FindForWorkdir(func(rel string) ([]byte, error) {
				return readFile(t.Context(), f.shares, f.root+"/code/app/"+rel)
			})
			if err != nil || got == nil || len(got.ForwardPorts) != 1 || got.ForwardPorts[0].Published != test.port {
				t.Errorf("%+v, %v, want port %d", got, err, test.port)
			}
		})
	}
}

// Rows 22 and 23: what was opened is what the box gets, also when the folder's
// name leads elsewhere before the mount.
func TestWhatWasOpenedIsWhatTheBoxGets(t *testing.T) {
	f := newSharedFolders(t)
	fd, _, err := openFolder(f.t.Context(), f.shares, f.root+"/code/app")
	f.do(err)
	defer func() { _ = unix.Close(fd) }()
	f.do(os.Rename(f.vm+"/code/app", f.vm+"/code/moved"))
	f.do(os.Symlink(f.root+"/private/app", f.vm+"/code/app"))
	if got := f.shown(fd); got != "/code/app" {
		t.Errorf("after the swap the box gets %s", got)
	}
	if got := f.opened("/code/app"); got != "link /code/app to /private/app out of /code" {
		t.Errorf("the next start: %s", got)
	}
}

// Row 21: only a new box's workdir is made, below its share and through no way out.
func TestMakeFolderStaysInTheShare(t *testing.T) {
	f := newSharedFolders(t)
	f.link("/code/out", "ROOT/private")
	f.link("/code/in", "real")
	for range 2 { // one that is there is fine
		f.do(makeFolder(t.Context(), f.shares, f.root+"/code/new/deep"))
	}
	f.do(makeFolder(t.Context(), f.shares, f.root+"/code/in/new"))
	for _, made := range []string{"/code/new/deep", "/code/real/new"} {
		if st, err := os.Lstat(f.vm + made); err != nil || !st.IsDir() {
			t.Errorf("%s was not made: %v", made, err)
		}
	}
	f.absent["/other"] = true
	for folder, kept := range map[string]string{"/code/out/new": "/private/new", "/other/new": "/other/new", "/private/new": "/private/new"} {
		if err := makeFolder(t.Context(), f.shares, f.root+folder); err == nil {
			t.Errorf("%s was made", folder)
		}
		if _, err := os.Lstat(f.vm + kept); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is there: %v", kept, err)
		}
	}
}

// A share that never answers properly holds a command only until its caller ends it.
func TestAskingAgainEndsWithTheCommand(t *testing.T) {
	for _, never := range []error{unix.EINTR, unix.EAGAIN} {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		err := again(ctx, func() error {
			if calls++; calls == 1000 {
				cancel()
			}
			return never
		})
		if calls != 1000 || !errors.Is(err, context.Canceled) {
			t.Errorf("%v: ended after %d calls: %v", never, calls, err)
		}
	}
	// Where nobody can end it, the fail-safe does.
	failSafe := openingFailSafe
	t.Cleanup(func() { openingFailSafe = failSafe })
	openingFailSafe = time.Millisecond
	if err := again(OutlivesClient(t.Context()), func() error { return unix.EAGAIN }); !errors.Is(err, errStillDisturbed) {
		t.Errorf("a setup without a client: %v", err)
	}
	if err := again(OutlivesClient(t.Context()), func() error { return unix.ENOENT }); !errors.Is(err, unix.ENOENT) {
		t.Errorf("a setup without a client, at once: %v", err)
	}
	// One more answer counts, whoever has ended the command meanwhile.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := again(ctx, func() error { return nil }); err != nil {
		t.Error(err)
	}
	f := newSharedFolders(t)
	isMounted = func(ctx context.Context, _ int) (bool, error) { return ctx.Err() == nil, nil }
	if err := checkFolder(ctx, f.shares, f.root+"/code/app", true); !errors.Is(err, context.Canceled) {
		t.Errorf("a command that was ended says: %v", err)
	}
	isMounted = func(context.Context, int) (bool, error) { return false, errStillDisturbed }
	if err := checkFolder(t.Context(), f.shares, f.root+"/code/app", true); !errors.Is(err, errStillDisturbed) || errors.As(err, new(*FolderError)) {
		t.Errorf("a share whose root never answers: %v", err)
	}
}

// A box can get a single file, but it can't work in one.
func TestAFileIsNoWorkdir(t *testing.T) {
	f := newSharedFolders(t)
	file := f.root + "/code/app/name"
	if err := errors.Join(checkFolder(t.Context(), f.shares, file, false), checkFolder(t.Context(), f.shares, f.root+"/code/app", true)); err != nil {
		t.Error(err)
	}
	var refused *FolderError
	if err := checkFolder(t.Context(), f.shares, file, true); !errors.As(err, &refused) || *refused != (FolderError{Path: file, File: true}) {
		t.Errorf("a file as the workdir: %v", err)
	}
}

// A box that runs holds its folder: it still opens after it is gone on the
// computer, and only the look at what was opened says so.
func TestAFolderThatABoxStillHoldsIsGone(t *testing.T) {
	f := newSharedFolders(t)
	real := statx
	t.Cleanup(func() { statx = real })
	for _, test := range []struct {
		folder  string
		failure error
		want    FolderError
	}{
		{"/code/app", unix.ENOENT, FolderError{Path: f.root + "/code/app"}},
		{"/code/app/name", unix.ENOENT, FolderError{Path: f.root + "/code/app/name"}},
		{"/code/lib", unix.ENOENT, FolderError{Path: f.root + "/code/lib", Share: f.root + "/code/lib", NotLive: true}},
		{"/code/app", unix.EIO, FolderError{}},
		{"/code/app", context.Canceled, FolderError{}},
	} {
		statx = func(ctx context.Context, fd int) (unix.Statx_t, error) {
			if path, _ := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd)); path == f.vm+test.folder {
				return unix.Statx_t{}, test.failure
			}
			return real(ctx, fd)
		}
		for _, dir := range []bool{true, false} {
			err := checkFolder(t.Context(), f.shares, f.root+test.folder, dir)
			if want := (FolderError{}); test.want == want {
				if !errors.Is(err, test.failure) || errors.As(err, new(*FolderError)) {
					t.Errorf("%s, %v, dir %v: %v", test.folder, test.failure, dir, err)
				}
				continue
			}
			var refused *FolderError
			if !errors.As(err, &refused) || *refused != test.want {
				t.Errorf("%s, %v, dir %v: %v", test.folder, test.failure, dir, err)
			}
		}
	}
}

func TestIsMounted(t *testing.T) {
	for path, want := range map[string]bool{"/proc": true, "/proc/self": false, resolvedTempDir(t): false} {
		fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := isMounted(t.Context(), fd); got != want || err != nil {
			t.Errorf("%s is the root of a mount: %v, %v", path, got, err)
		}
		_ = unix.Close(fd)
	}
}

func TestMakePlaceIsAFolderOrAFile(t *testing.T) {
	root := filepath.Join(t.TempDir(), "lower")
	for _, folder := range []bool{true, false} {
		place := filepath.Join(root, fmt.Sprint(folder), "home", "me", "notes")
		if err := makePlace(place, folder); err != nil {
			t.Fatal(err)
		}
		if st, err := os.Lstat(place); err != nil || st.IsDir() != folder || st.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s: %v, %v", place, st, err)
		}
	}
}

// The program's first thread never ends, so a copy's mounts would stay with it.
func TestACopyNeverRunsOnTheFirstThread(t *testing.T) {
	err := fromFirstThread(func() error {
		return onOwnThread(func() error {
			if unix.Gettid() == unix.Getpid() {
				return errors.New("on the first thread")
			}
			return nil
		})
	})
	if err != nil {
		t.Error(err)
	}
}

// fromFirstThread calls do on the program's first thread. With one processor, a
// goroutine that do starts and waits for runs there too.
func fromFirstThread(do func() error) error {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	done, release := make(chan error), make(chan struct{})
	defer close(release)
	var try func()
	try = func() {
		runtime.LockOSThread()
		first := unix.Gettid() == unix.Getpid()
		if !first {
			// The first thread may be the one that waits for the next timer. A
			// timer that ends sooner makes it free again.
			time.Sleep(time.Microsecond)
			go try() // this thread is held, so the next try gets another one
			<-release
		}
		runtime.UnlockOSThread()
		if first {
			done <- do()
		}
	}
	go try()
	return <-done
}
