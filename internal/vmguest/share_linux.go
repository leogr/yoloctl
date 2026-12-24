//go:build linux

package vmguest

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var errShareMountDeadline = errors.New("host grant mount timed out")

// startShareTransport gives the child the host's connection itself as standard
// input and output, so each side notices the other's end without our help. The
// child has the only copy afterwards; conn is closed here in every case.
func startShareTransport(cmd *exec.Cmd, conn net.Conn) (done <-chan error, abort func(), err error) {
	file, err := blockingCopy(conn)
	_ = conn.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("hand over the share connection: %w", err)
	}
	cmd.Stdin, cmd.Stdout = file, file
	err = startOwned(cmd)
	_ = file.Close()
	if err != nil {
		return nil, nil, err
	}
	result := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		ownedChildren.Delete(cmd.Process.Pid)
		result <- err
	}()
	return result, func() { _ = cmd.Process.Kill() }, nil
}

// blockingCopy duplicates a connection for a child and makes both wait. Go's own
// never do, and sshfs takes "nothing there yet" for a broken connection.
func blockingCopy(conn net.Conn) (file *os.File, err error) {
	c, ok := conn.(syscall.Conn)
	if !ok {
		return nil, fmt.Errorf("%T has no descriptor", conn)
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return nil, err
	}
	controlErr := raw.Control(func(own uintptr) {
		if err = unix.SetNonblock(int(own), false); err != nil {
			return
		}
		var fd int
		if fd, err = unix.FcntlInt(own, unix.F_DUPFD_CLOEXEC, 0); err == nil {
			file = os.NewFile(uintptr(fd), "share")
		}
	})
	return file, errors.Join(controlErr, err)
}

func awaitShare(dest string, mounted func() bool, done <-chan error, deadline <-chan time.Time, abort func(), onExit func(error)) error {
	recheck := time.NewTicker(time.Millisecond)
	defer recheck.Stop()
	for {
		if mounted() {
			go func() { onExit(<-done) }()
			return nil
		}
		select {
		case err := <-done:
			return fmt.Errorf("mount host grant: %w", err)
		case <-deadline:
			abort()
			return fmt.Errorf("%w: %s", errShareMountDeadline, dest)
		case <-recheck.C:
		}
	}
}
