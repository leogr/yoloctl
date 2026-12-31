//go:build libkrun && (linux || darwin)

package libkrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/leogr/yoloctl/internal/rotatelog"
	"github.com/leogr/yoloctl/internal/vmapi"
	"golang.org/x/sys/unix"
)

const (
	bootIdleTimeout       = 2 * time.Minute
	bootReadyProbeTimeout = 10 * time.Second
)

// The helper's stderr already feeds the observed boot log. Count completed
// I/O only. A blocked read, write or sync cannot refresh the idle clock.
type prepProgress struct {
	out  io.Writer
	now  func() time.Time
	last time.Time
	done int64
}

func (p *prepProgress) add(n int) {
	if p == nil || n <= 0 {
		return
	}
	p.done += int64(n)
	if now := p.now(); now.Sub(p.last) >= bootIdleTimeout/4 {
		p.last = now
		_, _ = fmt.Fprintf(p.out, "yoloctl: VM preparation: %d bytes\n", p.done)
	}
}

func (p *prepProgress) Write(b []byte) (int, error) {
	p.add(len(b))
	return len(b), nil
}

type prepProgressKey struct{}

func progressFrom(ctx context.Context) *prepProgress {
	p, _ := ctx.Value(prepProgressKey{}).(*prepProgress)
	return p
}

// bootActivity observes validated current log generations without replaying
// retained history. Rotation is coarse activity, never proof of readiness.
type bootActivity struct {
	previous os.FileInfo
	last     time.Time
	detached bool
	noticeAt time.Time
	log      *slog.Logger
}

func newBootActivity(ctx context.Context, path string, now time.Time) (*bootActivity, error) {
	st, err := bootLogStat(path)
	if err != nil {
		return nil, err
	}
	// Inspect the caller before Start adds its own cancellation channel.
	a := &bootActivity{previous: st, last: now, detached: ctx.Done() == nil}
	if !a.detached {
		a.noticeAt = now.Add(30 * time.Second)
		a.log = slog.Default()
	}
	return a, nil
}

func bootLogStat(path string) (os.FileInfo, error) {
	f, err := rotatelog.OpenRead(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return f.Stat()
}

func (a *bootActivity) observe(path string, now time.Time) error {
	st, err := bootLogStat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("observe boot output %s: %w", path, err)
	}
	if err == nil {
		if (os.SameFile(a.previous, st) && st.Size() > a.previous.Size()) || (!os.SameFile(a.previous, st) && st.Size() > 0) {
			a.last = now
		}
		a.previous = st
	}
	if a.detached && now.Sub(a.last) >= bootIdleTimeout {
		return fmt.Errorf("VM boot produced no new output for %s; inspect %s", bootIdleTimeout, path)
	}
	return nil
}

// A successful SSH probe still needs a live VM owned by this start.
func (a *bootActivity) afterProbe(ctx context.Context, now time.Time, ready bool, alive func() error) (bool, error) {
	if err := context.Cause(ctx); err != nil {
		return false, err
	}
	if ready {
		if err := alive(); err != nil {
			return false, err
		}
		err := context.Cause(ctx)
		return err == nil, err
	}
	if !a.noticeAt.IsZero() && !now.Before(a.noticeAt) {
		a.noticeAt = time.Time{}
		a.log.Info("Still waiting for the VM. Loading box images on first start can take several minutes. Ctrl+C cancels.", "actor", "vm", "executor", "libkrun")
	}
	return false, nil
}

