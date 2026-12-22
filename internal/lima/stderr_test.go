package lima

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Regression: a command that exits but leaves a daemonized grandchild
// inheriting (and holding open) stderr must NOT keep RunWithFilteredStderr
// blocked. This reproduces the `limactl start` host-agent hang that left
// `yoloctl space start` stuck "running" in the TUI: completion must gate on
// the DIRECT child exiting, not on stderr reaching EOF.
func TestRunWithFilteredStderrCompletesDespiteDaemonizedGrandchild(t *testing.T) {
	t.Setenv("YOLOCTL_DEBUG", "") // exercise the filtered (pipe) path, not the *os.File passthrough
	t.Run("quiet", func(t *testing.T) {
		checkStderrGrandchild(t, "sleep 30")
	})
	t.Run("writing", func(t *testing.T) {
		// Repeated writes inside the grace interval must not renew it.
		checkStderrGrandchild(t, `i=0
			while [ "$i" -lt 120 ]; do
				echo tick >&2 || exit
				sleep 0.05
				i=$((i + 1))
			done`)
	})
}

func checkStderrGrandchild(t *testing.T, script string) {
	t.Helper()
	var buf bytes.Buffer
	cmd := exec.Command("sh", "-c", "echo hello-stderr >&2; ("+script+") & exit 0")

	errc := make(chan error, 1)
	start := time.Now()
	go func() { errc <- RunWithFilteredStderr(cmd, &buf) }()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("RunWithFilteredStderr: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunWithFilteredStderr never returned: a daemonized grandchild holding stderr blocked completion")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("completion took %v; should finish at the direct child's exit, not the grandchild's", elapsed)
	}
	// The direct child's stderr is still captured (and filtered) before the
	// reader is force-stopped.
	if !strings.Contains(buf.String(), "hello-stderr") {
		t.Errorf("captured stderr = %q, want it to contain the child's line", buf.String())
	}
}

func TestFilteredStderrDrainsPastASlowWrite(t *testing.T) {
	t.Setenv("YOLOCTL_DEBUG", "")
	pager, output := io.Pipe()
	cmd := &exec.Cmd{}
	stop := AttachFilteredStderr(cmd, output)
	defer stop()
	defer func() { _ = pager.Close() }()
	child, ok := cmd.Stderr.(*os.File)
	if !ok {
		t.Fatal("expected a filtered stderr pipe")
	}

	// Reading just the first byte leaves the filter blocked writing the
	// rest of this line. The final bytes must be in a separate pipe read.
	if _, err := child.WriteString("first\n"); err != nil {
		t.Fatal(err)
	}
	var first [1]byte
	if _, err := io.ReadFull(pager, first[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := child.WriteString("second\ntail"); err != nil {
		t.Fatal(err)
	}
	go func() {
		stop()
		_ = output.Close()
	}()
	time.Sleep(2 * stderrDrainGrace)
	rest, err := io.ReadAll(pager)
	if got := string(first[:]) + string(rest); err != nil || got != "first\nsecond\ntail" {
		t.Fatalf("drained stderr = %q, err = %v", got, err)
	}
}

func TestFilterStderrTextSuppressesKnownLimaWarning(t *testing.T) {
	t.Setenv("YOLOCTL_DEBUG", "")
	raw := strings.Join([]string{
		`WARN[0000] treating lima version "218b564" as very latest release`,
		"real error: containerd unavailable",
		"",
	}, "\n")
	got := FilterStderrText(raw)
	if strings.Contains(got, "treating lima version") {
		t.Fatalf("known warning was not filtered: %q", got)
	}
	if !strings.Contains(got, "real error: containerd unavailable") {
		t.Fatalf("non-warning stderr was filtered: %q", got)
	}
}

func TestFilterStderrTextDebugPreservesKnownWarning(t *testing.T) {
	t.Setenv("YOLOCTL_DEBUG", "1")
	raw := `WARN[0000] treating lima version "218b564" as very latest release` + "\n"
	if got := FilterStderrText(raw); got != raw {
		t.Fatalf("debug filter = %q, want raw %q", got, raw)
	}
}

func TestStderrLineFilterSuppressesStreamingWarning(t *testing.T) {
	t.Setenv("YOLOCTL_DEBUG", "")
	var out bytes.Buffer
	filter := &stderrLineFilter{dst: &out, skip: isKnownBenignWarning}
	_, _ = filter.Write([]byte(`time="now" level=warning msg="treating lima version "218b564" as very latest release"` + "\n"))
	_, _ = filter.Write([]byte("real error"))
	filter.Flush()
	got := out.String()
	if strings.Contains(got, "treating lima version") {
		t.Fatalf("streaming warning was not filtered: %q", got)
	}
	if got != "real error" {
		t.Fatalf("streaming non-warning output got %q want %q", got, "real error")
	}
}

func TestScopedStderrLineFilterStreamsLargeUnrelatedLines(t *testing.T) {
	var out bytes.Buffer
	filter := &stderrLineFilter{dst: &out, maxLine: scopedDiagnosticLine, skip: func(s string) bool {
		return s == "eligible\n"
	}}
	part := strings.Repeat("x", scopedDiagnosticLine/2)
	for range 3 {
		_, _ = filter.Write([]byte(part))
	}
	if out.String() != strings.Repeat(part, 3) {
		t.Fatal("unexpected buffering of a long diagnostic")
	}
	_, _ = filter.Write([]byte("\neligible\nlast"))
	filter.Flush()
	if want := strings.Repeat(part, 3) + "\nlast"; out.String() != want {
		t.Fatal("unrelated line changed or scope did not reset after newline")
	}
}
