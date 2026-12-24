//go:build linux

package vmguest

import (
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

// shareConns returns the two ends of a connection, as the VM and the host have them.
func shareConns(t *testing.T) (guest, host *net.UnixConn) {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	var ends [2]*net.UnixConn
	for i, fd := range fds {
		file := os.NewFile(uintptr(fd), "share")
		conn, err := net.FileConn(file)
		_ = file.Close()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		ends[i] = conn.(*net.UnixConn)
	}
	return ends[0], ends[1]
}

// The host never answers. Each way to the end leaves no child, and no open
// connection: else the host would wait for its end forever.
func TestShareTransportEnds(t *testing.T) {
	for _, phase := range []string{"before readiness", "after readiness", "mount expiry", "unread output", "host gone"} {
		t.Run(phase, func(t *testing.T) {
			guest, host := shareConns(t)
			cmd, last := exec.Command("sh", "-c", "exit 7"), ""
			switch phase {
			case "mount expiry":
				cmd = exec.Command("sleep", "60")
			case "unread output":
				cmd, last = exec.Command("sh", "-c", "printf final; exit 7"), "final"
			case "host gone": // sshfs ends itself then, too
				cmd = exec.Command("sh", "-c", "cat; exit 7")
				if err := host.CloseWrite(); err != nil {
					t.Fatal(err)
				}
			}
			done, abort, err := startShareTransport(cmd, guest)
			if err != nil {
				t.Fatal(err)
			}
			defer abort()
			watchdog := time.NewTimer(30 * time.Second)
			defer watchdog.Stop()
			deadline := make(chan time.Time, 1)
			if phase == "mount expiry" {
				deadline <- time.Now()
			}
			observed, watched := make(chan error, 1), make(chan error, 1)
			go func() {
				observed <- awaitShare("/fixture", func() bool { return phase == "after readiness" }, done, deadline, abort,
					func(err error) { watched <- err })
			}()
			select {
			case err = <-observed:
			case <-watchdog.C:
				t.Fatal("readiness blocked on silent host")
			}
			switch phase {
			case "after readiness":
				if err != nil {
					t.Fatal(err)
				}
				select {
				case err = <-watched:
				case <-watchdog.C:
					t.Fatal("mount watcher did not get child exit")
				}
			case "mount expiry":
				if !errors.Is(err, errShareMountDeadline) || !strings.Contains(err.Error(), "/fixture") {
					t.Fatal(err)
				}
				select {
				case err = <-done:
				case <-watchdog.C:
					t.Fatal("expiry did not retire the child")
				}
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || phase != "mount expiry" && exit.ExitCode() != 7 {
				t.Fatalf("missing exact child exit: %v", err)
			}
			if _, owned := ownedChildren.Load(cmd.Process.Pid); owned {
				t.Fatal("child still registered")
			}
			if err := unix.Kill(cmd.Process.Pid, 0); !errors.Is(err, unix.ESRCH) {
				t.Fatalf("child left over: %v", err)
			}
			_ = host.SetReadDeadline(time.Now().Add(30 * time.Second))
			if raw, err := io.ReadAll(host); err != nil || string(raw) != last {
				t.Fatalf("transport left open, or lost output: %q, %v", raw, err)
			}
		})
	}
}

// sshfs takes "nothing there yet" for a broken connection, and so does cat.
func TestShareTransportWaitsForTheHost(t *testing.T) {
	guest, host := shareConns(t)
	_ = host.SetDeadline(time.Now().Add(30 * time.Second))
	cmd := exec.Command("sh", "-c", "echo asks; exec cat")
	done, abort, err := startShareTransport(cmd, guest)
	if err != nil {
		t.Fatal(err)
	}
	defer abort()
	if _, err := io.ReadFull(host, make([]byte, len("asks\n"))); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		t.Fatalf("the child did not wait for an answer: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := io.WriteString(host, "answer\n"); err != nil {
		t.Fatal(err)
	}
	_ = host.CloseWrite()
	if raw, err := io.ReadAll(host); err != nil || string(raw) != "answer\n" {
		t.Fatalf("share received %q: %v", raw, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestShareTransportDeliversFinalBytes(t *testing.T) {
	guest, host := shareConns(t)
	_ = host.SetDeadline(time.Now().Add(30 * time.Second))
	cmd := exec.Command("sh", "-c", `read -r line && printf 'response:%s\n' "$line"`)
	done, abort, err := startShareTransport(cmd, guest)
	if err != nil {
		t.Fatal(err)
	}
	defer abort()
	if _, err := io.WriteString(host, "request\n"); err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(host)
	if err != nil || string(raw) != "response:request\n" {
		t.Fatalf("share received %q: %v", raw, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestShareWaitIsPerGrant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, delay := range []time.Duration{6 * time.Second, 119 * time.Second} {
			start := time.Now()
			done := make(chan error, 1)
			timer := time.NewTimer(guestWaitTimeout)
			err := awaitShare("/fixture", func() bool { return time.Since(start) >= delay }, done, timer.C,
				func() { t.Error("grant canceled") }, func(error) {})
			timer.Stop()
			if err != nil || time.Since(start) < delay {
				t.Fatal(err, time.Since(start))
			}
			done <- nil
		}
	})
}
