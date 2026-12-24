package openshell

import (
	"bufio"
	"bytes"
	"context"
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
)

type rustRelayPeer struct {
	t      *testing.T
	root   string
	input  io.WriteCloser
	output *bufio.Scanner
	log    bytes.Buffer
	limit  time.Time
}

func (p *rustRelayPeer) expect(word string) {
	p.t.Helper()
	for p.output.Scan() {
		if strings.HasSuffix(p.output.Text(), word) {
			return
		}
	}
	p.t.Fatalf("relay ended before %s: %v", word, p.output.Err())
}

func (p *rustRelayPeer) command(word string) {
	p.t.Helper()
	if _, err := fmt.Fprintln(p.input, word); err != nil {
		p.t.Fatal(err)
	}
}

func (p *rustRelayPeer) dial() *net.UnixConn {
	p.t.Helper()
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: filepath.Join(p.root, "public/ssh.sock"), Net: "unix"})
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { _ = c.Close() })
	if err := c.SetDeadline(p.limit); err != nil {
		p.t.Fatal(err)
	}
	return c
}

func (p *rustRelayPeer) pair(up *net.UnixListener) (*net.UnixConn, *net.UnixConn) {
	p.t.Helper()
	c := p.dial()
	s, err := up.AcceptUnix()
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { _ = s.Close() })
	if err := s.SetDeadline(p.limit); err != nil {
		p.t.Fatal(err)
	}
	return c, s
}

func relayEOF(t *testing.T, c *net.UnixConn) {
	t.Helper()
	data, err := io.ReadAll(c)
	if err != nil || len(data) != 0 {
		t.Fatalf("expected clean EOF, got %d bytes: %v", len(data), err)
	}
}

