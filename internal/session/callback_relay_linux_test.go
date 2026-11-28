package session

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"
)

// scriptedChecker stands in for the VM-side reader: the listener check
// passes and each connection gets the next scripted verdict.
type scriptedChecker struct {
	mu       sync.Mutex
	verdicts []string
	checks   int
}

func (s *scriptedChecker) checkListener(bridge, helper boxProcess, port int) ownerReport {
	return ownerReport{Run: "ok", Bridge: "ok", Helper: "ok", Caller: "ok", NetNS: "ok", Table: "ok", Files: "ok", Listen: "ok",
		pins: pinnedProcesses{caller: &procHandle{dir: -1}, run: &procHandle{dir: -1}, bridge: &procHandle{dir: -1}}}
}

func (s *scriptedChecker) checkConnection(_ context.Context, rep *ownerReport, port, local int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rep.Accepted = "ok"
	if s.checks < len(s.verdicts) {
		rep.Accepted = s.verdicts[s.checks]
	}
	s.checks++
}

type fakeBridge struct {
	mu   sync.Mutex
	sent []map[string]any
}

func (f *fakeBridge) send(v any) error {
	b, _ := json.Marshal(v)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	f.mu.Lock()
	f.sent = append(f.sent, m)
	f.mu.Unlock()
	return nil
}

func (f *fakeBridge) wait(t *testing.T, what string, match func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		for _, m := range f.sent {
			if match(m) {
				f.mu.Unlock()
				return m
			}
		}
		f.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("bridge never got %s", what)
	return nil
}

func (f *fakeBridge) count(match func(map[string]any) bool) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, m := range f.sent {
		if match(m) {
			n++
		}
	}
	return n
}

func isOp(op string) func(map[string]any) bool {
	return func(m map[string]any) bool { return m["op"] == op }
}

type relayTest struct {
	h       *holder
	ln      *pipeListener
	view    *hostTestView
	bridge  *fakeBridge
	checker *scriptedChecker
}

func newRelayTest(t *testing.T, verdicts ...string) *relayTest {
	t.Helper()
	h, ln := fanoutHolder(t)
	r := &relayTest{h: h, ln: ln, view: attachHostTestView(t, ln, true), bridge: &fakeBridge{}, checker: &scriptedChecker{verdicts: verdicts}}
	old := newCallbackReader
	t.Cleanup(func() { newCallbackReader = old })
	newCallbackReader = func(RunIdentity) callbackChecker { return r.checker }
	h.mu.Lock()
	h.bridgeSend = r.bridge.send
	h.mu.Unlock()
	return r
}

func (r *relayTest) line(t *testing.T, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	if err := r.h.bridgeLine(b, boxProcess{PID: 7, Start: 60}, r.bridge.send); err != nil {
		t.Fatalf("bridge line %s: %v", b, err)
	}
}

