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
		// The program answered, so a refused Location is delivered with
		// its page not shown.
		{"vscode://extension/callback", "unshown"},
		{"file:///etc/passwd", "unshown"},
		{"https://user:secret@example.com/done", "unshown"},
		{"//example.com/done", "unshown"},
	} {
		t.Run(tc.location, func(t *testing.T) {
			r := newRelayTest(t)
			id := r.approve(t, r.view)
			ch, _ := r.view.host.SubmitCallback(id, "/cb?code=c", "localhost:1455")
			r.bridge.wait(t, "deliver", isOp("deliver"))
			r.line(t, map[string]any{"op": "done", "id": id, "kind": "outward", "status": 302, "location": tc.location})
			_, done := collect(t, ch)
			if done.Kind != tc.kind || (tc.kind == "outward" && done.Location != tc.location) || (tc.kind != "outward" && done.Location != "") {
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

// An end after a verified connection may follow a written request: the view
// hears "unknown", never "not delivered"; before one, nothing was written.
func TestCallbackRelayEndAfterAWriteIsUnknown(t *testing.T) {
	for _, tc := range []struct {
		name     string
		verified bool
		end      func(r *relayTest, id string)
		want     string
	}{
		{"cancel before any verified connection", false, func(r *relayTest, id string) { _ = r.view.host.CancelCallback(id) }, "error"},
		{"cancel after a verified connection", true, func(r *relayTest, id string) { _ = r.view.host.CancelCallback(id) }, "unknown"},
		{"bridge reports an unknown end", true, func(r *relayTest, id string) {
			r.line(t, map[string]any{"op": "done", "id": id, "kind": "unknown", "reason": "the program's answer could not be read"})
		}, "unknown"},
		{"bridge reports an unexpected kind after a write", true, func(r *relayTest, id string) {
			r.line(t, map[string]any{"op": "done", "id": id, "kind": "strange", "reason": "x"})
		}, "unknown"},
		{"bridge reports a refusal before any write", false, func(r *relayTest, id string) {
			r.line(t, map[string]any{"op": "done", "id": id, "kind": "error", "reason": "not verified"})
		}, "error"},
		{"a malformed page after the program answered", true, func(r *relayTest, id string) {
			r.line(t, map[string]any{"op": "body", "id": id, "data": "!!"})
		}, "unshown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRelayTest(t)
			id := r.approve(t, r.view)
			ch, _ := r.view.host.SubmitCallback(id, "/cb?code=c", "127.0.0.1:1455")
			r.bridge.wait(t, "deliver", isOp("deliver"))
			if tc.verified {
				r.line(t, map[string]any{"op": "connect", "id": id, "conn": 1, "port": 1455, "local": 50000})
				if v := r.bridge.wait(t, "verdict", isOp("verdict")); v["ok"] != true {
					t.Fatalf("verdict %v", v)
				}
			}
			tc.end(r, id)
			if _, done := collect(t, ch); done.Kind != tc.want {
				t.Fatalf("view heard %+v, want %s", done, tc.want)
			}
			if n := r.bridge.count(isOp("deliver")); n != 1 {
				t.Fatalf("%d deliveries, want exactly one (never replayed)", n)
			}
		})
	}
}

// The view submits a browser reply that was waiting at launch right after
// its Receive, without waiting for the bridge: the approval line still
// reaches the bridge first, and the one request is delivered once (based on
// archyAstra's ordering fixture).
func TestCallbackRelayFastReplyKeepsApprovalFirst(t *testing.T) {
	r := newRelayTest(t)
	approvalReady, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	send := func(v any) error {
		if result, ok := v.(bridgeResult); ok && result.Callback == "approved" {
			close(approvalReady)
			<-release // the approval line is slow to be written
		}
		return r.bridge.send(v)
	}
	r.h.mu.Lock()
	r.h.bridgeSend = send
	r.h.mu.Unlock()
	if err := r.h.bridgeLine([]byte(`{"url":"https://example.test/start","callback_port":1455,"helper":{"pid":9,"start":71}}`), boxProcess{PID: 7, Start: 60}, send); err != nil {
		t.Fatal(err)
	}
	req := <-r.view.requests
	ch, err := r.view.host.ExpectCallback(req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.view.host.ReplyBrowserVerify(req.ID); err != nil {
		t.Fatal(err)
	}
	if v := <-ch; v.Verified != "ok" {
		t.Fatalf("%+v", v)
	}
	if err := r.view.host.ReplyBrowserCallback(req.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-approvalReady:
	case <-time.After(3 * time.Second):
		t.Fatal("no approval")
	}
	if _, err := r.view.host.SubmitCallback(req.ID, "/done?code=c", "localhost:1455"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // room for a delivery to overtake, if it could
	if n := r.bridge.count(isOp("deliver")); n != 0 {
		t.Fatalf("delivery before the approval line (%d)", n)
	}
	once.Do(func() { close(release) })
	r.bridge.wait(t, "delivery", isOp("deliver"))
	r.bridge.mu.Lock()
	first := r.bridge.sent[0]
	r.bridge.mu.Unlock()
	if first["callback"] != "approved" {
		t.Fatalf("first bridge message %v", first)
	}
	r.line(t, map[string]any{"op": "connect", "id": req.ID, "conn": 1, "port": 1455, "local": 50000})
	r.bridge.wait(t, "verdict", isOp("verdict"))
	r.line(t, map[string]any{"op": "done", "id": req.ID, "kind": "page", "status": 200, "content_type": "text/html"})
	if _, done := collect(t, ch); done.Kind != "page" || r.bridge.count(isOp("deliver")) != 1 {
		t.Fatalf("done %+v, %d deliveries", done, r.bridge.count(isOp("deliver")))
	}
}

// Ending an old approval (its view's cancel or detach) never ends the one
// that replaced it; the replacement still delivers.
func TestCallbackRelayEndingAnOldApprovalKeepsItsReplacement(t *testing.T) {
	r := newRelayTest(t)
	first := r.approve(t, r.view)
	r.h.mu.Lock()
	a := r.h.callback
	r.h.mu.Unlock()
	second := r.approve(t, r.view) // a newer request replaces the first
	r.h.mu.Lock()
	b := r.h.callback
	r.h.mu.Unlock()
	if a == nil || b == nil || a == b || b.id != second {
		t.Fatalf("approvals %p %p", a, b)
	}
	r.h.endCallbackOf(a, "", "the window closed") // the old view's late cleanup
	if err := r.view.host.CancelCallback(first); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	r.h.mu.Lock()
	current := r.h.callback
	r.h.mu.Unlock()
	if current != b {
		t.Fatal("the replacement was ended by the old approval's cleanup")
	}
	ch, _ := r.view.host.SubmitCallback(second, "/cb?code=c", "127.0.0.1:1455")
	r.bridge.wait(t, "deliver", func(m map[string]any) bool { return m["op"] == "deliver" && m["id"] == second })
	r.line(t, map[string]any{"op": "connect", "id": second, "conn": 1, "port": 1455, "local": 50000})
	r.bridge.wait(t, "verdict", isOp("verdict"))
	r.line(t, map[string]any{"op": "done", "id": second, "kind": "page", "status": 200, "content_type": "text/html"})
	if _, done := collect(t, ch); done.Kind != "page" {
		t.Fatalf("%+v", done)
	}
}

// Close releases every watch on its own, even one whose callback already
// runs, and a watch added after close is released at once.
func TestCallbackProofReleasesEveryWatch(t *testing.T) {
	p := &callbackProof{}
	var released []string
	p.watch(func() bool { released = append(released, "view"); return false }) // its callback already ran
	p.watch(func() bool { released = append(released, "holder"); return true })
	p.close()
	p.close() // a second close releases nothing again
	p.watch(func() bool { released = append(released, "late"); return true })
	if fmt.Sprint(released) != "[view holder late]" || p.watches != nil {
		t.Fatalf("released %v, kept %d", released, len(p.watches))
	}
}

// The view detaches while its final Receive installs the approval's
// watches: under the race detector nothing races, and the approval ends
// with every watch released.
func TestCallbackDecisionRacesItsViewDetaching(t *testing.T) {
	r := newRelayTest(t)
	for i := 0; i < 20; i++ {
		view := attachHostTestView(t, r.ln, true)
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
		r.h.mu.Lock()
		p := r.h.callback
		r.h.mu.Unlock()
		go func() { _ = view.host.ReplyBrowserCallback(request.ID, nil, true) }()
		view.detach()
		deadline := time.Now().Add(5 * time.Second)
		for {
			p.watchMu.Lock()
			done := p.closed && p.watches == nil
			p.watchMu.Unlock()
			r.h.mu.Lock()
			gone := r.h.callback != p
			r.h.mu.Unlock()
			if done && gone {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("round %d: approval kept (closed=%v, current=%v)", i, done, !gone)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
}
