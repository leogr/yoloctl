package browserbridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/leogr/yoloctl/internal/spaceenv"
	"golang.org/x/sys/unix"
)

// Install prepares both peers before a box can bind the selection. Published
// directories are permanent while existing containers may still use them.
func Install(ctx context.Context) (string, error) {
	if !spaceenv.Native() || os.Geteuid() != 0 || os.Getegid() != 0 {
		return "", errors.New("browser peer installation requires the native root controller")
	}
	current := selected()
	if current.err != nil {
		return "", current.err
	}
	root, err := openInstallRoot(true)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	if err := installPair(ctx, root, current.pair, 0, 0); err != nil {
		return "", fmt.Errorf("install browser peers: %w", err)
	}
	return Source(), nil
}

// CurrentSetDamage runs the installer's own check of this build's set and
// makes and writes nothing. It returns the DamagedCurrentSet the installer
// would refuse with, or nil: also outside the native root controller, for an
// absent set or folder of the install path, which the installer makes, and for
// a read that failed.
func CurrentSetDamage() error {
	if !spaceenv.Native() || os.Geteuid() != 0 || os.Getegid() != 0 {
		return nil
	}
	current := selected()
	if current.err != nil {
		return nil
	}
	return setDamage("/", current.pair, 0, 0)
}

// setDamage is CurrentSetDamage's check below base, for a set owned by uid and
// gid. Tests walk from a temporary folder as themselves.
func setDamage(base string, p pair, uid, gid uint32) error {
	root, err := openInstallPath(base, uid, gid, false)
	if err == nil {
		err = verifyPair(int(root.Fd()), p.identity, p, uid, gid)
		_ = root.Close()
	}
	if err = damage(err); errors.As(err, new(DamagedCurrentSet)) {
		return err
	}
	return nil
}

// VerifyBound checks the inspected read-only set against its own receipt.
func VerifyBound(source string) bool {
	_, err := readBoundPeers(source)
	return err == nil
}

// Compatible checks which programs in the bound set can serve this holder.
func Compatible(source string) (browser, imagePaste bool) {
	current := selected()
	if current.err != nil {
		return false, false
	}
	bound, err := readBoundPeers(source)
	if err != nil {
		return false, false
	}
	return bound.matches(current.pair), bound.matchesImage(current.pair)
}

// BoundNativeReleaseInstaller inspects the bound set's own verified receipt.
func BoundNativeReleaseInstaller(source string) (bool, error) {
	info, err := readBoundPeers(source)
	return info.NativeReleaseInstall != "", err
}

// HasRelay distinguishes a verified older set from an unreadable or damaged set.
func HasRelay(source string) (bool, error) {
	info, err := readBoundPeers(source)
	return info.Relay != "", err
}

// HasRelay8 verifies the mounted set and reads the limit in its own receipt.
func HasRelay8(source string) (bool, error) {
	info, err := readBoundPeers(source)
	return info.RelayMaxBytes != 0, currentSetError(source, Source(), err)
}

// HasChatClientLaunch distinguishes a verified older set, whose chat server
// must be recreated before chat opens, from an unreadable or damaged set. What
// the check of the set this build binds now observed wrong is a
// DamagedCurrentSet (damage); an absent set, which a box recreate installs, and
// a read that failed keep their error.
func HasChatClientLaunch(source string) (bool, error) {
	info, err := readBoundPeers(source)
	return info.ChatClientLaunch != "", currentSetError(source, Source(), err)
}

// HasCodexResumeListener distinguishes a verified older reporter from the
// reporter with the holder-owned subscription mode.
func HasCodexResumeListener(source string) (bool, error) {
	info, err := readBoundPeers(source)
	return info.CodexResumeListener, currentSetError(source, Source(), err)
}

func currentSetError(source, current string, err error) error {
	if source != "" && source == current {
		return damage(err)
	}
	return err
}

// observed marks what a check read in this VM's copy and found wrong, as
// opposed to a read that failed.
type observed struct{ error }

func (e observed) Unwrap() error { return e.error }

// damage is the one rule for a DamagedCurrentSet: what the installer's checks
// observed. An absent folder, which the installer makes, and a read that failed
// keep their own error.
func damage(err error) error {
	if errors.As(err, new(observed)) && !errors.As(err, new(DamagedCurrentSet)) {
		return DamagedCurrentSet{Err: err}
	}
	return err
}

func readBoundPeers(source string) (artifact, error) {
	if !IsSource(source) || !spaceenv.Native() || os.Geteuid() != 0 || os.Getegid() != 0 {
		return artifact{}, errors.New("browser peers require a managed bound set and the native root controller")
	}
	root, err := openInstallRoot(false)
	if err != nil {
		return artifact{}, err
	}
	defer func() { _ = root.Close() }()
	return verifyBoundPeers(root, filepath.Base(source), runtime.GOARCH, 0, 0)
}

