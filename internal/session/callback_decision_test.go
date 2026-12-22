package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// The person's choice travels from the owning view to the holder. Receive
// first asks for verification; only a verified Receive comes back as
// receive, and only for a request that offered a callback port.
func TestCallbackChoiceReachesTheHolder(t *testing.T) {
	h, ln := fanoutHolder(t)
	view := attachHostTestView(t, ln, true)
	for _, tc := range []struct {
		port     int
		verify   bool
		verified bool
		receive  bool
		want     bool
	}{{1455, true, true, true, true}, {1455, true, false, true, false}, {1455, false, false, true, false}, {1455, true, true, false, false}, {0, true, true, true, false}} {
		result := make(chan bool, 1)
		checks := 0
		go func() {
			out, err := h.openBrowserRequest("https://example.org/authorize", tc.port, func(*holderClient, string) (bool, string) {
				checks++
				return tc.verified, "not checked"
			})
			if err != nil {
				t.Error(err)
			}
			result <- out.receive
		}()
		var request BrowserRequest
		select {
		case request = <-view.requests:
		case <-time.After(3 * time.Second):
			t.Fatal("request not delivered")
		}
		if request.CallbackPort != tc.port {
			t.Fatalf("port %d, want %d", request.CallbackPort, tc.port)
		}
		if tc.verify {
			ch, err := view.host.ExpectCallback(request.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := view.host.ReplyBrowserVerify(request.ID); err != nil {
				t.Fatal(err)
			}
			if tc.port != 0 {
				select {
				case v := <-ch:
					if want := map[bool]string{true: "ok", false: "refused"}[tc.verified]; v.Verified != want {
						t.Fatalf("verdict %+v", v)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("no verdict")
				}
			}
		}
		if err := view.host.ReplyBrowserCallback(request.ID, nil, tc.receive); err != nil {
			t.Fatal(err)
		}
		if got := <-result; got != tc.want {
			t.Fatalf("%+v: got %v", tc, got)
		}
	}
}

// No view, a failed or declined open, and Open only make zero reads of the
// box run's processes; Receive is the only path that creates the reader.
func TestCallbackDecisionReadsOnlyAfterReceive(t *testing.T) {
	var mu sync.Mutex
	var logs []string
	created := 0
	old := newCallbackReader
	t.Cleanup(func() { newCallbackReader = old })
	newCallbackReader = func(run RunIdentity) callbackChecker {
		created++
		return old(run)
	}
	h := &holder{hostCtx: context.Background(), logf: func(f string, a ...any) { mu.Lock(); logs = append(logs, fmt.Sprintf(f, a...)); mu.Unlock() }}
	last := func() string { mu.Lock(); defer mu.Unlock(); return logs[len(logs)-1] }
	viewCtx, closeView := context.WithCancel(context.Background())
	defer closeView()
	owner := &holderClient{ctx: viewCtx}
	helper := &boxProcess{PID: 9, Start: 71}
	bridge := boxProcess{PID: 7, Start: 60}
	out := func(receive bool, owner *holderClient) browserOutcome {
		return browserOutcome{id: "0123456789abcdefg", receive: receive, owner: owner}
	}
	for _, tc := range []struct {
		err      error
		receive  bool
		decision string
	}{
		{errNoBrowserView, false, "no-view"},
		{errors.New("browser request declined on host"), false, "not-opened"},
		{nil, false, "open-only"},
	} {
		if h.callbackDecision(out(tc.receive, owner), bridge, helper, 1455, tc.err) || h.callback != nil {
			t.Fatalf("%s approved", tc.decision)
		}
		if got := last(); got != "browser callback decision: port=1455 decision="+tc.decision+" reads=0" {
			t.Fatalf("log %q", got)
		}
	}
	// Receive from a view that is already gone reads nothing either.
	goneCtx, goneView := context.WithCancel(context.Background())
	goneView()
	if ok, _ := h.callbackVerify(&holderClient{ctx: goneCtx}, "0123456789abcdefg", bridge, helper, 1455); ok ||
		last() != "browser callback decision: port=1455 decision=receive approval=lapsed reads=0" {
		t.Fatalf("gone view approved: %q", last())
	}
	if created != 0 {
		t.Fatalf("%d readers before an accepted Receive", created)
	}
	// Receive without a verify approves nothing and reads nothing.
	if h.callbackDecision(out(true, owner), bridge, helper, 1455, nil) || created != 0 {
		t.Fatalf("unverified receive approved: created=%d", created)
	}
	// Verify is the read; Open only after it keeps nothing.
	if ok, _ := h.callbackVerify(owner, "0123456789abcdefg", bridge, helper, 1455); ok || created != 1 || h.callback == nil ||
		h.callback.report.Run != "unavailable" || !strings.Contains(last(), "phase=listener") {
		t.Fatalf("verify: created=%d %q", created, last())
	}
	if h.callbackDecision(out(false, owner), bridge, helper, 1455, nil) || h.callback != nil {
		t.Fatal("open only kept the approval")
	}
	// A verified Receive is approved, and lapses with its view.
	h.callbackVerify(owner, "0123456789abcdefg", bridge, helper, 1455)
	if !h.callbackDecision(out(true, owner), bridge, helper, 1455, nil) || h.callback == nil {
		t.Fatal("verified receive not approved")
	}
	h.callbackVerify(owner, "0123456789abcdefg", bridge, helper, 1455)
	h.callbackDecision(out(true, owner), bridge, helper, 1455, nil)
	closeView()
	deadline := time.Now().Add(3 * time.Second)
	for {
		h.mu.Lock()
		dropped := h.callback == nil
		h.mu.Unlock()
		if dropped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("approval kept after its view closed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, line := range logs {
		if strings.Contains(line, "https://") {
			t.Fatalf("URL logged: %q", line)
		}
	}
}

// A select evaluates its channel operands before receiving. Deliver the two
// frames at that point so even a fast holder sees the same ordering.
type browserReplyBurst struct {
	context.Context
	once sync.Once
	send func()
}

func (b *browserReplyBurst) Done() <-chan struct{} {
	b.once.Do(b.send)
	return b.Context.Done()
}

func TestBrowserFinalReplyBeforeVerifyIsRead(t *testing.T) {
	view := &holderClient{ctx: t.Context(), managed: true, browser: true}
	h := &holder{clients: []*holderClient{view}}
	h.hostCtx = &browserReplyBurst{Context: t.Context(), send: func() {
		if len(h.browserPending) != 1 {
			t.Fatal("expected one browser request")
		}
		for id, pending := range h.browserPending {
			for _, answer := range []hostResult{
				{ID: id, Stage: "verify", Receive: true},
				{ID: id, Receive: true},
			} {
				payload, err := json.Marshal(answer)
				if err != nil {
					t.Fatal(err)
				}
				if err := h.browserResult(view, payload); err != nil {
					t.Fatal(err)
				}
			}
			if got := len(pending.result); got != 2 {
				t.Fatalf("holder kept %d of 2 browser replies before its first read", got)
			}
		}
	}}
	out, err := h.openBrowserRequest("https://example.org/authorize", 0, nil)
	if err != nil || out.receive || out.owner != view {
		t.Fatalf("portless request: receive=%t, owner matches=%t, err=%v", out.receive, out.owner == view, err)
	}
}
