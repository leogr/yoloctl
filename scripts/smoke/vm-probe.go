//go:build ignore

// Vm-probe runs inside a disposable space VM, which has no Python. The smoke
// scripts build it on the host for the VM's architecture, send it in through
// space ssh, run it and remove it.
//
//	vm-probe echo PORT           TCP and UDP echo server on 127.0.0.1:PORT
//	vm-probe shares ROOT BACKEND share operations on a granted host directory,
//	                             never native state
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func main() {
	switch {
	case len(os.Args) == 3 && os.Args[1] == "echo":
		port, err := strconv.Atoi(os.Args[2])
		check(err)
		echo(port)
	case len(os.Args) >= 2 && os.Args[1] == "shares":
		if len(os.Args) != 4 {
			fail("usage: vm-probe shares ROOT BACKEND")
		}
		shares(os.Args[2], os.Args[3])
	default:
		fail("usage: vm-probe echo PORT | vm-probe shares ROOT BACKEND")
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func check(err error) {
	if err != nil {
		fail("vm-probe: %v", err)
	}
}

// mode is a file's permission and set-ID bits, as Python's stat.S_IMODE.
func mode(info os.FileInfo) uint32 {
	return info.Sys().(*syscall.Stat_t).Mode & 0o7777
}

func require(ok bool, format string, args ...any) {
	if !ok {
		fail("vm-probe: "+format, args...)
	}
}

// echo answers each TCP line with REPLY: and the line. A connection that
// sends "reverse\n" gets REVERSE and the server's half-close, and what it
// sends after that is kept: UDP STATUS answers with it. Any other datagram is
// echoed after UDP:, and STOP ends the server.
func echo(port int) {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	tcp, err := net.Listen("tcp", address)
	check(err)
	udp, err := net.ListenPacket("udp", address)
	check(err)
	var mu sync.Mutex
	reverse := ""
	client := func(c *net.TCPConn) {
		defer c.Close()
		// Each read and write may wait 20 seconds.
		read := func(p []byte) (int, error) {
			_ = c.SetDeadline(time.Now().Add(20 * time.Second))
			return c.Read(p)
		}
		var data []byte
		buf := make([]byte, 4096)
		for !bytes.HasSuffix(data, []byte("\n")) {
			n, err := read(buf)
			data = append(data, buf[:n]...)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return
			}
		}
		_ = c.SetDeadline(time.Now().Add(20 * time.Second))
		if string(data) != "reverse\n" {
			_, _ = c.Write(append([]byte("REPLY:"), data...))
			return
		}
		if _, err := c.Write([]byte("REVERSE")); err != nil || c.CloseWrite() != nil {
			return
		}
		data = data[:0]
		for {
			n, err := read(buf)
			data = append(data, buf[:n]...)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return
			}
		}
		mu.Lock()
		reverse = string(data)
		mu.Unlock()
	}
	go func() {
		for {
			c, err := tcp.Accept()
			if err != nil {
				return
			}
			go client(c.(*net.TCPConn))
		}
	}()
	fmt.Println("READY")
	buf := make([]byte, 4096)
	for {
		n, peer, err := udp.ReadFrom(buf)
		check(err)
		data := buf[:n]
		if string(data) == "STOP" {
			return
		}
		reply := append([]byte("UDP:"), data...)
		if string(data) == "STATUS" {
			mu.Lock()
			reply = []byte(reverse)
			mu.Unlock()
		}
		_, _ = udp.WriteTo(reply, peer)
	}
}

// shares checks a granted host directory: creation modes, operations on one
// open descriptor across rename and unlink, a write through a relative link,
// and an editor-style synced replacement. The host checks the results.
func shares(root, backend string) {
	if backend != "firecracker" && backend != "lima" {
		fail("vm-probe: unknown backend %q (want one of firecracker, lima)", backend)
	}
	private := filepath.Join(root, "private")
	check(os.Mkdir(private, 0o700))
	info, err := os.Stat(private)
	check(err)
	require(mode(info) == 0o700, "private directory mode %o", mode(info))
	original, renamed := filepath.Join(private, "before"), filepath.Join(private, "after")
	f, err := os.OpenFile(original, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	check(err)
	func() {
		defer f.Close()
		info, err := f.Stat()
		check(err)
		require(mode(info) == 0o600, "created file mode %o", mode(info))
		_, err = f.Write([]byte("original"))
		check(err)
		check(os.Rename(original, renamed))
		check(os.WriteFile(original, []byte("replacement"), 0o666))
		check(f.Truncate(2))
		check(f.Chmod(0o640))
		// futimens(fd), as the descriptor's own operation: utimensat with no path.
		times := [2]unix.Timespec{{Sec: 123456}, {Sec: 123457}}
		if _, _, errno := unix.Syscall6(unix.SYS_UTIMENSAT, f.Fd(), 0, uintptr(unsafe.Pointer(&times)), 0, 0, 0); errno != 0 {
			check(errno)
		}
		check(f.Sync())
		got, err := os.ReadFile(renamed)
		check(err)
		require(string(got) == "or", "renamed file holds %q", got)
		got, err = os.ReadFile(original)
		check(err)
		require(string(got) == "replacement", "replacement holds %q", got)
		info, err = os.Stat(renamed)
		check(err)
		require(mode(info) == 0o640, "renamed file mode %o", mode(info))
		info, err = f.Stat()
		check(err)
		require(info.ModTime().Unix() == 123457, "descriptor mtime %d", info.ModTime().Unix())
		check(os.Remove(renamed))
		if backend == "firecracker" {
			// Firecracker share contract: handle operations survive unlink.
			check(f.Truncate(1))
			check(f.Sync())
			info, err = f.Stat()
			check(err)
			require(info.Size() == 1, "size after unlink %d", info.Size())
		} else {
			// Lima selects its own mount type; on QEMU 8.2.2 9p this
			// returned ENOENT. This smoke does not qualify it there.
			fmt.Println("skip: post-unlink truncation is not qualified by this smoke on lima")
		}
	}()
	link := filepath.Join(private, "link")
	check(os.Symlink("../created-through-link", link))
	check(os.WriteFile(link, []byte("relative link"), 0o666))
	got, err := os.ReadFile(filepath.Join(root, "created-through-link"))
	check(err)
	require(string(got) == "relative link", "link target holds %q", got)
	// Editor-style replacement: sync content before atomic namespace publication.
	payload := make([]byte, 0, 256*16384)
	for range 16384 {
		for b := range 256 {
			payload = append(payload, byte(b))
		}
	}
	temp := filepath.Join(root, "replacement.tmp")
	out, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o666)
	check(err)
	_, err = out.Write(payload)
	check(errors.Join(err, out.Sync(), out.Close()))
	check(os.Rename(temp, filepath.Join(root, "durable-content")))
	got, err = os.ReadFile(filepath.Join(root, "durable-content"))
	check(err)
	require(bytes.Equal(got, payload), "durable content differs")
	// Directory fsync is handled eagerly by the SFTP server's namespace replies;
	// this smoke establishes live operations, not a host power-loss guarantee.
	sum := sha256.Sum256(payload)
	check(os.WriteFile(filepath.Join(root, "expected.sha256"), []byte(hex.EncodeToString(sum[:])), 0o666))
}