// approve runs one --callback-port request to Receive and returns its ID.
func (r *relayTest) approve(t *testing.T, view *hostTestView) string {
	t.Helper()
	r.line(t, map[string]any{"url": "https://idp.test/authorize?state=s", "callback_port": 1455, "helper": map[string]any{"pid": 9, "start": 71}})
	var request BrowserRequest
	select {
	case request = <-view.requests:
	case <-time.After(3 * time.Second):
		t.Fatal("no browser request")
	}
	ch, err := view.host.ExpectCallback(request.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := view.host.ReplyBrowserVerify(request.ID); err != nil {
		t.Fatal(err)
	}
	if v := <-ch; v.Verified != "ok" {
		t.Fatalf("verdict %+v", v)
	}
	if err := view.host.ReplyBrowserCallback(request.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	r.bridge.wait(t, "the approval", func(m map[string]any) bool { return m["callback"] == "approved" && m["port"].(float64) == 1455 })
	return request.ID
}

func collect(t *testing.T, ch <-chan CallbackReply) ([]byte, CallbackReply) {
	t.Helper()
	var body []byte
	for {
		select {
		case r, ok := <-ch:
			if !ok {
				return body, CallbackReply{Kind: "closed"}
			}
			if r.Done {
				return body, r
			}
			body = append(body, r.Body...)
		case <-time.After(3 * time.Second):
			t.Fatal("no answer for the view")
		}
	}
}

func TestCallbackRelayDeliversOnceForItsView(t *testing.T) {
	r := newRelayTest(t)
	id := r.approve(t, r.view)
	ch, err := r.view.host.SubmitCallback(id, "/cb?code=c&state=s", "localhost:1455")
	if err != nil {
		t.Fatal(err)
	}
	deliver := r.bridge.wait(t, "deliver", isOp("deliver"))
	if deliver["id"] != id || deliver["port"].(float64) != 1455 || deliver["target"] != "/cb?code=c&state=s" || deliver["authority"] != "localhost:1455" {
		t.Fatalf("deliver %v", deliver)
	}
	r.line(t, map[string]any{"op": "connect", "id": id, "conn": 1, "port": 1455, "local": 50000})
	if v := r.bridge.wait(t, "verdict", isOp("verdict")); v["ok"] != true || v["conn"].(float64) != 1 {
		t.Fatalf("verdict %v", v)
	}
	r.line(t, map[string]any{"op": "body", "id": id, "data": base64.StdEncoding.EncodeToString([]byte("signed in"))})
	r.line(t, map[string]any{"op": "done", "id": id, "kind": "page", "status": 200, "content_type": "text/html"})
	body, done := collect(t, ch)
	if string(body) != "signed in" || done.Kind != "page" || done.Status != 200 || done.ContentType != "text/html" {
		t.Fatalf("body %q done %+v", body, done)
	}
	// The one-time ID is spent: a second submission dispatches nothing.
	ch, err = r.view.host.SubmitCallback(id, "/cb?code=c&state=s", "localhost:1455")
	if err != nil {
		t.Fatal(err)
	}
	if _, done := collect(t, ch); done.Kind != "error" || r.bridge.count(isOp("deliver")) != 1 {
		t.Fatalf("second submission: %+v, %d delivers", done, r.bridge.count(isOp("deliver")))
	}
}

func TestCallbackRelayRefusesOtherViewsAndCancelledReplies(t *testing.T) {
	r := newRelayTest(t)
	id := r.approve(t, r.view)
	other := attachHostTestView(t, r.ln, true)
	ch, err := other.host.SubmitCallback(id, "/cb?code=c", "localhost:1455")
	if err != nil {
		t.Fatal(err)
	}
	if _, done := collect(t, ch); done.Kind != "error" || r.bridge.count(isOp("deliver")) != 0 {
		t.Fatalf("another view dispatched: %+v", done)
	}
	// A wrong authority from the owning view dispatches nothing either.
	ch, _ = r.view.host.SubmitCallback(id, "/cb?code=c", "evil.test:1455")
	if _, done := collect(t, ch); done.Kind != "error" || r.bridge.count(isOp("deliver")) != 0 {
		t.Fatalf("wrong authority dispatched: %+v", done)
	}
	// Cancel before the reply arrives: nothing is ever sent.
	if err := r.view.host.CancelCallback(id); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		r.h.mu.Lock()
		gone := r.h.callback == nil
		r.h.mu.Unlock()
		if gone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cancel kept the approval")
		}
		time.Sleep(5 * time.Millisecond)
	}
	ch, _ = r.view.host.SubmitCallback(id, "/cb?code=c", "localhost:1455")
	if _, done := collect(t, ch); done.Kind != "error" || r.bridge.count(isOp("deliver")) != 0 || r.bridge.count(isOp("cancel")) != 0 {
		t.Fatalf("after cancel: %+v", done)
	}
}

func TestCallbackRelayEndsWithItsView(t *testing.T) {
	r := newRelayTest(t)
	id := r.approve(t, r.view)
	if _, err := r.view.host.SubmitCallback(id, "/cb?code=c", "127.0.0.1:1455"); err != nil {
		t.Fatal(err)
	}
	r.bridge.wait(t, "deliver", isOp("deliver"))
	r.view.detach()
	if c := r.bridge.wait(t, "cancel", isOp("cancel")); c["id"] != id {
		t.Fatalf("cancel %v", c)
	}
	// A connection reported after that gets no verified verdict.
	r.line(t, map[string]any{"op": "connect", "id": id, "conn": 1, "port": 1455, "local": 50000})
	if v := r.bridge.wait(t, "verdict", isOp("verdict")); v["ok"] != false {
		t.Fatalf("verdict after detach %v", v)
	}
}

