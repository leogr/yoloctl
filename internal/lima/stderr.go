package lima

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// stderrDrainGrace covers all pipe reads after the child exits. A
// daemonized grandchild (e.g. Lima's host-agent) can keep writing.
// Time spent delivering output to a slow destination is separate.
// The diagnostic capture in diagnostics.go uses the same duration for its
// final drain.
const stderrDrainGrace = 200 * time.Millisecond

// DebugEnabled reports whether yoloctl should preserve noisy upstream
// subprocess diagnostics that are normally hidden from user-facing
// output.
func DebugEnabled() bool {
	return os.Getenv("YOLOCTL_DEBUG") == "1"
}

// FilterStderrText removes known-benign limactl warning lines unless
// YOLOCTL_DEBUG=1 is set. Lima occasionally emits compatibility
// warnings such as "treating lima version ... as very latest release"
// on otherwise successful commands; surfacing those in yoloctl's
// normal output makes healthy commands look broken.
func FilterStderrText(raw string) string {
	if DebugEnabled() {
		return raw
	}
	return filterDiagnosticText(raw, isKnownBenignWarning)
}

type diagnosticFilterKey struct{}

// WithDiagnosticFilter scopes an optional line filter to limactl subprocesses.
func WithDiagnosticFilter(ctx context.Context, skip func(string) bool) context.Context {
	return context.WithValue(ctx, diagnosticFilterKey{}, skip)
}

func diagnosticFilter(ctx context.Context, cmd *exec.Cmd) func(string) bool {
	if filepath.Base(cmd.Path) != DefaultBinary {
		return nil
	}
	skip, _ := ctx.Value(diagnosticFilterKey{}).(func(string) bool)
	return skip
}

func filterDiagnosticText(raw string, skip func(string) bool) string {
	if skip == nil {
		return raw
	}
	var b strings.Builder
	for len(raw) > 0 {
		n := len(raw)
		if i := strings.IndexByte(raw, '\n'); i >= 0 {
			n = i + 1
		}
		if !skip(raw[:n]) {
			b.WriteString(raw[:n])
		}
		raw = raw[n:]
	}
	return b.String()
}

// FilterCommandStderr applies the scoped rule before the existing warning
// suppression. Use it on captured diagnostics before rendering or truncating.
func FilterCommandStderr(ctx context.Context, cmd *exec.Cmd, raw string) string {
	return FilterStderrText(filterDiagnosticText(raw, diagnosticFilter(ctx, cmd)))
}

// WriteFilteredStderr applies FilterStderrText and writes the result
// to w. Nil writers and empty filtered output are no-ops.
func WriteFilteredStderr(w io.Writer, raw string) {
	if w == nil {
		return
	}
	filtered := FilterStderrText(raw)
	if filtered == "" {
		return
	}
	_, _ = io.WriteString(w, filtered)
}

// RunWithFilteredStderr runs cmd to completion with a streaming stderr
// filter attached, gating completion on the child PROCESS exiting — not on
// stderr reaching EOF. Use this for commands whose stderr is meant to be
// displayed live. For commands that capture stderr into a bytes.Buffer, keep
// using FilterStderrText / WriteFilteredStderr at the call site.
//
// See AttachFilteredStderr for why completion must not wait on stderr EOF.
func RunWithFilteredStderr(cmd *exec.Cmd, stderr io.Writer) error {
	stop := AttachFilteredStderr(cmd, stderr)
	defer stop()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Wait()
}

// AttachFilteredStderr attaches a streaming, benign-warning-filtering reader
// to cmd's stderr and returns a stop function the caller MUST invoke once,
// AFTER cmd.Wait() has returned (the child reaped). Use this when callers
// drive Start/Wait themselves; RunWithFilteredStderr wraps it for the Run
// case. Idempotent and safe to call from a defer.
//
// It hands the child an *os.File (an OS pipe write end), NOT the filter
// io.Writer directly, and that distinction is load-bearing: a non-*os.File
// stderr makes os/exec allocate its own pipe and a copier goroutine that
// cmd.Wait() joins. A command that daemonizes a grandchild inheriting stderr
// — limactl's long-lived host-agent, spawned via `space create` / `space
// start` / `run` — keeps that write end open forever, so the copier never
// EOFs and cmd.Wait() blocks indefinitely (the symptom: `yoloctl space
// start` stuck "running" in the TUI). With an *os.File stderr, os/exec
// spawns no copier and cmd.Wait() gates on the PROCESS alone; we own the
// reader and limit how long it waits for more data after the child exits.
// The reader can finish even if a lingering grandchild keeps writing.
func AttachFilteredStderr(cmd *exec.Cmd, stderr io.Writer) func() {
	return AttachFilteredStderrContext(context.Background(), cmd, stderr, nil)
}

// AttachFilteredStderrContext keeps the owned pipe and handles Lima records
// before forwarding stderr. A scoped diagnostic filter also applies in debug.
func AttachFilteredStderrContext(ctx context.Context, cmd *exec.Cmd, stderr io.Writer, handle func(string) bool) func() {
	skip := diagnosticFilter(ctx, cmd)
	if DebugEnabled() {
		return attachStderr(cmd, stderr, skip, scopedDiagnosticLine)
	}
	maxLine := 0
	if skip != nil && handle == nil {
		maxLine = scopedDiagnosticLine
	}
	return attachStderr(cmd, stderr, func(line string) bool {
		return skip != nil && skip(line) || isKnownBenignWarning(line) || handle != nil && handle(line)
	}, maxLine)
}

