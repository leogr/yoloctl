package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var execFixtureTarget = ExecTarget{Declaration: "box-declaration", Container: "container", Started: "first-run", PID: 42}

type execFixture struct {
	server *Server
	owner  Principal
	dial   func(context.Context) (io.ReadWriteCloser, error)
}

func newExecFixture(t *testing.T, run Handler) execFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	owner := Principal{Box: "operator", Incarnation: "owner-run"}
	spoolDir := t.TempDir()
	s := &Server{
		Hello:          Hello{Protocol: ProtocolVersion, Bundle: "test", Space: "dev", Generation: "g"},
		Operations:     map[string]Operation{"box.exec": {BoxAllowed: true}, ExecAttachMethod: {BoxAllowed: true}, ExecListMethod: {BoxAllowed: true}, execMirrorMethod: {BoxAllowed: true}},
		Execute:        run,
		ExecSpoolDir:   spoolDir,
		CheckPrincipal: func(_ context.Context, p Principal) error { return nil },
		ExecTarget: func(_ context.Context, p Principal, space, box string, use func(ExecTarget) error) error {
			if box == "protected" && !p.Admin() {
				return errors.New("protected chat server")
			}
			if space != "dev" || box != "worker" {
				return use(ExecTarget{})
			}
			return use(execFixtureTarget)
		},
	}
	return execFixture{s, owner, func(context.Context) (io.ReadWriteCloser, error) {
		in, out := net.Pipe()
		go s.ServeConn(ctx, out, owner)
		return in, nil
	}}
}
func (f execFixture) request(ctx context.Context, method string, args []string, flags map[string][]string, streams ClientIO) error {
	conn, err := f.dial(ctx)
	if err != nil {
		return err
	}
	return Call(ctx, conn, f.server.Hello, Request{ID: "test-exec-" + methodID(method), Method: method, Space: "dev", Args: args, Flags: flags, Dash: -1}, streams)
}
func (f execFixture) currentRun(t *testing.T) *execRun {
	t.Helper()
	f.server.execs.mu.Lock()
	defer f.server.execs.mu.Unlock()
	for _, e := range f.server.execs.runs {
		return e
	}
	t.Fatal("no current exec")
	return nil
}
func methodID(method string) string { return strings.ReplaceAll(method, ".", "-") }
func execWait[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for exec stream test")
		var zero T
		return zero
	}
}
func expectExecStatus(t *testing.T, err error, want int) {
	t.Helper()
	var exit *ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != want {
		t.Fatalf("status %d: got %v", want, err)
	}
}

func TestExecShareRetainsAdmittedReplayAfterPrimaryExit(t *testing.T) {
	initial := []byte{0, 'e', 255}
	tail := []byte{1, 2, 3, 0, '\n'}
	allowExit := make(chan struct{})
	started := make(chan struct{})
	var starts atomic.Int32
	f := newExecFixture(t, func(_ context.Context, _ Principal, _ Request, s Streams) (int, error) {
		starts.Add(1)
		_, _ = s.Err.Write([]byte("worker diagnostic"))
		_ = s.ExecPayload(Frame{Type: "exec-start", ExecTarget: &execFixtureTarget})
		_ = s.ExecPayload(Frame{Type: "exec-out", Data: initial})
		close(started)
		<-allowExit
		stdin, _ := io.ReadAll(s.In)
		if string(stdin) != "original input" {
			return 93, errors.New("changed initiating stdin/EOF")
		}
		_ = s.ExecPayload(Frame{Type: "exec-err", Data: tail})
		_ = s.ExecPayload(Frame{Type: "exec-diagnostic", Data: []byte("worker exit")})
		s.Exited()
		return 17, nil
	})
	primary := make(chan error, 1)
	var out, diag bytes.Buffer
	go func() {
		primary <- f.request(t.Context(), "box.exec", []string{"worker", "command"}, map[string][]string{"share": {"true"}}, ClientIO{In: strings.NewReader("original input"), Out: &out, Err: &diag, DialExecMirror: f.dial})
	}()
	execWait(t, started)
	id := f.currentRun(t).info.ID
	var raw bytes.Buffer
	if err := f.request(t.Context(), ExecListMethod, []string{"worker"}, nil, ClientIO{Out: &raw}); err != nil {
		t.Fatal(err)
	}
	var infos []ExecInfo
	if err := json.Unmarshal(raw.Bytes(), &infos); err != nil || len(infos) != 1 || infos[0].ID != id || infos[0].PTY || !infos[0].Replay {
		t.Fatalf("inventory %s (%v)", raw.String(), err)
	}
	paused, resume := make(chan struct{}), make(chan struct{})
	view := make(chan error, 1)
	var viewOut, viewErr bytes.Buffer
	go func() {
		view <- f.request(t.Context(), ExecAttachMethod, []string{"worker", id}, nil, ClientIO{ExecView: func(frame Frame) error {
			switch frame.Type {
			case "exec-out":
				viewOut.Write(frame.Data)
				close(paused)
				<-resume
			case "exec-err":
				viewErr.Write(frame.Data)
			}
			return nil
		}})
	}()
	execWait(t, paused)
	close(allowExit)
	expectExecStatus(t, execWait(t, primary), 17)
	if f.server.execs.get(id) != nil {
		t.Fatal("ended exec remains discoverable")
	}
	expectExecStatus(t, f.request(t.Context(), ExecAttachMethod, []string{"worker", id}, nil, ClientIO{}), 2)
	close(resume)
	expectExecStatus(t, execWait(t, view), 17)
	if starts.Load() != 1 || !bytes.Equal(out.Bytes(), initial) || !bytes.Equal(viewOut.Bytes(), initial) || !bytes.Equal(viewErr.Bytes(), tail) || diag.String() != "worker diagnostic"+string(tail)+"worker exit" {
		t.Fatalf("changed program output, diagnostics, or execution count (%d): %q %q %q %q", starts.Load(), out.Bytes(), diag.Bytes(), viewOut.Bytes(), viewErr.Bytes())
	}
}

