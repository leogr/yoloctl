package container

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// inShare follows a link only while it stays below the opened share: a
// relative one. Every absolute link is refused, and so is every way out.
const inShare = unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS

// again repeats a call that a signal cut off, as a shared folder's file system
// reports it, or that a rename elsewhere disturbed, as the kernel reports it. It
// ends with the command that asked, or where nobody can end that, after the
// fail-safe.
func again(ctx context.Context, call func() error) error {
	var end time.Time
	for {
		err := call()
		if !errors.Is(err, unix.EINTR) && !errors.Is(err, unix.EAGAIN) {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if ctx.Value(outlivesClientKey{}) == nil {
			continue
		}
		if now := time.Now(); end.IsZero() {
			end = now.Add(openingFailSafe)
		} else if now.After(end) {
			return errStillDisturbed
		}
	}
}

func openAt(ctx context.Context, above int, path string, resolve uint64) (fd int, err error) {
	err = again(ctx, func() error {
		fd, err = unix.Openat2(above, path, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: resolve})
		return err
	})
	return fd, err
}

// statx asks what fd is. Tests replace it.
var statx = func(ctx context.Context, fd int) (st unix.Statx_t, err error) {
	err = again(ctx, func() error { return unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_TYPE, &st) })
	return st, err
}

// isMounted reports whether fd is the root of a mount. A share that the VM did
// not get is an ordinary folder there, or nothing. Tests replace it.
var isMounted = func(ctx context.Context, fd int) (bool, error) {
	st, err := statx(ctx, fd)
	return err == nil && st.Attributes&unix.STATX_ATTR_MOUNT_ROOT != 0, err
}

// openShare opens the share that folder lies in. The share, and every share
// inside it, has to be mounted: a missing one would leave a folder of the VM,
// or of the outer share, in its place.
func openShare(ctx context.Context, shares *spaceconfig.Config, folder string) (int, string, error) {
	grant, ok := shares.GrantFor(folder)
	if !ok {
		return -1, "", fmt.Errorf("%s is not under any mount grant of its space", folder)
	}
	share := filepath.Clean(grant.Source)
	notLive := func(source string, err error) error {
		if ctx.Err() != nil {
			return ctx.Err() // nobody has an answer from the share
		}
		if errors.Is(err, errStillDisturbed) {
			return fmt.Errorf("open %s: %w", source, err)
		}
		return &FolderError{Path: folder, Share: filepath.Clean(source), NotLive: true}
	}
	root, err := openAt(ctx, unix.AT_FDCWD, shares.GuestPath(share), unix.RESOLVE_NO_SYMLINKS)
	if err != nil {
		return -1, "", notLive(share, err)
	}
	for _, m := range shares.Mounts {
		rel, err := filepath.Rel(share, m.Source)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		fd, err := openAt(ctx, root, rel, unix.RESOLVE_BENEATH|unix.RESOLVE_NO_SYMLINKS)
		live := false
		if err == nil {
			live, err = isMounted(ctx, fd)
			_ = unix.Close(fd)
		}
		if !live {
			_ = unix.Close(root)
			return -1, "", notLive(m.Source, err)
		}
	}
	return root, share, nil
}

// openFolder opens folder once, below its share, and reports whether it is a
// directory. The caller uses only what it returns, never the path again.
func openFolder(ctx context.Context, shares *spaceconfig.Config, folder string) (int, bool, error) {
	root, share, err := openShare(ctx, shares, folder)
	if err != nil {
		return -1, false, err
	}
	defer func() { _ = unix.Close(root) }()
	fd, err := openAt(ctx, root, below(share, folder), inShare)
	if err != nil {
		return -1, false, refusal(ctx, root, share, folder, err)
	}
	// A folder that is gone on the computer can still open here, as seen with a
	// box running in it. This question then says that it is gone.
	st, err := statx(ctx, fd)
	if err == nil {
		return fd, st.Mode&unix.S_IFMT == unix.S_IFDIR, nil
	}
	_ = unix.Close(fd)
	switch {
	case !errors.Is(err, unix.ENOENT):
		return -1, false, fmt.Errorf("open %s: %w", folder, err)
	case filepath.Clean(folder) == share:
		return -1, false, &FolderError{Path: folder, Share: share, NotLive: true}
	}
	return -1, false, &FolderError{Path: folder}
}

