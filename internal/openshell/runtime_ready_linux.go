package openshell

import (
	"context"
	"errors"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// The supervisor combines this abstract client address with the Unix peer's
// root/PID 1 credentials. It affects logging only.
const runtimeReadinessAddressPrefix = "@yoloctl-readiness-"

func dialRuntimeReadiness(ctx context.Context, target, local string) (net.Conn, error) {
	dialer := net.Dialer{LocalAddr: &net.UnixAddr{Name: local, Net: "unix"}}
	conn, err := dialer.DialContext(ctx, "unix", target)
	var syscallErr *os.SyscallError
	if errors.As(err, &syscallErr) && syscallErr.Syscall == "bind" {
		// If the optional label cannot be bound, keep probing anonymously.
		return (&net.Dialer{}).DialContext(ctx, "unix", target)
	}
	return conn, err
}

func checkRuntimePrivateSocket(root *os.File, name string, uid, gid int) error {
	fd, err := unix.Openat2(int(root.Fd()), name, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS})
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFSOCK || stat.Uid != uint32(uid) || stat.Gid != uint32(gid) || stat.Nlink != 1 || stat.Mode&0o7000 != 0 {
		return errors.New("runtime private endpoint has an unexpected type, owner or link")
	}
	return nil
}
