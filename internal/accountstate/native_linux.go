package accountstate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"

	"github.com/leogr/yoloctl/internal/ext4sb"
)

// The native controller's own account-storage route: verify and the account
// leaf mkdir run here, in the controller's process, with the checks every
// account operation makes (guest_linux.go). Every other action runs in the
// private account-state action, and a host never takes this route. It
// creates nothing but the requested account and leaf, and it never mounts or
// repairs.

const nativeDirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

var (
	errNativeNotExt4      = errors.New("account disk is not a mounted ext4 filesystem")
	errNativeOwnerMissing = errors.New("account disk ownership marker is missing")
	errNotRegular         = errors.New("expected regular file")
)

// Kernel views the mount check reads; tests point them at fixtures, and
// substitute the mount check and root ownership as the guest tests do.
var (
	nativeMountInfo     = "/proc/self/mountinfo"
	nativeSysBlockRoot  = "/sys/dev/block"
	nativeDeviceRoot    = "/dev"
	nativeMountedExt4At = mountedExt4UUID
	nativeChown         = unix.Fchownat
)

func nativeAction(action string) bool { return action == "verify" || action == "mkdir" }

// selfGuestCommand starts this running build's account-state action. The
// kernel resolves /proc/self/exe to the executing file even after the
// installed path was replaced. It is started directly: behind sudo it would
// name sudo itself.
func selfGuestCommand(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "/proc/self/exe", "controller-internal", GuestAction)
}

// nativeCall settles, once, whether a call's caller left during its reads or
// its mutation began: the two never both happen.
type nativeCall struct {
	mu                  sync.Mutex
	abandoned, mutating bool
}

// mutate reports whether the call may start creating: not once its caller
// has left. After it returns true the caller waits for the call to end.
func (c *nativeCall) mutate(ctx context.Context) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.abandoned || ctx.Err() != nil {
		return false
	}
	c.mutating = true
	return true
}

// leave reports whether the caller may return now: yes during the reads, no
// once a mutation began.
func (c *nativeCall) leave() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.abandoned = !c.mutating
	return c.abandoned
}

// executeNative runs one native action under its caller's context. A storage
// read that stalls in the kernel keeps its goroutine, but the caller is
// released when its context ends, and nothing is created after that. A
// creation already under way ends within the call. A context that ended
// discards any result, as the guest verifier's transport does.
func executeNative(ctx context.Context, req Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, errors.Join(err, context.Cause(ctx))
	}
	type outcome struct {
		result Result
		err    error
	}
	call := &nativeCall{}
	done := make(chan outcome, 1)
	go func() {
		result, err := runNative(ctx, req, call)
		done <- outcome{result, err}
	}()
	var o outcome
	select {
	case o = <-done:
	case <-ctx.Done():
		if call.leave() {
			return Result{}, errors.Join(ctx.Err(), context.Cause(ctx))
		}
		o = <-done
	}
	if err := ctx.Err(); err != nil {
		return Result{}, errors.Join(err, context.Cause(ctx))
	}
	return o.result, o.err
}

func runNative(ctx context.Context, req Request, call *nativeCall) (Result, error) {
	root, uuid, err := openNativeAccountState(req)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = unix.Close(root) }()
	if req.Action == "verify" {
		return Result{UUID: uuid}, nil
	}
	if !call.mutate(ctx) {
		return Result{}, errors.Join(errors.New("caller left before account creation"), ctx.Err(), context.Cause(ctx))
	}
	return Result{}, nativeMkdir(ctx, root, req)
}

// openNativeAccountState is every account operation's common prefix (see
// runGuest): the filesystem mounted exactly at the disk mount is ext4 with
// the declared UUID, the disk carries this space's ownership marker, and the
// public account-state root is the live bind of the disk's account-state
// directory. It returns that directory, opened from the disk without
// following links.
func openNativeAccountState(req Request) (int, string, error) {
	disk, uuid, err := openAccountDisk(req)
	if err != nil {
		return -1, "", err
	}
	defer func() { _ = unix.Close(disk) }()
	if err := checkNativeOwner(disk, req.ID); err != nil {
		return -1, "", err
	}
	root, err := unix.Openat(disk, "account-state", nativeDirFlags, 0)
	if err != nil {
		return -1, "", fmt.Errorf("open account-state: %w", err)
	}
	if err := checkLiveBind(root, req.Root); err != nil {
		_ = unix.Close(root)
		return -1, "", err
	}
	return root, uuid, nil
}

