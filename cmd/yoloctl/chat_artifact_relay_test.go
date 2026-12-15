package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const relayArtifact = "01234567-89ab-cdef-0123-456789abcdef"

// Production accepts the preview arguments and an optional export flag. The
// fixture also takes a test child and timeout, and advances its clock
// between verification and reply to exercise the independent reply deadline.
type relayFixture struct{ program, client, wait string }

func relayUnderTest(t *testing.T, fakeAirc, deadline string) relayFixture {
	t.Helper()
	fixtures := os.Getenv("YOLOCTL_BROWSER_FIXTURE_PAIR")
	if fixtures == "" {
		t.Skip("compiled chat artifact relay fixture: make test-browser-bridge")
	}
	airc := filepath.Join(t.TempDir(), "airc")
	if err := os.WriteFile(airc, []byte("#!/bin/sh\n"+fakeAirc), 0o700); err != nil {
		t.Fatal(err)
	}
	return relayFixture{filepath.Join(fixtures, "chat-artifact-relay"), airc, deadline}
}

func (f relayFixture) command(ctx context.Context, args []string) *exec.Cmd {
	return exec.CommandContext(ctx, f.program, append([]string{f.client, f.wait}, args...)...)
}

type relayRun struct {
	stdout, stderr []byte
	code           int
	took           time.Duration
}

// runRelay runs the relay; closeInput ends its cancel channel after delay
// (negative: keep it open until the relay exits).
func runRelay(t *testing.T, fixture relayFixture, args []string, closeInput time.Duration) relayRun {
	t.Helper()
	cmd := fixture.command(t.Context(), args)
	cmd.Dir = t.TempDir()
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if closeInput >= 0 {
		go func() { time.Sleep(closeInput); _ = in.Close() }()
	}
	err = cmd.Wait()
	_ = in.Close()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return relayRun{out.Bytes(), errOut.Bytes(), code, time.Since(start)}
}

func relayArgs(data []byte) []string {
	sum := sha256.Sum256(data)
	return []string{"/config/client.toml", relayArtifact, intString(len(data)), hex.EncodeToString(sum[:])}
}

func intString(n int) string { return strconv.Itoa(n) }

// fakeDownload writes data to the destination (argument 7: PATH) as AIRC
// does and prints its JSON reply.
func fakeDownload(data string, extra string) string {
	sum := sha256.Sum256([]byte(data))
	return `umask 077; [ "$1 $2 $3" = "artifact download --config" ] || exit 9
printf '%s' '` + base64.StdEncoding.EncodeToString([]byte(data)) + `' | base64 -d > "$6"
` + extra + `
printf '{"bytes":` + intString(len(data)) + `,"sha256":"` + hex.EncodeToString(sum[:]) + `","filename":"a.png"}\n'
`
}

func TestRelayReturnsVerifiedBytesAndCleansUp(t *testing.T) {
	data := []byte("PNG-ish bytes")
	// The fake download records the destination the relay gave it, so the
	// test checks that download's own folder, not every relay's on the host.
	// The record's path reaches the fake through the environment, so any
	// character in the temporary folder's name is safe.
	destination := filepath.Join(t.TempDir(), "destination")
	t.Setenv("YOLOCTL_TEST_RELAY_DESTINATION", destination)
	script := relayUnderTest(t, fakeDownload(string(data), `printf '%s' "$6" > "$YOLOCTL_TEST_RELAY_DESTINATION"`), "5.0")
	run := runRelay(t, script, relayArgs(data), -1)
	if run.code != 0 {
		t.Fatalf("exit %d: %s", run.code, run.stderr)
	}
	if len(run.stdout) < 4 || binary.BigEndian.Uint32(run.stdout) != uint32(len(data)) || !bytes.Equal(run.stdout[4:], data) {
		t.Fatalf("frame %q", run.stdout)
	}
	raw, err := os.ReadFile(destination)
	if err != nil || !strings.HasPrefix(filepath.Base(filepath.Dir(string(raw))), "yolo-artifact-") {
		t.Fatalf("the relay's download destination was not recorded: %q %v", raw, err)
	}
	if _, err := os.Stat(filepath.Dir(string(raw))); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("private download left: %s (%v)", filepath.Dir(string(raw)), err)
	}
}

