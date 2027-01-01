//go:build libkrun

package libkrun

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/vmapi"
	"golang.org/x/sys/unix"
)

const stopSocket = "stop.sock"

// The trial takes macOS 15.3 and later.
func checkMacVersion(version string) error {
	var major, minor int
	if n, err := fmt.Sscanf(version, "%d.%d", &major, &minor); n < 1 {
		return fmt.Errorf("read the macOS version %q: %w", version, err)
	}
	if major < 15 || major == 15 && minor < 3 {
		return fmt.Errorf("libkrun on a Mac needs macOS 15.3 or later, and this one has %s. Update macOS or use Lima", version)
	}
	return nil
}

func hostReady() error {
	version, err := unix.Sysctl("kern.osproductversion")
	if err != nil {
		return fmt.Errorf("read the macOS version: %w", err)
	}
	if err := checkMacVersion(version); err != nil {
		return err
	}
	return checkSocketParent()
}

// os.MkdirTemp appends a decimal uint32 to "ykr-". Account for its
// longest spelling and all helper endpoints before installing or starting.
func checkSocketParent() error {
	// Match makePrivateDir's cleaned parent. Stat follows the Mac's /var
	// alias, but the socket addresses use the spelling passed to MkdirTemp.
	tmp := filepath.Clean(os.TempDir())
	const remedy = "set TMPDIR to a private absolute directory you own with mode 0700"
	if !filepath.IsAbs(tmp) {
		return errors.New(remedy)
	}
	var st unix.Stat_t
	if err := unix.Stat(tmp, &st); err != nil {
		return fmt.Errorf("inspect TMPDIR %q: %w. %s", tmp, err, remedy)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || int(st.Uid) != os.Geteuid() ||
		st.Mode&0o077 != 0 || st.Mode&0o300 != 0o300 {
		return fmt.Errorf("cannot use TMPDIR %q for private VM sockets. %s", tmp, remedy)
	}
	return checkSocketPaths(filepath.Join(tmp, "ykr-4294967295"))
}

func checkSocketPaths(dir string) error {
	for _, name := range []string{"net", "ssh", "forward", hostStorageSocket, stopSocket} {
		if len(filepath.Join(dir, name)) >= len(unix.RawSockaddrUnix{}.Path) {
			return errors.New("choose a shorter TMPDIR for the VM sockets, using a private absolute directory you own with mode 0700")
		}
	}
	return nil
}

// Only the owning helper can signal an unreaped child on Darwin. The
// private directory belongs to one run. A stale record must never stop
// the next run even if a directory name is reused.
func (s runtimeState) stopRequest() string {
	return fmt.Sprintf("%d %s %d %s\n", s.Helper.PID, s.Helper.Start, s.VM.PID, s.VM.Start)
}

func (s runtimeState) forceStop(ctx context.Context) error {
	if s.LaunchPending {
		return errors.New("VM launch is pending. Retry stop once the helper publishes its child")
	}
	if live, err := s.VM.alive(); err != nil || !live {
		return err
	}
	c, err := dialPrivate(ctx, s.Dir, stopSocket)
	if err == nil {
		err = s.exchangeStop(ctx, c)
	} else {
		err = fmt.Errorf("contact the owning VM helper: %w", err)
	}
	if err != nil {
		// The helper may have reaped the child and closed the connection
		// before the reply arrived. Observe once without replaying the stop.
		if live, observed := s.VM.alive(); observed == nil && !live {
			return nil
		}
	}
	return err
}

func (s runtimeState) exchangeStop(ctx context.Context, c net.Conn) error {
	defer func() { _ = c.Close() }()
	cancel := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := io.WriteString(c, s.stopRequest()); err != nil {
		return err
	}
	var reply [1]byte
	if _, err := io.ReadFull(c, reply[:]); err != nil {
		return errors.Join(ctx.Err(), err)
	}
	switch reply[0] {
	case 'Y':
		return nil
	case 'P':
		return fmt.Errorf("%w: free space on both backing filesystems before stopping", vmapi.ErrHostStoragePaused)
	case 'L':
		return errors.New("cannot confirm storage headroom. Check free space on both backing filesystems before retrying")
	default:
		return errors.New("VM stop declined. Check the current VM with space list before retrying")
	}
}

// Install before publishing this pair. Serialize the final fresh pressure
// check with the monitor, including its signal and state update. The
// separate read-only status endpoint remains available during a sample.
func (s runtimeState) armForce(parent context.Context, g *hostStorageGuard) (func() error, func(), error) {
	ln, err := net.Listen("unix", filepath.Join(s.Dir, stopSocket))
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	context.AfterFunc(ctx, func() { _ = ln.Close() })
	var transition sync.Mutex
	step := func() error {
		transition.Lock()
		defer transition.Unlock()
		return g.step()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = ln.Close() }()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if s.handleStop(ctx, c, g, &transition) {
				return
			}
		}
	}()
	return step, func() { cancel(); <-done }, nil
}

func (s runtimeState) handleStop(ctx context.Context, c net.Conn, g *hostStorageGuard, transition *sync.Mutex) bool {
	defer func() { _ = c.Close() }()
	cancel := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer cancel()
	if err := c.SetDeadline(time.Now().Add(bootSettlementWait)); err != nil {
		return false
	}
	want := s.stopRequest()
	got, err := bufio.NewReader(c).ReadSlice('\n')
	reply := byte('N')
	if err == nil && string(got) == want {
		transition.Lock()
		reply = g.tryForce(ctx)
		transition.Unlock()
	}
	_, _ = c.Write([]byte{reply})
	return reply == 'Y'
}

func (g *hostStorageGuard) tryForce(ctx context.Context) byte {
	if ctx.Err() != nil {
		return 'N'
	}
	if g.snapshot().Paused {
		return 'P'
	}
	if g.check(hostStoragePauseFree) != nil {
		return 'L'
	}
	if ctx.Err() != nil {
		return 'N'
	}
	if err := g.signal(unix.SIGKILL); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return 'N'
	}
	return 'Y'
}
