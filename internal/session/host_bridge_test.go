package session

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type browserBridgeTest struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *os.File
	reader *bufio.Reader
	err    bytes.Buffer
	waited bool
}

// pipeReadFailSafe ends one wait for a line from a test child that is gone or
// never writes it. It bounds that single read, never the whole test, so a slow
// earlier step does not shorten a later one.
const pipeReadFailSafe = 2 * time.Minute

// readPipeLine reads one line under its own fail-safe.
func readPipeLine(file *os.File, reader *bufio.Reader) ([]byte, error) {
	if err := file.SetReadDeadline(time.Now().Add(pipeReadFailSafe)); err != nil {
		return nil, err
	}
	return reader.ReadBytes('\n')
}

// stdoutFile returns the read end of a child's stdout pipe, which supports
// read deadlines.
func stdoutFile(t *testing.T, cmd *exec.Cmd) *os.File {
	t.Helper()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	file, ok := out.(*os.File)
	if !ok {
		t.Fatalf("stdout pipe is %T, want *os.File", out)
	}
	return file
}

func browserTestDirectory(t *testing.T) string {
	t.Helper()
	// Keep Unix socket paths short on macOS, and never use the live box path.
	dir, err := os.MkdirTemp("/tmp", "yoloctl-browser-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func browserTestCommand(t *testing.T, directory string) *exec.Cmd {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the guest browser bridge uses Linux /proc and SO_PEERCRED")
	}
	pair := os.Getenv("YOLOCTL_BROWSER_FIXTURE_PAIR")
	if pair == "" {
		t.Skip("run make test-browser-bridge to build the private Rust fixture peers")
	}
	t.Setenv("YOLOCTL_FIXTURE_SHIM", filepath.Join(pair, "open-url"))
	t.Setenv("YOLOCTL_FIXTURE_SOCKET", filepath.Join(directory, "browser.sock"))
	return exec.CommandContext(t.Context(), filepath.Join(pair, "browser-bridge"), directory)
}

func startTestBrowserBridge(t *testing.T, directory string) *browserBridgeTest {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the guest browser bridge uses Linux /proc and SO_PEERCRED")
	}
	b := &browserBridgeTest{cmd: browserTestCommand(t, directory)}
	var err error
	b.in, err = b.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	b.out = stdoutFile(t, b.cmd)
	b.cmd.Stderr = &b.err
	if err := b.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = b.in.Close()
		if !b.waited {
			_ = b.cmd.Wait()
		}
	})
	b.reader = bufio.NewReader(b.out)
	line, err := readPipeLine(b.out, b.reader)
	var ready struct {
		Directory string `json:"directory"`
	}
	if err != nil || json.Unmarshal(line, &ready) != nil || ready.Directory != directory {
		// A bridge that failed readiness may never consume its stdin EOF.
		_ = b.cmd.Process.Kill()
		_ = b.in.Close()
		_ = b.cmd.Wait()
		b.waited = true
		t.Fatalf("ready=%q %v; %s", line, err, b.err.String())
	}
	return b
}

func (b *browserBridgeTest) request(t *testing.T, value string) {
	t.Helper()
	line, err := readPipeLine(b.out, b.reader)
	var request struct {
		URL string `json:"url"`
	}
	if err != nil || json.Unmarshal(line, &request) != nil || request.URL != value {
		t.Fatalf("request=%q %v, want %q", line, err, value)
	}
}

func (b *browserBridgeTest) stop(t *testing.T, crash bool) {
	t.Helper()
	if crash {
		_ = b.cmd.Process.Kill()
	}
	_ = b.in.Close()
	err := b.cmd.Wait()
	b.waited = true
	if !crash && err != nil {
		t.Fatalf("bridge exit=%v; %s", err, b.err.String())
	}
}

