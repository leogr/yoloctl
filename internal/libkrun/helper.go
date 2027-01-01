//go:build libkrun && (linux || darwin)

package libkrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/containers/gvisor-tap-vsock/pkg/types"
	"github.com/containers/gvisor-tap-vsock/pkg/virtualnetwork"
	"github.com/leogr/yoloctl/internal/ext4sb"
	"github.com/leogr/yoloctl/internal/guestbinary"
	"github.com/leogr/yoloctl/internal/rotatelog"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

// Helper runs in the separate private vm-internal process. Linux delivers
// the parent death signal on exit of the exact thread that started the child.
func Helper(parent context.Context, name string) (result error) {
	if runtime.GOOS == "darwin" {
		if err := hostReady(); err != nil {
			return err
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ctx, cancel := signal.NotifyContext(parent, syscall.SIGTERM, syscall.SIGINT)
	defer cancel()

	var starter process
	if _, err := fmt.Fscanln(os.Stdin, &starter.PID, &starter.Start); err != nil || starter.PID != os.Getppid() {
		return errors.New("missing starting command. Run space start again to boot the VM")
	}
	d := Driver{}
	dir, err := d.InstanceDir(name)
	if err != nil {
		return err
	}
	owner, err := lockFile(filepath.Join(dir, "lock"))
	if err != nil {
		return err
	}
	defer func() { _ = owner.Close() }()
	// A previous CLI may have died before this helper even took the lock.
	if err := starter.requireStarter(); err != nil {
		return err
	}
	if live, err := recordedRunning(dir); err != nil {
		return err
	} else if live {
		return errors.New("VM is already running")
	}

	c, err := readConfig(dir)
	if err != nil {
		return err
	}
	b, err := spaceconfig.LoadBootstrap(name)
	if err != nil {
		return err
	}
	if b.VM.Backend != d.Kind() || b.DiskID != c.Spec.DiskID || b.VM.Image != c.Spec.Image || b.UID != c.UID || b.GID != c.GID {
		return errors.New("libkrun instance differs from selected bootstrap")
	}
	dataDir, err := d.AccountDiskDir(c.Spec.DiskID)
	if err != nil {
		return err
	}
	diskLock, err := lockFile(filepath.Join(dataDir, "lock"))
	if err != nil {
		return err
	}
	defer func() { _ = diskLock.Close() }()

	progress := &prepProgress{out: os.Stderr, now: time.Now, last: time.Now()}
	ctx = context.WithValue(ctx, prepProgressKey{}, progress)
	media, err := openImageReporting(ctx, c.Spec.Image, filepath.Base(c.Spec.Image), progress.add)
	if err != nil {
		return err
	}
	defer func() { _ = media.Close() }()
	if c.Image != media.Image {
		return errors.New("libkrun image changed; select a verified replacement with --vm-image")
	}

	data, _, err := d.openDataDisk(c.Spec.DiskID, unix.O_RDWR)
	if err != nil {
		return err
	}
	defer func() { _ = data.Close() }()
	system, err := openLocked(filepath.Join(dir, "system.ext4"), unix.O_RDWR)
	if err != nil {
		return err
	}
	defer func() { _ = system.Close() }()
	storage := &backingStorage{files: []*os.File{data, system}, sample: hostAvailable}
	if err = storage.require(hostStorageStartFree); err != nil {
		return err
	}

	self, err := os.Executable()
	if err != nil {
		return err
	}
	guest, err := bootController(self, c.Image.GuestArch, progress.add)
	if err != nil {
		return err
	}
	grow, err := pendingGrow(b, c.Spec.DiskID)
	if err != nil {
		return err
	}
	boot, err := bootDisk(ctx, dir, vmwire.Boot{Schema: vmwire.Protocol, Name: name, DiskID: c.Spec.DiskID, UID: c.UID, GID: c.GID, Mounts: c.Spec.Mounts, DataDiskGrow: grow}, guest)
	if err != nil {
		return err
	}
	defer func() { _ = boot.Close() }()
	shares, err := openFolders(c.Spec.Mounts)
	if err != nil {
		return err
	}
	defer closeFiles(shares)
	if c.Spec.Format {
		if err = allowFormat(b, c.Spec.DiskID); err != nil {
			return err
		}
		st, err := data.Stat()
		if err != nil {
			return err
		}
		if err = (&backingStorage{files: []*os.File{data}, sample: hostAvailable}).require(hostStorageStartFree + vmapi.FormatAllocation(d.Kind(), uint64(st.Size()))); err != nil {
			return err
		}
		next, err := formatData(ctx, data, formatDisk)
		if err != nil {
			return err
		}
		_ = data.Close()
		data, storage.files[0] = next, next
		c.Spec.Format = false
		if err = writeRecord(dir, "vm.json", c); err != nil {
			return err
		}
	}

	// Read the final filesystems after any first-start format, through
	// the same locked handles the child inherits as data and system.
	dataUUID, systemUUID, err := launchDiskUUIDs(data, system, b.DiskUUID)
	if err != nil {
		return err
	}

	private, err := makePrivateDir()
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(private) }()
	sockets := Sockets{Network: filepath.Join(private, "net"), SSH: filepath.Join(private, "ssh"), Forward: filepath.Join(private, "forward")}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	if err = serveNetwork(ctx, sockets.Network, stop); err != nil {
		return err
	}
	w, finish, err := openHelperLog(filepath.Join(dir, "vm.log"), logTail)
	if err != nil {
		return err
	}
	defer func() { finish(result) }()
	log := slog.New(slog.NewTextHandler(w.BestEffort(), nil))
	slog.SetDefault(log)

	child, err := launcherCommand(media.Launcher, c.Spec.Image)
	if err != nil {
		return err
	}
	// Match LaunchLine exactly. The parent never issues LOCK_UN, even on
	// failure. The child retains the descriptions until it exits.
	child.ExtraFiles = append([]*os.File{media.Kernel, media.Rootfs, data, system, boot}, shares...)
	// Give os/exec distinct writers so that console and diagnostics have
	// independent drains, while the rotating file serializes writes.
	child.Stdout = w.BestEffort()
	child.Stderr = struct{ io.Writer }{w.BestEffort()}
	return supervise(ctx, dir, private, starter, child, storage, log, func() ([]byte, error) {
		for _, f := range []*os.File{data, system} {
			if err := checkDiskHandle(f); err != nil {
				return nil, err
			}
		}
		return LaunchLine(c.Spec, c.UID, c.GID, sockets, time.Now(), dataUUID, systemUUID, b.VM.RefusesSharedFileMemory())
	})
}

func bootController(self, arch string, report func(int)) (guestbinary.Artifact, error) {
	guest, err := guestbinary.ResolveReporting(self, arch, report)
	if err != nil {
		return guestbinary.Artifact{}, fmt.Errorf("missing matching Linux/%s controller, run make build-libkrun", arch)
	}
	return guest, nil
}

func makePrivateDir() (string, error) {
	parent, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", err
	}
	return os.MkdirTemp(parent, "ykr-")
}