// below is folder as a path from share, which holds it.
func below(share, folder string) string {
	return filepath.Join(".", strings.TrimPrefix(filepath.Clean(folder), share))
}

// refusal says what is in the way of folder. The kernel tells only the kind of
// failure, so the one link is read here, for the message alone.
func refusal(ctx context.Context, root int, share, folder string, cause error) error {
	missing := errors.Is(cause, unix.ENOENT) || errors.Is(cause, unix.ENOTDIR)
	if !missing && !errors.Is(cause, unix.EXDEV) && !errors.Is(cause, unix.ELOOP) {
		return fmt.Errorf("open %s: %w", folder, cause)
	}
	path := share
	for name := range strings.SplitSeq(below(share, folder), "/") {
		path = filepath.Join(path, name)
		if fd, err := openAt(ctx, root, below(share, path), inShare); err == nil {
			_ = unix.Close(fd)
			continue
		}
		target := linkBelow(ctx, root, below(share, path))
		if target == "" {
			break
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
			if missing && strings.HasPrefix(target, strings.TrimSuffix(share, "/")+"/") {
				return &FolderError{Path: target} // the link is fine, its folder is gone
			}
		}
		return &FolderError{Path: folder, Link: path, Target: target, Share: share}
	}
	return &FolderError{Path: folder}
}

// linkBelow reads the link at path, whose parent folder opens, or returns "".
func linkBelow(ctx context.Context, root int, path string) string {
	above, err := openAt(ctx, root, filepath.Dir(path), inShare)
	if err != nil {
		return ""
	}
	defer func() { _ = unix.Close(above) }()
	target, n := make([]byte, unix.PathMax), 0
	err = again(ctx, func() error {
		n, err = unix.Readlinkat(above, filepath.Base(path), target)
		return err
	})
	if err != nil {
		return ""
	}
	return string(target[:n])
}

// checkFolder asks what mountPlaces will. With dir, a file in the folder's
// place is no folder.
func checkFolder(ctx context.Context, shares *spaceconfig.Config, folder string, dir bool) error {
	fd, isDir, err := openFolder(ctx, shares, folder)
	if err != nil {
		return err
	}
	_ = unix.Close(fd)
	if dir && !isDir {
		return &FolderError{Path: folder, File: true}
	}
	return nil
}

// readFile reads a file as openFolder opens it.
func readFile(ctx context.Context, shares *spaceconfig.Config, name string) ([]byte, error) {
	fd, _, err := openFolder(ctx, shares, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(fd) }()
	return os.ReadFile(fmt.Sprintf("/proc/self/fd/%d", fd))
}

// makeFolder makes a new box's workdir, and what is missing above it, below its
// share.
func makeFolder(ctx context.Context, shares *spaceconfig.Config, folder string) error {
	root, share, err := openShare(ctx, shares, folder)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(root) }()
	fd, err := makeBelow(ctx, root, below(share, folder))
	if err != nil {
		return fmt.Errorf("create workdir %s: %w", folder, err)
	}
	return unix.Close(fd)
}

func makeBelow(ctx context.Context, root int, path string) (int, error) {
	fd, err := openAt(ctx, root, path, inShare)
	if path == "." || !errors.Is(err, unix.ENOENT) {
		return fd, err
	}
	above, err := makeBelow(ctx, root, filepath.Dir(path))
	if err != nil {
		return -1, err
	}
	err = again(ctx, func() error { return unix.Mkdirat(above, filepath.Base(path), 0o755) })
	_ = unix.Close(above)
	if err != nil && !errors.Is(err, unix.EEXIST) {
		return -1, err
	}
	return openAt(ctx, root, path, inShare)
}