// Exercise the actual installed helper with stdio discarded, as browser
// launchers commonly do. These are local processes, not an OpenShell VM test.
func TestBrowserBridgeWithoutTerminalOrInheritedOutput(t *testing.T) {
	dir := browserTestDirectory(t)
	b := startTestBrowserBridge(t, dir)
	value := "https://example.org/?a=$(id)&b='quoted'"
	for _, helper := range []string{"open-url", "xdg-open"} {
		name := filepath.Join(dir, helper)
		link, err := os.Readlink(name)
		if err != nil || link != os.Getenv("YOLOCTL_FIXTURE_SHIM") {
			t.Fatalf("%s link = %q, %v", helper, link, err)
		}
		t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
		child := exec.CommandContext(t.Context(), helper, value)
		child.Dir = t.TempDir()
		child.Stdin, child.Stdout, child.Stderr = nil, io.Discard, io.Discard
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		b.request(t, value)
		if _, err := io.WriteString(b.in, "{}\n"); err != nil {
			t.Fatal(err)
		}
		if err := child.Wait(); err != nil {
			t.Fatalf("helper: %v", err)
		}
	}
	b.stop(t, false)
	if _, err := os.Stat(filepath.Join(dir, "browser.sock")); !os.IsNotExist(err) {
		t.Fatal("bridge socket survived EOF")
	}
	for _, name := range []string{"open-url", "xdg-open", "bridge.lock"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("stable entry %s removed: %v", name, err)
		}
	}
}

// The same long-lived process keeps its inherited BROWSER across graceful and
// abrupt bridge restarts. Interrupted requests fail; only new requests run.
func TestBrowserBridgeRestartRetainsDaemonEnvironment(t *testing.T) {
	dir := browserTestDirectory(t)
	b := startTestBrowserBridge(t, dir)
	// Every wait below is one pipe read with its own fail-safe; the daemon
	// itself has no aggregate deadline (see browserTestCommand).
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python is required for the daemon fixture")
	}
	daemon := exec.CommandContext(t.Context(), python, "-u", "-c", `
import json, os, subprocess, sys
for url in sys.stdin:
    result = subprocess.run([os.environ["BROWSER"], url.strip()], capture_output=True)
    print(json.dumps({"status": result.returncode, "error": result.stderr.decode()}), flush=True)
`)
	daemon.Env = append(os.Environ(), "BROWSER="+filepath.Join(dir, "open-url"))
	in, err := daemon.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out := stdoutFile(t, daemon)
	reader := bufio.NewReader(out)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	// Cleanup runs after t.Context is cancelled, which kills a daemon that is
	// stuck elsewhere; a deferred Wait here would wait for it instead.
	t.Cleanup(func() { _ = in.Close(); _ = daemon.Wait() })
	readResult := func(wantError string) {
		t.Helper()
		var result struct {
			Status int
			Error  string
		}
		line, err := readPipeLine(out, reader)
		if err != nil || json.Unmarshal(line, &result) != nil ||
			(result.Status != 0) != (wantError != "") || !strings.Contains(result.Error, wantError) {
			t.Fatalf("daemon result=%q %v; want error %q", line, err, wantError)
		}
	}
	send := func(value string) {
		t.Helper()
		// A daemon that is gone fails here at once, not in the next read.
		if _, err := fmt.Fprintln(in, value); err != nil {
			t.Fatalf("daemon input %q: %v", value, err)
		}
	}
	for _, crash := range []bool{false, true} {
		value := fmt.Sprintf("https://example.org/interrupted-%t", crash)
		send(value)
		b.request(t, value)
		b.stop(t, crash)
		readResult("interrupted")
		send("https://example.org/no-holder")
		readResult("no active managed session")
		b = startTestBrowserBridge(t, dir)
		value = fmt.Sprintf("https://example.org/new-request-%t", crash)
		send(value)
		b.request(t, value) // no interrupted action was retried ahead of this one
		_, _ = io.WriteString(b.in, "{}\n")
		readResult("")
	}
}

func TestBrowserBridgeExclusiveEndpoint(t *testing.T) {
	dir := browserTestDirectory(t)
	b := startTestBrowserBridge(t, dir)
	competing := browserTestCommand(t, dir)
	if out, err := competing.CombinedOutput(); err == nil || !bytes.Contains(out, []byte("another browser bridge is still active")) {
		t.Fatalf("competing bridge: %v %s", err, out)
	}
	child := exec.CommandContext(t.Context(), filepath.Join(dir, "xdg-open"), "https://example.org/still-live")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	b.request(t, "https://example.org/still-live")
	_, _ = io.WriteString(b.in, "{}\n")
	if err := child.Wait(); err != nil {
		t.Fatalf("competing bridge damaged active endpoint: %v", err)
	}
}