func TestRelayPrivateDirectoryModeWithRestrictiveUmask(t *testing.T) {
	f := relayUnderTest(t, fakeDownload("ok", `test "$(stat -c %a "${6%/*}")" = 700 || exit 3`), "5")
	cmd := exec.CommandContext(t.Context(), "sh", append([]string{"-c", `umask 777; exec "$@"`, "sh", f.program, f.client, f.wait}, relayArgs([]byte("ok"))...)...)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Equal(out, []byte{0, 0, 0, 2, 'o', 'k'}) {
		t.Fatalf("frame %q: %v", out, err)
	}
}

func TestRelayReportsPrivateDirectoryOnCleanupFailure(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "directory")
	t.Setenv("YOLOCTL_TEST_RELAY_DIRECTORY", marker)
	child := fakeDownload("ok", `dir=${6%/*}; touch "$dir/leftover"; printf '%s' "$dir" > "$YOLOCTL_TEST_RELAY_DIRECTORY"`)
	run := runRelay(t, relayUnderTest(t, child, "5"), relayArgs([]byte("ok")), -1)
	raw, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	dir := string(raw)
	if filepath.Dir(dir) != "/tmp" || !strings.HasPrefix(filepath.Base(dir), "yolo-artifact-") {
		t.Fatalf("unexpected directory %q", dir)
	}
	t.Cleanup(func() { _ = os.Remove(filepath.Join(dir, "leftover")); _ = os.Remove(dir) })
	if run.code == 0 || len(run.stdout) != 0 || !strings.Contains(string(run.stderr), "private download left at "+dir) {
		t.Fatalf("%+v", run)
	}
}

func TestRelayRefusesAndNeverWritesAFrame(t *testing.T) {
	data := "good"
	for name, c := range map[string]struct {
		airc  string
		args  []string
		input time.Duration
	}{
		"missing bytes":     {strings.Replace(fakeDownload(data, ""), `"bytes":4,`, "", 1), relayArgs([]byte(data)), -1},
		"wrong file hash":   {fakeDownload(data, `printf evil > "$6"`), relayArgs([]byte(data)), -1},
		"fifo":              {fakeDownload(data, `rm "$6"; mkfifo "$6"`), relayArgs([]byte(data)), -1},
		"stderr flood":      {"head -c 8193 /dev/zero >&2", relayArgs([]byte(data)), -1},
		"zero size":         {fakeDownload(data, ""), relayArgs(nil), -1},
		"hash mismatch":     {fakeDownload("evil", ""), relayArgs([]byte(data)), -1},
		"size mismatch":     {fakeDownload(data+"x", ""), relayArgs([]byte(data)), -1},
		"symlink":           {fakeDownload(data, `rm "$6"; ln -s /etc/passwd "$6"`), relayArgs([]byte(data)), -1},
		"wrong mode":        {fakeDownload(data, `chmod 0644 "$6"`), relayArgs([]byte(data)), -1},
		"child failure":     {"exit 3\n", relayArgs([]byte(data)), -1},
		"output flood":      {"yes x | head -c 20000\nsleep 30\n", relayArgs([]byte(data)), -1},
		"canceled by input": {"sleep 30\n", relayArgs([]byte(data)), 200 * time.Millisecond},
		"bad artifact id":   {fakeDownload(data, ""), []string{"/c", "https://x", "4", strings.Repeat("a", 64)}, -1},
		"unicode digit":     {fakeDownload(data, ""), []string{"/c", relayArtifact, "²", strings.Repeat("a", 64)}, -1},
	} {
		script := relayUnderTest(t, c.airc, "5.0")
		run := runRelay(t, script, c.args, c.input)
		if run.code == 0 || len(run.stdout) != 0 || !bytes.Contains(run.stderr, []byte("artifact relay:")) {
			t.Errorf("%s: exit %d stdout %q stderr %q", name, run.code, run.stdout, run.stderr)
		}
		if run.took > 4*time.Second {
			t.Errorf("%s: took %s", name, run.took)
		}
	}
}

