//go:build linux

package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestChatServiceControlVerifiesExactDaemonPeer(t *testing.T) {
	if os.Getuid() == 0 || os.Getgid() == 0 {
		t.Skip("fixture's process must have non-root UID and GID")
	}
	socketDir, err := os.MkdirTemp("/tmp", "ys-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketDir) })
	addr := &net.UnixAddr{Name: filepath.Join(socketDir, "control"), Net: "unix"}
	listener, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	conn, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pid, uid, gid := os.Getpid(), os.Getuid(), os.Getgid()
	if err := verifyChatServicePeer(conn, pid, uid, gid, exe); errors.Is(err, unix.ENOPROTOOPT) {
		t.Skip("kernel does not provide socket pidfds")
	} else if err != nil {
		t.Fatal(err)
	}
	if err := verifyChatServicePeer(conn, pid+1, uid, gid, exe); err == nil {
		t.Fatal("accepted the wrong PID")
	}
	if err := verifyChatServicePeer(conn, pid, uid+1, gid, exe); err == nil {
		t.Fatal("accepted the wrong UID")
	}
	other := filepath.Join(socketDir, "other")
	if err := os.WriteFile(other, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := verifyChatServicePeer(conn, pid, uid, gid, other); err == nil {
		t.Fatal("accepted a different executable")
	}
}