func launchDiskUUIDs(data, system io.ReaderAt, savedData string) (string, string, error) {
	d, err := ext4sb.Read(data)
	if err != nil {
		return "", "", fmt.Errorf("read libkrun data disk UUID: %w", err)
	}
	s, err := ext4sb.Read(system)
	if err != nil {
		return "", "", fmt.Errorf("read libkrun system disk UUID: %w", err)
	}
	const zero = "00000000-0000-0000-0000-000000000000"
	if d.UUID == zero || s.UUID == zero || d.UUID == s.UUID {
		return "", "", errors.New("libkrun needs distinct nonzero data and system disk UUIDs. Restore the original disk pair")
	}
	if savedData != "" && d.UUID != savedData {
		return "", "", errors.New("libkrun data disk UUID differs from the saved one. Restore this space's original data disk")
	}
	return d.UUID, s.UUID, nil
}

func closeFiles(files []*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}

func openFolders(mounts []vmapi.Mount) ([]*os.File, error) {
	files := make([]*os.File, 0, len(mounts))
	for _, m := range mounts {
		if !filepath.IsAbs(m.Location) || filepath.Clean(m.Location) != m.Location {
			closeFiles(files)
			return nil, fmt.Errorf("require a canonical folder path for %q", m.Location)
		}
		fd, err := unix.Open(m.Location, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			closeFiles(files)
			return nil, fmt.Errorf("open shared folder %s: %w", m.Location, err)
		}
		files = append(files, os.NewFile(uintptr(fd), m.Location))
	}
	return files, nil
}