// A reply can arrive after either direction sent its final byte. Use enough
// data to cross the relay's buffer and the local socket send queue.
func relayTransfer(t *testing.T, src, dst *net.UnixConn, data []byte) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := src.Write(data)
		if err == nil {
			err = src.CloseWrite()
		}
		done <- err
	}()
	b, err := io.ReadAll(dst)
	if err != nil || !bytes.Equal(b, data) {
		t.Fatalf("received %d of %d bytes: %v", len(b), len(data), err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRustPublicRelay(t *testing.T) {
	bin := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if bin == "" {
		t.Skip("requires Rust library test executable")
	}
	for _, kind := range []string{"private-dir", "readable-dir", "owner", "group-write", "world-write", "special",
		"occupied", "foreign-close", "foreign-socket", "linked-close", "worker-end", "missing-close", "renamed-dir", "half-close", "reply-first", "admission",
		"64-handlers", "backpressure", "cancel-active", "absent-target", "invalid-target", "private-owner",
		"refused-target", "full-target", "second-gate", "second-path"} {
		t.Run(kind, func(t *testing.T) {
			root := runtimeSocketFixture(t)
			alias := fmt.Sprintf("/proc/self/fd/%d", root.Fd())
			public := filepath.Join(alias, "public")
			private := filepath.Join(alias, "run/ssh/ssh.sock")
			if err := os.MkdirAll(filepath.Dir(private), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(public, 0700); err != nil {
				t.Fatal(err)
			}
			sock := filepath.Join(public, "ssh.sock")
			if mode, ok := map[string]os.FileMode{"readable-dir": 0755, "group-write": 0770, "world-write": 0702, "special": os.ModeSticky | 0700}[kind]; ok {
				if err := os.Chmod(public, mode); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "occupied" {
				if err := os.WriteFile(sock, []byte("existing"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			up, err := net.ListenUnix("unix", &net.UnixAddr{Name: private, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			up.SetUnlinkOnClose(false)
			defer func() { _ = up.Close() }()
			ctx, cancel := context.WithTimeout(t.Context(), runtimeFailSafe)
			defer cancel()
			deadline, _ := ctx.Deadline()
			if err := up.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "absent-target", "invalid-target":
				if err := os.Remove(private); err != nil {
					t.Fatal(err)
				}
				if kind == "invalid-target" {
					if err := os.WriteFile(private, nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
			case "refused-target":
				if err := up.Close(); err != nil {
					t.Fatal(err)
				}
			case "full-target":
				fullReadinessQueue(t, up, private)
			}

			cmd := exec.CommandContext(ctx, bin, "--exact", "relay::tests::controller_relay", "--ignored", "--nocapture")
			cmd.Dir = root.Name()
			cmd.Env = append(os.Environ(), "YOLOCTL_TEST_RELAY="+kind)
			if strings.HasPrefix(kind, "second-") {
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, out)
				}
				conn, err := up.AcceptUnix()
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = conn.Close() }()
				if err := conn.SetDeadline(deadline); err != nil {
					t.Fatal(err)
				}
				relayEOF(t, conn)
				return
			}
			p := rustRelayPeer{t: t, root: alias, limit: deadline}
			p.input, err = cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			p.output = bufio.NewScanner(output)
			cmd.Stderr = &p.log
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = p.input.Close()
				if t.Failed() {
					cancel()
				}
				if err := cmd.Wait(); err != nil {
					t.Errorf("relay fixture: %v %s", err, p.log.String())
				}
			}()
			switch kind {
			case "owner", "group-write", "world-write", "special", "occupied":
				p.expect("REFUSED")
				if kind == "occupied" {
					b, err := os.ReadFile(sock)
					if err != nil || string(b) != "existing" {
						t.Fatalf("occupied entry changed: %q %v", b, err)
					}
				} else if _, err := os.Lstat(sock); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("refused publication left socket: %v", err)
				}
				return
			}
			p.expect("LISTENING")
			info, err := os.Lstat(sock)
			if err != nil || info.Mode() != os.ModeSocket|0600 {
				t.Fatalf("published socket %v: %v", info, err)
			}
			var closed []*net.UnixConn
			switch kind {
			case "half-close", "reply-first":
				client, server := p.pair(up)
				if kind == "reply-first" {
					client, server = server, client
				}
				relayTransfer(t, client, server, bytes.Repeat([]byte{0, 1, 255, 42}, 256*1024))
				relayTransfer(t, server, client, []byte("reply after EOF"))
			case "admission":
				client, server := p.pair(up)
				// The target accepts before the relay's second admission check. A byte
				// that arrives shows that the stream was admitted.
				if _, err := client.Write([]byte{1}); err != nil {
					t.Fatal(err)
				}
				if _, err := io.ReadFull(server, make([]byte, 1)); err != nil {
					t.Fatalf("admitted stream: %v", err)
				}
				p.command("off")
				p.expect("OK")
				relayEOF(t, p.dial())
				relayTransfer(t, client, server, []byte("retained"))
				p.command("on")
				p.expect("OK")
				client, server = p.pair(up)
				relayTransfer(t, server, client, []byte("recovered"))
			case "64-handlers":
				client, server := p.pair(up)
				for i := 1; i < 64; i++ {
					p.pair(up)
				}
				relayEOF(t, p.dial())
				relayTransfer(t, client, server, nil)
				relayTransfer(t, server, client, nil)
				client, server = p.pair(up)
				relayTransfer(t, client, server, []byte("released slot"))
			case "backpressure":
				slow, sink := p.pair(up)
				if err := sink.SetReadBuffer(4096); err != nil {
					t.Fatal(err)
				}
				pending := bytes.Repeat([]byte("slow"), 1024*1024)
				finished := make(chan error, 1)
				go func() {
					_, err := slow.Write(pending)
					if err == nil {
						err = slow.CloseWrite()
					}
					finished <- err
				}()
				// Seeing the start at the upstream establishes that this stream is active.
				first := make([]byte, 4)
				if _, err := io.ReadFull(sink, first); err != nil || !bytes.Equal(first, pending[:4]) {
					t.Fatalf("slow stream: %v", err)
				}
				client, server := p.pair(up)
				relayTransfer(t, client, server, []byte("independent"))
				rest, err := io.ReadAll(sink)
				if err != nil || !bytes.Equal(rest, pending[4:]) {
					t.Fatalf("slow stream lost bytes: %v", err)
				}
				if err := <-finished; err != nil {
					t.Fatal(err)
				}
			case "cancel-active":
				c, s := p.pair(up)
				closed = []*net.UnixConn{c, s}
			case "absent-target", "invalid-target", "private-owner", "refused-target", "full-target":
				relayEOF(t, p.dial())
			case "worker-end":
				p.command("end")
				p.expect("OK")
				if _, err := os.Lstat(sock); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("relay signaled completion before withdrawal: %v", err)
				}
			case "linked-close":
				if err := os.Link(sock, filepath.Join(public, "alias")); err != nil {
					t.Fatal(err)
				}
			case "foreign-socket":
				if err := os.Remove(sock); err != nil {
					t.Fatal(err)
				}
				replacement, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = replacement.Close() }()
				if err := os.Chmod(sock, 0600); err != nil {
					t.Fatal(err)
				}
			case "foreign-close", "missing-close":
				if err := os.Remove(sock); err != nil {
					t.Fatal(err)
				}
				if kind == "foreign-close" {
					if err := os.WriteFile(sock, []byte("foreign"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			case "renamed-dir":
				moved := filepath.Join(alias, "moved")
				if err := os.Rename(public, moved); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(public, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(sock, []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			p.command("close")
			if kind == "foreign-close" || kind == "foreign-socket" || kind == "linked-close" || kind == "missing-close" {
				p.expect("CLEANUP-ERROR")
			} else {
				p.expect("CLOSED")
			}
			for _, c := range closed {
				relayEOF(t, c)
			}
			if kind == "foreign-socket" || kind == "linked-close" {
				after, err := os.Lstat(sock)
				if err != nil || after.Mode() != os.ModeSocket|0600 || os.SameFile(info, after) != (kind == "linked-close") {
					t.Fatalf("cleanup changed the socket: %v %v", after, err)
				}
				return
			}
			if kind == "foreign-close" || kind == "renamed-dir" {
				b, err := os.ReadFile(sock)
				if err != nil || string(b) != "foreign" {
					t.Fatalf("foreign entry changed: %q %v", b, err)
				}
				if kind == "foreign-close" {
					return
				}
				sock = filepath.Join(alias, "moved/ssh.sock")
			}
			if _, err := os.Lstat(sock); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("owned socket remained: %v", err)
			}
		})
	}
}
