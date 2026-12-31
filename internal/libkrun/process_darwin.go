//go:build libkrun

package libkrun

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

func hostReady() error { return nil }

func cloneFile(src *os.File, path string) error {
	return unix.Fclonefileat(int(src.Fd()), unix.AT_FDCWD, path, 0)
}

func launcherCommand(f *os.File, dir string) (*exec.Cmd, error) {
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

// Use the original unreaped child handle when stopping and resuming a
// writer. A PID read from disk never establishes ownership for this path.
func signalChild(child *os.Process, _ process, sig unix.Signal) error {
	return child.Signal(sig)
}

// Losing the helper never authorizes adopting its child.
func (p process) signal(sig unix.Signal) error {
	if p.PID <= 1 || p.Start == "" {
		return errors.New("missing process identity")
	}
	live, err := p.alive()
	if err != nil || !live {
		return err
	}
	return unix.Kill(p.PID, sig)
}
