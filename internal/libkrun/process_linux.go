//go:build libkrun

package libkrun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func cloneFile(src *os.File, path string) error {
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	return errors.Join(unix.IoctlFileClone(int(dst.Fd()), int(src.Fd())), dst.Close())
}

func launcherCommand(f *os.File, _ string) (*exec.Cmd, error) {
	raiseOpenFiles()
	// Resolve the verified file through the helper, not a potentially renumbered
	// child descriptor. ExtraFiles starts with the kernel in slot three.
	cmd := exec.Command(fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), f.Fd()))
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	return cmd, nil
}

func hostReady() error {
	kvm, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("libkrun requires accessible /dev/kvm: %w", err)
	}
	return kvm.Close()
}

func identity(pid int) (process, error) {
	b, e := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if e != nil {
		return process{}, e
	}
	i := strings.LastIndex(string(b), ") ")
	if i < 0 {
		return process{}, errors.New("invalid process identity")
	}
	tail := string(b[i+2:])
	fields := strings.Fields(tail)
	if len(fields) < 20 {
		return process{}, errors.New("short process identity")
	}
	if fields[0] == "Z" {
		return process{}, os.ErrNotExist
	}
	if _, err := strconv.ParseUint(fields[19], 10, 64); err != nil {
		return process{}, err
	}
	return process{pid, fields[19]}, nil
}

// Keep the Linux waiter and the original cleanup handle. Guard signals
// and forced stop still use pidfds.
func watchChild(cmd *exec.Cmd) (*os.Process, <-chan error, process, error) {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	id, err := identity(cmd.Process.Pid)
	return cmd.Process, done, id, err
}

func signalChild(_ *os.Process, p process, sig unix.Signal) error {
	return p.signal(sig)
}

func (p process) signal(sig unix.Signal) error {
	if p.PID <= 1 || p.Start == "" {
		return errors.New("missing process identity")
	}
	fd, e := unix.PidfdOpen(p.PID, 0)
	if errors.Is(e, unix.ESRCH) {
		return nil
	}
	if e != nil {
		return e
	}
	defer func() { _ = unix.Close(fd) }()
	current, e := identity(p.PID)
	if gone(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if current != p {
		return nil
	}
	return unix.PidfdSendSignal(fd, sig, nil, 0)
}

func (s runtimeState) forceStop(ctx context.Context) error {
	if live, e := s.VM.alive(); e != nil {
		return e
	} else if live {
		if e = ctx.Err(); e != nil {
			return e
		}
		if e = s.VM.signal(unix.SIGKILL); e != nil {
			return e
		}
	}
	if live, e := s.Helper.alive(); e != nil {
		return e
	} else if live {
		if e = ctx.Err(); e != nil {
			return e
		}
		if e = s.Helper.signal(unix.SIGTERM); e != nil {
			return e
		}
	}
	return nil
}

// Linux already signals the owner via pidfd.
func (runtimeState) armForce(_ context.Context, g *hostStorageGuard) (func() error, func(), error) {
	return g.step, func() {}, nil
}
