package openshell

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRustPrivateProbe(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	for _, tc := range []struct {
		name, outcome string
		accept        bool
	}{
		{"connected", "connected", true}, {"ordinary-mode", "connected", true}, {"busy-label", "connected", true},
		{"missing-health", "not-ready", false}, {"missing-ssh", "not-ready", false},
		{"regular-health", "invalid", false}, {"linked-ssh-dir", "invalid", false},
		{"hard-link-ssh", "invalid", false}, {"special-mode", "invalid", false}, {"wrong-owner", "invalid", false},
		{"refused-health", "not-ready", false}, {"refused-ssh", "not-ready", false},
		{"backlog-full", "not-ready", false}, {"pre-cancel", "not-ready", false},
		{"silent", "timed-out", true}, {"cancel-wait", "not-ready", true},
		{"recheck-missing", "not-ready", true}, {"recheck-regular", "invalid", true}, {"recheck-rebound", "connected", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runtimeSocketFixture(t)
			alias := fmt.Sprintf("/proc/self/fd/%d", run.Fd())
			if err := os.Mkdir(filepath.Join(alias, "ssh"), 0700); err != nil {
				t.Fatal(err)
			}
			listen := func(name string) *net.UnixListener {
				t.Helper()
				l, err := net.ListenUnix("unix", &net.UnixAddr{Name: name, Net: "unix"})
				if err != nil {
					t.Fatal(err)
				}
				l.SetUnlinkOnClose(false)
				t.Cleanup(func() { _ = l.Close() })
				return l
			}
			healthPath := filepath.Join(alias, "ready.sock")
			sshPath := filepath.Join(alias, "ssh/ssh.sock")
			health, ssh := listen(healthPath), listen(sshPath)
			cancelRead, cancelWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = cancelRead.Close(); _ = cancelWrite.Close() })
			uid, gid := os.Geteuid(), os.Getegid()
			switch tc.name {
			case "ordinary-mode":
				err = os.Chmod(sshPath, 0777)
			case "busy-label":
				label := runtimeReadinessAddressPrefix + rand.Text()
				listen(label)
				err = os.WriteFile(filepath.Join(alias, "label"), []byte(label[1:]), 0600)
			case "missing-health", "regular-health":
				err = os.Remove(healthPath)
				if err == nil && tc.name == "regular-health" {
					err = os.WriteFile(healthPath, nil, 0600)
				}
			case "missing-ssh":
				err = os.Remove(sshPath)
			case "linked-ssh-dir":
				err = os.Rename(filepath.Join(alias, "ssh"), filepath.Join(alias, "actual"))
				if err == nil {
					err = os.Symlink("actual", filepath.Join(alias, "ssh"))
				}
			case "hard-link-ssh":
				err = os.Link(sshPath, filepath.Join(alias, "other"))
			case "special-mode":
				err = os.Chmod(sshPath, os.ModeSticky|0700)
			case "wrong-owner":
				uid ^= 1
			case "refused-health":
				err = health.Close()
			case "refused-ssh":
				err = ssh.Close()
			case "pre-cancel":
				err = cancelWrite.Close()
			case "backlog-full":
				fullReadinessQueue(t, ssh, sshPath)
			}
			if err != nil {
				t.Fatal(err)
			}
			// Compare metadata failures with the two current names the reference checks.
			for _, name := range []string{"ready.sock", "ssh/ssh.sock"} {
				if e := checkRuntimePrivateSocket(run, name, uid, gid); e != nil {
					want := "invalid"
					if errors.Is(e, os.ErrNotExist) {
						want = "not-ready"
					}
					if want != tc.outcome {
						t.Fatalf("reference metadata gives %s, expected %s", want, tc.outcome)
					}
					break
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), runtimeFailSafe)
			defer cancel()
			cmd := exec.CommandContext(ctx, peer, "--exact", "probe::tests::controller_transport", "--ignored")
			cmd.Dir = run.Name()
			cmd.Env = append(os.Environ(), "YOLOCTL_TEST_PROBE="+tc.name)
			cmd.ExtraFiles = []*os.File{cancelRead}
			served := make(chan error, 1)
			if tc.accept {
				go func() { served <- serveRustProbe(tc.name, health, ssh, sshPath, cancelWrite) }()
			}
			start := time.Now()
			out, err := cmd.CombinedOutput()
			// Release a pending accept if the client refused earlier than expected.
			_ = ssh.Close()
			_ = health.Close()
			if err != nil {
				t.Fatalf("Rust transport: %v\n%s", err, out)
			}
			if tc.accept {
				if err := <-served; err != nil {
					t.Fatal(err)
				}
			}
			got, err := os.ReadFile(filepath.Join(alias, "rust-result"))
			if err != nil || string(got) != tc.outcome {
				t.Fatalf("got %q, want %q: %v", got, tc.outcome, err)
			}
			if tc.name == "silent" && time.Since(start) < time.Second {
				t.Fatal("silent try ended before its deadline")
			}
		})
	}
}

