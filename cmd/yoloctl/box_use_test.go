package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/terminal"
)

// A framed managed peer exercises the real frontend, session decoder and
// controller routing without requiring a VM. The holder itself is covered by
// session's mixed-view tests; this fixture also sends forged ordinary stdout.
func boxUsePacket(w io.Writer, kind byte, p []byte) error {
	header := []byte{kind, 0, 0}
	binary.BigEndian.PutUint16(header[1:], uint16(len(p)))
	_, err := w.Write(append(header, p...))
	return err
}

func boxUseReadPacket(r io.Reader) ([]byte, error) {
	var header [3]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	p := make([]byte, binary.BigEndian.Uint16(header[1:]))
	_, err := io.ReadFull(r, p)
	return p, err
}

func boxUseBootstrap(stream io.ReadWriter, snapshot []byte) error {
	if err := boxUsePacket(stream, 'h', []byte{6}); err != nil {
		return err
	}
	p, err := boxUseReadPacket(stream)
	if err != nil {
		return err
	}
	var sub struct{ Bundle, Core string }
	if err := json.Unmarshal(p, &sub); err != nil {
		return err
	}
	state, _ := json.Marshal(map[string]any{"Bundle": sub.Bundle, "Core": sub.Core, "Session": "fixture", "Client": "self", "SnapshotBytes": len(snapshot)})
	if err := boxUsePacket(stream, 'b', state); err != nil {
		return err
	}
	for len(snapshot) > 0 {
		n := min(len(snapshot), 32768)
		if err := boxUsePacket(stream, 's', snapshot[:n]); err != nil {
			return err
		}
		snapshot = snapshot[n:]
	}
	return boxUsePacket(stream, 'S', nil)
}

// boxUseEmitter sequences live holder events after bootstrap. Its activity
// uses the holder's shape: a global input sequence and the source's cumulative
// queued bytes. Only one goroutine may own an emitter.
type boxUseEmitter struct {
	view           io.Writer
	frames, inputs uint64
}

func (e *boxUseEmitter) emit(kind byte, p []byte) error {
	e.frames++
	return boxUsePacket(e.view, kind, append(binary.BigEndian.AppendUint64(nil, e.frames), p...))
}

func (e *boxUseEmitter) accept(source string, bytes uint64) error {
	e.inputs++
	p, _ := json.Marshal(session.InputActivity{Sequence: e.inputs, Source: source, Bytes: bytes})
	return e.emit('a', p)
}

// boxUseAdmit reads the attachment's original input route and reports each
// chunk as queued for "self", as the holder does after accepting DATA frames.
func boxUseAdmit(in io.Reader, events chan<- func(*boxUseEmitter) error, received chan<- string) {
	var total uint64
	buf := make([]byte, 64)
	for {
		n, err := in.Read(buf)
		if n > 0 {
			total += uint64(n)
			accepted := total
			received <- string(buf[:n])
			events <- func(e *boxUseEmitter) error { return e.accept("self", accepted) }
		}
		if err != nil {
			return
		}
	}
}

