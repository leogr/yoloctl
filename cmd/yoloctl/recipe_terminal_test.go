package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/recipe"
)

// fakeBoxUse answers the requests a boxUseTerminal writes, as box use
// would: answer(op) gives the reply's type and fields.
func fakeBoxUse(t *testing.T, answer func(req map[string]any) map[string]any) (*boxUseTerminal, *[]map[string]any) {
	t.Helper()
	in, send := net.Pipe()
	term := &boxUseTerminal{send: send, replies: make(chan json.RawMessage, 16), done: make(chan error, 1), refused: &refusalRecords{}}
	var seen []map[string]any
	go func() {
		defer close(term.replies)
		defer func() { _ = in.Close() }()
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			var req map[string]any
			if json.Unmarshal(sc.Bytes(), &req) != nil {
				return
			}
			seen = append(seen, req)
			reply := answer(req)
			if reply == nil {
				return // the attachment ends without a reply
			}
			reply["id"] = req["id"]
			b, _ := json.Marshal(reply)
			term.replies <- b
		}
		term.done <- nil
	}()
	t.Cleanup(func() { _ = send.Close() })
	return term, &seen
}

func screenReply(rev int, lines ...string) map[string]any {
	return map[string]any{"type": "screen", "screen": map[string]any{"revision": rev, "rows": len(lines), "cols": 80, "full": true,
		"lines": lines, "cursor": map[string]any{"row": len(lines) - 1, "col": 2}, "input": map[string]any{"peer_revision": 4}}}
}

// Each request maps to box use's own operation and each reply to what the
// engine needs: a full frame, acceptance, an unknown delivery or a refusal.
func TestBoxUseTerminalMapsReplies(t *testing.T) {
	term, seen := fakeBoxUse(t, func(req map[string]any) map[string]any {
		switch req["op"] {
		case "screen":
			return screenReply(3, "", "❯ ")
		case "wait":
			return map[string]any{"type": "wait", "timed_out": false}
		case "text":
			if req["text"] == "refused" {
				return map[string]any{"type": "error", "error": "text must not be empty"}
			}
			return map[string]any{"type": "sent"}
		case "key":
			return map[string]any{"type": "input_uncertain", "error": "input may be partially delivered"}
		}
		return nil
	})
	ctx := t.Context()
	f, err := term.Look(ctx)
	if err != nil || f.Revision != 3 || f.Cols != 80 || f.PeerRevision != 4 || f.CursorCol != 2 {
		t.Fatalf("look %+v %v", f, err)
	}
	if f, err := term.Wait(ctx, 3, 30*time.Second); err != nil || f.Revision != 3 {
		t.Fatalf("wait %+v %v", f, err)
	}
	if err := term.Text(ctx, "hi"); err != nil {
		t.Fatalf("accepted text: %v", err)
	}
	if err := term.Text(ctx, "refused"); err == nil || errors.Is(err, recipe.ErrInputUnknown) {
		t.Fatalf("a refusal before sending is not an unknown delivery: %v", err)
	}
	if err := term.Key(ctx, "enter"); !errors.Is(err, recipe.ErrInputUnknown) {
		t.Fatalf("an uncertain key: %v", err)
	}
	var ops []string
	for _, r := range *seen {
		ops = append(ops, r["op"].(string))
	}
	if got := strings.Join(ops, ","); got != "screen,wait,screen,text,text,key" {
		t.Fatalf("requests %s", got)
	}
	if (*seen)[1]["timeout_ms"].(float64) != 30000 || (*seen)[1]["since"].(float64) != 3 {
		t.Fatalf("wait request %v", (*seen)[1])
	}
}

