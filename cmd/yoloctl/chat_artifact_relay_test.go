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

// relayUnderTest runs the embedded relay with a fake AIRC client and short
// timings; the program text is otherwise unchanged.
func relayUnderTest(t *testing.T, fakeAirc string, deadline string) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	dir := t.TempDir()
	airc := filepath.Join(dir, "airc")
	if err := os.WriteFile(airc, []byte("#!/bin/sh\n"+fakeAirc), 0o700); err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(chatArtifactRelay, `AIRC = "/usr/local/bin/airc"`, `AIRC = "`+airc+`"`, 1)
	script = strings.Replace(script, "WAIT_LIMIT = 120.0", "WAIT_LIMIT = "+deadline, 1)
	if script == chatArtifactRelay {
		t.Fatal("substitution failed")
	}
	return script
}

type relayRun struct {
	stdout, stderr []byte
	code           int
	took           time.Duration
}

// runRelay runs the relay; closeInput ends its cancel channel after delay
// (negative: keep it open until the relay exits).
func runRelay(t *testing.T, script string, args []string, closeInput time.Duration) relayRun {
	t.Helper()
	cmd := exec.Command("python3", append([]string{"-c", script}, args...)...)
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

func TestRelayRefusesAndNeverWritesAFrame(t *testing.T) {
	data := "good"
	for name, c := range map[string]struct {
		airc  string
		args  []string
		input time.Duration
	}{
		"hash mismatch":     {fakeDownload("evil", ""), relayArgs([]byte(data)), -1},
		"size mismatch":     {fakeDownload(data+"x", ""), relayArgs([]byte(data)), -1},
		"symlink":           {fakeDownload(data, `rm "$6"; ln -s /etc/passwd "$6"`), relayArgs([]byte(data)), -1},
		"wrong mode":        {fakeDownload(data, `chmod 0644 "$6"`), relayArgs([]byte(data)), -1},
		"child failure":     {"exit 3\n", relayArgs([]byte(data)), -1},
		"output flood":      {"yes x | head -c 20000\nsleep 30\n", relayArgs([]byte(data)), -1},
		"canceled by input": {"sleep 30\n", relayArgs([]byte(data)), 200 * time.Millisecond},
		"bad artifact id":   {fakeDownload(data, ""), []string{"/c", "https://x", "4", strings.Repeat("a", 64)}, -1},
		"oversize request":  {fakeDownload(data, ""), []string{"/c", relayArtifact, intString(4<<20 + 1), strings.Repeat("a", 64)}, -1},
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
	// Advance only the relay's test clock after the real download and
	// verification. A reply that reuses the download deadline has already
	// expired. A fresh reply can proceed without a real-time sleep.
	const mainGuard = `if __name__ == "__main__":`
	const advanceAfterVerify = `
fixture_verify = verify
fixture_monotonic = time.monotonic

def verify(*args):
    data = fixture_verify(*args)
    time.monotonic = lambda: fixture_monotonic() + 2 * WAIT_LIMIT
    return data

`

	for _, cancelReply := range []bool{false, true} {
		name := "downloads and replies within separate waits"
		if cancelReply {
			name = "cancel blocked reply"
		}
		t.Run(name, func(t *testing.T) {
			script := relayUnderTest(t, download, "120.0")
			if strings.Count(script, mainGuard) != 1 {
				t.Fatal("cannot install the relay test clock")
			}
			script = strings.Replace(script, mainGuard, advanceAfterVerify+mainGuard, 1)
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, "python3", append([]string{"-c", script}, relayArgs(data)...)...)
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
