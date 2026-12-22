package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/manifestio"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"golang.org/x/sys/unix"
)

type recordSink struct {
	mu      sync.Mutex
	records []slog.Record
}

func (s *recordSink) Handle(_ context.Context, r slog.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, r)
	return nil
}

// helperStream is what stop-workloads writes for two running boxes: coder
// stops, sol fails. The stopped box writes nothing.
func helperStream(t *testing.T) []byte {
	t.Helper()
	var wire bytes.Buffer
	l := prettylog.New(&wire, prettylog.Options{Format: prettylog.FormatWire, Verbosity: prettylog.Normal})
	coder := l.StartStep("Stopping box coder", prettylog.Actor("host"))
	sol := l.StartStep("Stopping box sol", prettylog.Actor("host"))
	coder.Done()
	sol.Fail(errors.New("stop box sol: timed out"))
	return wire.Bytes()
}

// The helper's steps are shown inside the caller's step, each with its own
// outcome; nothing else in the record changes.
func TestStopRecordsNestUnderTheCallerStep(t *testing.T) {
	sink := &recordSink{}
	if err := relayStopRecords(t.Context(), bytes.NewReader(helperStream(t)), "export-step", sink); err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, r := range sink.records {
		st := prettylog.StructureOf(r)
		if st.Parent != "export-step" {
			t.Fatalf("%s %s: parent %q", r.Message, st.State, st.Parent)
		}
		got[r.Message] = append(got[r.Message], st.State+":"+st.Err)
	}
	if strings.Join(got["Stopping box coder"], ",") != "running:,ok:" || strings.Join(got["Stopping box sol"], ",") != "running:,failed:stop box sol: timed out" {
		t.Fatalf("steps = %v", got)
	}
	// Without a caller step they stay root steps.
	sink = &recordSink{}
	if err := relayStopRecords(t.Context(), bytes.NewReader(helperStream(t)), "", sink); err != nil {
		t.Fatal(err)
	}
	for _, r := range sink.records {
		if p := prettylog.StructureOf(r).Parent; p != "" {
			t.Fatalf("root step got parent %q", p)
		}
	}
}

// A stray line inside the record stream (a tool writing to the helper's
// standard output) cannot block the helper: the reader reports one error,
// drains the rest and keeps what it read before.
func TestStopRecordsStrayLineIsDrainedAndReported(t *testing.T) {
	stream := helperStream(t)
	pr, pw := io.Pipe()
	wrote := make(chan error, 1)
	go func() {
		_, err := pw.Write(stream[:len(stream)/2])
		if err == nil {
			_, err = pw.Write([]byte("0123456789abcdef stray engine line\n"))
		}
		if err == nil {
			_, err = pw.Write(bytes.Repeat([]byte("more output\n"), 4096))
		}
		_ = pw.Close()
		wrote <- err
	}()
	sink := &recordSink{}
	err := relayStopRecords(t.Context(), pr, "export-step", sink)
	if err == nil {
		t.Fatal("a broken stream was not reported")
	}
	select {
	case werr := <-wrote:
		if werr != nil {
			t.Fatalf("writer: %v", werr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the helper's writes were not drained")
	}
	if len(sink.records) == 0 {
		t.Fatal("records before the stray line were lost")
	}
}

// Nothing but records reaches the stream: the helper's standard output is
// /dev/null after stopWorkloadRecords, and the returned file is the original.
func TestStopWorkloadRecordsTakesStandardOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("replaces this process's standard output")
	}
	pr, pw, err := osPipe()
	if err != nil {
		t.Fatal(err)
	}
	restore, err := swapStdout(pw)
	if err != nil {
		t.Fatal(err)
	}
	records, err := stopWorkloadRecords()
	if err != nil {
		restore()
		t.Fatal(err)
	}
	_, _ = writeFD1([]byte("stray\n"))
	_, _ = records.Write([]byte("record"))
	_ = records.Close()
	restore()
	_ = pw.Close()
	got, _ := io.ReadAll(pr)
	if string(got) != "record" {
		t.Fatalf("stream = %q", got)
	}
}

