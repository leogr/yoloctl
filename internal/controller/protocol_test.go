package controller

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

func TestRecoveryClosesWithoutReviewAndNeverReplays(t *testing.T) {
	receipts := Receipts{t.TempDir()}
	req := request("box.create")
	req.ID = "pending-request-123456"
	if _, err := receipts.Begin(req, Principal{}, "generation-1"); err != nil {
		t.Fatal(err)
	}
	if closed, err := receipts.Recover(); err != nil || !closed {
		t.Fatal(closed, err)
	}
	s := &Server{Hello: hello(), Receipts: receipts, Operations: map[string]Operation{"box.create": {Mutates: true}}, Execute: func(context.Context, Principal, Request, Streams) (int, error) { return 0, nil }}
	if err := invoke(t, s, request("box.create"), nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := invoke(t, s, req, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("interrupted request replayed")
	}
}

func TestReceiptWriteFailureKeepsResultAndAdmissionWhileReconciled(t *testing.T) {
	for _, duringSetup := range []bool{false, true} {
		name := "final-result"
		if duringSetup {
			name = "setup-proof"
		}
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			dir, saved := filepath.Join(parent, "receipts"), filepath.Join(parent, "saved")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			var writes atomic.Int32
			s := &Server{Hello: hello(), Receipts: Receipts{dir},
				Operations: map[string]Operation{"box.create": {Mutates: true}, "box.list": {}},
				Execute: func(_ context.Context, _ Principal, req Request, streams Streams) (int, error) {
					if req.Method == "box.list" {
						return 0, nil
					}
					if writes.Add(1) > 1 {
						return 0, nil
					}
					// Keep the pending record, but make its next replacement fail
					// even when the test runner is root (no chmod-based simulation).
					if err := os.Rename(dir, saved); err != nil {
						return 2, err
					}
					if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
						return 2, err
					}
					if duringSetup {
						_ = streams.Release()
					}
					return 0, nil
				},
			}
			req := request("box.create")
			if err := invoke(t, s, req, nil, io.Discard, io.Discard); err != nil {
				t.Fatal("record failure replaced outcome", err)
			}
			if err := os.Remove(dir); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(saved, dir); err != nil {
				t.Fatal(err)
			}
			// Recording health is diagnostic, not mutation authority.
			if err := invoke(t, s, request("box.list"), nil, io.Discard, io.Discard); err != nil {
				t.Fatal(err)
			}
			var notice strings.Builder
			if err := invoke(t, s, request("control.ping"), nil, io.Discard, &notice); err != nil || !strings.Contains(notice.String(), "memory") {
				t.Fatal("controller hid failed receipt storage", err, notice.String())
			}
			next := request("box.create")
			next.ID += "-next"
			if err := invoke(t, s, next, nil, io.Discard, io.Discard); err != nil {
				t.Fatalf("mutation after receipt failure: %v", err)
			}
			if writes.Load() != 2 {
				t.Fatal("a second mutation did not run")
			}
			// A recovery pass reconciles the original execution's own outcome
			// and reopens admission without a restart or replay.
			if s.recoveryPass(t.Context()) || s.receiptFailure != nil {
				t.Fatal("healthy storage stayed held", s.receiptFailure)
			}
			receipt, err := s.Receipts.Read(req.ID)
			// A failed setup record does not cancel the worker or replace its result.
			want := "complete"
			if err != nil || receipt.State != want || receipt.SetupComplete != duringSetup {
				t.Fatalf("reconciled outcome: %+v, %v", receipt, err)
			}
			next.ID += "-repaired"
			if err := invoke(t, s, next, nil, io.Discard, io.Discard); err != nil || writes.Load() != 3 {
				t.Fatal("reconciled controller refused a new mutation", err)
			}
		})
	}
}

