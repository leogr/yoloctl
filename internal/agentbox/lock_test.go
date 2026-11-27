package agentbox

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/layout"
	"golang.org/x/sys/unix"
)

func TestLockConfig_Acquires(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	release, err := LockConfig("default", "coder")
	if err != nil {
		t.Fatalf("LockConfig: %v", err)
	}
	defer release()
	// Lock file exists on disk after acquisition.
	dir, _ := layout.BoxesDir("default")
	if _, err := exec.Command("test", "-f", filepath.Join(dir, "coder.lock")).Output(); err != nil {
		// `test -f` exits non-zero when file missing. Use Go's
		// os.Stat for a cleaner error.
		t.Errorf("lock file not created at expected path under %s", dir)
	}
}

func TestLockConfig_ReleaseLetsSecondAcquire(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	release, err := LockConfig("default", "coder")
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}
	release()
	// After release the next acquire should succeed immediately.
	release2, err := LockConfig("default", "coder")
	if err != nil {
		t.Fatalf("second lock after release: %v", err)
	}
	release2()
}

func TestLockConfig_BlocksConcurrentProcess(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir, err := layout.BoxesDir("default")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	holder := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLockConfigHolderProcess$")
	holder.Env = append(os.Environ(), "YOLOCTL_TEST_LOCK_CONFIG_HOLDER=1")
	holder.Stderr = os.Stderr
	release, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	state, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		_ = release.Close()
		if !waited {
			_ = holder.Process.Kill()
			_ = holder.Wait()
		}
	}()
	status := bufio.NewReader(state)
	expect := func(want string) {
		t.Helper()
		if got, err := status.ReadString('\n'); err != nil || got != want+"\n" {
			t.Fatalf("lock holder status=%q err=%v, want %q", got, err, want)
		}
	}
	expect("locked")

	// An actual nonblocking attempt distinguishes lock contention from a
	// contender that has simply not been scheduled yet.
	f, err := os.OpenFile(filepath.Join(dir, "coder.lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); !errors.Is(err, unix.EWOULDBLOCK) {
		t.Fatalf("expected external LockConfig to hold coder.lock: %v", err)
	}

	attempting := make(chan struct{})
	acquired := make(chan error, 1)
	go func() {
		close(attempting)
		unlock, err := LockConfig("default", "coder")
		if err == nil {
			unlock()
		}
		acquired <- err
	}()
	<-attempting
	select {
	case err := <-acquired:
		t.Fatalf("LockConfig returned before the holder was released: %v", err)
	case <-time.After(300 * time.Millisecond):
		// The holder has already proved it owns the lock and cannot release
		// early. Give a fail-fast contender time to report its error.
	}
	if _, err := io.WriteString(release, "r"); err != nil {
		t.Fatal(err)
	}
	expect("released")
	select {
	case err := <-acquired:
		if err != nil {
			t.Fatalf("LockConfig contender: %v", err)
		}
	case <-ctx.Done():
		t.Fatalf("LockConfig contender did not finish after release: %v", ctx.Err())
	}
	if err := release.Close(); err != nil {
		t.Fatal(err)
	}
	err = holder.Wait()
	waited = true
	if err != nil {
		t.Fatal(err)
	}
}

func TestLockConfigHolderProcess(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_LOCK_CONFIG_HOLDER") != "1" {
		return
	}
	unlock, err := LockConfig("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintln(os.Stdout, "locked")
	var release [1]byte
	if _, err := io.ReadFull(os.Stdin, release[:]); err != nil || release[0] != 'r' {
		unlock()
		t.Fatalf("lock release signal=%q err=%v", release, err)
	}
	unlock()
	_, _ = fmt.Fprintln(os.Stdout, "released")
	// Keep the child alive until the parent observes that unlock did the work.
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal(err)
	}
}

func TestLockConfig_RejectsBadName(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	// Invalid name should fail through layout.BoxPath's validation.
	// path before any file work happens. ".." is the classic
	// path-traversal probe.
	_, err := LockConfig("default", "..")
	if err == nil {
		t.Fatal("expected error for invalid name, got nil")
	}
	// Validation happens inside layout.BoxLockPath before any file
	// work. Acceptable as long as some error surfaces.
	if !strings.Contains(err.Error(), "..") && !strings.Contains(err.Error(), "lock") {
		t.Errorf("error %q should mention either the bad name or the lock file", err.Error())
	}
}