func TestBoxUseControllerUsesPrivateStateAndOriginalInput(t *testing.T) {
	schemas := buildBoxUseSchemaChecker(t)
	requestSchema := schemas.schema("request", false)
	responseSchema := schemas.schema("response", true)
	vt, err := terminal.New(6, 60, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = vt.Close() }()
	_, _ = vt.Write([]byte("SHARED_SCREEN\r\n> "))
	snapshot, err := vt.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	requests, input := io.Pipe()
	output, replies := io.Pipe()
	t.Cleanup(func() { _ = requests.Close(); _ = input.Close(); _ = output.Close(); _ = replies.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := newClientRootCmd()
	cmd.SetArgs([]string{"box", "attach", "box", "--box-use"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetIn(requests)
	cmd.SetOut(replies)
	var diagnostics bytes.Buffer
	cmd.SetErr(&diagnostics)
	events := make(chan func(*boxUseEmitter) error, 4)
	gotInput := make(chan string, 8)
	callErr := make(chan error, 1)
	target := controllerTarget{Operator: true, Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
		if !req.View || req.Terminal || streams.Resize != nil || streams.View == nil {
			return errors.New("box-use selected raw/PTY routing")
		}
		_, _ = io.WriteString(streams.Out, "FAKE_SCREEN_FROM_STDOUT\n")
		if err := boxUseBootstrap(streams.View, snapshot); err != nil {
			return err
		}
		go boxUseAdmit(streams.In, events, gotInput)
		emitter := &boxUseEmitter{view: streams.View}
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-streams.Signals:
				// Final output must be drained so a deliberate detach still gets
				// its operation receipt after the frontend closes its view.
				_, err := streams.View.Write([]byte("trailing-view-bytes"))
				return err
			case event := <-events:
				if err := event(emitter); err != nil {
					return err
				}
			}
		}
	}}
	stubBoxUseContractTarget(t, target)
	go func() {
		callErr <- cmd.ExecuteContext(ctx)
		_ = replies.Close()
	}()
	lines := make(chan string, 8)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(output)
		scanner.Buffer(make([]byte, 4096), 512<<10)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	// Drain decoded replies before observing exit: a successful detach
	// may finish while its final response is still queued by the decoder.
	next := func(kind string) map[string]any {
		t.Helper()
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("frontend output ended before %s", kind)
			}
			response := boxUseRecord(t, responseSchema, line)
			if response["type"] != kind {
				t.Fatalf("response = %+v, want %s", response, kind)
			}
			return response
		case <-ctx.Done():
			t.Fatal("response timed out")
		}
		return nil
	}
	writeRequest := func(p string) {
		t.Helper()
		if _, err := io.WriteString(input, p+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	send := func(p string) {
		t.Helper()
		boxUseRecord(t, requestSchema, p)
		writeRequest(p)
	}
	if ready := next("ready"); ready["session"] != "fixture" || ready["client"] != "self" {
		t.Fatalf("wrong attachment identity: %v", ready)
	}
	send(`{"id":"1","op":"screen"}`)
	first := next("screen")
	encoded, _ := json.Marshal(first)
	if !bytes.Contains(encoded, []byte("SHARED_SCREEN")) || bytes.Contains(encoded, []byte("FAKE_SCREEN")) {
		t.Fatalf("wrong provenance: %s", encoded)
	}
	writeRequest(`{"id":"bad","op":"text","text":"should not send","unknown":true}`)
	if reply := next("error"); reply["id"] != "bad" {
		t.Fatalf("wrong error correlation: %v", reply)
	}
	send(`{"id":"history","op":"history"}`)
	if reply := next("history"); reply["id"] != "history" {
		t.Fatalf("wrong history correlation: %v", reply)
	}
	send(`{"id":"2","op":"text","text":"hello"}`)
	if reply := next("sent"); reply["id"] != "2" {
		t.Fatalf("wrong text correlation: %v", reply)
	}
	send(`{"id":"3","op":"key","key":"enter"}`)
	if reply := next("sent"); reply["id"] != "3" {
		t.Fatalf("wrong key correlation: %v", reply)
	}
	var delivered string
	for delivered != "hello\r" {
		select {
		case p := <-gotInput:
			delivered += p
		case <-ctx.Done():
			t.Fatalf("input = %q", delivered)
		}
	}
	waitAfter := func(id string, since int64) map[string]any {
		t.Helper()
		send(fmt.Sprintf(`{"id":%q,"op":"wait","since":%d,"settle_ms":0}`, id, since))
		response := next("wait")
		screen := response["screen"].(map[string]any)
		revision, err := screen["revision"].(json.Number).Int64()
		if err != nil || response["id"] != id || response["timed_out"] != nil || revision <= since {
			t.Fatalf("wait after revision %d did not observe a change: %+v", since, response)
		}
		return screen
	}
	// Own acceptance advances this attachment's revision; wait from after it.
	send(`{"id":"3b","op":"screen"}`)
	revision, err := next("screen")["screen"].(map[string]any)["revision"].(json.Number).Int64()
	if err != nil {
		t.Fatal(err)
	}
	const peerSequence = 9007199254740993
	events <- func(e *boxUseEmitter) error {
		e.inputs = peerSequence - 1
		return e.accept("another-agent", 17)
	}
	accepted := waitAfter("4a", revision)
	activity := accepted["input"].(map[string]any)
	if activity["last_peer"] != "another-agent" ||
		activity["sequence"] != json.Number("9007199254740993") ||
		activity["peer_revision"] != json.Number("9007199254740993") ||
		accepted["full"] != false || accepted["lines"] != nil || accepted["changed"] != nil {
		t.Fatalf("wrong peer-only delta: %+v", accepted)
	}
	// A peer acceptance can satisfy a wait without changing any screen text.
	// Send the screen data after observing that acceptance, then wait from its revision.
	events <- func(e *boxUseEmitter) error { return e.emit('d', []byte("\x1b[2;1H> peer steering")) }
	revision, err = accepted["revision"].(json.Number).Int64()
	if err != nil {
		t.Fatal(err)
	}
	wait := waitAfter("4", revision)
	encoded, _ = json.Marshal(wait)
	if !bytes.Contains(encoded, []byte("another-agent")) || !bytes.Contains(encoded, []byte("peer steering")) {
		t.Fatalf("missing collaboration: %s", encoded)
	}
	send(`{"id":"5","op":"detach"}`)
	if reply := next("detached"); reply["id"] != "5" {
		t.Fatalf("wrong detach correlation: %v", reply)
	}
	select {
	case err := <-callErr:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("detach did not finish receipt")
	}
	if line, ok := <-lines; ok {
		t.Fatalf("output after detach: %q", line)
	}
	if !strings.Contains(diagnostics.String(), "FAKE_SCREEN_FROM_STDOUT") {
		t.Fatal("setup stdout did not reach diagnostics")
	}
}

func TestBoxUseModeIsExclusiveAndAvailableThroughAlias(t *testing.T) {
	for _, args := range [][]string{{"attach"}, {"box", "attach"}} {
		root := newRootCmd()
		cmd, _, err := root.Find(args)
		if err != nil {
			t.Fatal(err)
		}
		if cmd.Flags().Lookup("box-use") == nil {
			t.Fatal("missing box-use flag")
		}
		if err := cmd.Flags().Parse([]string{"--box-use", "--passthrough"}); err != nil {
			t.Fatal(err)
		}
		if err := cmd.ValidateFlagGroups(); err == nil {
			t.Fatal("conflicting frontends accepted")
		}
	}
}

func TestBoxUseSessionExitAndUncertainSetup(t *testing.T) {
	schemas := buildBoxUseSchemaChecker(t)
	responseSchema := schemas.schema("response", true)
	vt, err := terminal.New(2, 20, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = vt.Close() }()
	_, _ = vt.Write([]byte("\x1b[2mFINAL_SCREEN\x1b[0m\x1b[H"))
	snapshot, err := vt.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []string{"exit", "exit zero", "disconnect", "unknown", "unavailable"} {
		t.Run(tc, func(t *testing.T) {
			cmd := newAgentboxAttachCmd()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd.SetContext(ctx)
			input, writer := io.Pipe()
			defer func() { _ = input.Close(); _ = writer.Close() }()
			cmd.SetIn(input)
			var output bytes.Buffer
			cmd.SetOut(&output)
			cmd.SetErr(io.Discard)
			target := controllerTarget{Operator: true, Call: func(_ context.Context, _ controller.Request, streams controller.ClientIO) error {
				if tc == "unknown" {
					return &controller.OutcomeUnknown{ID: "inspect-this", Cause: io.ErrUnexpectedEOF}
				}
				if tc == "unavailable" {
					return &controller.ExitError{Status: 2, Message: "matching controller required"}
				}
				if err := boxUseBootstrap(streams.View, snapshot); err != nil {
					return err
				}
				if tc == "disconnect" {
					return nil
				}
				status := byte(7)
				if tc == "exit zero" {
					status = 0
				}
				return boxUsePacket(streams.View, 'e', []byte{0, 0, 0, status})
			}}
			err := callControllerBoxUse(cmd, target, controller.Request{Method: "box.attach"})
			records := boxUseRecords(t, responseSchema, output.String())
			switch tc {
			case "unknown":
				var unknown *controller.OutcomeUnknown
				if len(records) != 0 || !errors.As(err, &unknown) || unknown.ID != "inspect-this" {
					t.Fatalf("lost uncertain receipt: %v, stdout=%q", err, output.String())
				}
			case "unavailable":
				if len(records) != 0 || err == nil || err.Error() != "matching controller required" {
					t.Fatalf("lost setup failure: %v, stdout=%q", err, output.String())
				}
			default:
				if len(records) != 2 || records[0]["type"] != "ready" ||
					records[1]["id"] != nil || !strings.Contains(output.String(), "FINAL_SCREEN") {
					t.Fatalf("wrong final screen: %v, stdout=%q", err, output.String())
				}
				final := records[1]
				screen := final["screen"].(map[string]any)
				suffix, ok := screen["cursor_suffix_style"].(map[string]any)
				if !ok || suffix["end"] != json.Number("12") || suffix["style"].(map[string]any)["faint"] != true {
					t.Fatalf("lost rendition in the final screen: %v", screen)
				}
				if tc == "disconnect" {
					if final["type"] != "disconnected" || classifyError(err) == 0 {
						t.Fatalf("disconnect = %v, stdout=%q", err, output.String())
					}
				} else if final["type"] != "exit" || final["status"] != json.Number(fmt.Sprint(classifyError(err))) ||
					(tc == "exit" && classifyError(err) != 7) || (tc == "exit zero" && classifyError(err) != 0) {
					t.Fatalf("exit = %v, stdout=%q", err, output.String())
				}
			}
		})
	}
}

// A finite invocation's io.Pipe write returns before the controller relays it.
// sent, and therefore detach, waits until the holder has queued every byte of
// this attachment; peer and partial own progress cannot release it. Without
// that acceptance the input is uncertain and is never resent.
func TestBoxUseSentWaitsForHolderAcceptance(t *testing.T) {
	schemas := buildBoxUseSchemaChecker(t)
	responseSchema := schemas.schema("response", true)
	vt, err := terminal.New(3, 40, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = vt.Close() }()
	_, _ = vt.Write([]byte("$ "))
	snapshot, err := vt.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []string{"accepted", "disconnected", "canceled"} {
		t.Run(tc, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			batchCtx, stopBatch := context.WithCancel(ctx)
			defer stopBatch()
			batch, err := prepareBoxUseBatch(newAgentboxUseCmd(), []string{"coder", "text", "hello"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			delivered := make(chan string, 1)
			var out bytes.Buffer
			var attachErr error
			err = batch.Run(batchCtx, &out, func(ctx context.Context, in io.Reader, out io.Writer) error {
				attach := newAgentboxAttachCmd()
				attach.SetContext(ctx)
				attach.SetIn(in)
				attach.SetOut(out)
				attach.SetErr(io.Discard)
				target := controllerTarget{Operator: true, Call: func(ctx context.Context, _ controller.Request, streams controller.ClientIO) error {
					if err := boxUseBootstrap(streams.View, snapshot); err != nil {
						return err
					}
					e := &boxUseEmitter{view: streams.View}
					got := make([]byte, 5)
					if _, err := io.ReadFull(streams.In, got); err != nil {
						return err
					}
					// The frontend's write has returned; holder admission is withheld.
					if err := e.accept("peer", 64); err != nil {
						return err
					}
					if err := e.accept("self", 2); err != nil {
						return err
					}
					select {
					case <-streams.Signals:
						return errors.New("detached before the holder accepted input")
					default:
					}
					switch tc {
					case "disconnected":
						delivered <- string(got)
						return errors.New("session view lost")
					case "canceled":
						stopBatch()
					case "accepted":
						if err := e.accept("self", 5); err != nil {
							return err
						}
					}
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-streams.Signals:
					}
					rest, err := io.ReadAll(streams.In)
					delivered <- string(got) + string(rest)
					return err
				}}
				attachErr = callControllerBoxUse(attach, target, controller.Request{ID: "test-" + tc, Method: "box.attach"})
				return attachErr
			})
			if got := <-delivered; got != "hello" {
				t.Fatalf("holder input = %q, want exactly one copy", got)
			}
			sent := strings.Contains(out.String(), `"type":"sent"`)
			records := boxUseRecords(t, responseSchema, out.String())
			if tc == "accepted" {
				if err != nil || !sent || !strings.Contains(out.String(), `"type":"detached"`) {
					t.Fatalf("accepted input: %v\n%s", err, out.String())
				}
				return
			}
			if sent || err == nil || attachErr == nil || !strings.Contains(attachErr.Error(), "inspect before sending again") {
				t.Fatalf("unconfirmed input: batch %v, attach %v\n%s", err, attachErr, out.String())
			}
			if tc == "disconnected" && (len(records) != 2 || records[0]["type"] != "ready" ||
				records[1]["type"] != "input_uncertain" || records[1]["id"] != "1") {
				t.Fatalf("no uncertain record:\n%s", out.String())
			}
		})
	}
}

// The receipt drain after the frontend exits waits for a receipt later than
// the 5 s it used to allow, and a missing one gives the unknown outcome at the
// fail-safe: one call, cancelled, never replayed.
func TestBoxUseReceiptDrainUsesOneFailSafe(t *testing.T) {
	vt, err := terminal.New(2, 20, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = vt.Close() }()
	_, _ = vt.Write([]byte("\x1b[2mFINAL_SCREEN\x1b[0m\x1b[H"))
	snapshot, err := vt.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, receipt func(context.Context) error) (string, int, error) {
		cmd := newAgentboxAttachCmd()
		cmd.SetContext(t.Context())
		input, writer := io.Pipe()
		defer func() { _ = input.Close(); _ = writer.Close() }()
		cmd.SetIn(input)
		var output bytes.Buffer
		cmd.SetOut(&output)
		cmd.SetErr(io.Discard)
		calls := 0
		target := controllerTarget{Operator: true, Call: func(ctx context.Context, _ controller.Request, streams controller.ClientIO) error {
			calls++
			if err := boxUseBootstrap(streams.View, snapshot); err != nil {
				return err
			}
			if err := boxUsePacket(streams.View, 'e', []byte{0, 0, 0, 7}); err != nil {
				return err
			}
			return receipt(ctx)
		}}
		err := callControllerBoxUse(cmd, target, controller.Request{ID: "drain", Method: "box.attach"})
		return output.String(), calls, err
	}
	t.Run("late receipt", func(t *testing.T) {
		output, calls, err := run(t, func(ctx context.Context) error {
			select {
			case <-time.After(5500 * time.Millisecond):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		if classifyError(err) != 7 || !strings.Contains(output, `"status":7`) || calls != 1 {
			t.Fatalf("late receipt lost the session's exit: err=%v calls=%d output=%s", err, calls, output)
		}
	})
	t.Run("missing receipt", func(t *testing.T) {
		old := boxUseReceiptFailSafe
		boxUseReceiptFailSafe = 300 * time.Millisecond
		t.Cleanup(func() { boxUseReceiptFailSafe = old })
		cancelled := make(chan struct{})
		// The real Call reports a cancelled connection as an unknown outcome
		// (internal/controller/client.go), which the drain returns as is.
		_, calls, err := run(t, func(ctx context.Context) error {
			<-ctx.Done()
			close(cancelled)
			return &controller.OutcomeUnknown{ID: "drain", Cause: ctx.Err()}
		})
		var unknown *controller.OutcomeUnknown
		if !errors.As(err, &unknown) || unknown.ID != "drain" || calls != 1 {
			t.Fatalf("missing receipt = %v, calls = %d", err, calls)
		}
		select {
		case <-cancelled:
		default:
			t.Fatal("the drained call was not cancelled at the fail-safe")
		}
	})
}