// mountPlaces mounts the folder of each place, all of one box, on a memory disk
// of their own. A place that spare names may stay without its folder.
func mountPlaces(ctx context.Context, space string, places []Place, spare func(Place) bool) error {
	shares, err := spaceconfig.Load(space)
	if err != nil {
		return err
	}
	box := places[0].box
	disk := filepath.Join(placesRoot, box)
	if err := os.MkdirAll(disk, 0o700); err != nil {
		return err
	}
	// A start that was cut off leaves its disk. If it stays, the new one hides it.
	_ = ClearPlacesFn(box)
	if err := unix.Mount("yoloctl-mounts", disk, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "mode=0700"); err != nil {
		return &os.PathError{Op: "mount", Path: disk, Err: err}
	}
	// Linux makes every mount below a shared one shared too, and /run is shared
	// in Lima's VM.
	if err := unix.Mount("", disk, "", unix.MS_PRIVATE, ""); err != nil {
		return &os.PathError{Op: "make private", Path: disk, Err: err}
	}
	for _, place := range places {
		opened, isDir, err := openFolder(ctx, shares, place.Folder)
		if err == nil {
			if err = mountOpened(opened, isDir, place.path()); err != nil {
				err = fmt.Errorf("mount %s: %w", place.Folder, err)
			}
			_ = unix.Close(opened)
		}
		if err != nil && (spare == nil || !spare(place)) {
			return err
		}
	}
	return nil
}

// mountOpened mounts exactly what was opened, with the shares inside it, at
// place.
func mountOpened(opened int, isDir bool, place string) error {
	tree, err := unix.OpenTree(opened, "", unix.AT_EMPTY_PATH|unix.AT_RECURSIVE|unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC)
	if err != nil {
		return os.NewSyscallError("open_tree", err)
	}
	defer func() { _ = unix.Close(tree) }()
	// Before it is put in place: otherwise clearing the place would also take a
	// share inside the folder out of the VM.
	if err := unix.MountSetattr(tree, "", unix.AT_EMPTY_PATH|unix.AT_RECURSIVE, &unix.MountAttr{Propagation: unix.MS_PRIVATE}); err != nil {
		return os.NewSyscallError("mount_setattr", err)
	}
	if err := makePlace(place, isDir); err != nil {
		return err
	}
	return os.NewSyscallError("move_mount", unix.MoveMount(tree, "", unix.AT_FDCWD, place, unix.MOVE_MOUNT_F_EMPTY_PATH))
}

// makePlace makes the empty folder or file that place is mounted on.
func makePlace(place string, folder bool) error {
	if err := os.MkdirAll(filepath.Dir(place), 0o700); err != nil {
		return err
	}
	if folder {
		return os.Mkdir(place, 0o700)
	}
	return os.WriteFile(place, nil, 0o600)
}

// clearPlaces takes the box's memory disk away, with every mount on it. The
// folder it was on stays, empty.
func clearPlaces(box string) error {
	disk := filepath.Join(placesRoot, box)
	for {
		err := unix.Unmount(disk, unix.MNT_DETACH|unix.UMOUNT_NOFOLLOW)
		if errors.Is(err, unix.EINVAL) || errors.Is(err, fs.ErrNotExist) {
			return nil // nothing is mounted there any more
		}
		if err != nil {
			return &os.PathError{Op: "unmount", Path: disk, Err: err}
		}
	}
}

// withOwnMounts runs do where only it sees what it mounts. All of that is gone
// when do ends, also when yoloctl is killed.
func withOwnMounts(do func() error) error {
	return onOwnThread(func() error {
		if err := unix.Unshare(unix.CLONE_NEWNS); err != nil {
			return os.NewSyscallError("unshare", err)
		}
		if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
			return os.NewSyscallError("mount", err)
		}
		return do()
	})
}

// onOwnThread runs do on a thread that ends with it, and so do its mounts.
func onOwnThread(do func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		if unix.Gettid() == unix.Getpid() {
			// The program's first thread never ends. While it is held here, do
			// runs on another one.
			done <- onOwnThread(do)
			runtime.UnlockOSThread()
			return
		}
		done <- do() // never unlocked, so the thread ends
	}()
	return <-done
}
