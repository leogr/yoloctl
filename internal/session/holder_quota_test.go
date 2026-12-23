package session_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/boxuse"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/session"
)

// codexQuotaFrames are the recorded Codex /status screens, idle, in a
// bordered composer: the free prompt, the echo moved up one row inside
// intact borders, and the reply with the composer back in place.
func codexQuotaFrames(t *testing.T) (start, echo, reply recipe.Frame) {
	t.Helper()
	file, err := os.Open("../recipe/testdata/codex-status.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	frames, err := recipe.ReadFrames(file)
	if err != nil || len(frames) != 2 {
		t.Fatalf("recorded screens: %d frames, %v", len(frames), err)
	}
	typed, reply := frames[0], frames[1]
	// Make the recorded screens idle. The input, cursor and reply block
	// are from the capture, with suggestions absent on the initial prompt.
	for _, frame := range []*recipe.Frame{&typed, &reply} {
		for i, line := range frame.Lines {
			if strings.HasPrefix(line, "◦ Working ") {
				frame.Lines[i] = ""
			}
		}
	}
	border := strings.Repeat("─", 40)
	bordered := func(f recipe.Frame, row int, line string, col int) recipe.Frame {
		f.Lines = slices.Clone(f.Lines)
		f.Lines[row-1], f.Lines[row], f.Lines[row+1] = border, line, border
		f.CursorRow, f.CursorCol = row, col
		return f
	}
	row := typed.CursorRow
	start = typed
	start.Lines = slices.Clone(typed.Lines)
	start.Lines[36], start.Lines[37] = "", ""
	start = bordered(start, row, "› Ask Codex to do anything", 2)
	echo = start
	echo.Lines = slices.Clone(start.Lines)
	echo.Lines[row+1] = ""
	echo = bordered(echo, row-1, "› /status", 9)
	return start, echo, bordered(reply, row, "› Ask Codex to do anything", 2)
}

// privateQuotaView connects a private recipe attachment (boxuse.RunRecipe)
// to the holder through the worker's relay, as recipe runs do: its command
// stdin is empty, and the controller's byte stream between the view and the
// relay is split into single bytes. cut, when set, ends that stream halfway
// through the first input frame.
func privateQuotaView(t *testing.T, ctx context.Context, holder io.ReadWriteCloser, marker string, cut bool) *quotaStream {
	t.Helper()
	front, frontWire := net.Pipe()
	relayLocal, relayWire := net.Pipe()
	t.Cleanup(func() { _ = front.Close(); _ = frontWire.Close(); _ = relayLocal.Close(); _ = relayWire.Close() })
	go func() { _ = session.RelayExpect(ctx, holder, relayLocal, nil, marker) }()
	go func() { _, _ = io.Copy(frontWire, relayWire) }()
	go func() {
		defer func() { _ = relayWire.Close(); _ = frontWire.Close() }()
		for {
			var header [3]byte
			if _, err := io.ReadFull(frontWire, header[:]); err != nil {
				return
			}
			payload := make([]byte, binary.BigEndian.Uint16(header[1:]))
			if _, err := io.ReadFull(frontWire, payload); err != nil {
				return
			}
			frame := append(header[:], payload...)
			if cut && header[0] == session.QuotaFrameData {
				frame = frame[:len(header)+len(payload)/2]
			}
			for _, b := range frame {
				if _, err := relayWire.Write([]byte{b}); err != nil {
					return
				}
			}
			if cut && header[0] == session.QuotaFrameData {
				return
			}
		}
	}()
	return startQuotaStreamWith(t, ctx, func(ctx context.Context, requests io.Reader, replies io.Writer) error {
		return boxuse.RunRecipe(ctx, front, requests, replies)
	})
}

// The built-in quota on Codex reaches the holder as one queued input: the
// whole /status and Enter, before any output, through the private view and
// the relay with the stream split into bytes. A focus report from another
// attachment is not a peer; typing or Escape is (holder packet counts).
func TestQuotaAfterTerminalFocus(t *testing.T) {
	start, echo, reply := codexQuotaFrames(t)
	item, err := recipe.Lookup("quota")
	if err != nil {
		t.Fatal(err)
	}
	spec, err := recipe.ParseRecipe(item.Raw)
	if err != nil {
		t.Fatal(err)
	}
	freeComposer, err := recipe.ParseRecipe([]byte(`version: 1
screens: {codex: codex-recipe}
steps:
  - wait: {for: [prompt_empty_bordered, prompt_empty, prompt_while_working], within: 1s}
  - stop: {outcome: ok}
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, paste := range []struct{ name, mode, packet string }{
		{"plain", "", "/status\r"},
		{"bracketed paste", "\x1b[?2004h", "\x1b[200~/status\x1b[201~\r"},
	} {
		for _, tc := range []struct {
			name, peer, outcome string
		}{
			{"output only", "", recipe.OutcomeOK},
			{"automatic focus", "\x1b[I", recipe.OutcomeOK},
			{"coalesced focus", "\x1b[O\x1b[I", recipe.OutcomeOK},
			{"peer typing", "x", recipe.OutcomeNeedsHuman},
			{"focus with peer typing", "\x1b[Ox", recipe.OutcomeNeedsHuman},
			{"peer Escape", "\x1b", recipe.OutcomeNeedsHuman},
		} {
			t.Run(paste.name+"/"+tc.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				attach, attachPeer, output, input, marker := session.QuotaHolderFixture(t, start.Rows, start.Cols)
				holder, _ := attach()
				peer := attachPeer()
				output([]byte(paste.mode))
				output(quotaTestScreen(start))
				terminal := privateQuotaView(t, ctx, holder, marker, false)
				before := observeQuotaInput(t, terminal, 0).Input.Sequence
				// The agent: no output until the holder queued the whole
				// command; then the moved echo and the reply.
				var delivered []string
				agent := make(chan error, 1)
				go func() {
					agent <- func() error {
						select {
						case got := <-input:
							delivered = append(delivered, got)
							if got != paste.packet {
								return fmt.Errorf("holder queued %q first, want %q in one input", got, paste.packet)
							}
						case <-ctx.Done():
							return ctx.Err()
						}
						if tc.outcome == recipe.OutcomeOK {
							output(quotaTestScreen(echo))
						} // a peer's input first: no echo it could edit
						if tc.peer != "" {
							// The focus report a second attachment may send on a
							// redraw that enables focus reporting, queued ahead of
							// the reply in the holder's sequenced event stream.
							if err := peer([]byte(tc.peer)); err != nil {
								return err
							}
							select {
							case got := <-input:
								delivered = append(delivered, got)
							case <-ctx.Done():
								return ctx.Err()
							}
						}
						output(quotaTestScreen(reply))
						return nil
					}()
				}()
				run := &recipe.Run{Recipe: spec, Name: "quota", Source: item.Source, Box: recipe.Box{
					Fields: map[string]string{"agent": "codex", "adapter": "codex"}, Terminal: terminal,
				}}
				got := run.Execute(ctx)
				if err := <-agent; err != nil {
					t.Fatalf("%v; recipe result %+v", err, got)
				}
				if got.Outcome != tc.outcome || !slices.Equal(got.Sent, []string{"text", "enter"}) || terminal.submits != 1 {
					t.Fatalf("recipe result %+v", got)
				}
				want := []string{paste.packet}
				if tc.peer != "" {
					want = append(want, tc.peer)
				}
				if !slices.Equal(delivered, want) {
					t.Fatalf("agent input %q, want %q", delivered, want)
				}
				select {
				case extra := <-input:
					t.Fatalf("holder queued more input: %q", extra)
				default:
				}
				in := observeQuotaInput(t, terminal, before+uint64(len(want))).Input
				if in.Sequence != before+uint64(len(want)) {
					t.Fatalf("input sequence %d, want %d", in.Sequence, before+uint64(len(want)))
				}
				if got.Outcome == recipe.OutcomeOK {
					if got.Outputs["week_used"] != "81" || got.Outputs["week_resets"] != "7:07 AM on 2 Nov" || got.Outputs["read_from"] != "new_reply" {
						t.Fatalf("quota outputs %+v", got.Outputs)
					}
					// The next run, on the same holder and last screen, finds
					// the composer free and sends nothing.
					next := &recipe.Run{Recipe: freeComposer, Name: "free", Source: recipe.SourceCustom, Box: recipe.Box{
						Fields: map[string]string{"agent": "codex", "adapter": "codex"}, Terminal: terminal,
					}}
					if res := next.Execute(ctx); res.Outcome != recipe.OutcomeOK || len(res.Sent) != 0 || terminal.submits != 1 {
						t.Fatalf("next run %+v", res)
					}
					if after := observeQuotaInput(t, terminal, 0).Input; after.Sequence != in.Sequence {
						t.Fatalf("input sequence %d after the next run, want %d", after.Sequence, in.Sequence)
					}
					select {
					case extra := <-input:
						t.Fatalf("the next run queued input: %q", extra)
					default:
					}
				} else if got.Reason != "Another viewer sent input to this session. Hand control back to that viewer." || got.Step != "quota.yaml:42" || got.Outputs["week_used"] != recipe.Unavailable {
					t.Fatalf("peer guard outcome %+v", got)
				} else if in.PeerRevision != in.Sequence || in.LastPeer == "" {
					t.Fatalf("last real input did not belong to the external peer: %+v", in)
				}
			})
		}
	}
}

// A frame cut in transport queues nothing: the holder never sees part of
// the command, and the run reports unknown delivery without resending.
func TestQuotaCutFrameQueuesNothing(t *testing.T) {
	start, _, _ := codexQuotaFrames(t)
	item, err := recipe.Lookup("quota")
	if err != nil {
		t.Fatal(err)
	}
	spec, err := recipe.ParseRecipe(item.Raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	attach, _, output, input, marker := session.QuotaHolderFixture(t, start.Rows, start.Cols)
	holder, _ := attach()
	output(quotaTestScreen(start))
	terminal := privateQuotaView(t, ctx, holder, marker, true)
	run := &recipe.Run{Recipe: spec, Name: "quota", Source: item.Source, Box: recipe.Box{
		Fields: map[string]string{"agent": "codex", "adapter": "codex"}, Terminal: terminal,
	}}
	got := run.Execute(ctx)
	if got.Outcome != recipe.OutcomeDeliveryUnknown || !slices.Equal(got.Sent, []string{"/status and Enter (unknown)"}) || terminal.submits != 1 {
		t.Fatalf("recipe result %+v", got)
	}
	view, _ := attach()
	if in := observeQuotaInput(t, startQuotaStream(t, ctx, view, io.Discard), 0).Input; in.Sequence != 0 {
		t.Fatalf("holder counted input %+v", in)
	}
	select {
	case got := <-input:
		t.Fatalf("holder queued %q from a cut frame", got)
	default:
	}
}

func TestBoxUseFirstScreenAfterFocus(t *testing.T) {
	for _, tt := range []struct {
		name        string
		beforeFocus []string
		focus       []string
		wantPeer    uint64
	}{
		{name: "empty session"},
		{name: "focus only", focus: []string{"\x1b[I", "\x1b[O"}},
		{name: "typing only", beforeFocus: []string{"x"}, wantPeer: 1},
		{name: "typing then focus from another attachment", beforeFocus: []string{"x"}, focus: []string{"\x1b[I"}, wantPeer: 1},
		{name: "latest typing then repeated focus", beforeFocus: []string{"x", "\x1b[O", "y"}, focus: []string{"\x1b[O", "\x1b[I"}, wantPeer: 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			attach, attachPeer, _, received, marker := session.QuotaHolderFixture(t, 24, 80)
			open := func() *quotaStream {
				view, _ := attach()
				return startQuotaStream(t, ctx, view, io.Discard)
			}
			observer := open()
			typing, focusing := attachPeer(), attachPeer()
			send := func(write func([]byte) error, packets []string) {
				t.Helper()
				for _, packet := range packets {
					if err := write([]byte(packet)); err != nil {
						t.Fatal(err)
					}
					select {
					case got := <-received:
						if got != packet {
							t.Fatalf("holder queued %q, want %q", got, packet)
						}
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
				}
			}
			send(typing, tt.beforeFocus)
			before := observeQuotaInput(t, observer, uint64(len(tt.beforeFocus)))
			send(focusing, tt.focus)
			want := before.Input
			if want.PeerRevision != tt.wantPeer || want.LastNonFocus != tt.wantPeer || (want.LastPeer != "") != (tt.wantPeer != 0) {
				t.Fatalf("input before focus: %+v, want peer revision %d", want, tt.wantPeer)
			}
			want.Sequence += uint64(len(tt.focus))
			current := observeQuotaInput(t, observer, want.Sequence)
			fresh := observeQuotaInput(t, open(), 0)
			if current.Input != want || fresh.Input != want {
				t.Fatalf("continued input %+v, fresh input %+v, want %+v", current.Input, fresh.Input, want)
			}
			view, _ := attach()
			screen, err := boxuse.ReadScreen(ctx, view, marker)
			if err != nil || screen.Input.LastNonFocus != want.LastNonFocus || screen.Input.Sequence != want.Sequence {
				t.Fatalf("exact snapshot input %+v, want %+v, err %v", screen.Input, want, err)
			}
			view, _ = attach()
			if _, err := boxuse.ReadScreen(ctx, view, "replaced-holder"); err == nil {
				t.Fatal("snapshot admitted a different holder")
			}
		})
	}
}

type quotaObservation struct {
	Revision uint64
	Input    struct {
		Sequence     uint64
		LastNonFocus uint64 `json:"last_non_focus"`
		PeerRevision uint64 `json:"peer_revision"`
		LastPeer     string `json:"last_peer"`
	}
}

func observeQuotaInput(t *testing.T, stream *quotaStream, sequence uint64) quotaObservation {
	t.Helper()
	read := func(op string, fields map[string]any) quotaObservation {
		t.Helper()
		raw, err := stream.call(op, fields, op)
		if err != nil {
			t.Fatal(err)
		}
		var record struct{ Screen quotaObservation }
		if err := json.Unmarshal(raw, &record); err != nil {
			t.Fatal(err)
		}
		return record.Screen
	}
	screen := read("screen", map[string]any{})
	for screen.Input.Sequence < sequence {
		screen = read("wait", map[string]any{"since": screen.Revision, "settle_ms": 0})
	}
	return screen
}

func startQuotaStream(t *testing.T, ctx context.Context, view io.ReadWriteCloser, send io.Writer) *quotaStream {
	t.Helper()
	return startQuotaStreamWith(t, ctx, func(ctx context.Context, requests io.Reader, replies io.Writer) error {
		return boxuse.Run(ctx, view, requests, replies, send)
	})
}

func startQuotaStreamWith(t *testing.T, ctx context.Context, run func(context.Context, io.Reader, io.Writer) error) *quotaStream {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	requests, write := io.Pipe()
	read, replies := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = replies.Close() }()
		_ = run(ctx, requests, replies)
	}()
	t.Cleanup(func() {
		cancel()
		_ = write.Close()
		_ = read.Close()
		<-done
	})
	stream := &quotaStream{write: json.NewEncoder(write), read: json.NewDecoder(read)}
	var ready struct{ Type string }
	if err := stream.read.Decode(&ready); err != nil || ready.Type != "ready" {
		t.Fatalf("box use ready: %+v, %v", ready, err)
	}
	return stream
}

func quotaTestScreen(frame recipe.Frame) []byte {
	var output strings.Builder
	output.WriteString("\x1b[2J\x1b[?1004h")
	for i, line := range frame.Lines {
		if line != "" {
			fmt.Fprintf(&output, "\x1b[%d;1H%s", i+1, line)
		}
	}
	fmt.Fprintf(&output, "\x1b[%d;%dH", frame.CursorRow+1, frame.CursorCol+1)
	return []byte(output.String())
}

type quotaStream struct {
	write   *json.Encoder
	read    *json.Decoder
	next    int
	submits int
}

func (s *quotaStream) call(op string, fields map[string]any, want string) (json.RawMessage, error) {
	s.next++
	fields["id"], fields["op"] = fmt.Sprint(s.next), op
	if err := s.write.Encode(fields); err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if err := s.read.Decode(&raw); err != nil {
		return nil, err
	}
	var got struct{ Type string }
	if err := json.Unmarshal(raw, &got); err != nil {
		return nil, err
	}
	if got.Type != want {
		return nil, fmt.Errorf("box use %s: %s", op, raw)
	}
	return raw, nil
}

func (s *quotaStream) Look(context.Context) (recipe.Frame, error) {
	raw, err := s.call("screen", map[string]any{}, "screen")
	if err != nil {
		return recipe.Frame{}, err
	}
	f, found, err := recipe.ScreenFrame(raw)
	if err == nil && !found {
		err = fmt.Errorf("box use gave no full screen")
	}
	return f, err
}

func (s *quotaStream) Wait(ctx context.Context, since uint64, timeout time.Duration) (recipe.Frame, error) {
	_, err := s.call("wait", map[string]any{"since": since, "timeout_ms": timeout.Milliseconds(), "settle_ms": 0}, "wait")
	if err != nil {
		return recipe.Frame{}, err
	}
	return s.Look(ctx)
}

func (s *quotaStream) Key(_ context.Context, key string) error {
	_, err := s.call("key", map[string]any{"key": key}, "sent")
	return err
}

func (s *quotaStream) Text(_ context.Context, text string) error {
	_, err := s.call("text", map[string]any{"text": text}, "sent")
	return err
}

// SubmitStatus is the private attachment's one input. A reply other than
// sent is uncertain delivery, as the recipe terminal maps it.
func (s *quotaStream) SubmitStatus(context.Context) error {
	s.submits++
	_, err := s.call("submit_status", map[string]any{}, "sent")
	if err != nil {
		return fmt.Errorf("%w: %v", recipe.ErrInputUnknown, err)
	}
	return nil
}
