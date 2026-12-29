package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatui"
)

// The preview only ever asks for the screen and waits for changes: no text,
// key, history or detach request, so it can send no input.
func TestPeekLoopSendsOnlyScreenAndWait(t *testing.T) {
	replies := []string{
		`{"type":"ready","version":1,"session":"s","client":"c"}`,
		`{"id":"1","type":"screen","screen":{"revision":4,"rows":24,"start_row":0,"lines":["Allow writing?","1. Allow once"],"cursor":{"row":1,"col":3,"visible":true}}}`,
		`{"id":"2","type":"wait","timed_out":true}`,
		`{"id":"3","type":"screen","screen":{"revision":5,"rows":24,"start_row":0,"lines":["done"],"cursor":{"row":0,"col":0,"visible":false}}}`,
		`{"type":"exit"}`,
	}
	out := strings.NewReader(strings.Join(replies, "\n") + "\n")
	var sent strings.Builder
	var frames []chatui.PeekFrameMsg
	err := peekLoop(out, &sent, func(f chatui.PeekFrameMsg) { frames = append(frames, f) })
	if err == nil || err.Error() != "the session ended" {
		t.Fatalf("exit ends the preview: %v", err)
	}
	if len(frames) != 2 || frames[0].Lines[0] != "Allow writing?" || frames[0].CursorRow != 1 || !frames[0].CursorVisible || frames[1].Lines[0] != "done" {
		t.Fatalf("frames: %+v", frames)
	}
	scanner := bufio.NewScanner(strings.NewReader(sent.String()))
	var ops []string
	for scanner.Scan() {
		var r map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		ops = append(ops, r["op"].(string))
		for k := range r {
			if k != "id" && k != "op" && k != "since" && k != "timeout_ms" {
				t.Fatalf("unexpected field %q in %s", k, scanner.Text())
			}
		}
	}
	if strings.Join(ops, ",") != "screen,wait,screen,wait" {
		t.Fatalf("requests: %v", ops)
	}
	if err := peekLoop(strings.NewReader(`{"id":"1","type":"screen","error":"session changed"}`+"\n"), io.Discard, func(chatui.PeekFrameMsg) {}); err == nil || err.Error() != "session changed" {
		t.Fatalf("a refusal is the preview's error: %v", err)
	}
}

// Hold the first send while later frames compete for the pending slot.
func peekFramesDuringSend(t *testing.T, later ...chatui.PeekFrameMsg) []chatui.PeekFrameMsg {
	t.Helper()
	var got []chatui.PeekFrameMsg
	synctest.Test(t, func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		p := newPeekPump(t.Context(), func(msg tea.Msg) {
			got = append(got, msg.(chatui.PeekFrameMsg))
			if len(got) == 1 {
				close(started)
				select {
				case <-release:
				case <-t.Context().Done():
				}
			}
		})
		p.put(chatui.PeekFrameMsg{Lines: []string{"1"}})
		<-started
		for _, frame := range later {
			p.put(frame)
		}
		close(release)
		synctest.Wait()
	})
	return got
}