func osPipe() (*os.File, *os.File, error) { return os.Pipe() }

// swapStdout points file descriptor 1 at w until restore.
func swapStdout(w *os.File) (restore func(), err error) {
	saved, err := unix.Dup(1)
	if err != nil {
		return nil, err
	}
	if err := unix.Dup2(int(w.Fd()), 1); err != nil {
		_ = unix.Close(saved)
		return nil, err
	}
	return func() { _ = unix.Dup2(saved, 1); _ = unix.Close(saved) }, nil
}

func writeFD1(p []byte) (int, error) { return unix.Write(1, p) }

// A cut stream never turns a started stop into a reported success: the box
// whose end did not arrive is ended as unknown, under the same parent.
func TestStopRecordsCutStreamEndsStartedStepsAsUnknown(t *testing.T) {
	var wire bytes.Buffer
	l := prettylog.New(&wire, prettylog.Options{Format: prettylog.FormatWire, Verbosity: prettylog.Normal})
	coder := l.StartStep("Stopping box coder", prettylog.Actor("host"))
	l.StartStep("Stopping box sol", prettylog.Actor("host"))
	coder.Done()
	sink := &recordSink{}
	if err := relayStopRecords(t.Context(), &wire, "export-step", sink); err != nil {
		t.Fatal(err)
	}
	last := sink.records[len(sink.records)-1]
	st := prettylog.StructureOf(last)
	if last.Message != "Stopping box sol" || st.State != string(prettylog.StepUnknown) || st.Parent != "export-step" || st.Err == "" {
		t.Fatalf("last = %q %+v", last.Message, st)
	}
	ends := 0
	for _, r := range sink.records {
		if s := prettylog.StructureOf(r); s.Step == st.Step && s.State != string(prettylog.StepRunning) {
			ends++
		}
	}
	if ends != 1 || len(sink.records) != 4 {
		t.Fatalf("ends = %d, records = %d", ends, len(sink.records))
	}
}

// An older helper ignores the request and writes no records: nothing is shown
// from stdout, and its stderr notices keep today's path.
func TestStopRecordsEmptyStreamShowsNothing(t *testing.T) {
	sink := &recordSink{}
	if err := relayStopRecords(t.Context(), bytes.NewReader(nil), "export-step", sink); err != nil || len(sink.records) != 0 {
		t.Fatalf("err = %v, records = %d", err, len(sink.records))
	}
}

func TestExportStopChecksSchemaBeforeStoppingBoxes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "agentbox", "testdata", "session-schema", "c002090ed", "unset.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	path, err := layout.BoxPath("work", "unset")
	if err != nil {
		t.Fatal(err)
	}
	if err := manifestio.Write(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	resolver := boxstate.NewResolver()
	resolver.ListSpaces = func(context.Context) ([]vmhost.Instance, error) {
		return []vmhost.Instance{{Name: "work", Status: "Running"}}, nil
	}
	resolver.ListContainers = func(context.Context, string) ([]container.Container, error) {
		return []container.Container{{Name: "unset", Status: "Up 1 minute"}}, nil
	}
	boxes, err := resolver.ResolveSpace(t.Context(), "work", boxstate.RuntimeInventory)
	if err != nil {
		t.Fatal(err)
	}
	req, err := readStopWorkloadsRequest(strings.NewReader(`{"progress":true,"export":true}`))
	if err != nil {
		t.Fatal(err)
	}
	calls := installStopAgentboxRuntimeHooks(t, nil)
	err = req.stop(t.Context(), "work", boxes, io.Discard, nil)
	if err == nil || err.Error() != "One or more boxes use schema_version 1. Run yoloctl space upgrade work on the host before starting or restarting boxes." || len(*calls) != 0 {
		t.Fatalf("export --stop: %v, effects %v", err, *calls)
	}
	req.Export = false
	if err := req.stop(t.Context(), "work", boxes, io.Discard, nil); err != nil || !strings.Contains(strings.Join(*calls, " "), "stop-container") {
		t.Fatalf("ordinary stop: %v, effects %v", err, *calls)
	}
}

