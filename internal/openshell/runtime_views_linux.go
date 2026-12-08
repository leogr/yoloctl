package openshell

import (
	"errors"
	"os"
	"path"

	"golang.org/x/sys/unix"
)

// These exact generation-local leaves are mutable infrastructure state, not
// credentials or authority. Neither native projection is mounted in a child;
// only the opened control/run leaves enter their separately private views.
type runtimeShared struct {
	control       *os.File
	supervisorRun *os.File
}

func (s runtimeShared) close() error {
	var err error
	if s.control != nil {
		err = errors.Join(err, s.control.Close())
	}
	if s.supervisorRun != nil {
		err = errors.Join(err, s.supervisorRun.Close())
	}
	return err
}

// Only an initial fresh generation may prepare these leaves. Existing paths
// are refused instead of adopted, emptied, or repaired. Failed initialization
// retains exact partial state for the enclosing native lifecycle receipt.
func prepareRuntimeSharedAt(status *os.File, uid, gid int) (runtimeShared, error) {
	control, err := createRuntimeDirectoryAt(status, "runtime-control", 0o711, uid, gid)
	if err != nil {
		return runtimeShared{}, err
	}
	shared := runtimeShared{control: control}
	run, err := createRuntimeDirectoryAt(status, "runtime-supervisor", 0o700, uid, gid)
	if err != nil {
		_ = shared.close()
		return runtimeShared{}, err
	}
	shared.supervisorRun = run
	for _, name := range []string{"tmp", "ssh", "proxy-tls"} {
		dir, err := createRuntimeDirectoryAt(run, name, 0o700, uid, gid)
		if err != nil {
			_ = shared.close()
			return runtimeShared{}, err
		}
		if err := dir.Close(); err != nil {
			_ = shared.close()
			return runtimeShared{}, err
		}
	}
	if err := status.Sync(); err != nil {
		_ = shared.close()
		return runtimeShared{}, err
	}
	return shared, nil
}

func createRuntimeDirectoryAt(parent *os.File, name string, mode uint32, uid, gid int) (*os.File, error) {
	if name == "" || path.Base(name) != name || name == "." || name == ".." || (mode != 0o700 && mode != 0o711) {
		return nil, errors.New("invalid private runtime directory construction")
	}
	if err := unix.Mkdirat(int(parent.Fd()), name, 0o700); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	fail := func(err error) (*os.File, error) { _ = file.Close(); return nil, err }
	if uid != os.Geteuid() || gid != os.Getegid() {
		if err := unix.Fchown(fd, uid, gid); err != nil {
			return fail(err)
		}
	}
	if err := unix.Fchmod(fd, mode); err != nil {
		return fail(err)
	}
	if err := file.Sync(); err != nil {
		return fail(err)
	}
	if err := parent.Sync(); err != nil {
		return fail(err)
	}
	return file, nil
}

const boundaryCARoot = "/run/openshell-supervisor-ca"

func ensureBoundaryCAMountpoint(run *os.File, uid, gid uint32) error {
	const leaf = "openshell-supervisor-ca"
	if err := unix.Mkdirat(int(run.Fd()), leaf, 0o755); err != nil && !errors.Is(err, unix.EEXIST) {
		return err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(int(run.Fd()), leaf, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uid || st.Gid != gid || st.Mode&0o7022 != 0 {
		return errors.New("boundary CA mountpoint is not an owned protected directory")
	}
	return nil
}

// createViewPath operates only inside our freshly mounted empty tmpfs, never
// an image/workdir/native-state path. Its caller fixes every member name.
func createViewPath(root *os.File, name string, mode uint32, uid, gid int) error {
	parent := path.Dir(name)
	dir := root
	if parent != "." {
		fd, err := unix.Openat(int(root.Fd()), parent, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		dir = os.NewFile(uintptr(fd), parent)
		defer func() { _ = dir.Close() }()
	}
	if err := unix.Mkdirat(int(dir.Fd()), path.Base(name), 0o700); err != nil {
		return err
	}
	fd, err := unix.Openat(int(dir.Fd()), path.Base(name), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	if err := unix.Fchown(fd, uid, gid); err != nil {
		return err
	}
	return unix.Fchmod(fd, mode)
}

func writeRuntimeViewFiles(root *os.File, payload runtimeChildPayload, source, target string, uid, gid int, mode uint32) error {
	names, err := runtimeChildFiles(payload.Role)
	if err != nil {
		return err
	}
	fd, err := unix.Openat(int(root.Fd()), target, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	dir := os.NewFile(uintptr(fd), target)
	defer func() { _ = dir.Close() }()
	for _, name := range names {
		if path.Dir(name) != source {
			return errors.New("private view attempted to copy another child's authority")
		}
		body, ok := payload.Files[name]
		if !ok || sha256Hex(body) != payload.Record.Files[name] {
			return errors.New("private view source changed after verification")
		}
		member, err := unix.Openat(fd, path.Base(name), unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		if err != nil {
			return err
		}
		file := os.NewFile(uintptr(member), path.Base(name))
		if err := unix.Fchown(member, uid, gid); err != nil {
			_ = file.Close()
			return err
		}
		if _, err := file.Write(body); err != nil {
			_ = file.Close()
			return err
		}
		if err := unix.Fchmod(member, mode); err != nil {
			_ = file.Close()
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
	}
	return nil
}