// At most one frame waits for the view. A newer one replaces it.
func TestPeekPumpKeepsOnlyTheNewestFrame(t *testing.T) {
	got := peekFramesDuringSend(t,
		chatui.PeekFrameMsg{Lines: []string{"2"}},
		chatui.PeekFrameMsg{Lines: []string{"3"}},
		chatui.PeekFrameMsg{Lines: []string{"4"}},
	)
	want := []chatui.PeekFrameMsg{{Lines: []string{"1"}}, {Lines: []string{"4"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("delivered %+v, want %+v", got, want)
	}
}

// A changed member or another box opens no preview child.
func TestChatPeekRefusesAnotherRun(t *testing.T) {
	req := chatui.PeekRequest{Key: "k", Account: "msol5", Launch: chatui.LaunchIdentity{BoxID: "box-sol5", Generation: 3, Holder: exactHolder}}
	for target, want := range map[chatui.AttachTarget]string{
		{Account: "msol5", BoxID: "box-other", State: "running"}: "this session changed",
		{Account: "msol5", BoxID: "box-sol5", State: "stopped"}:  "the box is stopped",
	} {
		err := runChatPeek(t.Context(), "work", func(context.Context, string) tea.Msg { return chatui.AttachTargetMsg{Target: target} }, req, func(chatui.PeekFrameMsg) {
			t.Fatal("no frame")
		})
		if err == nil || err.Error() != want {
			t.Fatalf("%+v: %v, want %q", target, err, want)
		}
	}
}

// Each failure keeps its own reason.
func TestChatPeekKeepsEachReason(t *testing.T) {
	req := chatui.PeekRequest{Key: "k", Account: "msol5", Launch: chatui.LaunchIdentity{BoxID: "box-sol5", Generation: 3, Holder: exactHolder}}
	lookup := errors.New("the controller did not answer within 10s")
	err := runChatPeek(t.Context(), "work", func(context.Context, string) tea.Msg { return chatui.AttachTargetMsg{Err: lookup} }, req, func(chatui.PeekFrameMsg) {})
	if !errors.Is(err, lookup) {
		t.Fatalf("lookup reason: %v", err)
	}
	var s peekStderr
	_, _ = s.Write([]byte("starting\nThis session changed. Select its current wait.\n"))
	if s.last() != "This session changed. Select its current wait." {
		t.Fatalf("the child's last line: %q", s.last())
	}
}

// The lookup ends with the preview.
func TestChatPeekLookupEndsWithThePreview(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	ended := make(chan struct{})
	stop := chatPeeker(ctx, "work", func(ctx context.Context, _ string) tea.Msg {
		close(started)
		<-ctx.Done()
		close(ended)
		return chatui.AttachTargetMsg{Err: ctx.Err()}
	}, func(tea.Msg) {})(chatui.PeekRequest{Key: "k", Account: "msol5"})
	<-started
	stop.Stop()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("stopping the preview cancels its lookup")
	}
	cancel()
}

// A child that refuses and exits before reading a request: the preview
// reports its reason, not the write error.
func TestChatPeekReasonBeforeTheFirstRequest(t *testing.T) {
	script := filepath.Join(t.TempDir(), "yoloctl")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec 0<&-\necho 'This session changed. Select its current wait.' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	previous := peekExecutable
	t.Cleanup(func() { peekExecutable = previous })
	peekExecutable = func() (string, error) { return script, nil }
	req := chatui.PeekRequest{Key: "k", Account: "msol5", Launch: chatui.LaunchIdentity{BoxID: "box-sol5", Generation: 3, Holder: exactHolder}}
	target := chatui.AttachTarget{Account: "msol5", Box: "sol5", BoxID: "box-sol5", State: "running",
		RoomID: "00112233445566778899aabbccddeeff", MemberID: "10112233445566778899aabbccddeeff"}
	target.BoxID = "20112233445566778899aabbccddeeff"
	req.Launch.BoxID = target.BoxID
	err := runChatPeek(t.Context(), "work", func(context.Context, string) tea.Msg { return chatui.AttachTargetMsg{Target: target} }, req, func(chatui.PeekFrameMsg) {})
	if err == nil || err.Error() != "This session changed. Select its current wait." {
		t.Fatalf("reason: %v", err)
	}
}

// A structured outcome after a screen is kept; stderr is only for an end
// the child did not explain.
func TestChatPeekKeepsTheStructuredOutcome(t *testing.T) {
	for _, tc := range []struct{ child, want string }{
		{`{"id":"1","type":"screen","screen":{"revision":1,"rows":24,"lines":["x"]}}` + "\n" + `{"type":"exit","status":0}`, "the session ended"},
		{`{"id":"1","type":"screen","screen":{"revision":1,"rows":24,"lines":["x"]}}` + "\n" + `{"type":"exit","status":3}`, "the session ended with status 3"},
		{`{"id":"1","type":"screen","screen":{"revision":1,"rows":24,"lines":["x"]}}` + "\n" + `{"id":"2","type":"wait","error":"session closed: holder stopped"}`, "session closed: holder stopped"},
		{`{"id":"1","type":"screen","screen":{"revision":1,"rows":24,"lines":["x"]}}`, "the child's last line"},
	} {
		script := filepath.Join(t.TempDir(), "yoloctl")
		body := "#!/bin/sh\necho 'informational note' >&2\ncat <<'EOF'\n" + tc.child + "\nEOF\necho \"the child's last line\" >&2\n"
		if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
		previous := peekExecutable
		peekExecutable = func() (string, error) { return script, nil }
		target := chatui.AttachTarget{Account: "msol5", Box: "sol5", BoxID: "20112233445566778899aabbccddeeff", State: "running",
			RoomID: "00112233445566778899aabbccddeeff", MemberID: "10112233445566778899aabbccddeeff"}
		req := chatui.PeekRequest{Key: "k", Account: "msol5", Launch: chatui.LaunchIdentity{BoxID: target.BoxID, Generation: 3, Holder: exactHolder}}
		err := runChatPeek(t.Context(), "work", func(context.Context, string) tea.Msg { return chatui.AttachTargetMsg{Target: target} }, req, func(chatui.PeekFrameMsg) {})
		peekExecutable = previous
		if err == nil || err.Error() != tc.want {
			t.Fatalf("%q: %v, want %q", tc.child, err, tc.want)
		}
	}
}

// The child wrote its outcome and closed its input: the outcome is read
// even though the next request cannot be written.
func TestChatPeekReadsTheOutcomeAfterAClosedRequestPipe(t *testing.T) {
	r, w := io.Pipe()
	_ = r.Close() // every write fails
	out := strings.NewReader(`{"id":"1","type":"screen","screen":{"revision":1,"rows":24,"lines":["x"]}}` + "\n" + `{"type":"exit","status":3}` + "\n")
	var frames int
	err := peekLoop(out, w, func(chatui.PeekFrameMsg) { frames++ })
	if err == nil || err.Error() != "the session ended with status 3" || frames != 1 {
		t.Fatalf("outcome %v frames %d", err, frames)
	}
	if err := peekLoop(strings.NewReader(`{"type":"wait","error":"disconnected: holder stopped"}`+"\n"), w, func(chatui.PeekFrameMsg) {}); err == nil || err.Error() != "disconnected: holder stopped" {
		t.Fatalf("queued disconnect keeps its cause: %v", err)
	}
}