func fullReadinessQueue(t *testing.T, listener *net.UnixListener, path string) {
	t.Helper()
	raw, err := listener.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var listenErr error
	if err := raw.Control(func(fd uintptr) { listenErr = unix.Listen(int(fd), 0) }); err != nil {
		t.Fatal(err)
	}
	if listenErr != nil {
		t.Fatal(listenErr)
	}
	occupied, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = occupied.Close() })
	// The production dialer gets a definite refusal when this Unix listen queue is full.
	ctx, cancel := context.WithTimeout(t.Context(), runtimeFailSafe)
	defer cancel()
	conn, err := dialRuntimeReadiness(ctx, path, runtimeReadinessAddressPrefix+rand.Text())
	if err == nil {
		_ = conn.Close()
		t.Fatal("fixture did not fill the listen queue")
	}
	if !errors.Is(err, unix.EAGAIN) {
		t.Fatalf("reference queue result: %v", err)
	}
}

func serveRustProbe(kind string, health, ssh *net.UnixListener, sshPath string, cancelWrite *os.File) error {
	peer, err := ssh.AcceptUnix()
	if err != nil {
		return err
	}
	defer func() { _ = peer.Close() }()
	if err := peer.SetDeadline(time.Now().Add(runtimeFailSafe)); err != nil {
		return err
	}
	label := peer.RemoteAddr().String()
	if kind == "busy-label" {
		if label != "" && label != "@" {
			return fmt.Errorf("fallback kept label %q", label)
		}
	} else {
		suffix, ok := strings.CutPrefix(label, runtimeReadinessAddressPrefix)
		if !ok || len(suffix) != 26 || strings.Trim(suffix, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
			return fmt.Errorf("unrecognized readiness peer %q", label)
		}
		healthPeer, err := health.AcceptUnix()
		if err != nil {
			return err
		}
		defer func() { _ = healthPeer.Close() }()
		if err := healthPeer.SetDeadline(time.Now().Add(runtimeFailSafe)); err != nil {
			return err
		}
		raw, err := io.ReadAll(healthPeer)
		if err != nil || len(raw) != 0 {
			return fmt.Errorf("health connection: %q, %v", raw, err)
		}
	}
	switch kind {
	case "cancel-wait", "silent":
		if kind == "cancel-wait" {
			if err := cancelWrite.Close(); err != nil {
				return err
			}
		}
		_, err = io.Copy(io.Discard, peer)
		return err
	case "recheck-missing", "recheck-regular", "recheck-rebound":
		if err := os.Remove(sshPath); err != nil {
			return err
		}
		switch kind {
		case "recheck-regular":
			if err := os.WriteFile(sshPath, nil, 0600); err != nil {
				return err
			}
		case "recheck-rebound":
			next, err := net.ListenUnix("unix", &net.UnixAddr{Name: sshPath, Net: "unix"})
			if err != nil {
				return err
			}
			next.SetUnlinkOnClose(false)
			defer func() { _ = next.Close() }()
		}
	}
	_, err = peer.Write([]byte{1})
	return err
}