func (d Driver) Start(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := hostReady(); err != nil {
		return err
	}
	dir, e := d.InstanceDir(name)
	if e != nil {
		return e
	}
	live, e := running(dir)
	if e != nil {
		return e
	}
	if live {
		s, err := readState(dir)
		if err != nil {
			return err
		}
		if err := checkHostStoragePause(ctx, s); err != nil {
			return err
		}
		if s.LaunchPending || s.VM.PID == 0 {
			return errors.New("VM is starting; wait for its current start to finish")
		}
		return nil
	}
	c, e := readConfig(dir)
	if e != nil {
		return e
	}
	dataDir, e := d.AccountDiskDir(c.Spec.DiskID)
	if e != nil {
		return e
	}
	if e = requireHostStorage(filepath.Join(dir, "system.ext4"), filepath.Join(dataDir, "data.ext4")); e != nil {
		return e
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}

	log, e := rotatelog.OpenStartupFile(filepath.Join(dir, "vm.log"))
	if e != nil {
		return e
	}
	defer func() { _ = log.Close() }()
	starter, e := identity(os.Getpid())
	if e != nil {
		return e
	}
	helper := exec.Command(exe, "vm-internal", "libkrun-helper", name)
	helper.Stdin = strings.NewReader(fmt.Sprintf("%d %s\n", starter.PID, starter.Start))
	helper.Stdout, helper.Stderr = log, log
	helper.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	activity, e := newBootActivity(ctx, filepath.Join(dir, "vm.log"), time.Now())
	if e != nil {
		return e
	}
	if e = helper.Start(); e != nil {
		return e
	}
	done := make(chan error, 1)
	go func() { done <- helper.Wait() }()
	ready, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	owner, identityErr := identity(helper.Process.Pid)
	if identityErr != nil {
		cancel(fmt.Errorf("observe launched helper: %w", identityErr))
	}
	published := false
	alive := func() error { return bootVMAlive(dir, owner, &published) }
	for {
		if err := activity.observe(filepath.Join(dir, "vm.log"), time.Now()); err != nil {
			cancel(err)
		}
		if err := alive(); err != nil {
			cancel(err)
		}
		probe, stop := context.WithTimeout(ready, bootReadyProbeTimeout)
		out, err := d.Shell(probe, name, "", []string{"test", "-f", "/run/yoloctl-vm/ready"}).CombinedOutput()
		stop()
		select {
		case e := <-done:
			return fmt.Errorf("VM helper exited (%v); inspect %s: %s", e, filepath.Join(dir, "vm.log"), out)
		default:
		}
		ok, err := activity.afterProbe(ready, time.Now(), err == nil && published, alive)
		if err != nil {
			cancel(err)
		} else if ok {
			return nil
		}
		// A paused boot remains live with its RAM intact. Never turn storage
		// pressure into forced termination at the normal readiness deadline.
		if s, err := readState(dir); err == nil {
			// An unanswered observation must let the supervision loop recheck.
			storageProbe, stop := context.WithTimeout(ctx, time.Second)
			err = checkHostStoragePause(storageProbe, s)
			stop()
			if errors.Is(err, vmapi.ErrHostStoragePaused) {
				return err
			}
		}
		select {
		case e := <-done:
			return fmt.Errorf("VM helper exited (%v); inspect %s: %s", e, filepath.Join(dir, "vm.log"), out)
		case <-ready.Done():
			cleanupErr := settleBootFailure(context.WithoutCancel(ctx), dir, owner, published, func() error {
				return retireBootHelper(done, helper.Process.Signal, helper.Process.Kill)
			}, func(cleanup context.Context) error { return d.Stop(cleanup, name, true) })
			return errors.Join(context.Cause(ready), cleanupErr)

		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (d Driver) Stop(ctx context.Context, name string, force bool) error {
	return d.stop(ctx, name, force, d.requestPoweroff)
}

func (d Driver) stop(ctx context.Context, name string, force bool, poweroff func(context.Context, string) ([]byte, error)) error {
	dir, e := d.InstanceDir(name)
	if e != nil {
		return e
	}
	s, e := readState(dir)
	if errors.Is(e, os.ErrNotExist) {
		live, err := running(dir)
		if err != nil || !live {
			return err
		}
		s, e = readState(dir)
	}
	if e != nil {
		return e
	}
	if e = checkHostStoragePause(ctx, s); e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	var shutdownErr error
	if force {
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
	} else {
		live, e := s.VM.alive()
		if e != nil {
			return e
		}
		if live {
			if b, e := poweroff(ctx, name); e != nil {
				// Poweroff can close SSH before its successful reply arrives.
				// Observe termination without replaying or racing a disk flush.
				shutdownErr = fmt.Errorf("guest shutdown: %w: %s", e, b)
			}
		}
	}
	return waitForStop(ctx, func() (bool, error) { return running(dir) }, func() error {
		return checkHostStoragePause(ctx, s)
	}, shutdownErr)
}

func (d Driver) requestPoweroff(ctx context.Context, name string) ([]byte, error) {
	return d.Shell(ctx, name, "", []string{"sudo", "/sbin/yoloctl-init", "poweroff"}).CombinedOutput()
}

func waitForStop(ctx context.Context, running func() (bool, error), checkStorage func() error, shutdownErr error) error {
	for {
		live, e := running()
		if e != nil {
			return e
		}
		if !live {
			return nil
		}
		if e = checkStorage(); e != nil {
			return e
		}
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), shutdownErr)
		case <-time.After(10 * time.Millisecond):
		}
	}
}