func TestExecLiveJoinIsDormantAndOrdered(t *testing.T) {
	early := make(chan struct{})
	send := make(chan struct{})
	stop := make(chan struct{})
	f := newExecFixture(t, func(ctx context.Context, _ Principal, _ Request, s Streams) (int, error) {
		_ = s.ExecPayload(Frame{Type: "exec-start", ExecTarget: &execFixtureTarget})
		_ = s.ExecPayload(Frame{Type: "exec-out", Data: []byte("before")})
		close(early)
		select {
		case <-ctx.Done():
			return 2, ctx.Err()
		case <-send:
		}
		_ = s.ExecPayload(Frame{Type: "exec-out", Data: []byte("after")})
		select {
		case <-ctx.Done():
			return 2, ctx.Err()
		case <-stop:
		}
		return 0, nil
	})
	primary := make(chan error, 1)
	go func() {
		primary <- f.request(t.Context(), "box.exec", []string{"worker", "command"}, nil, ClientIO{DialExecMirror: f.dial})
	}()
	execWait(t, early)
	id := f.currentRun(t).info.ID
	run := f.server.execs.get(id)
	run.mu.Lock()
	offset := run.offset
	run.mu.Unlock()
	if offset != 0 {
		t.Fatalf("mirrored output without any viewer: offset %d", offset)
	}
	expectExecStatus(t, f.request(t.Context(), ExecAttachMethod, []string{"other", id}, nil, ClientIO{}), 2)
	expectExecStatus(t, f.request(t.Context(), ExecAttachMethod, []string{"worker", id}, map[string][]string{"interactive": {"true"}}, ClientIO{}), 2)
	ready := make(chan struct{}, 2)
	views := make(chan error, 2)
	packets := make(chan string, 2)
	for range 2 {
		go func() {
			views <- f.request(t.Context(), ExecAttachMethod, []string{"worker", id}, nil, ClientIO{ExecView: func(frame Frame) error {
				switch frame.Type {
				case "exec-ready":
					ready <- struct{}{}
				case "exec-out":
					packets <- string(frame.Data)
				}
				return nil
			}})
		}()
	}
	execWait(t, ready)
	execWait(t, ready)
	close(send)
	for range 2 {
		if got := execWait(t, packets); got != "after" {
			t.Fatalf("late viewer saw %q", got)
		}
	}
	close(stop)
	if err := execWait(t, primary); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := execWait(t, views); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExecMirrorLostTailLeavesSharedPrefixAndClosesSpool(t *testing.T) {
	registry := &execRegistry{}
	run := registry.prepare(t.Context(), Request{ID: "test-interrupted-exec", Space: "work", Args: []string{"worker", "command"}, Flags: map[string][]string{"share": {"true"}}}, Principal{})
	run.start(execFixtureTarget, false, Size{})
	if _, err := run.subscribe("worker", ExecTarget{}, false); err == nil || !strings.HasSuffix(err.Error(), "check yoloctl box session worker --space work") {
		t.Fatal("joined a replaced run, or the refusal has no usable remedy", err)
	}
	viewer, err := run.subscribe("worker", execFixtureTarget, false)
	if err != nil {
		t.Fatal(err)
	}
	writer, reader := net.Pipe()
	defer func() { _ = writer.Close(); _ = reader.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	spoolDir := t.TempDir()
	go func() {
		defer close(done)
		run.mirror(ctx, reader, NewWire(reader, reader), spoolDir)
	}()
	prefix := []byte{0, 255, 'x'}
	wire := NewWire(writer, writer)
	if err := wire.Write(Frame{Type: "exec-out", Data: prefix, Offset: 1}); err != nil {
		t.Fatal(err)
	}
	if err := wire.Write(Frame{Type: "exec-out", Data: []byte("lost"), Offset: 3}); err != nil {
		t.Fatal(err)
	}
	execWait(t, done)
	registry.remove(run)
	run.finish(Frame{Type: "exit", Status: 17})
	run.mu.Lock()
	spool := run.spool
	run.mu.Unlock()
	if spool == nil {
		t.Fatal("admitted reader lost its spool")
	}
	var out bytes.Buffer
	run.view(t.Context(), NewWire(nil, &out), viewer)
	replay := NewWire(&out, nil)
	ready, _ := replay.Read()
	data, _ := replay.Read()
	end, _ := replay.Read()
	if ready.Type != "exec-ready" || data.Type != "exec-out" || !bytes.Equal(data.Data, prefix) || end.Type != "exit" || !strings.Contains(end.Error, "incomplete output tail") {
		t.Fatalf("replayed %#v %#v %#v", ready, data, end)
	}
	if _, err := spool.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("spool survives last reader: %v", err)
	}
}

func TestExecInteractiveInputKeepsInitiatorEOF(t *testing.T) {
	first := make(chan string, 1)
	started := make(chan struct{})
	last := make(chan string, 1)
	finish := make(chan struct{})
	f := newExecFixture(t, func(ctx context.Context, _ Principal, _ Request, s Streams) (int, error) {
		_ = s.ExecPayload(Frame{Type: "exec-start", ExecTarget: &execFixtureTarget, PTY: true, Cols: 80, Rows: 24})
		close(started)
		buf := make([]byte, len("viewer"))
		n, err := io.ReadFull(s.In, buf)
		if err != nil {
			return 2, err
		}
		first <- string(buf[:n])
		tail, err := io.ReadAll(s.In)
		if err != nil {
			return 2, err
		}
		last <- string(tail)
		select {
		case <-ctx.Done():
			return 2, ctx.Err()
		case <-finish:
		}
		_ = s.ExecPayload(Frame{Type: "exec-out", Data: []byte("after EOF")})
		return 17, nil
	})
	ownerIn, ownerWriter := io.Pipe()
	defer func() { _ = ownerIn.Close(); _ = ownerWriter.Close() }()
	primary := make(chan error, 1)
	go func() {
		primary <- f.request(t.Context(), "box.exec", []string{"worker", "command"}, nil, ClientIO{In: ownerIn, DialExecMirror: f.dial})
	}()
	execWait(t, started)
	id := f.currentRun(t).info.ID
	viewerIn, viewerWriter := io.Pipe()
	defer func() { _ = viewerIn.Close(); _ = viewerWriter.Close() }()
	viewer := make(chan error, 1)
	ready := make(chan struct{})
	var seen, notice bytes.Buffer
	go func() {
		viewer <- f.request(t.Context(), ExecAttachMethod, []string{"worker", id}, map[string][]string{"interactive": {"true"}}, ClientIO{In: viewerIn, Err: &notice, ExecView: func(f Frame) error {
			if f.Type == "exec-ready" {
				close(ready)
			}
			if f.Type == "exec-out" {
				seen.Write(f.Data)
			}
			return nil
		}})
	}()
	execWait(t, ready)
	if _, err := io.WriteString(viewerWriter, "viewer"); err != nil {
		t.Fatal(err)
	}
	if got := execWait(t, first); got != "viewer" {
		t.Fatalf("input %q", got)
	}
	if _, err := io.WriteString(ownerWriter, "owner"); err != nil {
		t.Fatal(err)
	}
	_ = ownerWriter.Close()
	if got := execWait(t, last); got != "owner" {
		t.Fatalf("input/EOF %q", got)
	}
	// Extra viewer bytes after the primary EOF cannot reopen it.
	if _, err := io.WriteString(viewerWriter, "refused"); err != nil {
		t.Fatal(err)
	}
	close(finish)
	expectExecStatus(t, execWait(t, viewer), 17)
	expectExecStatus(t, execWait(t, primary), 17)
	if seen.String() != "after EOF" {
		t.Fatalf("viewer got %q", seen.String())
	}
}

func TestExecMirrorConnectionFailurePreservesPrimaryResult(t *testing.T) {
	started := make(chan struct{})
	f := newExecFixture(t, func(_ context.Context, _ Principal, _ Request, s Streams) (int, error) {
		_ = s.ExecPayload(Frame{Type: "exec-start", ExecTarget: &execFixtureTarget})
		close(started)
		input, err := io.ReadAll(s.In)
		if err != nil || string(input) != "in" {
			return 2, errors.New("changed input")
		}
		_ = s.ExecPayload(Frame{Type: "exec-out", Data: []byte{0, 254}})
		_ = s.ExecPayload(Frame{Type: "exec-err", Data: []byte{0, 255}})
		return 17, nil
	})
	var out, diagnostic bytes.Buffer
	in, write := io.Pipe()
	defer func() { _ = in.Close(); _ = write.Close() }()
	done := make(chan error, 1)
	go func() {
		done <- f.request(t.Context(), "box.exec", []string{"worker", "command"}, map[string][]string{"share": {"true"}}, ClientIO{
			In: in, Out: &out, Err: &diagnostic,
			DialExecMirror: func(context.Context) (io.ReadWriteCloser, error) { return nil, errors.New("mirror unavailable") },
		})
	}()
	execWait(t, started)
	run := f.currentRun(t)
	for {
		run.mu.Lock()
		unavailable, changed := run.producerClosed, run.changed
		run.mu.Unlock()
		if unavailable {
			break
		}
		execWait(t, changed)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := f.request(ctx, ExecAttachMethod, []string{"worker", run.info.ID}, nil, ClientIO{})
	expectExecStatus(t, err, 2)
	if !strings.Contains(err.Error(), "mirror is unavailable") {
		t.Fatalf("missing mirror refusal: %v", err)
	}
	if _, err := io.WriteString(write, "in"); err != nil {
		t.Fatal(err)
	}
	_ = write.Close()
	expectExecStatus(t, execWait(t, done), 17)
	if !bytes.Equal(out.Bytes(), []byte{0, 254}) || !bytes.Equal(diagnostic.Bytes(), []byte{0, 255}) {
		t.Fatalf("changed execution output: %v %v", out.Bytes(), diagnostic.Bytes())
	}
}

func TestExecLiveOutputArrivingDuringJoinFollowsReady(t *testing.T) {
	registry := &execRegistry{}
	run := registry.prepare(t.Context(), Request{ID: "test-exec-joining", Args: []string{"worker", "command"}}, Principal{})
	run.start(execFixtureTarget, true, Size{Cols: 80, Rows: 24})
	viewer, err := run.subscribe("worker", execFixtureTarget, false)
	if err != nil {
		t.Fatal(err)
	}
	request := execWait(t, run.control)
	producer, mirror := net.Pipe()
	defer func() { _ = producer.Close(); _ = mirror.Close() }()
	viewConn, consumer := net.Pipe()
	defer func() { _ = viewConn.Close(); _ = consumer.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go run.mirror(ctx, mirror, NewWire(mirror, mirror), "")
	go run.view(ctx, NewWire(viewConn, viewConn), viewer)

	// The consumer has not read its ready announcement. Deliver the boundary
	// and first line from the producer while the join is in progress.
	producerWire := NewWire(producer, producer)
	if err := producerWire.Write(Frame{Type: "exec-boundary", Offset: request.Offset, Cols: 91, Rows: 33}); err != nil {
		t.Fatal(err)
	}
	if err := producerWire.Write(Frame{Type: "exec-out", Offset: 1, Data: []byte("first line\r\n")}); err != nil {
		t.Fatal(err)
	}
	for {
		run.mu.Lock()
		appended, changed := run.offset == 1, run.changed
		run.mu.Unlock()
		if appended {
			break
		}
		execWait(t, changed)
	}

	_ = consumer.SetReadDeadline(time.Now().Add(5 * time.Second))
	consumerWire := NewWire(consumer, consumer)
	ready, err := consumerWire.Read()
	if err != nil || ready.Type != "exec-ready" || !ready.PTY || ready.Cols != 91 || ready.Rows != 33 {
		t.Fatalf("first viewer frame = %+v, %v", ready, err)
	}
	first, err := consumerWire.Read()
	if err != nil || first.Type != "exec-out" || string(first.Data) != "first line\r\n" {
		t.Fatalf("first line after ready = %+v, %v", first, err)
	}
}