// A stream that ends while input waits for its reply is an unknown
// delivery; afterwards nothing more is sent.
func TestBoxUseTerminalLostReplyIsUnknown(t *testing.T) {
	term, seen := fakeBoxUse(t, func(req map[string]any) map[string]any {
		if req["op"] == "key" {
			return nil
		}
		return map[string]any{"type": "sent"}
	})
	if err := term.Key(t.Context(), "enter"); !errors.Is(err, recipe.ErrInputUnknown) {
		t.Fatalf("lost reply: %v", err)
	}
	if err := term.Text(t.Context(), "again"); err == nil || errors.Is(err, recipe.ErrInputUnknown) || len(*seen) != 1 {
		t.Fatalf("after the end: %v, %d requests", err, len(*seen))
	}
}

// A step's deadline that ends before box use answers its wait leaves the
// attachment usable: the late reply is skipped by its request ID and the
// next screen read works (archyAstra, slice 3 r1 2).
func TestBoxUseTerminalSurvivesAStepDeadline(t *testing.T) {
	release := make(chan struct{})
	term, _ := fakeBoxUse(t, func(req map[string]any) map[string]any {
		if req["op"] == "wait" {
			<-release // answered only after the step's deadline
			return map[string]any{"type": "wait", "timed_out": true}
		}
		return screenReply(5, "", "❯ ")
	})
	step, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := term.Wait(step, 4, 30*time.Second); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wait: %v", err)
	}
	close(release)
	f, err := term.Look(t.Context())
	if err != nil || f.Revision != 5 {
		t.Fatalf("look after the deadline: %+v %v", f, err)
	}
}

func TestBoxUseTerminalBlockedWriteFollowsDeadline(t *testing.T) {
	for _, op := range []string{"screen", "enter"} {
		t.Run(op, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				in, send := net.Pipe()
				defer func() { _ = in.Close(); _ = send.Close() }()
				term := &boxUseTerminal{send: send, replies: make(chan json.RawMessage, 1)}
				step, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				var err error
				if op == "screen" {
					_, err = term.Look(step)
				} else {
					err = term.Key(step, "enter")
				}
				if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, recipe.ErrInputUnknown) {
					t.Fatalf("%s during backpressure: %v", op, err)
				}
				read := make(chan string, 1)
				go func() {
					line, _ := bufio.NewReader(in).ReadString('\n')
					read <- line
					term.replies <- json.RawMessage(`{"id":"r2","type":"screen","screen":{"revision":5,"rows":1,"cols":80,"full":true,"lines":["test"]}}`)
				}()
				f, err := term.Look(t.Context())
				if err != nil || f.Revision != 5 {
					t.Fatalf("look after deadline: %+v %v", f, err)
				}
				if line := <-read; line != "{\"id\":\"r2\",\"op\":\"screen\"}\n" {
					t.Fatalf("next request %q", line)
				}
			})
		})
	}
}

func TestBoxUseTerminalPartialWriteClosesStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		peer, send := net.Pipe()
		defer func() { _ = peer.Close(); _ = send.Close() }()
		term := &boxUseTerminal{send: send}
		first := make(chan string, 1)
		go func() {
			var b [1]byte
			n, _ := io.ReadFull(peer, b[:])
			first <- string(b[:n])
		}()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := term.Key(ctx, "escape"); !errors.Is(err, recipe.ErrInputUnknown) {
			t.Fatalf("partly written key: %v", err)
		}
		if got := <-first; got != "{" {
			t.Fatalf("first byte = %q", got)
		}
		if _, err := term.Look(t.Context()); err == nil {
			t.Fatal("accepted another request")
		}
		if tail, err := io.ReadAll(peer); err != nil || len(tail) != 0 {
			t.Fatalf("stream tail = %q, err = %v", tail, err)
		}
	})
}

func TestBoxUseTerminalDetachFollowsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, send := net.Pipe()
		defer func() { _ = in.Close() }()
		attachment, stop := context.WithCancel(t.Context())
		term := &boxUseTerminal{send: send, done: make(chan error, 1), cancel: stop}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		// The attachment has stopped reading and does not send its receipt.
		if err := term.close(ctx); !errors.Is(err, context.DeadlineExceeded) || attachment.Err() == nil {
			t.Fatalf("close: %v, attachment context: %v", err, attachment.Err())
		}
	})
}