// DiagnosticWriter filters a subprocess capture before its destination
// summarizes or truncates it. The caller flushes after the capture ends.
func DiagnosticWriter(ctx context.Context, cmd *exec.Cmd, dst io.Writer) (io.Writer, func()) {
	skip := diagnosticFilter(ctx, cmd)
	if skip == nil {
		return dst, func() {}
	}
	filter := &stderrLineFilter{dst: dst, skip: skip, maxLine: scopedDiagnosticLine}
	return filter, filter.Flush
}

// The scoped rule recognizes a fixed Lima log format. Pass longer lines
// through without buffering so a diagnostic tail stays bounded.
const scopedDiagnosticLine = 4096

// AttachDiagnosticStderr preserves a direct stderr destination when no
// scoped rule applies. A scoped rule uses the same process-owned pipe.
func AttachDiagnosticStderr(ctx context.Context, cmd *exec.Cmd, stderr io.Writer) func() {
	return attachStderr(cmd, stderr, diagnosticFilter(ctx, cmd), scopedDiagnosticLine)
}

// RunWithDiagnosticOutput streams both outputs to one destination, filtering
// only the subprocess diagnostics. Serialize writes when a filter separates
// the streams and the destination is not a file.
func RunWithDiagnosticOutput(ctx context.Context, cmd *exec.Cmd, dst io.Writer) error {
	if _, isFile := dst.(*os.File); dst != nil && !isFile && diagnosticFilter(ctx, cmd) != nil {
		dst = &lockedDiagnosticWriter{dst: dst}
	}
	cmd.Stdout = dst
	flush := AttachDiagnosticStderr(ctx, cmd, dst)
	defer flush()
	return cmd.Run()
}

type lockedDiagnosticWriter struct {
	mu  sync.Mutex
	dst io.Writer
}

func (w *lockedDiagnosticWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dst.Write(p)
}

func attachStderr(cmd *exec.Cmd, stderr io.Writer, skip func(string) bool, maxLine int) func() {
	if stderr == nil || skip == nil {
		// No filtering / discard: hand stderr straight to the child. Callers pass an
		// *os.File (os.Stderr or similar), so this stays copier-free too; a
		// nil writer sends the child's stderr to /dev/null.
		cmd.Stderr = stderr
		return func() {}
	}
	filter := &stderrLineFilter{dst: stderr, skip: skip, maxLine: maxLine}
	stop, err := pipeStderr(cmd, filter, filter.Flush)
	if err != nil {
		// Couldn't make a pipe — fall back to a direct attach. Callers pass
		// an *os.File here, so this stays copier-free (no hang); the only
		// loss is that benign upstream warnings aren't filtered out.
		cmd.Stderr = stderr
		return func() {}
	}
	return stop
}

// RunWithRawStderr streams application bytes through the same owned pipe
// as filtered diagnostics, including the limited drain after the child exits.
func RunWithRawStderr(cmd *exec.Cmd, stderr io.Writer) error {
	if stderr == nil {
		return cmd.Run()
	}
	stop, err := pipeStderr(cmd, stderr, nil)
	if err != nil {
		return err
	}
	defer stop()
	return cmd.Run()
}

func pipeStderr(cmd *exec.Cmd, dst io.Writer, flush func()) (func(), error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = pw
	// The stop function arms the read in flight. The reader alone rearms
	// subsequent reads, pausing the countdown while it delivers output.
	var drainMu sync.Mutex
	var deadline time.Time // zero until the child exits
	limitRead := func(remaining time.Duration) {
		deadline = time.Now().Add(remaining)
		if err := pr.SetReadDeadline(deadline); err != nil {
			// A pipe without deadline support must still release the caller.
			_ = pr.Close()
		}
	}
	done := make(chan struct{})
	go func() {
		buf := make([]byte, 16*1024)
		remaining := stderrDrainGrace
		for {
			drainMu.Lock()
			if !deadline.IsZero() {
				limitRead(remaining)
			}
			drainMu.Unlock()

			n, rerr := pr.Read(buf)
			drainMu.Lock()
			if !deadline.IsZero() {
				remaining = time.Until(deadline)
			}
			drainMu.Unlock()
			if n > 0 {
				_, _ = dst.Write(buf[:n])
			}
			if rerr != nil || remaining <= 0 {
				break
			}
		}
		if flush != nil {
			flush()
		}
		close(done)
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			// Allow immediate EOF and cover a read already in flight.
			_ = pw.Close()
			drainMu.Lock()
			limitRead(stderrDrainGrace)
			drainMu.Unlock()
			<-done
			_ = pr.Close()
		})
	}, nil
}

type stderrLineFilter struct {
	mu          sync.Mutex
	dst         io.Writer
	skip        func(string) bool
	partial     string
	maxLine     int
	passthrough bool
}

func (f *stderrLineFilter) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for raw := string(p); raw != ""; {
		n := len(raw)
		newline := strings.IndexByte(raw, '\n')
		if newline >= 0 {
			n = newline + 1
		}
		line := f.partial + raw[:n]
		raw, f.partial = raw[n:], ""
		switch {
		case f.passthrough || f.maxLine != 0 && len(line) > f.maxLine:
			f.passthrough = newline < 0
			if _, err := io.WriteString(f.dst, line); err != nil {
				return 0, err
			}
		case newline < 0:
			f.partial = line
		default:
			if err := f.writeLine(line); err != nil {
				return 0, err
			}
		}
	}
	return len(p), nil
}

func (f *stderrLineFilter) Flush() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.partial == "" {
		return
	}
	_ = f.writeLine(f.partial)
	f.partial = ""
}

func (f *stderrLineFilter) writeLine(line string) error {
	if f.skip(line) {
		return nil
	}
	_, err := io.WriteString(f.dst, line)
	return err
}

func isKnownBenignWarning(line string) bool {
	line = strings.ToLower(line)
	return strings.Contains(line, "treating lima version") &&
		strings.Contains(line, "as very latest release")
}
