//go:build linux

package main

import (
	"errors"
	"net"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// SO_PEERPIDFD pins the original socket peer even if its numerical PID could
// be reused. The expected PID comes from the guest supervisor's main process.
func verifyChatServicePeer(conn *net.UnixConn, pid, uid, gid int, binary string) error {
	if pid <= 1 || uid <= 0 || gid <= 0 {
		return errors.New("managed chat service has no verified daemon identity")
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Ucred
	var peerFD = -1
	var socketErr error
	if err := raw.Control(func(fd uintptr) {
		cred, socketErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if socketErr == nil {
			peerFD, socketErr = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_PEERPIDFD)
		}
	}); err != nil {
		return err
	}
	if socketErr != nil {
		return socketErr
	}
	if peerFD >= 0 {
		defer func() { _ = unix.Close(peerFD) }()
	}
	if cred == nil || int(cred.Pid) != pid || cred.Uid != uint32(uid) || cred.Gid != uint32(gid) || peerFD < 0 {
		return errors.New("managed chat control peer is not the selected service daemon")
	}
	expected, err := os.Stat(binary)
	if err != nil {
		return err
	}
	actual, err := os.Stat("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return err
	}
	if !os.SameFile(actual, expected) {
		return errors.New("managed chat control peer runs a different executable")
	}
	ready, err := unix.Poll([]unix.PollFd{{Fd: int32(peerFD), Events: unix.POLLIN}}, 0)
	if err != nil {
		return err
	}
	if ready != 0 {
		return errors.New("managed chat control peer exited during verification")
	}
	return nil
}