// openAccountDisk opens the disk mount without following links and checks
// that the filesystem mounted exactly there is ext4 with the declared UUID,
// when one is declared. It returns the opened mount and the UUID.
func openAccountDisk(req Request) (int, string, error) {
	disk, err := unix.Open(req.Mount, nativeDirFlags, 0)
	if err != nil {
		return -1, "", fmt.Errorf("open account disk: %w", err)
	}
	uuid, err := nativeMountedExt4At(disk, req.Mount)
	if err == nil && req.UUID != "" && req.UUID != uuid {
		err = errors.New("account disk filesystem identity does not match declaration")
	}
	if err != nil {
		_ = unix.Close(disk)
		return -1, "", err
	}
	return disk, uuid, nil
}

// checkLiveBind requires the public account-state root to be the opened disk
// directory itself, the live bind, never a fallback directory.
func checkLiveBind(root int, public string) error {
	var bind, opened unix.Stat_t
	if err := unix.Lstat(public, &bind); err != nil {
		return fmt.Errorf("check account state mount: %w", err)
	}
	if err := unix.Fstat(root, &opened); err != nil {
		return err
	}
	if bind.Dev != opened.Dev || bind.Ino != opened.Ino {
		return errors.New("account state mount is unavailable")
	}
	return nil
}

// checkNativeOwner compares the first 100 bytes of the disk's ownership
// marker, a regular file opened without following links or blocking, with
// the declared disk ID.
func checkNativeOwner(disk int, id string) error {
	fd, err := unix.Openat(disk, ".yoloctl-owner", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return errNativeOwnerMissing
	}
	if err != nil {
		return fmt.Errorf("open account disk ownership marker: %w", err)
	}
	defer func() { _ = unix.Close(fd) }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return errNotRegular
	}
	marker := make([]byte, 100)
	n := 0
	for n < len(marker) {
		read, err := unix.Read(fd, marker[n:])
		if err != nil {
			return fmt.Errorf("read account disk ownership marker: %w", err)
		}
		if read == 0 {
			break
		}
		n += read
	}
	if string(marker[:n]) != id {
		return errors.New("account disk belongs to another space")
	}
	return nil
}

// nativeMkdir is the mkdir action: the account directory (root:root) and
// the agent leaf (the box user), each mode 0700 when created and kept as it
// is when present, opened without following links. An account or leaf that
// vanishes during the call reads as absent, as for every action. Once begun, it runs
// within its caller's wait; a context that ends between the two creates no
// leaf.
func nativeMkdir(ctx context.Context, root int, req Request) error {
	acct, err := nativeDirectory(root, req.Account, 0, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(acct) }()
	if req.Agent == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(err, context.Cause(ctx))
	}
	leaf, err := nativeDirectory(acct, req.Agent, req.UID, req.GID)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	_ = unix.Close(leaf)
	return nil
}

func nativeDirectory(fd int, name string, uid, gid int) (int, error) {
	return openDirectory(fd, name, true, uid, gid)
}

// openDirectory opens directory name in fd without following a link. With
// create, a missing one is made first, mode 0700 and owned by uid:gid; one
// already present is kept as it is.
func openDirectory(fd int, name string, create bool, uid, gid int) (int, error) {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return -1, errors.New("invalid path component")
	}
	if create {
		if err := unix.Mkdirat(fd, name, 0o700); err == nil {
			if err := nativeChown(fd, name, uid, gid, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return -1, fmt.Errorf("own directory: %w", err)
			}
		} else if !errors.Is(err, unix.EEXIST) {
			return -1, fmt.Errorf("create directory: %w", err)
		}
	}
	child, err := unix.Openat(fd, name, nativeDirFlags, 0)
	if err != nil {
		return -1, fmt.Errorf("open directory: %w", err)
	}
	return child, nil
}