func verifyBoundPeers(root *os.File, name, arch string, uid, gid uint32) (artifact, error) {
	dir, err := openSetDirectory(int(root.Fd()), name, uid, gid)
	if err != nil {
		return artifact{}, err
	}
	defer func() { _ = dir.Close() }()
	fd := int(dir.Fd())
	receipt, err := openSetMember(fd, "manifest.json", 0o444, uid, gid)
	if err != nil {
		return artifact{}, err
	}
	defer func() { _ = receipt.Close() }()
	record, err := io.ReadAll(receipt)
	if err != nil {
		return artifact{}, err
	}
	info, identity, err := readReceipt(record, arch)
	if err != nil {
		return artifact{}, observed{err}
	}
	if identity != name {
		return artifact{}, observed{errors.New("the bound program set differs from its receipt identity")}
	}
	if err := verifyPeerHash(fd, bridgeName, info.Bridge, uid, gid); err != nil {
		return artifact{}, err
	}
	if err := verifyPeerHash(fd, shimName, info.Shim, uid, gid); err != nil {
		return artifact{}, err
	}
	if info.Relay != "" {
		if err := verifyPeerHash(fd, relayName, info.Relay, uid, gid); err != nil {
			return artifact{}, err
		}
	}
	if info.Observe != "" {
		if err := verifyPeerHash(fd, ObserveName, info.Observe, uid, gid); err != nil {
			return artifact{}, err
		}
	}
	if info.ImagePaste != "" {
		if err := verifyPeerHash(fd, imageName, info.ImagePaste, uid, gid); err != nil {
			return artifact{}, err
		}
	}
	if info.AgyLaunch != "" {
		if err := verifyPeerHash(fd, agyName, info.AgyLaunch, uid, gid); err != nil {
			return artifact{}, err
		}
	}
	if info.ChatClientLaunch != "" {
		if err := verifyPeerHash(fd, chatLaunchName, info.ChatClientLaunch, uid, gid); err != nil {
			return artifact{}, err
		}
	}
	if info.TeamTool != "" {
		if err := verifyPeerHash(fd, TeamToolName, info.TeamTool, uid, gid); err != nil {
			return artifact{}, err
		}
	}
	if info.NativeReleaseInstall != "" {
		if err := verifyPeerHash(fd, NativeReleaseInstallName, info.NativeReleaseInstall, uid, gid); err != nil {
			return artifact{}, err
		}
	}
	return info, nil
}

func verifyPeerHash(parent int, name, expected string, uid, gid uint32) error {
	file, err := openSetMember(parent, name, 0o555, uid, gid)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	n, err := io.Copy(hash, file)
	if err != nil {
		return err
	}
	if n == 0 || fmt.Sprintf("%x", hash.Sum(nil)) != expected {
		return observed{fmt.Errorf("installed program set member %s differs from its receipt", name)}
	}
	return nil
}

func openInstallRoot(create bool) (*os.File, error) {
	return openInstallPath("/", 0, 0, create)
}

// openInstallPath walks InstallRoot below base, making each absent folder when
// create is set. A folder that uid and gid do not own alone, or a name that is
// not a folder, is damage. Tests walk from a temporary folder as themselves.
func openInstallPath(base string, uid, gid uint32, create bool) (*os.File, error) {
	fd, err := unix.Open(base, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	walked := base
	for name := range strings.SplitSeq(strings.TrimPrefix(InstallRoot, "/"), "/") {
		walked = filepath.Join(walked, name)
		if create {
			if err := unix.Mkdirat(fd, name, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
				_ = unix.Close(fd)
				return nil, err
			}
		}
		next, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
			err = damage(observed{fmt.Errorf("browser peer install path %s is not a folder", walked)})
		}
		if err == nil {
			var st unix.Stat_t
			if err = unix.Fstat(next, &st); err == nil {
				if st.Uid != uid || st.Gid != gid || st.Mode&0o7022 != 0 {
					err = damage(observed{fmt.Errorf("browser peer install path %s has an untrusted owner or writer", walked)})
				} else if create {
					err = unix.Fsync(fd)
				}
			}
		}
		_ = unix.Close(fd)
		if err != nil {
			if next >= 0 {
				_ = unix.Close(next)
			}
			return nil, err
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), filepath.Join(base, InstallRoot)), nil
}

type member struct {
	name string
	mode os.FileMode
	data []byte
}