func TestBrowserBridgeRejectsUnsafeEndpoints(t *testing.T) {
	for _, name := range []string{"directory symlink", "public directory", "lock symlink", "lock pipe", "socket symlink"} {
		t.Run(name, func(t *testing.T) {
			root := browserTestDirectory(t)
			dir := filepath.Join(root, "bridge")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(root, "untouched")
			if err := os.WriteFile(outside, []byte("untouched"), 0o600); err != nil {
				t.Fatal(err)
			}
			var err error
			switch name {
			case "directory symlink":
				dir = filepath.Join(root, "link")
				err = os.Symlink(filepath.Join(root, "bridge"), dir)
			case "public directory":
				err = os.Chmod(dir, 0o755)
			case "lock symlink":
				err = os.Symlink(outside, filepath.Join(dir, "bridge.lock"))
			case "lock pipe":
				err = unix.Mkfifo(filepath.Join(dir, "bridge.lock"), 0o600)
			case "socket symlink":
				err = os.Symlink(outside, filepath.Join(dir, "browser.sock"))
			}
			if err != nil {
				t.Fatal(err)
			}
			if out, err := browserTestCommand(t, dir).CombinedOutput(); err == nil {
				t.Fatalf("accepted unsafe %s: %s", name, out)
			}
			if got, err := os.ReadFile(outside); err != nil || string(got) != "untouched" {
				t.Fatalf("changed unrelated file: %q %v", got, err)
			}
		})
	}
}

func imageTestProgram(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the image-paste helper targets Linux guests")
	}
	programs := os.Getenv("YOLOCTL_BROWSER_FIXTURE_PAIR")
	if programs == "" {
		t.Skip("run make test-browser-bridge to build the private image-paste fixture")
	}
	return filepath.Join(programs, "image-paste")
}

func TestImageUploadHelperCreatesPrivateFileAndCleansPartialWrites(t *testing.T) {
	program := imageTestProgram(t)
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	for _, delta := range []int{0, 1, -1} {
		// Use a random basename chosen by the test/holder, never caller input.
		dir, err := os.MkdirTemp("/tmp", "yoloctl-upload-test-")
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(dir)
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		want := data.Len() + delta
		cmd := exec.CommandContext(t.Context(), program, "upload", name, strconv.Itoa(want))
		cmd.Stdin = bytes.NewReader(data.Bytes())
		if out, err := cmd.CombinedOutput(); (err == nil) != (delta == 0) {
			t.Fatalf("size delta %d: %v %s", delta, err, out)
		}
		if delta != 0 {
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("partial upload was left behind")
			}
			continue
		}
		path := filepath.Join(dir, "clipboard.png")
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, data.Bytes()) {
			t.Fatalf("stored=%q %v", got, err)
		}
		for path, mode := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != mode {
				t.Fatalf("permissions %s: %v %v", path, info, err)
			}
		}
		// A repeated operation cannot replace the previous file or follow a
		// planted path. Retrying uncertain uploads requires a new user action.
		cmd = exec.CommandContext(t.Context(), program, "upload", name, strconv.Itoa(data.Len()))
		cmd.Stdin = bytes.NewReader(bytes.Repeat([]byte{'x'}, data.Len()))
		if err := cmd.Run(); err == nil {
			t.Fatal("reused existing upload directory")
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data.Bytes()) {
			t.Fatalf("collision changed the existing image: %v", err)
		}
	}
}

func TestBrowserLaunchQuotesExecutableAndRetainsExplicitChoice(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		cmd := exec.Command("sh", "-c", browserLaunch([]string{"sh", "-c", `printf '%s\n' "$BROWSER" "$PATH"`}, "/tmp/yoloctl-browser-quoted"))
		cmd.Env = []string{"PATH=/usr/bin:/bin"}
		want := "/tmp/yoloctl-browser-quoted/open-url"
		if explicit {
			cmd.Env = append(cmd.Env, "BROWSER=already-chosen")
			want = "already-chosen"
		}
		got, err := cmd.Output()
		if err != nil || string(got) != want+"\n/tmp/yoloctl-browser-quoted:/usr/bin:/bin\n" {
			t.Fatalf("launch=%q %v", got, err)
		}
	}
}

