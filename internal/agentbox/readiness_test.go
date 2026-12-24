package agentbox

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/spaceenv"
)

// nativeReadiness reports whether this process may drive the readiness wait.
// The wait runs only in the space controller, whose context is installed once
// per process, so the calling test re-runs itself in a child that has it and
// keeps it out of the rest of the package's host tests.
func nativeReadiness(t *testing.T) bool {
	t.Helper()
	if os.Getenv("YOLOCTL_TEST_NATIVE_READINESS") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), "YOLOCTL_TEST_NATIVE_READINESS=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native readiness fixture: %v\n%s", err, out)
		}
		return false
	}
	disk := t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "ready", DiskID: strings.Repeat("a", 32), DiskUUID: "fixture", DiskMount: disk, ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	return true
}

// Only the container inspection is substituted: the production probe runs
// against real Unix sockets, including a stale socket inode.
func readinessSocket(t *testing.T) string {
	t.Helper()
	// Keep below sockaddr_un's path limit even with long test names on macOS.
	dir, err := os.MkdirTemp("", "yolo-ready-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	script := `#!/bin/sh
set -eu
[ "$#" = 6 ]
[ "$1 $2 $3 $4" = "inspect --type container --format" ] && [ "$5" = '{{json .State}}' ] && [ "$6" = coder ]
if [ "${YOLOCTL_TEST_INSPECT_HANG:-0}" = 1 ]; then exec sleep 30; fi
if [ -n "${YOLOCTL_TEST_EXIT_OBSERVED:-}" ]; then : > "$YOLOCTL_TEST_EXIT_OBSERVED"; fi
printf '%s\n' "${YOLOCTL_TEST_CONTAINER_STATE:-}"
`
	if err := os.WriteFile(filepath.Join(dir, "nerdctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return filepath.Join(dir, "ssh.sock")
}

// waitReady is the wait as the controller runs it, on the fixture's socket.
func waitReady(ctx context.Context, path string, timeout time.Duration) error {
	return waitForSandboxSocket(ctx, "ready", "coder", path, timeout)
}

func TestSandboxReadinessRequiresSpaceController(t *testing.T) {
	err := WaitForSandboxSocket(t.Context(), "ready", "coder", readinessWait)
	if err == nil || !strings.Contains(err.Error(), "requires the native space controller") {
		t.Fatalf("readiness ran outside the space controller: %v", err)
	}
}

func readinessListener(t *testing.T, path string, handle func(net.Conn)) *net.UnixListener {
	t.Helper()
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
			handle(conn)
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-done
	})
	return ln
}

func TestSandboxReadinessRejectsStaleSocket(t *testing.T) {
	if !nativeReadiness(t) {
		return
	}
	path := readinessSocket(t)
	ln := readinessListener(t, path, func(net.Conn) {})
	ln.SetUnlinkOnClose(false)
	_ = ln.Close()
	info, err := os.Stat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("expected a stale socket inode: %v", err)
	}
	err = waitReady(context.Background(), path, 300*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stale socket treated as ready: %v", err)
	}
	if !strings.Contains(err.Error(), "box logs coder --space ready") {
		t.Fatalf("missing startup diagnostic hint: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	readinessListener(t, path, func(conn net.Conn) {
		_, _ = io.WriteString(conn, "SSH-2.0-test-supervisor\r\n")
		_, _ = io.Copy(io.Discard, conn)
	})
	if err := waitReady(context.Background(), path, readinessWait); err != nil {
		t.Fatalf("replacement listener never became ready: %v", err)
	}
}

func TestSandboxReadinessRequiresSSHGreeting(t *testing.T) {
	if !nativeReadiness(t) {
		return
	}
	for _, mode := range []string{"missing", "silent", "wrong-protocol", "incomplete"} {
		t.Run(mode, func(t *testing.T) {
			path := readinessSocket(t)
			if mode != "missing" {
				readinessListener(t, path, func(conn net.Conn) {
					switch mode {
					case "wrong-protocol":
						_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n")
					case "incomplete":
						_, _ = io.WriteString(conn, "SSH-2.0-incomplete")
					}
					_, _ = io.Copy(io.Discard, conn)
				})
			}
			err := waitReady(context.Background(), path, 300*time.Millisecond)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("%s endpoint treated as ready: %v", mode, err)
			}
		})
	}
}

// readinessWait is the limit of a wait expected to succeed: it returns as
// soon as the supervisor answers, so only a broken wait spends it (a short
// limit failed on a loaded host while the retry was still on its way).
const readinessWait = 2 * time.Minute

func TestSandboxReadinessRetriesUntilSupervisorAnswers(t *testing.T) {
	if !nativeReadiness(t) {
		return
	}
	path := readinessSocket(t)
	var attempts atomic.Int32
	readinessListener(t, path, func(conn net.Conn) {
		if attempts.Add(1) == 1 {
			return // Listener is present but the supervisor is not serving yet.
		}
		_, _ = io.WriteString(conn, "SSH-2.0-test-supervisor\r\n")
		_, _ = io.Copy(io.Discard, conn)
	})
	if err := waitReady(context.Background(), path, readinessWait); err != nil {
		t.Fatal(err)
	}
	if got := attempts.Load(); got < 2 {
		t.Fatalf("returned without retrying failed connection: %d attempts", got)
	}
}

func TestSandboxReadinessBoundsSilentSupervisor(t *testing.T) {
	if !nativeReadiness(t) {
		return
	}
	for _, mode := range []string{"timeout", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			path := readinessSocket(t)
			// The supervisor accepts every connection and never answers.
			readinessListener(t, path, func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) })
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			want := context.DeadlineExceeded
			if mode == "canceled" {
				timer := time.AfterFunc(100*time.Millisecond, cancel)
				defer timer.Stop()
				want = context.Canceled
			}
			started := time.Now()
			err := waitReady(ctx, path, 300*time.Millisecond)
			if !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
			if elapsed := time.Since(started); elapsed > 3*time.Second {
				t.Fatalf("silent supervisor escaped deadline: %s", elapsed)
			}
		})
	}
}

func TestSandboxReadinessReportsContainerExit(t *testing.T) {
	if !nativeReadiness(t) {
		return
	}
	path := readinessSocket(t)
	observed := filepath.Join(t.TempDir(), "exit-observed")
	t.Setenv("YOLOCTL_TEST_CONTAINER_STATE", `{"Status":"exited","Running":false,"ExitCode":3}`)
	t.Setenv("YOLOCTL_TEST_EXIT_OBSERVED", observed)
	// A probe after the first definite exit would now report readiness. The
	// inspected exit must win before the poller can make that request.
	readinessListener(t, path, func(conn net.Conn) {
		if _, err := os.Stat(observed); err != nil {
			return
		}
		_, _ = io.WriteString(conn, "SSH-2.0-test-supervisor\r\n")
		_, _ = io.Copy(io.Discard, conn)
	})
	ctx, cancel := context.WithTimeout(t.Context(), readinessWait)
	defer cancel()
	err := waitReady(ctx, path, readinessWait)
	if ctx.Err() != nil {
		t.Fatalf("waited for socket timeout after container exit: %v", ctx.Err())
	}
	if err == nil || !strings.Contains(err.Error(), "exited with code 3") ||
		!strings.Contains(err.Error(), "box logs coder --space ready") {
		t.Fatalf("missing early-exit diagnostic: %v", err)
	}
}

func TestSandboxReadinessDoesNotInferExitFromUncertainState(t *testing.T) {
	if !nativeReadiness(t) {
		return
	}
	for _, state := range []string{"", "invalid", `{}`, `{"Status":"exited"}`, `{"Status":"created","ExitCode":0}`, `{"Status":"running","Running":true,"ExitCode":0}`} {
		t.Run(state, func(t *testing.T) {
			path := readinessSocket(t)
			t.Setenv("YOLOCTL_TEST_CONTAINER_STATE", state)
			err := waitReady(t.Context(), path, 200*time.Millisecond)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("uncertain state reported as exit: %v", err)
			}
		})
	}
}

func TestSandboxReadinessBoundsHungInspect(t *testing.T) {
	if !nativeReadiness(t) {
		return
	}
	path := readinessSocket(t)
	t.Setenv("YOLOCTL_TEST_INSPECT_HANG", "1")
	start := time.Now()
	err := waitReady(t.Context(), path, 300*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
		t.Fatalf("inspect escaped readiness deadline: %v", err)
	}
}

func TestNativeReadinessValidatesBoundedGreeting(t *testing.T) {
	for _, greeting := range []string{"SSH-2.0-supervisor\r\n", "HTTP/1.1 200 OK\r\n", "SSH-2.0-incomplete", "SSH-2.0-" + strings.Repeat("x", 300) + "\n"} {
		t.Run(greeting[:8], func(t *testing.T) {
			path := readinessSocket(t)
			readinessListener(t, path, func(c net.Conn) { _, _ = io.WriteString(c, greeting); _, _ = io.Copy(io.Discard, c) })
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			err := probeSandboxSSH(ctx, path)
			if (err == nil) != (greeting == "SSH-2.0-supervisor\r\n") {
				t.Fatalf("unexpected greeting result: %v", err)
			}
		})
	}
}