func TestCallbackRelayRefusedHopAndConcurrentPrompt(t *testing.T) {
	r := newRelayTest(t, "ok", "mismatch")
	id := r.approve(t, r.view)
	ch, _ := r.view.host.SubmitCallback(id, "/cb?code=c", "localhost:1455")
	r.bridge.wait(t, "deliver", isOp("deliver"))
	// An ordinary open request arrives while the reply is being delivered;
	// its prompt waits, and the delivery still finishes.
	r.line(t, map[string]any{"url": "https://example.org/other"})
	var b BrowserRequest
	select {
	case b = <-r.view.requests:
	case <-time.After(3 * time.Second):
		t.Fatal("second request never reached the view")
	}
	// Like the bridge, report the next connection only after the verdict.
	r.line(t, map[string]any{"op": "connect", "id": id, "conn": 1, "port": 1455, "local": 50000})
	r.bridge.wait(t, "first verdict", isOp("verdict"))
	r.line(t, map[string]any{"op": "connect", "id": id, "conn": 2, "port": 1455, "local": 50001})
	deadline := time.Now().Add(3 * time.Second)
	for r.bridge.count(isOp("verdict")) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	r.bridge.mu.Lock()
	verdicts := map[string]any{}
	for _, m := range r.bridge.sent {
		if m["op"] == "verdict" {
			verdicts[fmt.Sprint(m["conn"])] = m["ok"]
		}
	}
	r.bridge.mu.Unlock()
	if verdicts["1"] != true || verdicts["2"] != false {
		t.Fatalf("verdicts %v", verdicts)
	}
	r.line(t, map[string]any{"op": "done", "id": id, "kind": "error", "reason": "not verified"})
	if _, done := collect(t, ch); done.Kind != "error" || done.Reason != "not verified" {
		t.Fatalf("done %+v", done)
	}
	// The waiting prompt still gets its own answer.
	if err := r.view.host.ReplyBrowser(b.ID, nil); err != nil {
		t.Fatal(err)
	}
	r.bridge.wait(t, "the second request's result", func(m map[string]any) bool {
		_, hasOp := m["op"]
		return !hasOp && m["callback"] == nil && m["error"] == nil
	})
}

// An outward redirect reaches the browser only if it is a web address the
// box could ask to open anyway.
func TestCallbackRelayOutwardRedirectRule(t *testing.T) {
	for _, tc := range []struct {
		location string
		kind     string
	}{
		{"https://example.com/done", "outward"},
		{"vscode://extension/callback", "error"},
		{"file:///etc/passwd", "error"},
		{"https://user:secret@example.com/done", "error"},
		{"//example.com/done", "error"},
	} {
		t.Run(tc.location, func(t *testing.T) {
			r := newRelayTest(t)
			id := r.approve(t, r.view)
			ch, _ := r.view.host.SubmitCallback(id, "/cb?code=c", "localhost:1455")
			r.bridge.wait(t, "deliver", isOp("deliver"))
			r.line(t, map[string]any{"op": "done", "id": id, "kind": "outward", "status": 302, "location": tc.location})
			_, done := collect(t, ch)
			if done.Kind != tc.kind || (tc.kind == "outward" && done.Location != tc.location) || (tc.kind == "error" && done.Location != "") {
				t.Fatalf("%+v", done)
			}
		})
	}
}

// An authorization page with a loopback redirect_uri and no --callback-port
// (the shape AWS and Codex open) is a page that asks for a browser reply too.
func TestCallbackRelayRecognizesRedirectURI(t *testing.T) {
	r := newRelayTest(t)
	r.line(t, map[string]any{"url": "https://auth.openai.com/oauth/authorize?response_type=code&redirect_uri=http%3A%2F%2Flocalhost%3A1455%2Fauth%2Fcallback&state=s",
		"helper": map[string]any{"pid": 9, "start": 71}})
	select {
	case request := <-r.view.requests:
		if request.CallbackPort != 1455 {
			t.Fatalf("request %+v", request)
		}
		_ = r.view.host.ReplyBrowser(request.ID, nil)
	case <-time.After(3 * time.Second):
		t.Fatal("no browser request")
	}
	r.bridge.wait(t, "a declined browser-reply result", func(m map[string]any) bool { return m["callback"] == "declined" })
}
