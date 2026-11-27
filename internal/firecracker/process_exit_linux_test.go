//go:build linux && amd64

package firecracker

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// bug-space-destroy-proc-stat-race: a VM process that exits while its stat
// entry is being read answers ESRCH; that proves it has ended, like a missing
// entry or a zombie. Any other failure still proves nothing.
func TestExitDuringIdentityReadCountsAsStopped(t *testing.T) {
	me, err := identity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = writeState(dir, runtimeState{Helper: me, VM: me, Dir: "/tmp/yfc-fixture"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { readProcStat = os.ReadFile })
	// signal opens a pidfd first; a kernel or sandbox without pidfd_open
	// cannot reach the identity check, so only that part is skipped there.
	pidfd := true
	if fd, err := unix.PidfdOpen(me.PID, 0); errors.Is(err, unix.ENOSYS) {
		pidfd = false
		t.Log("pidfd_open unavailable: signal checks skipped")
	} else if err != nil {
		t.Fatal(err)
	} else {
		_ = unix.Close(fd)
	}
	stat := func(state string) []byte {
		return fmt.Appendf(nil, "%d (yfc) %s %s", me.PID, state, strings.Repeat("0 ", 25))
	}
	for _, tc := range []struct {
		name    string
		read    func(string) ([]byte, error)
		stopped bool
	}{
		{"exited while read (ESRCH)", func(path string) ([]byte, error) {
			return nil, &fs.PathError{Op: "read", Path: path, Err: unix.ESRCH}
		}, true},
		{"entry missing (ENOENT)", func(path string) ([]byte, error) {
			return nil, &fs.PathError{Op: "open", Path: path, Err: unix.ENOENT}
		}, true},
		{"zombie", func(string) ([]byte, error) { return stat("Z"), nil }, true},
		{"malformed entry", func(string) ([]byte, error) { return []byte("garbage"), nil }, false},
		{"unreadable entry (EIO)", func(path string) ([]byte, error) {
			return nil, &fs.PathError{Op: "read", Path: path, Err: unix.EIO}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readProcStat = tc.read
			live, err := me.alive()
			if tc.stopped != (err == nil && !live) {
				t.Fatalf("alive = %v, %v", live, err)
			}
			// Signal 0 sends nothing; a gone process needs no signal.
			if err := me.signal(0); pidfd && tc.stopped != (err == nil) {
				t.Fatalf("signal = %v", err)
			}
			live, err = running(dir)
			if tc.stopped != (err == nil && !live) {
				t.Fatalf("running = %v, %v", live, err)
			}
			err = waitForStop(t.Context(), func() (bool, error) { return running(dir) }, func() error { return nil }, nil)
			if tc.stopped != (err == nil) {
				t.Fatalf("waitForStop = %v", err)
			}
			if !tc.stopped && errors.Is(err, unix.ESRCH) {
				t.Fatal("fixture: a non-exit case reported ESRCH")
			}
		})
	}
}

// archyAstra: one process exiting during the read does not end the wait while
// its peer (here the helper) still runs.
func TestExitDuringIdentityReadKeepsWaitingForPeer(t *testing.T) {
	me, err := identity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	peer, err := identity(os.Getppid())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = writeState(dir, runtimeState{Helper: me, VM: peer, Dir: "/tmp/yfc-fixture"}); err != nil {
		t.Fatal(err)
	}
	vmStat := fmt.Sprintf("/proc/%d/stat", peer.PID)
	readProcStat = func(path string) ([]byte, error) {
		if path == vmStat {
			return nil, &fs.PathError{Op: "read", Path: path, Err: unix.ESRCH}
		}
		return os.ReadFile(path)
	}
	t.Cleanup(func() { readProcStat = os.ReadFile })
	if live, err := running(dir); err != nil || !live {
		t.Fatalf("running with a live helper = %v, %v", live, err)
	}
	held := errors.New("still waiting")
	polls := 0
	err = waitForStop(t.Context(), func() (bool, error) { return running(dir) }, func() error {
		if polls++; polls == 3 {
			return held
		}
		return nil
	}, nil)
	if !errors.Is(err, held) || polls != 3 {
		t.Fatalf("the wait ended while the helper ran: %v after %d polls", err, polls)
	}
}