func TestImageReuseOnlyMapsWorkdirDescendants(t *testing.T) {
	for _, tc := range []struct{ root, source, want string }{
		{"/home/repo", "/home/repo/image.png", "/workdir/home/repo/image.png"},
		{"/home/repo", "/home/repo/sub/a b.png", "/workdir/home/repo/sub/a b.png"},
		{"/home/repo", "/home/repo2/image.png", ""},
		{"/home/repo", "/home/repo/../image.png", ""},
		{"/home/repo", "/home/repo", ""},
		{"/home/repo", "/home/repo/image.png\ncommand", ""},
		{"", "/home/repo/image.png", ""},
		{"relative", "/home/repo/image.png", ""},
	} {
		if got := workdirImagePath(tc.root, tc.source); got != tc.want {
			t.Errorf("map(%q,%q)=%q", tc.root, tc.source, got)
		}
	}
}

func TestImageReuseHelperVerifiesBytesWithoutFollowingLinks(t *testing.T) {
	program := imageTestProgram(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "an image $(id).png")
	if err := os.WriteFile(path, pngData.Bytes(), 0o400); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(pngData.Bytes()))
	for name, target := range map[string]string{"link.png": path, "linkdir": dir} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Mkfifo(filepath.Join(dir, "pipe.png"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "changed.png"), bytes.Repeat([]byte{'x'}, pngData.Len()), 0o600); err != nil {
		t.Fatal(err)
	}
	type reuseCase struct {
		path, digest string
		size         int
		hit          bool
	}
	cases := []reuseCase{
		{path, digest, pngData.Len(), true},
		{path, digest, pngData.Len() + 1, false},
		{path, strings.Repeat("0", sha256.Size*2), pngData.Len(), false},
		{filepath.Join(dir, "missing.png"), digest, pngData.Len(), false},
		{filepath.Join(dir, "link.png"), digest, pngData.Len(), false},
		{filepath.Join(dir, "linkdir", filepath.Base(path)), digest, pngData.Len(), false},
		{filepath.Join(dir, "pipe.png"), digest, pngData.Len(), false},
		{filepath.Join(dir, "changed.png"), digest, pngData.Len(), false},
		{dir, digest, pngData.Len(), false},
	}
	if os.Geteuid() != 0 {
		unreadable := filepath.Join(dir, "unreadable.png")
		if err := os.WriteFile(unreadable, pngData.Bytes(), 0); err != nil {
			t.Fatal(err)
		}
		cases = append(cases, reuseCase{unreadable, digest, pngData.Len(), false})
	}
	for _, tc := range cases {
		ctx, cancel := context.WithTimeout(t.Context(), pipeReadFailSafe)
		cmd := exec.CommandContext(ctx, program, "reuse", dir, strings.TrimPrefix(tc.path, dir+"/"), strconv.Itoa(tc.size), tc.digest)
		out, err := cmd.CombinedOutput()
		cancel()
		if tc.hit {
			if err != nil {
				t.Fatalf("read-only reuse: %v %s", err, out)
			}
		} else {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 3 {
				t.Fatalf("miss %s: %v %s", tc.path, err, out)
			}
		}
		if len(out) != 0 {
			t.Fatalf("probe leaked output: %q", out)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, pngData.Bytes()) {
		t.Fatal("probe changed file")
	}
}

// Model a peer whose stdout stays open even after the SSH close request.
func TestBrowserReadinessCancellationDoesNotWaitForPeerEOF(t *testing.T) {
	reader, writer := io.Pipe()
	defer func() { _ = reader.Close() }()
	defer func() { _ = writer.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { _, err := browserReadyLine(ctx, bufio.NewReader(reader)); result <- err }()
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("readiness: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("optional browser startup waited for remote EOF")
	}
}