func TestStopWorkloadsRequest(t *testing.T) {
	for _, tc := range []struct {
		in       string
		progress bool
		bad      bool
	}{
		{"", false, false}, // an older host sends nothing
		{"{}", false, false},
		{`{"progress":true}`, true, false},
		{`{"progress":true,"other":1}`, false, true},
	} {
		req, err := readStopWorkloadsRequest(strings.NewReader(tc.in))
		if (err != nil) != tc.bad || !tc.bad && req.Progress != tc.progress {
			t.Errorf("%q: %+v, %v", tc.in, req, err)
		}
	}
}

// A stop without an acknowledged native result is unknown, not failed; an
// ordinary error fails; success is done.
func TestEndStopStepKeepsUnknownApart(t *testing.T) {
	var wire bytes.Buffer
	l := prettylog.New(&wire, prettylog.Options{Format: prettylog.FormatWire, Verbosity: prettylog.Normal})
	endStopStep(l.StartStep("a"), nil)
	endStopStep(l.StartStep("b"), &agentbox.NativeEffectsUncertain{Cause: errors.New("not acknowledged")})
	endStopStep(l.StartStep("c"), errors.New("refused"))
	endStopStep(nil, errors.New("no step"))
	got := map[string]string{}
	reader := prettylog.NewWireReader(&wire)
	for {
		r, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if st := prettylog.StructureOf(r); st.State != string(prettylog.StepRunning) {
			got[r.Message] = st.State
		}
	}
	if got["a"] != "ok" || got["b"] != "unknown" || got["c"] != "failed" || len(got) != 3 {
		t.Fatalf("ends = %v", got)
	}
}

// A malformed record whose decode error wraps io.EOF is not a clean end: the
// relay reports it and drains everything after it, so the helper's later
// writes cannot stall.
func TestStopRecordsMalformedRecordIsNotCleanEnd(t *testing.T) {
	stream := append([]byte{0, 0, 0, 3, ' ', ' ', ' '}, helperStream(t)...)
	r := bytes.NewReader(stream)
	err := relayStopRecords(t.Context(), r, "export-step", &recordSink{})
	if err == nil {
		t.Fatal("a malformed record was taken as the clean end of the stream")
	}
	if r.Len() != 0 {
		t.Fatalf("%d bytes left unread", r.Len())
	}
}

// An older VM reports failing boxes as one raw error with joined lines.
// The host logs each box failure and keeps the helper's exit status.
func TestStopWorkloadsLogsFailuresFromOlderGuest(t *testing.T) {
	// Inspect wraps nerdctl stderr in parentheses, preserving its final newline.
	inspectErr := errors.New("inspect c01: exit status 1 (nerdctl: inspect failed\n)")
	failed := errors.Join(
		fmt.Errorf("stop box %s: %w", "c01", inspectErr),
		fmt.Errorf("stop box %s: %w", "c02", unix.EPERM),
	)
	var helper bytes.Buffer
	if status := controllerInternalStatus(&helper, failed); status != 2 {
		t.Fatal("failing box stop does not exit 2", status)
	}
	stderr, err := os.CreateTemp(t.TempDir(), "vm-stderr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stderr.Close() })
	originalStderr := os.Stderr
	os.Stderr = stderr
	t.Cleanup(func() { os.Stderr = originalStderr })

	var logged bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &logged))
	host, flush := infraStderr(stderr, "stop-workloads")
	const toolOutput = "Error: container tool is unavailable\r\n"
	_, err = io.WriteString(host, toolOutput)
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range [][]byte{helper.Bytes()[:12], helper.Bytes()[12:]} {
		if _, err := host.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	flush()
	const wantLog = "error: host: stop box c01: inspect c01: exit status 1 (nerdctl: inspect failed\n" +
		"error: host: )\n" +
		"error: host: stop box c02: operation not permitted\n"
	if logged.String() != wantLog {
		t.Fatalf("logged stderr = %q, want %q", logged.String(), wantLog)
	}
	if _, err := stderr.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(stderr)
	if err != nil || string(raw) != toolOutput {
		t.Fatalf("raw stderr = %q, want %q (read error %v)", raw, toolOutput, err)
	}
}