func (p pair) members() []member {
	members := []member{
		{ObserveName, 0o555, p.observe},
		{bridgeName, 0o555, p.bridge},
		{"manifest.json", 0o444, p.record},
		{shimName, 0o555, p.shim},
	}
	if len(p.nativeReleaseInstall) != 0 {
		members = append(members, member{NativeReleaseInstallName, 0o555, p.nativeReleaseInstall})
	}
	if len(p.agy) != 0 {
		members = append(members, member{agyName, 0o555, p.agy})
	}
	if len(p.teamTool) != 0 {
		members = append(members, member{TeamToolName, 0o555, p.teamTool})
	}
	if len(p.chatLaunch) != 0 {
		members = append(members, member{chatLaunchName, 0o555, p.chatLaunch})
	}
	if len(p.relay) != 0 {
		members = append(members, member{relayName, 0o555, p.relay})
	}
	if len(p.image) != 0 {
		members = append(members, member{imageName, 0o555, p.image})
	}
	return members
}

func installPair(ctx context.Context, root *os.File, p pair, uid, gid uint32) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	fd := int(root.Fd())
	if err := verifyPair(fd, p.identity, p, uid, gid); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return damage(err)
		}
		return root.Sync()
	}
	stagePath, err := os.MkdirTemp(root.Name(), ".stage-")
	if err != nil {
		return err
	}
	stage := filepath.Base(stagePath)
	published := false
	defer func() {
		if !published {
			err = errors.Join(err, os.Chmod(stagePath, 0o700), os.RemoveAll(stagePath))
		}
	}()
	for _, entry := range p.members() {
		if err := writeMember(stagePath, entry); err != nil {
			return err
		}
	}
	dir, err := os.Open(stagePath)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if err := dir.Chmod(0o555); err != nil {
		return err
	}
	if err := dir.Sync(); err != nil {
		return err
	}
	if err := verifyPair(fd, stage, p, uid, gid); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if published, err = publishStage(fd, stage, p, uid, gid); err != nil {
		return err
	}
	return root.Sync()
}

// publishStage gives the checked stage the set's name. A set published there
// meanwhile is checked as installPair's first check checks it, so its damage
// is the same DamagedCurrentSet on this attempt and on the next.
func publishStage(fd int, stage string, p pair, uid, gid uint32) (bool, error) {
	err := unix.Renameat2(fd, stage, fd, p.identity, unix.RENAME_NOREPLACE)
	if !errors.Is(err, os.ErrExist) {
		return err == nil, err
	}
	return false, damage(verifyPair(fd, p.identity, p, uid, gid))
}

func writeMember(directory string, entry member) (err error) {
	file, err := os.OpenFile(filepath.Join(directory, entry.name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if _, err := file.Write(entry.data); err != nil {
		return err
	}
	if err := file.Chmod(entry.mode); err != nil {
		return err
	}
	return file.Sync()
}

func openSetDirectory(parent int, directory string, uid, gid uint32) (*os.File, error) {
	fd, err := unix.Openat(parent, directory, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
		return nil, observed{fmt.Errorf("installed program set %s is not a folder", directory)}
	}
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	if st.Uid != uid || st.Gid != gid || st.Mode&0o7777 != 0o555 {
		_ = unix.Close(fd)
		return nil, observed{errors.New("installed program set directory has unexpected ownership or mode")}
	}
	return os.NewFile(uintptr(fd), directory), nil
}

func verifyPair(parent int, directory string, p pair, uid, gid uint32) error {
	dir, err := openSetDirectory(parent, directory, uid, gid)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	fd := int(dir.Fd())
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}
	members := p.members()
	if len(names) != len(members) {
		return observed{errors.New("installed program set directory has missing or unexpected members")}
	}
	for _, entry := range members {
		if err := verifyMember(fd, entry, uid, gid); err != nil {
			return err
		}
	}
	return nil
}

func openSetMember(parent int, name string, mode os.FileMode, uid, gid uint32) (*os.File, error) {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		// %v hides the system error: a missing member must never look like an
		// absent set, which installPair would install over the folder.
		cause := fmt.Errorf("read installed program set member %s: %v", name, err)
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP) {
			return nil, observed{cause}
		}
		return nil, cause
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("inspect installed program set member %s: %v", name, err)
	}
	if st.Uid != uid || st.Gid != gid || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0o7777 != uint32(mode) {
		_ = unix.Close(fd)
		return nil, observed{fmt.Errorf("installed program set member %s has unexpected ownership, type or mode", name)}
	}
	return os.NewFile(uintptr(fd), name), nil
}

func verifyMember(parent int, entry member, uid, gid uint32) error {
	file, err := openSetMember(parent, entry.name, entry.mode, uid, gid)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() != int64(len(entry.data)) {
		return observed{fmt.Errorf("installed program set member %s has unexpected length", entry.name)}
	}
	data := make([]byte, len(entry.data))
	if _, err := file.ReadAt(data, 0); err != nil {
		return err
	}
	if !bytes.Equal(data, entry.data) {
		return observed{fmt.Errorf("installed program set member %s differs from its build receipt", entry.name)}
	}
	return nil
}
