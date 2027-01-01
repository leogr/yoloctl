//go:build libkrun

package libkrun

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

func cloneFile(src *os.File, path string) error {
	return unix.Fclonefileat(int(src.Fd()), unix.AT_FDCWD, path, 0)
}

func launcherCommand(f *os.File, dir string) (*exec.Cmd, error) {
	raiseOpenFiles()
	// Darwin requires the executable path for the signed launcher.
	path := filepath.Join(dir, "launcher")
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	named, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(opened, named) {
		return nil, errors.New("libkrun launcher changed after image verification")
	}
	return exec.Command(path), nil
}

func identity(pid int) (process, error) {
	entries, err := unix.SysctlKinfoProcSlice("kern.proc.pid", pid)
	if err != nil {
		return process{}, err
	}
	if len(entries) == 0 {
		return process{}, os.ErrNotExist
	}
	if len(entries) != 1 || int(entries[0].Proc.P_pid) != pid {
		return process{}, errors.New("uncertain libkrun process identity")
	}
	p := entries[0].Proc
	if p.P_stat == 5 { // SZOMB
		return process{}, os.ErrNotExist
	}
	started := p.P_starttime.Sec*1_000_000 + int64(p.P_starttime.Usec)
	if started <= 0 {
		return process{}, errors.New("missing libkrun process creation time")
	}
	return process{pid, strconv.FormatInt(started, 10)}, nil
}

// On Darwin os.Process.Signal uses a PID. Wait can otherwise reap the
// child and free its PID during delivery (Go issue 13987).
type directChild struct {
	mu      sync.Mutex
	retired bool
	deliver func(os.Signal) error
}

func (c *directChild) Signal(sig os.Signal) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.retired {
		return os.ErrProcessDone
	}
	return c.deliver(sig)
}

func (c *directChild) Kill() error { return c.Signal(os.Kill) }

func (c *directChild) reap(wait func() error) error {
	c.mu.Lock()
	c.retired = true
	c.mu.Unlock()
	return wait()
}

// Both the starter and the helper own one direct child. Read its identity
// before it can be reaped. Even when that lookup fails, keep cleanup and
// the sole waiter attached to the original child.
func watchChild(cmd *exec.Cmd) (*directChild, <-chan error, process, error) {
	c := &directChild{deliver: cmd.Process.Signal}
	done := make(chan error, 1)
	pid := cmd.Process.Pid
	id, err := identity(pid)
	go func(observed error) {
		// A zombie or absent entry permits retirement. An uncertain
		// observation leaves signals available and exit unconfirmed.
		for !gone(observed) {
			time.Sleep(100 * time.Millisecond)
			_, observed = identity(pid)
		}
		done <- c.reap(cmd.Wait)
	}(err)
	return c, done, id, err
}

func signalChild(child *directChild, _ process, sig unix.Signal) error {
	return child.Signal(sig)
}
