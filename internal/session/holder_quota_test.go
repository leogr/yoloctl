package session_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/boxuse"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/session"
)

func TestQuotaAfterTerminalFocus(t *testing.T) {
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
	start := typed
	start.Lines = slices.Clone(typed.Lines)
	start.Lines[36], start.Lines[37] = "", ""
	start.Lines[start.CursorRow], start.CursorCol = "› Ask Codex to do anything", 2

	item, err := recipe.Lookup("quota")
	if err != nil {
		t.Fatal(err)
	}
	spec, err := recipe.ParseRecipe(item.Raw)
	if err != nil {
		t.Fatal(err)
	}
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
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			attach, attachPeer, output, input, _ := session.QuotaHolderFixture(t, start.Rows, start.Cols)
			view, own := attach()
			peer := attachPeer()
			output(quotaTestScreen(start))
			var delivered []string
			accept := func(send func([]byte) error, p []byte) error {
				if err := send(p); err != nil {
					return err
				}
				select {
				case got := <-input:
					if got != string(p) {
						return fmt.Errorf("holder queued %q, want %q", got, p)
					}
					delivered = append(delivered, got)
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			send := quotaInputWriter(func(p []byte) (int, error) {
				if err := accept(own, p); err != nil {
					return 0, err
				}
				switch string(p) {
				case "/status":
					output(quotaTestScreen(typed))
				case "\r":
					// Model the focus report a second attachment may send on a
					// redraw that enables focus reporting. Queue it ahead of the
					// reply in the holder's sequenced event stream.
					if tc.peer != "" {
						if err := accept(peer, []byte(tc.peer)); err != nil {
							return 0, err
						}
					}
					output(quotaTestScreen(reply))
				default:
					return 0, fmt.Errorf("unexpected recipe input %q", p)
				}
				return len(p), nil
			})
			terminal := startQuotaStream(t, ctx, view, send)
			run := &recipe.Run{Recipe: spec, Name: "quota", Source: item.Source, Box: recipe.Box{
				Fields: map[string]string{"agent": "codex"}, Terminal: terminal,
			}}
			got := run.Execute(ctx)
			if got.Outcome != tc.outcome || !slices.Equal(got.Sent, []string{"text", "enter"}) {
				t.Fatalf("recipe result %+v", got)
			}
			want := []string{"/status", "\r"}
			if tc.peer != "" {
				want = append(want, tc.peer)
			}
			if !slices.Equal(delivered, want) {
				t.Fatalf("agent input %q, want %q", delivered, want)
			}
			if got.Outcome == recipe.OutcomeOK {
				if got.Outputs["week_used"] != "81" || got.Outputs["week_resets"] != "7:07 AM on 2 Nov" || got.Outputs["read_from"] != "new_reply" {
					t.Fatalf("quota outputs %+v", got.Outputs)
				}
			} else if got.Reason != "Another viewer sent input to this session. Hand control back to that viewer." || got.Step != "quota.yaml:41" || got.Outputs["week_used"] != recipe.Unavailable {
				t.Fatalf("peer guard outcome %+v", got)
			} else if in := observeQuotaInput(t, terminal, 3).Input; in.PeerRevision != 3 || in.LastPeer == "" {
				t.Fatalf("last real input did not belong to the external peer: %+v", in)
			}
		})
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
		{name: "latest typing then repeated focus", beforeFocus: []string{"x", "\x1b[I", "y"}, focus: []string{"\x1b[O", "\x1b[I"}, wantPeer: 3},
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
	ctx, cancel := context.WithCancel(ctx)
	requests, write := io.Pipe()
	read, replies := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = replies.Close() }()
		_ = boxuse.Run(ctx, view, requests, replies, send)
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

type quotaInputWriter func([]byte) (int, error)

func (f quotaInputWriter) Write(p []byte) (int, error) { return f(p) }

type quotaStream struct {
	write *json.Encoder
	read  *json.Decoder
	next  int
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
