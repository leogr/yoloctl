package openshell

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
)

var errRuntimeSSHKey = errors.New("runtime SSH endpoint differs from the pinned generation key")

// errRuntimeProbeTimedOut reports a try that only ran out of time: the
// endpoint neither answered nor failed. The monitor keeps its previous
// readiness and tries again, so one slow try never closes SSH admission.
var errRuntimeProbeTimedOut = errors.New("runtime readiness probe ran out of time")

// The supervisor combines this abstract client address with the Unix peer's
// root/PID 1 credentials. It affects logging only.
const runtimeReadinessAddressPrefix = "@yoloctl-readiness-"

// probeRuntimeReadyAt requires both the upstream's private readiness listener
// (published after attach/confirm) and a responding SSH handshake with this
// generation's key. Merely connecting to a stopped server's backlog is not
// readiness. No workload, session, exec request or forwarding channel is sent.
func probeRuntimeReadyAt(ctx context.Context, run *os.File, key ssh.PublicKey, uid, gid int) (bool, error) {
	if key == nil || key.Type() != ssh.KeyAlgoED25519 {
		return false, errors.New("runtime readiness lacks its pinned SSH identity")
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	// notReady is the answer of a try that got no definite result: it ran out
	// of its own time (not an explicit stop) or the endpoint is not ready.
	notReady := func(err error) (bool, error) {
		if probeRanOutOfTime(parent, ctx, err) {
			return false, errRuntimeProbeTimedOut
		}
		return false, nil
	}
	for _, name := range []string{"ready.sock", "ssh/ssh.sock"} {
		if err := checkRuntimePrivateSocket(run, name, uid, gid); err != nil {
			if errors.Is(err, unix.ENOENT) {
				return false, nil
			}
			return false, err
		}
	}
	health := fmt.Sprintf("/proc/self/fd/%d/ready.sock", run.Fd())
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", health)
	if err != nil {
		return notReady(err)
	}
	if err := conn.Close(); err != nil {
		return false, err
	}
	target := fmt.Sprintf("/proc/self/fd/%d/ssh/ssh.sock", run.Fd())
	conn, err = dialRuntimeReadiness(ctx, target, runtimeReadinessAddressPrefix+rand.Text())
	if err != nil {
		return notReady(err)
	}
	defer func() { _ = conn.Close() }()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return false, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	transport, _, _, err := ssh.NewClientConn(conn, target, &ssh.ClientConfig{User: "sandbox", HostKeyCallback: func(_ string, _ net.Addr, actual ssh.PublicKey) error {
		if !bytes.Equal(actual.Marshal(), key.Marshal()) {
			return errRuntimeSSHKey
		}
		return nil
	}})
	if err != nil {
		if errors.Is(err, errRuntimeSSHKey) {
			return false, errRuntimeSSHKey
		}
		return notReady(err)
	}
	defer func() { _ = transport.Close() }()
	if err := ctx.Err(); err != nil {
		return notReady(err)
	}
	// Recheck the currently selected paths after the handshake. The private
	// supervisor can legitimately remove/rebind readiness as attach degrades.
	for _, name := range []string{"ready.sock", "ssh/ssh.sock"} {
		if err := checkRuntimePrivateSocket(run, name, uid, gid); err != nil {
			if errors.Is(err, unix.ENOENT) {
				return false, nil
			}
			return false, err
		}
	}
	return true, nil
}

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

// probeRanOutOfTime reports a try that ended because its own time ran out
// while its parent is still live. The connection's deadline equals the try's
// and can fire first, so an I/O timeout counts the same as the try's context.
func probeRanOutOfTime(parent, try context.Context, err error) bool {
	// An explicit stop, and a definite refusal, are never a timeout.
	if parent.Err() != nil || errors.Is(err, syscall.ECONNREFUSED) {
		return false
	}
	return errors.Is(try.Err(), context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded)
}
