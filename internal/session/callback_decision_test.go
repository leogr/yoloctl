package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// The person's choice travels from the owning view to the holder; only a
// request that offered a callback port can come back as receive.
func TestCallbackChoiceReachesTheHolder(t *testing.T) {
	h, ln := fanoutHolder(t)
	view := attachHostTestView(t, ln, true)
	for _, tc := range []struct {
		port    int
		receive bool
		want    bool
	}{{1455, true, true}, {1455, false, false}, {0, true, false}} {
		result := make(chan bool, 1)
		go func() {
			out, err := h.openBrowserRequest("https://example.org/authorize", tc.port)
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
		if err := view.host.ReplyBrowserCallback(request.ID, nil, tc.receive); err != nil {
			t.Fatal(err)
		}
		if got := <-result; got != tc.want {
			t.Fatalf("port %d receive %v: got %v", tc.port, tc.receive, got)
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
	if h.callbackDecision(out(true, &holderClient{ctx: goneCtx}), bridge, helper, 1455, nil) ||
		last() != "browser callback decision: port=1455 decision=receive approval=lapsed reads=0" {
		t.Fatalf("gone view approved: %q", last())
	}
	if created != 0 {
		t.Fatalf("%d readers before an accepted Receive", created)
	}
	if !h.callbackDecision(out(true, owner), bridge, helper, 1455, nil) || created != 1 || h.callback == nil ||
		h.callback.report.Run != "unavailable" || !strings.Contains(last(), "phase=listener") {
		t.Fatalf("receive: created=%d %q", created, last())
	}
	p := h.takeCallback()
	if verdict := h.callbackConnection(p, 1456, 50000); verdict != "unexpected" {
		t.Fatalf("other port: %s", verdict)
	}
	if verdict := h.callbackConnection(nil, 1455, 50000); verdict != "unexpected" {
		t.Fatalf("no approval: %s", verdict)
	}

	// The approval lapses with the view that gave it: no read after it
	// closed, and the pending approval is dropped.
	h.callbackDecision(out(true, owner), bridge, helper, 1455, nil)
	p = h.callback
	closeView()
	if verdict := h.callbackConnection(p, 1455, 50000); verdict != "lapsed" {
		t.Fatalf("closed view: %s", verdict)
	}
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