// The guest opens exactly one network stream. A lost stream retires this VM
// rather than reconnecting or replaying operations.
func serveNetwork(ctx context.Context, path string, stop context.CancelCauseFunc) error {
	network, err := virtualnetwork.New(&types.Configuration{
		MTU: 1500, Subnet: "192.168.127.0/24", GatewayIP: "192.168.127.1", GatewayMacAddress: "5a:94:ef:e4:0c:dd",
		GatewayVirtualIPs: []string{"192.168.127.1"}, DHCPStaticLeases: map[string]string{"192.168.127.2": "5a:94:ef:e4:0c:ee"}, Protocol: types.QemuProtocol,
	})
	if err != nil {
		return err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	context.AfterFunc(ctx, func() { _ = ln.Close() })
	go func() {
		defer func() { _ = ln.Close() }()
		conn, err := ln.Accept()
		if err == nil {
			defer func() { _ = conn.Close() }()
			closeConn := context.AfterFunc(ctx, func() { _ = conn.Close() })
			defer closeConn()
			err = network.AcceptQemu(ctx, conn)
		}
		if ctx.Err() == nil {
			stop(errors.Join(errors.New("libkrun VM network ended"), err))
		}
	}()
	return nil
}

// supervise publishes a pending launch before exec and an exact child
// identity before the first byte on stdin. The pipe stays open for the VM.
func supervise(parent context.Context, dir, private string, starter process, child *exec.Cmd, storage *backingStorage, log *slog.Logger, line func() ([]byte, error)) (result error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	me, err := identity(os.Getpid())
	if err != nil {
		return err
	}
	if err = storage.require(hostStorageStartFree); err != nil {
		return err
	}
	pipe, err := child.StdinPipe()
	if err != nil {
		return err
	}
	defer func() { _ = pipe.Close() }()
	state := runtimeState{Helper: me, Dir: private, LaunchPending: true}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = writeState(dir, state); err != nil {
		return err
	}
	if err = child.Start(); err != nil {
		state.LaunchPending = false
		return errors.Join(err, writeState(dir, state))
	}
	vmProcess, done, vm, identityErr := watchChild(child)
	// Network EOF can cancel ctx before the launcher exits. Keep the
	// read-only storage status available through the child wait below.
	status, closeStatus := context.WithCancel(context.WithoutCancel(ctx))
	defer closeStatus()
	reaped := false
	defer func() {
		cancel()
		if !reaped {
			_ = vmProcess.Kill()
			select {
			case exit := <-done:
				if child.ProcessState != nil && child.ProcessState.ExitCode() > 0 {
					result = errors.Join(result, childExit(exit))
				}
			case <-time.After(bootSettlementWait):
				result = errors.Join(result, errors.New("VM child termination could not be established; keep the disks"))
				return
			}
		}
		if child.ProcessState == nil {
			result = errors.Join(result, errors.New("VM exit unconfirmed; retain disks"))
			return
		}
		// Only a successful Wait can clear a pending launch after exec.
		if state.LaunchPending {
			state.LaunchPending = false
			state.VM = process{}
			result = errors.Join(result, writeState(dir, state))
		}
	}()
	if identityErr != nil {
		return identityErr
	}
	state.VM = vm
	guard := &hostStorageGuard{check: storage.require, signal: func(sig unix.Signal) error {
		return signalChild(vmProcess, vm, sig)
	}, log: log}
	if err = guard.serve(status, private); err != nil {
		return err
	}
	active := state
	active.LaunchPending = false
	step, closeForce, err := active.armForce(ctx, guard)
	if err != nil {
		return err
	}
	defer closeForce()
	if err = writeState(dir, active); err != nil {
		return err
	}
	state = active
	raw, err := line()
	if err != nil {
		return err
	}
	if err = storage.require(hostStorageStartFree); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// The exact child is now visible to stop. If the initiating CLI lost its
	// lifecycle lock before publication, settle this child without booting.
	if err = starter.requireStarter(); err != nil {
		return err
	}
	// A child stalled before reading its launch description must still stop.
	written := make(chan error, 1)
	go func() { _, err := pipe.Write(raw); written <- err }()
	select {
	case err = <-written:
		if err != nil {
			return fmt.Errorf("send libkrun launch description: %w", err)
		}
	case err = <-done:
		reaped = true
		return errors.Join(errors.New("VM child exited before boot"), childExit(err))
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	watched := make(chan struct{})
	go func() { defer close(watched); guard.watch(ctx, step) }()
	defer func() { cancel(); <-watched }()
	if runtime.GOOS != "darwin" {
		forwarded := make(chan struct{})
		go func() {
			defer close(forwarded)
			forwardPorts(ctx, dir, private, func() bool { return guard.snapshot().Paused })
		}()
		defer func() { cancel(); <-forwarded }()
	}
	select {
	case err := <-done:
		reaped = true
		return childExit(err)
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

func openHelperLog(path string, limit int64) (*rotatelog.Writer, func(error), error) {
	w, err := rotatelog.Open(path, limit)
	if err != nil {
		return nil, nil, err
	}
	finish, drained, err := rotatelog.CaptureStdio(w.BestEffort())
	if err != nil {
		_ = w.Close()
		return nil, nil, err
	}
	return w, func(result error) {
		// Only the helper uses this pipe. The VM has separate drains.
		// Close stderr before vm-internal can print the same error again.
		finish()
		<-drained
		if result != nil {
			_, _ = fmt.Fprintln(w, "VM:", result)
		}
		_ = w.Close()
	}, nil
}

// Preserve the launcher exit for diagnostics. Never retry after a reset or panic.
func childExit(err error) error {
	if err == nil {
		return nil
	}
	reason := "unexpected exit"
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		switch exit.ExitCode() {
		case 10:
			reason = "invalid launch description"
		case 11:
			reason = "invalid inherited file"
		case 13:
			reason = "engine setup or run failed"
		case 14:
			reason = "engine panic"
		case 20:
			reason = "helper lost"
		case 30:
			reason = "guest reset"
		}
	}
	return fmt.Errorf("libkrun child %s: %w", reason, err)
}