func TestRelayRefusesRequestAboveEightMiB(t *testing.T) {
	fixture := relayUnderTest(t, fakeDownload("good", ""), "5.0")
	args := []string{"/c", relayArtifact, intString((8 << 20) + 1), strings.Repeat("a", 64)}
	run := runRelay(t, fixture, args, -1)
	if run.code != 2 || len(run.stdout) != 0 || string(run.stderr) != "artifact relay: invalid size\n" {
		t.Fatalf("exit %d, received %d bytes: %s", run.code, len(run.stdout), run.stderr)
	}
}

func TestRelayDeadlineStopsAStuckChildEvenIfItIgnoresTerm(t *testing.T) {
	script := relayUnderTest(t, "trap '' TERM\nwhile :; do sleep 1; done\n", "0.5")
	run := runRelay(t, script, relayArgs([]byte("x")), -1)
	if run.code == 0 || len(run.stdout) != 0 || !bytes.Contains(run.stderr, []byte("deadline")) {
		t.Fatalf("exit %d stdout %q stderr %q", run.code, run.stdout, run.stderr)
	}
	if run.took > 4*time.Second {
		t.Fatalf("relay took %s", run.took)
	}
}

func TestRelayReplyHasOwnWaitAndStillHonorsCancel(t *testing.T) {
	data := make([]byte, 1<<20) // larger than the unread pipe can hold
	sum := sha256.Sum256(data)
	download := fmt.Sprintf(`umask 077; head -c %d /dev/zero > "$6"
printf '{"bytes":%d,"sha256":"%x"}\n'
`, len(data), len(data), sum)
	for _, cancelReply := range []bool{false, true} {
		name := "downloads and replies within separate waits"
		if cancelReply {
			name = "cancel blocked reply"
		}
		t.Run(name, func(t *testing.T) {
			script := relayUnderTest(t, download, "120.0")
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			cmd := script.command(ctx, relayArgs(data))
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				cancel()
				if cmd.ProcessState == nil {
					_ = cmd.Wait()
				}
			}()
			var header [4]byte
			if _, err := io.ReadFull(out, header[:]); err != nil || binary.BigEndian.Uint32(header[:]) != uint32(len(data)) {
				cancel()
				waitErr := cmd.Wait()
				t.Fatalf("no verified reply header: %x %v (relay: %v %s)", header, err, waitErr, stderr.String())
			}
			if cancelReply {
				if err := in.Close(); err != nil {
					t.Fatal(err)
				}
				if err := cmd.Wait(); err == nil || !strings.Contains(stderr.String(), "canceled during reply") {
					t.Fatalf("blocked reply survived cancellation: %v %s", err, stderr.String())
				}
				return
			}
			got, err := io.ReadAll(out)
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err != nil || !bytes.Equal(got, data) {
				t.Fatalf("reply did not get its own wait: %d bytes, %v %s", len(got), err, stderr.String())
			}
		})
	}
}

func TestRelayEightMiBReadInBothModes(t *testing.T) {
	const size = 8 << 20
	data := bytes.Repeat([]byte{0x2a}, size)
	input := filepath.Join(t.TempDir(), "payload")
	if err := os.WriteFile(input, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOLOCTL_TEST_RELAY_LARGE_INPUT", input)
	sum := sha256.Sum256(data)
	// Use buffered reads and writes to avoid copy_file_range hitting the
	// relay's file-size limit while checking for EOF on older kernels.
	script := fmt.Sprintf(`umask 077; dd bs=65536 < "$YOLOCTL_TEST_RELAY_LARGE_INPUT" > "$6" || exit 9
printf '{"bytes":%d,"sha256":"%x"}\n'`, size, sum)
	fixture := relayUnderTest(t, script, "30.0")
	for _, mode := range []string{"preview", "export"} {
		t.Run(mode, func(t *testing.T) {
			args := relayArgs(data)
			if mode == "export" {
				args = append(args, "--report-unavailable")
			}
			got := runRelay(t, fixture, args, -1)
			if got.code != 0 || len(got.stdout) != size+4 || binary.BigEndian.Uint32(got.stdout[:4]) != size ||
				!bytes.Equal(got.stdout[4:], data) {
				t.Fatalf("exit %d, received %d bytes: %s", got.code, len(got.stdout), got.stderr)
			}
		})
	}
}