// mountedExt4UUID resolves the filesystem mounted exactly at mount through
// the opened directory disk: its mount ID names one kernel mountinfo entry,
// which must be that mountpoint and ext4. The entry's device number names
// the block device through sysfs, never a udev alias; the device opened
// there must carry that number, and its superblock gives the UUID.
func mountedExt4UUID(disk int, mount string) (string, error) {
	var sx unix.Statx_t
	if err := unix.Statx(disk, "", unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, &sx); err != nil {
		return "", fmt.Errorf("read account disk mount: %w", err)
	}
	if sx.Mask&unix.STATX_MNT_ID == 0 || sx.Mnt_id == 0 {
		return "", errors.New("account disk mount identity is unavailable")
	}
	raw, err := os.ReadFile(nativeMountInfo)
	if err != nil {
		return "", fmt.Errorf("read mounts: %w", err)
	}
	entry, ok, err := findNativeMount(raw, sx.Mnt_id)
	if err != nil {
		return "", err
	}
	if !ok || entry.point != mount || entry.fstype != "ext4" {
		return "", errNativeNotExt4
	}
	uuid, err := blockDeviceUUID(entry.device)
	if err != nil {
		return "", err
	}
	if uuid == "" {
		return "", errNativeNotExt4
	}
	return uuid, nil
}

type nativeMount struct {
	device        uint64
	point, fstype string
}

// findNativeMount reads the entry with mount ID id from kernel mountinfo:
// "ID PARENT MAJOR:MINOR ROOT POINT OPTIONS [OPTIONAL...] - FSTYPE SOURCE SUPER".
func findNativeMount(raw []byte, id uint64) (nativeMount, bool, error) {
	want := strconv.FormatUint(id, 10)
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != want {
			continue
		}
		separator := -1
		for i := 6; i < len(fields); i++ {
			if fields[i] == "-" {
				separator = i
				break
			}
		}
		numbers := strings.Split(fields[2], ":")
		if separator < 0 || separator+1 >= len(fields) || len(numbers) != 2 {
			return nativeMount{}, false, errors.New("invalid mount entry")
		}
		major, majorErr := strconv.ParseUint(numbers[0], 10, 32)
		minor, minorErr := strconv.ParseUint(numbers[1], 10, 32)
		point, pointErr := unescapeNativeMount(fields[4])
		if majorErr != nil || minorErr != nil || pointErr != nil {
			return nativeMount{}, false, errors.New("invalid mount entry")
		}
		return nativeMount{device: unix.Mkdev(uint32(major), uint32(minor)), point: point, fstype: fields[separator+1]}, true, nil
	}
	return nativeMount{}, false, nil
}

// unescapeNativeMount reverses mountinfo's octal escapes such as \040.
func unescapeNativeMount(s string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			out.WriteByte(s[i])
			continue
		}
		if i+3 >= len(s) {
			return "", errors.New("truncated mount escape")
		}
		n, err := strconv.ParseUint(s[i+1:i+4], 8, 8)
		if err != nil {
			return "", errors.New("invalid mount escape")
		}
		out.WriteByte(byte(n))
		i += 3
	}
	return out.String(), nil
}

// blockDeviceUUID opens the block device with number dev, found by its
// kernel name in sysfs, and reads its ext4 superblock UUID.
func blockDeviceUUID(dev uint64) (string, error) {
	uevent, err := os.ReadFile(path.Join(nativeSysBlockRoot, fmt.Sprintf("%d:%d", unix.Major(dev), unix.Minor(dev)), "uevent"))
	if err != nil {
		return "", fmt.Errorf("find account disk device: %w", err)
	}
	name := ""
	for _, line := range strings.Split(string(uevent), "\n") {
		if value, ok := strings.CutPrefix(line, "DEVNAME="); ok {
			name = value
		}
	}
	if name == "" || path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") {
		return "", errors.New("account disk device has no usable kernel name")
	}
	fd, err := unix.Open(path.Join(nativeDeviceRoot, name), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", fmt.Errorf("open account disk device: %w", err)
	}
	device := os.NewFile(uintptr(fd), name)
	defer func() { _ = device.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFBLK || st.Rdev != dev {
		return "", errors.New("account disk device does not match its mount")
	}
	return ext4UUID(device)
}

// zeroUUID is how ext4sb renders a filesystem whose UUID was cleared; blkid
// and findmnt report such a filesystem with no UUID.
const zeroUUID = "00000000-0000-0000-0000-000000000000"

// ext4UUID reads an ext4 superblock's UUID; a cleared one is no identity.
func ext4UUID(r io.ReaderAt) (string, error) {
	sb, err := ext4sb.Read(r)
	if err != nil {
		return "", fmt.Errorf("read account disk: %w", err)
	}
	if sb.UUID == zeroUUID {
		return "", errNativeNotExt4
	}
	return sb.UUID, nil
}