func TestCatalogSnapshotFreezesAtomicReplacements(t *testing.T) {
	source, parent := t.TempDir(), t.TempDir()
	for _, kind := range []string{"agents", "features", "capabilities"} {
		if err := os.Mkdir(filepath.Join(source, kind), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := safepath.WriteFile(source, "agents/test.yaml", []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	first, digest, cleanup, err := CatalogSnapshot(source, parent)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := safepath.WriteFile(source, "agents/test.yaml", []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := safepath.ReadFile(first, "agents/test.yaml", MaxDocument)
	if err != nil || string(raw) != "old" {
		t.Fatalf("operation snapshot changed: %q %v", raw, err)
	}
	_, next, cleanup2, err := CatalogSnapshot(source, parent)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup2()
	if next == digest {
		t.Fatal("catalog revision unchanged")
	}
	if err := os.Symlink(filepath.Join(source, "agents/test.yaml"), filepath.Join(source, "features/unsafe.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := CatalogSnapshot(source, parent); err == nil {
		t.Fatal("accepted symlink catalog")
	}
}

// While a definition has unsaved changes, Emacs keeps a lock beside it: the
// link .#NAME.yaml, which points at no file. Hidden files are no definitions,
// so every command still runs, on the same catalog revision.
func TestCatalogSnapshotSkipsHiddenFiles(t *testing.T) {
	source, parent := t.TempDir(), t.TempDir()
	kinds := []string{"agents", "features", "capabilities"}
	for _, kind := range kinds {
		if err := os.Mkdir(filepath.Join(source, kind), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := safepath.WriteFile(source, filepath.Join(kind, "test.yaml"), []byte(kind), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, clean, cleanup, err := CatalogSnapshot(source, parent)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	for _, kind := range kinds {
		if err := os.Symlink("person@host.4711:1790000000", filepath.Join(source, kind, ".#test.yaml")); err != nil {
			t.Fatal(err)
		}
		if err := safepath.WriteFile(source, filepath.Join(kind, ".draft.yaml"), []byte("draft"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir, digest, cleanup2, err := CatalogSnapshot(source, parent)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup2()
	if digest != clean {
		t.Error("hidden files changed the catalog revision")
	}
	for _, kind := range kinds {
		entries, err := os.ReadDir(filepath.Join(dir, kind))
		if err != nil || len(entries) != 1 || entries[0].Name() != "test.yaml" {
			t.Errorf("%s in the snapshot: %v, %v", kind, entries, err)
		}
		if raw, err := safepath.ReadFile(dir, filepath.Join(kind, "test.yaml"), MaxDocument); err != nil || string(raw) != kind {
			t.Errorf("%s/test.yaml in the snapshot: %q, %v", kind, raw, err)
		}
	}
}

func request(method string) Request {
	return Request{ID: "test-request-0123456789", Method: method, Space: "work", Dash: -1}
}

func hello() Hello { return Hello{ProtocolVersion, "build-1", "work", "generation-1"} }

func TestWireRejectsMalformedFrames(t *testing.T) {
	for _, raw := range [][]byte{
		{0, 0, 0, 0},
		binary.BigEndian.AppendUint32(nil, MaxFrame+1),
		append(binary.BigEndian.AppendUint32(nil, 4), '{'),
		append(binary.BigEndian.AppendUint32(nil, 12), []byte(`{"oops":1234}`)...),
	} {
		if _, err := NewWire(bytes.NewReader(raw), io.Discard).Read(); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

func TestWireWriteRejectsInvalidRequestPayload(t *testing.T) {
	req := request("box.list")
	req.Payload = json.RawMessage("{")
	var output bytes.Buffer
	err := NewWire(nil, &output).Write(Frame{Type: "request", Request: &req})
	var marshalErr *json.MarshalerError
	if !errors.As(err, &marshalErr) || output.Len() != 0 {
		t.Fatalf("invalid payload wrote %d bytes, error = %v", output.Len(), err)
	}
}

func TestRequestValidateRejectsShortID(t *testing.T) {
	req := request("box.list")
	req.ID = strings.Repeat("a", 15)
	if err := req.Validate(); err == nil || err.Error() != "invalid controller request ID" {
		t.Fatalf("short request ID: %v", err)
	}
}

func TestRequestValidateRejectsOverlongTerm(t *testing.T) {
	req := request("box.list")
	req.Term = strings.Repeat("x", 129)
	if err := req.Validate(); err == nil || err.Error() != "controller request exceeds limits" {
		t.Fatalf("overlong terminal name: %v", err)
	}
}

func TestScopeAndCompatibilityBeforeExecution(t *testing.T) {
	ops := map[string]Operation{"box.list": {BoxAllowed: true}, "account.show": {}}
	p := Principal{"operator", "container-1"}
	for _, req := range []Request{
		func() Request { r := request("box.list"); r.Space = "other"; return r }(),
		request("account.show"), request("box.future-command"),
		func() Request {
			r := request("box.list")
			r.Flags = map[string][]string{"all-spaces": {"true"}}
			return r
		}(),
		func() Request {
			r := request("box.list")
			r.Flags = map[string][]string{"from-space": {"other"}}
			return r
		}(),
	} {
		if err := Authorize(p, req, "work", ops); err == nil {
			t.Fatalf("authorized %+v", req)
		}
	}
	if err := Authorize(p, request("box.list"), "work", ops); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Hello){
		func(h *Hello) { h.Bundle = "old" },
		func(h *Hello) { h.Protocol++ },
		func(h *Hello) { h.Space = "other" },
		func(h *Hello) { h.Generation = "old" },
	} {
		h := hello()
		mutate(&h)
		if err := MatchHello(h, hello()); err == nil {
			t.Fatal("accepted incompatible hello")
		}
	}
}

// invoke makes one call over an in-memory connection. The call follows its
// test's context: go test's own deadline ends a hung call, never a short fixed
// timeout that a loaded machine can outlast.
func invoke(t *testing.T, s *Server, req Request, in io.Reader, out, stderr io.Writer) error {
	t.Helper()
	left, right := net.Pipe()
	ctx := t.Context()
	done := make(chan struct{})
	go func() { s.ServeConn(ctx, right, Principal{}); close(done) }()
	err := Call(ctx, left, hello(), req, ClientIO{In: in, Out: out, Err: stderr})
	<-done
	return err
}

// A call that outlasts three seconds, as a loaded gate made one, still
// returns its result (flake-controller-invoke-3s-deadline).
func TestInvokeFollowsItsTestNotAFixedDeadline(t *testing.T) {
	s := storeServer(t)
	s.Execute = func(ctx context.Context, _ Principal, _ Request, _ Streams) (int, error) {
		select {
		case <-time.After(3200 * time.Millisecond):
			return 0, nil
		case <-ctx.Done():
			return 1, ctx.Err()
		}
	}
	if err := invoke(t, s, request("box.start"), nil, io.Discard, io.Discard); err != nil {
		t.Fatal("a slow call lost its result:", err)
	}
}

func TestCallRequestWriteFailureReturnsUnknownOutcome(t *testing.T) {
	client, server := net.Pipe()
	defer func() { _ = client.Close(); _ = server.Close() }()
	req, h := request("box.stop"), hello()
	result := make(chan error, 1)
	go func() { result <- Call(t.Context(), client, h, req, ClientIO{}) }()

	wire := NewWire(server, server)
	if _, err := wire.Read(); err != nil {
		t.Fatal(err)
	}
	if err := wire.Write(Frame{Type: "hello", Hello: &h}); err != nil {
		t.Fatal(err)
	}
	// The handshake reached the client. Close the peer before it reads any of
	// the request so the write fails before the response stream starts.
	_ = server.Close()
	err := <-result
	var outcome *OutcomeUnknown
	if !errors.As(err, &outcome) || !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("request write error: %v", err)
	}
	if outcome.ID != req.ID || outcome.Method != req.Method || outcome.Space != req.Space {
		t.Fatalf("unknown outcome lost its request identity: %+v", outcome)
	}
}

func TestControlCallsDoNotSendUnreadStreamFrames(t *testing.T) {
	// Control methods return directly, without the worker's input pump. Bytes
	// left unread at close make a Unix bridge report ECONNRESET after success.
	for _, method := range []string{"control.ping", "control.drain", "control.resume", "control.receipts", "control.status"} {
		t.Run(method, func(t *testing.T) {
			client, server := net.Pipe()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			defer func() { _ = client.Close(); _ = server.Close() }()
			result := make(chan error, 1)
			go func() { result <- Call(ctx, client, hello(), request(method), ClientIO{}) }()
			wire := NewWire(server, server)
			if _, err := wire.Read(); err != nil {
				t.Fatal(err)
			}
			h := hello()
			if err := wire.Write(Frame{Type: "hello", Hello: &h}); err != nil {
				t.Fatal(err)
			}
			if _, err := wire.Read(); err != nil {
				t.Fatal(err)
			}
			_ = server.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
			f, err := wire.Read()
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("unexpected stream frame for control request: %+v, %v", f, err)
			}
			_ = server.SetReadDeadline(time.Time{})
			if err := wire.Write(Frame{Type: "exit"}); err != nil {
				t.Fatal(err)
			}
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestStreamPreservesBytesEOFAndStatus(t *testing.T) {
	s := &Server{Hello: hello(), Operations: map[string]Operation{"box.exec": {}},
		Execute: func(_ context.Context, _ Principal, _ Request, s Streams) (int, error) {
			raw, err := io.ReadAll(s.In)
			if err != nil {
				return 2, err
			}
			_, _ = s.Out.Write(raw)
			_, _ = s.Err.Write([]byte("separate\x00stderr"))
			return 17, nil
		},
	}
	var out, stderr bytes.Buffer
	err := invoke(t, s, request("box.exec"), strings.NewReader("exact\r\n\x00bytes"), &out, &stderr)
	var exit *ExitError
	if !errors.As(err, &exit) || exit.Status != 17 {
		t.Fatalf("exit: %v", err)
	}
	if out.String() != "exact\r\n\x00bytes" || stderr.String() != "separate\x00stderr" {
		t.Fatalf("changed stream: %q / %q", out.String(), stderr.String())
	}
}

func TestExecInputReadError(t *testing.T) {
	readErr := errors.New("input file unreadable")
	for _, tc := range []struct {
		name   string
		method string
		same   bool
		end    error
		status int
		want   error
	}{
		{"after bytes", "box.exec", false, readErr, 0, readErr},
		{"with bytes", "box.exec", true, readErr, 0, readErr},
		{"normal EOF", "box.exec", true, io.EOF, 0, nil},
		{"remote failure", "box.exec", true, readErr, 17, nil},
		{"attach", "box.attach", true, readErr, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const prefix = "first row\n"
			in := io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(tc.end))
			if tc.same {
				in = iotest.DataErrReader(in)
			}
			s := &Server{Hello: hello(), Operations: map[string]Operation{tc.method: {}},
				Execute: func(_ context.Context, _ Principal, _ Request, s Streams) (int, error) {
					_, err := io.Copy(s.Out, s.In)
					return tc.status, err
				},
			}
			var out bytes.Buffer
			err := invoke(t, s, request(tc.method), in, &out, io.Discard)
			if out.String() != prefix {
				t.Fatalf("received %q, want %q", out.String(), prefix)
			}
			if tc.status != 0 {
				var exit *ExitError
				if !errors.As(err, &exit) || exit.Status != tc.status {
					t.Fatalf("lost remote status %d: %v", tc.status, err)
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestExecExitDoesNotWaitForStdin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, writer := io.Pipe()
		defer func() { _ = writer.Close() }()
		s := &Server{Hello: hello(), Operations: map[string]Operation{"box.exec": {}},
			Execute: func(_ context.Context, _ Principal, _ Request, s Streams) (int, error) {
				_, err := io.CopyN(io.Discard, s.In, 1)
				return 0, err
			},
		}
		// The command needs one byte. Its caller owns the still-open pipe.
		err := invoke(t, s, request("box.exec"), io.MultiReader(strings.NewReader("x"), in), io.Discard, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
	})
}

func TestStreamInputFlowControlBeyondWindow(t *testing.T) {
	raw := bytes.Repeat([]byte("large\x00input\n"), 100000)
	s := &Server{Hello: hello(), Operations: map[string]Operation{"box.exec": {}},
		Execute: func(_ context.Context, _ Principal, _ Request, s Streams) (int, error) {
			_, err := io.Copy(s.Out, s.In)
			return 0, err
		},
	}
	var out bytes.Buffer
	if err := invoke(t, s, request("box.exec"), bytes.NewReader(raw), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), raw) {
		t.Fatalf("stream truncated: %d/%d", out.Len(), len(raw))
	}
}

func TestOperatorAdmissionIsNotRepeatedForInFlightExecution(t *testing.T) {
	for _, method := range []string{"box.exec", "box.logs"} {
		t.Run(method, func(t *testing.T) {
			var revoked atomic.Bool
			var checks, executions atomic.Int32
			s := &Server{Hello: hello(), Operations: map[string]Operation{method: {BoxAllowed: true}},
				CheckPrincipal: func(_ context.Context, _ Principal) error {
					checks.Add(1)
					if revoked.Load() {
						return errors.New("revoked")
					}
					return nil
				},
				Execute: func(ctx context.Context, _ Principal, _ Request, streams Streams) (int, error) {
					executions.Add(1)
					revoked.Store(true)
					// Outlive the removed one-second authority timer. Grant changes
					// refuse new requests, but do not end this admitted execution.
					timer := time.NewTimer(1300 * time.Millisecond)
					defer timer.Stop()
					select {
					case <-ctx.Done():
						return 2, ctx.Err()
					case <-timer.C:
						_, err := io.WriteString(streams.Out, "admitted command completed\n")
						return 0, err
					}
				},
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			call := func(out io.Writer) error {
				left, right := net.Pipe()
				done := make(chan struct{})
				go func() {
					s.ServeConn(ctx, right, Principal{Box: "operator", Incarnation: "incarnation"})
					close(done)
				}()
				err := Call(ctx, left, hello(), request(method), ClientIO{Out: out, Err: io.Discard})
				<-done
				return err
			}
			var out bytes.Buffer
			if err := call(&out); err != nil {
				t.Fatalf("grant change ended admitted execution: %v", err)
			}
			if out.String() != "admitted command completed\n" || checks.Load() != 1 || executions.Load() != 1 {
				t.Fatalf("output=%q checks=%d executions=%d", out.String(), checks.Load(), executions.Load())
			}
			if err := call(io.Discard); err == nil || !strings.Contains(err.Error(), "revoked") {
				t.Fatalf("new request after revocation: %v", err)
			}
			if checks.Load() != 2 || executions.Load() != 1 {
				t.Fatalf("revoked request executed: checks=%d executions=%d", checks.Load(), executions.Load())
			}
		})
	}
}

func TestOperatorExecutionStillHonorsExplicitCancellation(t *testing.T) {
	for _, cause := range []string{"client-disconnect", "controller-context"} {
		t.Run(cause, func(t *testing.T) {
			started, stopped := make(chan struct{}), make(chan struct{})
			var checks atomic.Int32
			s := &Server{Hello: hello(), Operations: map[string]Operation{"box.exec": {BoxAllowed: true}},
				CheckPrincipal: func(context.Context, Principal) error { checks.Add(1); return nil },
				Execute: func(ctx context.Context, _ Principal, _ Request, _ Streams) (int, error) {
					close(started)
					<-ctx.Done()
					close(stopped)
					return 2, ctx.Err()
				},
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			serverCtx, stopServer := context.WithCancel(ctx)
			defer stopServer()
			left, right := net.Pipe()
			defer func() { _ = left.Close() }()
			done := make(chan struct{})
			go func() {
				s.ServeConn(serverCtx, right, Principal{Box: "operator", Incarnation: "incarnation"})
				close(done)
			}()
			result := make(chan error, 1)
			go func() {
				result <- Call(ctx, left, hello(), request("box.exec"), ClientIO{Out: io.Discard, Err: io.Discard})
			}()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("execution did not start")
			}
			if cause == "client-disconnect" {
				_ = left.Close()
			} else {
				stopServer()
			}
			select {
			case <-stopped:
			case <-ctx.Done():
				t.Fatal("explicit cancellation did not stop execution")
			}
			if err := <-result; err == nil {
				t.Fatal("canceled request succeeded")
			}
			<-done
			if checks.Load() != 1 {
				t.Fatalf("authority checks=%d", checks.Load())
			}
		})
	}
}

func TestReceiptsPreventReplayAndDrainClosesAdmission(t *testing.T) {
	var called atomic.Int32
	s := &Server{Hello: hello(), Receipts: Receipts{t.TempDir()},
		Operations: map[string]Operation{"box.create": {Mutates: true}},
		Execute: func(_ context.Context, _ Principal, _ Request, _ Streams) (int, error) {
			called.Add(1)
			return 0, nil
		},
	}
	r := request("box.create")
	if err := invoke(t, s, r, nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := invoke(t, s, r, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("replayed mutation")
	}
	if called.Load() != 1 {
		t.Fatal("worker replayed")
	}
	receipt, err := s.Receipts.Read(r.ID)
	if err != nil || receipt.State != "complete" {
		t.Fatalf("%+v %v", receipt, err)
	}
	if err := s.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.ID += "-next"
	if err := invoke(t, s, r, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("admitted after drain")
	}
}

func TestDrainWaitsForSetupButNotAttachment(t *testing.T) {
	s := &Server{Hello: hello(), Receipts: Receipts{t.TempDir()}}
	release, _, err := s.admit(request("box.attach"), Principal{}, true)
	if err != nil {
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() { waited <- s.Drain(context.Background()) }()
	select {
	case <-waited:
		t.Fatal("drained active setup")
	case <-time.After(20 * time.Millisecond):
	}
	release()
	release()
	select {
	case err := <-waited:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("drain did not finish")
	}
}

func TestStorePublicationRecoveryAndNativeStatePreserved(t *testing.T) {
	disk := t.TempDir()
	native := filepath.Join(disk, "account-state")
	if err := os.Mkdir(native, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(native, "history"), []byte("native history"), 0o600); err != nil {
		t.Fatal(err)
	}
	boot := &spaceconfig.Bootstrap{Name: "work", DiskID: strings.Repeat("a", 32), DiskUUID: "uuid", Mounts: []spaceconfig.Mount{{Source: "/work", Writable: true}}}
	bundle := StoreBundle{Schema: 1, Settings: spaceconfig.Settings{SchemaVersion: 1, Name: "work", DefaultAccount: "personal", DefaultWorkdir: "/work"},
		Accounts: map[string][]byte{"personal": []byte("schema_version: 1\nname: personal\n")}}
	first, err := PublishStore(disk, boot, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.RemoveFile(filepath.Join(disk, ".controller"), "ready"); err != nil {
		t.Fatal(err)
	}
	second, err := PublishStore(disk, boot, bundle)
	if err != nil || second != first {
		t.Fatalf("recovery: %s %v", second, err)
	}
	raw, _ := os.ReadFile(filepath.Join(native, "history"))
	if string(raw) != "native history" {
		t.Fatal("native state changed")
	}
	if err := ActivateStore(disk); err != nil {
		t.Fatal(err)
	}
	if _, err := PublishStore(disk, boot, bundle); err == nil {
		t.Fatal("reinitialized active store")
	}
}

func TestStoreRefusesSubstitutedConfig(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "config")); err != nil {
		t.Fatal(err)
	}
	if err := verifyDocuments(filepath.Join(root, "config"), map[string][]byte{"space.yaml": {}}); err == nil {
		t.Fatal("accepted symlink store")
	}
}

func TestResumeDoesNotClearUncertainOutcomesOrBypassFlushFailure(t *testing.T) {
	s := &Server{Hello: hello(), Receipts: Receipts{t.TempDir()}, RecoveryRequired: true, Operations: map[string]Operation{"box.create": {Mutates: true}}}
	// A legacy unknown outcome holds the whole space.
	earlier := request("box.create")
	earlier.ID = "earlier-0123456789abcdef"
	held, err := s.Receipts.Begin(earlier, Principal{}, "generation-1")
	if err != nil {
		t.Fatal(err)
	}
	held.State = "uncertain"
	if err := s.Receipts.Save(held); err != nil {
		t.Fatal(err)
	}
	if err := s.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.ResumeAdmission = func() error { return errors.New("flush failed") }
	if err := s.Resume(); err == nil || !s.draining {
		t.Fatal("resumed after failed maintenance flush")
	}
	s.ResumeAdmission = func() error { return nil }
	if err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	if s.RecoveryRequired {
		t.Fatal("finished receipt kept a recovery fence")
	}
	if release, _, err := s.admit(request("box.create"), Principal{}, true); err != nil {
		t.Fatal(err)
	} else {
		release()
	}
	if err := s.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.receiptFailure = errors.New("durability unknown")
	if err := s.Resume(); err != nil || s.receiptFailure == nil {
		t.Fatal("receipt failure fenced resume or was hidden", err)
	}
}

func TestOperatorCannotResumeHostMaintenance(t *testing.T) {
	s := &Server{Hello: hello(), Receipts: Receipts{t.TempDir()}, draining: true}
	left, right := net.Pipe()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { s.ServeConn(ctx, right, Principal{Box: "operator", Incarnation: "current"}); close(done) }()
	err := Call(ctx, left, hello(), request("control.resume"), ClientIO{Out: io.Discard, Err: io.Discard})
	<-done
	if err == nil || !s.draining {
		t.Fatal("operator resumed maintenance", err)
	}
}

// A space may have no account left, but an inventory always says so.
func TestStoreRequiresAnAccountInventory(t *testing.T) {
	boot := &spaceconfig.Bootstrap{Name: "work", DiskID: strings.Repeat("a", 32), DiskUUID: "uuid", Mounts: []spaceconfig.Mount{{Source: "/work", Writable: true}}}
	bundle := StoreBundle{Schema: 1, Settings: spaceconfig.Settings{SchemaVersion: 1, Name: "work", DefaultAccount: "personal", DefaultWorkdir: "/work"}}
	if _, err := bundle.Documents(boot); err == nil {
		t.Fatal("accepted a store without an account inventory")
	}
	bundle.Accounts = map[string][]byte{}
	if _, err := bundle.Documents(boot); err != nil {
		t.Fatalf("a space whose last account was destroyed: %v", err)
	}
}
