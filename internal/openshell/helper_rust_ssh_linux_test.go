package openshell

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// The supervisor counts raw bytes after its authentication hook when deciding
// whether a connection was an idle readiness check.
type readinessSSHWire struct {
	net.Conn
	fragment      bool
	authenticated atomic.Bool
	afterAuth     atomic.Int64
}

func (w *readinessSSHWire) Read(p []byte) (int, error) {
	n, err := w.Conn.Read(p)
	if w.authenticated.Load() {
		w.afterAuth.Add(int64(n))
	}
	return n, err
}

func (w *readinessSSHWire) Write(p []byte) (int, error) {
	if !w.fragment {
		return w.Conn.Write(p)
	}
	for written := 0; written < len(p); {
		n, err := w.Conn.Write(p[written:min(written+7, len(p))])
		written += n
		if err != nil {
			return written, err
		}
	}
	return len(p), nil
}

func TestRustAuthenticatedProbe(t *testing.T) {
	bin := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if bin == "" {
		t.Skip("requires the Rust library test executable")
	}
	key := func() ssh.Signer {
		t.Helper()
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		signer, err := ssh.NewSignerFromKey(private)
		if err != nil {
			t.Fatal(err)
		}
		return signer
	}
	host, other := key(), key()
	for _, tc := range []struct{ name, want string }{
		{"match", "ready"}, {"fragmented", "ready"}, {"wrong-key", "invalid"}, {"auth-denied", "not-ready"},
		{"silent-banner", "timed-out"}, {"cancel-banner", "not-ready"},
		{"silent-auth", "timed-out"}, {"cancel-auth", "not-ready"},
		{"missing-health", "not-ready"}, {"missing-ssh", "not-ready"},
		{"regular-health", "invalid"}, {"regular-ssh", "invalid"},
		{"rebound-health", "ready"}, {"rebound-ssh", "ready"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runtimeSocketFixture(t)
			if err := os.Mkdir(filepath.Join(run.Name(), "ssh"), 0700); err != nil {
				t.Fatal(err)
			}
			listen := func(name string) *net.UnixListener {
				t.Helper()
				l, err := net.ListenUnix("unix", &net.UnixAddr{Name: fmt.Sprintf("/proc/self/fd/%d/%s", run.Fd(), name), Net: "unix"})
				if err != nil {
					t.Fatal(err)
				}
				l.SetUnlinkOnClose(false)
				t.Cleanup(func() { _ = l.Close() })
				return l
			}
			listen("ready.sock")
			listener := listen("ssh/ssh.sock")
			pin := host
			if tc.name == "wrong-key" {
				pin = other
			}
			if err := os.WriteFile(filepath.Join(run.Name(), "host.pub"), ssh.MarshalAuthorizedKey(pin.PublicKey()), 0600); err != nil {
				t.Fatal(err)
			}
			cancelRead, cancelWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cancelRead.Close() }()
			defer func() { _ = cancelWrite.Close() }()
			ctx, stop := context.WithTimeout(t.Context(), runtimeFailSafe)
			defer stop()
			clientDone := make(chan struct{})
			served := make(chan error, 1)
			go func() {
				conn, err := listener.AcceptUnix()
				if err != nil {
					served <- err
					return
				}
				defer func() { _ = conn.Close() }()
				if deadline, ok := ctx.Deadline(); ok {
					err = conn.SetDeadline(deadline)
				}
				if err == nil {
					err = serveGenerationLogin(tc.name, host, run, conn, cancelWrite, clientDone)
				}
				served <- err
			}()
			cmd := exec.CommandContext(ctx, bin, "--ignored", "--exact", "probe::tests::generation_login")
			cmd.Dir = run.Name()
			cmd.ExtraFiles = []*os.File{cancelRead}
			started := time.Now()
			out, err := cmd.CombinedOutput()
			elapsed := time.Since(started)
			close(clientDone)
			_ = listener.Close()
			peerErr := <-served
			if err != nil || peerErr != nil {
				t.Fatalf("client %v (%s), peer %v", err, out, peerErr)
			}
			if strings.HasPrefix(tc.name, "silent-") && elapsed < time.Second {
				t.Fatalf("probe expired early after %v", elapsed)
			}
			b, err := os.ReadFile(filepath.Join(run.Name(), "rust-result"))
			if err != nil || string(b) != tc.want {
				t.Fatalf("readiness %q, want %q (%v)", b, tc.want, err)
			}
		})
	}
}

func serveGenerationLogin(kind string, host ssh.Signer, root *os.File, conn net.Conn, stop *os.File, clientDone <-chan struct{}) error {
	stall := func() {
		if strings.HasPrefix(kind, "cancel-") {
			_ = stop.Close()
		}
		<-clientDone
	}
	if strings.HasSuffix(kind, "-banner") {
		stall()
		return nil
	}
	wire := &readinessSSHWire{Conn: conn, fragment: kind == "fragmented"}
	user := ""
	var setupErr error
	var replacement net.Listener
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(host)
	config.NoClientAuthCallback = func(meta ssh.ConnMetadata) (*ssh.Permissions, error) {
		user = meta.User()
		switch kind {
		case "auth-denied":
			return nil, errors.New("login refused")
		case "cancel-auth", "silent-auth":
			stall()
		default:
			action, member, _ := strings.Cut(kind, "-")
			if member == "health" || member == "ssh" {
				path := fmt.Sprintf("/proc/self/fd/%d/ready.sock", root.Fd())
				if member == "ssh" {
					path = fmt.Sprintf("/proc/self/fd/%d/ssh/ssh.sock", root.Fd())
				}
				setupErr = os.Remove(path)
				if setupErr == nil {
					switch action {
					case "regular":
						setupErr = os.WriteFile(path, nil, 0600)
					case "rebound":
						replacement, setupErr = net.Listen("unix", path)
					}
				}
			}
		}
		wire.authenticated.Store(true)
		return nil, setupErr
	}
	session, _, _, err := ssh.NewServerConn(wire, config)
	if session != nil {
		_ = session.Wait()
		_ = session.Close()
	}
	if replacement != nil {
		_ = replacement.Close()
	}
	if setupErr != nil {
		return setupErr
	}
	if kind == "wrong-key" {
		if user != "" || err == nil {
			return errors.New("client attempted login with an untrusted key")
		}
		return nil
	}
	if user != "sandbox" {
		return fmt.Errorf("none login user %q, SSH error %v", user, err)
	}
	if kind == "auth-denied" || kind == "cancel-auth" || kind == "silent-auth" {
		return nil
	}
	if err != nil {
		return err
	}
	if n := wire.afterAuth.Load(); n != 0 {
		return fmt.Errorf("received %d bytes after authentication", n)
	}
	return nil
}
