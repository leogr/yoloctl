package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestBrowserHelperRejectsInvalidCallbackPort(t *testing.T) {
	directory := browserTestDirectory(t)
	b := startTestBrowserBridge(t, directory)
	for _, args := range [][]string{
		{"--callback-port", "0", "https://example.test/"},
		{"--callback-port", "65536", "https://example.test/"},
		{"--callback-port", "+80", "https://example.test/"},
		{"--callback-port", "٨٠٨٠", "https://example.test/"},
		{"--callback-port", "x", "https://example.test/"},
		{"--callback-port", "", "https://example.test/"},
	} {
		out, err := exec.CommandContext(t.Context(), filepath.Join(directory, "open-url"), args...).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "--callback-port needs a port") {
			t.Fatalf("%q: %v %s", args, err, out)
		}
	}
	b.stop(t, false)
}

func TestBrowserHelperAcceptsDecimalCallbackPort(t *testing.T) {
	dir := browserTestDirectory(t)
	bridge := startTestBrowserBridge(t, dir)
	child := exec.CommandContext(t.Context(), filepath.Join(dir, "open-url"), "--callback-port", "08080", "https://example.test/")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Wait() })
	line, err := readPipeLine(bridge.out, bridge.reader)
	var request struct {
		Port int `json:"callback_port"`
	}
	if err != nil || json.Unmarshal(line, &request) != nil || request.Port != 8080 {
		t.Fatalf("callback port request: %q, %v", line, err)
	}
	if _, err := io.WriteString(bridge.in, "{}\n"); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	bridge.stop(t, false)
}

func TestBrowserHelperRejectsNonUTF8WithoutPrintingURL(t *testing.T) {
	dir := browserTestDirectory(t)
	bridge := startTestBrowserBridge(t, dir)
	url := "https://example.test/do-not-print-this\xff"
	out, err := exec.CommandContext(t.Context(), filepath.Join(dir, "open-url"), url).CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.HasPrefix(string(out), "yoloctl browser: ") || strings.Contains(string(out), "do-not-print-this") {
		t.Fatalf("invalid URL result: %v %q", err, out)
	}
	bridge.stop(t, false)
}

func TestBrowserHelperRefusesAFullAcceptQueue(t *testing.T) {
	dir := browserTestDirectory(t)
	bridge := startTestBrowserBridge(t, dir)
	bridge.stop(t, false)
	socket := &net.UnixAddr{Name: filepath.Join(dir, "browser.sock"), Net: "unix"}
	listener, err := net.ListenUnix("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	raw, err := listener.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var listenErr error
	if err = raw.Control(func(fd uintptr) { listenErr = unix.Listen(int(fd), 0) }); err != nil || listenErr != nil {
		t.Fatalf("set fixture backlog: %v %v", err, listenErr)
	}
	// Linux queues one connection at backlog zero. Keep it queued until the
	// shim has replied. A blocking connect cannot finish while it is queued.
	first, err := net.DialUnix("unix", nil, socket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), pipeReadFailSafe)
	defer cancel()
	out, err := exec.CommandContext(ctx, filepath.Join(dir, "open-url"), "https://example.test/").CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || ctx.Err() != nil {
		t.Fatalf("full accept queue: %v %q", err, out)
	}
}
