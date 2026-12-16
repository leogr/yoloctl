package controller

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/chatpublish"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func TestChatActivityKnownFailureAndScope(t *testing.T) {
	base := Receipt{ID: "test-request-0123456789", Method: "box.start", State: "complete", Status: 2, Target: "web"}
	for _, tc := range []struct {
		name        string
		change      func(*Receipt)
		interrupted bool
		want        bool
		target      string
		exit        int
		recovered   bool
	}{
		{name: "refusal before permission", want: true, target: "web", exit: 2},
		{name: "legacy waiting interruption", interrupted: true},
		{name: "completion succeeds", change: func(r *Receipt) { r.Completion = &Completion{Status: 0} }},
		{name: "completion fails", change: func(r *Receipt) { r.Status, r.Completion = 0, &Completion{Status: 3} }, want: true, target: "web", exit: 3},
		{name: "recovered completion", change: func(r *Receipt) {
			r.State, r.Recovery, r.Completion = "recovered", &Recovery{Disposition: DispositionRecordedCompletion}, &Completion{Status: 3}
		}, interrupted: true, want: true, target: "web", exit: 3, recovered: true},
		{name: "interrupted before effects", change: func(r *Receipt) {
			r.State, r.Recovery = "recovered", &Recovery{Disposition: DispositionNotApplied}
		}, interrupted: true},
		{name: "exec result unknown", change: func(r *Receipt) { r.Method, r.State = "box.exec", "command-uncertain" }},
		{name: "setup complete", change: func(r *Receipt) { r.State = "setup-complete" }},
		{name: "uncertain", change: func(r *Receipt) { r.State = "uncertain" }},
		{name: "pending", change: func(r *Receipt) { r.State = "pending" }},
		{name: "copy destination", change: func(r *Receipt) {
			r.Method, r.Target = "box.copy", ""
			r.Scope = &Scope{Writes: []Resource{box("dst"), box("dst"), {Kind: ResourceChat}}, Reads: []Resource{box("src")}}
		}, want: true, target: "dst", exit: 2},
		{name: "destroy also writes server", change: func(r *Receipt) {
			r.Method, r.Scope = "box.destroy", writes(box("web"), box("chat-server"))
		}, want: true, target: "web", exit: 2},
		{name: "ambiguous writes", change: func(r *Receipt) {
			r.Method, r.Target, r.Scope = "chat.connect", "", writes(box("web"), box("other"))
		}},
		{name: "no name", change: func(r *Receipt) { r.Target = "" }},
		{name: "space method ignores box", change: func(r *Receipt) { r.Method = "account.destroy" }, want: true, exit: 2},
		{name: "strict job", change: func(r *Receipt) { r.Method = "image.job" }},
		{name: "internal cleanup", change: func(r *Receipt) { r.Method = "image.cleanup" }},
		{name: "trigger summary", change: func(r *Receipt) { r.Method = "trigger.run" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			if tc.change != nil {
				tc.change(&r)
			}
			got := activityFailure(r, tc.interrupted)
			if (got.ID != "") != tc.want || got.Target != tc.target || got.Exit != tc.exit || got.Recovered != tc.recovered {
				t.Fatalf("failure = %+v from %+v", got, r)
			}
		})
	}
}

func TestChatActivityChecksIdentityCoverageAfterResolution(t *testing.T) {
	for _, tc := range []struct {
		name         string
		change       Receipt
		when         string
		spaceFailure bool
		operator     bool
		allowed      bool
	}{
		{name: "same name finished after admission", change: Receipt{Method: "box.create", Scope: writes(box("web"))}, when: "before finish"},
		{name: "same name finished after failure", change: Receipt{Method: "box.destroy", Scope: writes(box("web"))}, when: "after finish"},
		{name: "permitted change still running", change: Receipt{Method: "chat.enroll", Scope: writes(box("web"))}, when: "running"},
		{name: "waiting change", change: Receipt{Method: "chat.revoke", Scope: writes(box("web")), EffectPhase: EffectWaiting}, when: "running", allowed: true},
		{name: "settled memory entry", change: Receipt{Method: "box.create", Scope: writes(box("web"))}, when: "settled", allowed: true},
		{name: "unrelated change", change: Receipt{Method: "chat.state.enroll", Scope: writes(box("other"))}, when: "after finish", allowed: true},
		{name: "unknown effect scope", change: Receipt{Method: "chat.enroll"}, when: "running"},
		{name: "global effect scope", change: Receipt{Method: "chat.revoke", Scope: &Scope{Global: true}}, when: "after finish"},
		{name: "prior finish", change: Receipt{Method: "box.create", Scope: writes(box("web"))}, when: "before admission", allowed: true},
		{name: "own destroy", allowed: true},
		{name: "collision discovered after resolution", when: "collision"},
		{name: "coverage lost", when: "coverage lost"},
		{name: "overwritten during resolution", when: "overwritten"},
		{name: "host space failure needs no coverage", when: "coverage lost", spaceFailure: true, allowed: true},
		{name: "operator name can change on a space failure", change: Receipt{Method: "box.create", Scope: writes(box("caller"))}, when: "after finish", spaceFailure: true, operator: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{chatActivity: &chatActivityQueue{wake: make(chan struct{}, 1)}, executions: make(map[string]*liveReceipt)}
			finish := func(r Receipt, admitted uint64) { s.finishChatActivity(r, admitted, false, true) }
			change := tc.change
			change.ID, change.State, change.Status = "the-identity-change-01", "complete", 2
			if tc.when == "before admission" {
				finish(change, 0)
			}
			admitted := s.chatActivity.finished
			if tc.when == "before finish" {
				finish(change, admitted)
			}
			if tc.when == "coverage lost" {
				for range receiptLimit {
					finish(Receipt{}, 0)
				}
			}
			r := Receipt{ID: "the-original-failure-01", Method: "box.destroy", State: "complete", Status: 2, Target: "web", Scope: writes(box("web"))}
			if tc.spaceFailure {
				r.Method = "agent.update"
			}
			if tc.operator {
				r.Principal = Principal{Box: "caller"}
			}
			finish(r, admitted)
			seq := s.chatActivity.finished
			candidate := *s.chatActivity.at(seq)
			switch tc.when {
			case "after finish":
				finish(change, admitted)
			case "running", "settled":
				s.executions[change.ID] = &liveReceipt{receipt: &change, settled: tc.when == "settled"}
			case "collision":
				s.collisions = map[string]receiptCollision{r.ID: {}}
			case "overwritten":
				for range receiptLimit {
					finish(Receipt{}, 0)
				}
			}
			if got := s.chatActivityStillBound(seq, candidate); got != tc.allowed {
				t.Fatalf("post allowed = %v, want %v", got, tc.allowed)
			}
		})
	}
}

func TestChatActivityLiveFinalizationDoesNotWaitForPost(t *testing.T) {
	s := storeServer(t)
	s.Operations["box.exec"] = Operation{Mutates: true, EffectGated: true, Footprint: FootprintBox}
	s.Execute = func(ctx context.Context, _ Principal, req Request, streams Streams) (int, error) {
		switch req.Flags["test"][0] {
		case "refuse":
			return 2, errors.New("SENTINEL-error")
		case "interrupted":
			return 2, &WorkerInterrupted{Cause: errors.New("SENTINEL-interrupted")}
		case "exec-fail":
			if err := streams.BeginEffects(ctx, scopeIntent(writes(box("web")))); err != nil {
				return 2, err
			}
			return 3, nil
		default:
			return 0, nil
		}
	}
	dir, err := os.MkdirTemp("", "yc-activity-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "control.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	control := managedchat.Control{Socket: socket, VerifyPeer: func(*net.UnixConn) error { return nil }}
	posted := make(chan string, 2)
	ack := make(chan struct{})
	go func() {
		for range 2 {
			peer, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			line, err := bufio.NewReader(peer).ReadString('\n')
			if err == nil {
				posted <- line
				select {
				case <-t.Context().Done():
				case <-ack:
					_, _ = io.WriteString(peer, `{"ok":true,"result":{"time":"2026-12-11T15:00:00Z","records":[{"channel":"#dev","msgid":"example-id"}]}}`+"\n")
				}
			}
			_ = peer.Close()
		}
	}()
	results := make(chan error, 2)
	s.PostChatSystem = func(ctx context.Context, post chatpublish.SystemPost) {
		_, err := chatpublish.SystemPublish(ctx, control, post)
		results <- err
	}
	s.StartChatActivity(t.Context(), func(f ChatActivityFailure) (chatpublish.SystemPost, error) {
		if f.Target != "web" || f.Duration < 0 {
			t.Errorf("unsafe failure projected: %+v", f)
		}
		return chatpublish.SystemPost{To: chatpublish.SystemTarget{JoinedAccount: "web-account"}, Text: f.ID, Data: map[string]any{"exit": f.Exit}}, nil
	})
	run := func(caseName, method string, want int) string {
		t.Helper()
		req := request(method)
		req.ID, req.Args, req.Flags = fmt.Sprintf("chat-activity-%s-01", caseName), []string{"web"}, map[string][]string{"test": {caseName}}
		if method == "box.exec" {
			req.Args = append(req.Args, "SENTINEL-argv")
			req.Dash = 1
			req.Payload = []byte("{\"secret\":\"SENTINEL-payload\"}")
		}
		err := invoke(t, s, req, nil, io.Discard, io.Discard)
		var exit *ExitError
		if want == 0 && err != nil || want != 0 && (!errors.As(err, &exit) || exit.Status != want) {
			t.Fatalf("%s returned %v, want exit %d", caseName, err, want)
		}
		return req.ID
	}
	expect := func(id string, status int) {
		t.Helper()
		select {
		case line := <-posted:
			var request struct {
				Op   string
				Text string
				To   map[string]any
				Data struct{ Exit int }
			}
			if err := json.Unmarshal([]byte(line), &request); err != nil {
				t.Fatal(err)
			}
			if request.Op != "system_publish" || request.Text != id || request.Data.Exit != status ||
				len(request.To) != 1 || request.To["joined_account"] != "web-account" {
				t.Fatalf("publish = %s, want %s exit %d with one joined account", line, id, status)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no post for", id)
		}
	}
	first := run("refuse", "box.start", 2)
	expect(first, 2)
	run("interrupted", "box.start", 2)
	run("success", "box.start", 0)
	second := run("exec-fail", "box.exec", 3)
	if err := s.Drain(t.Context()); err != nil {
		t.Fatalf("drain should finish during a pending chat post: %v", err)
	}
	close(ack)
	expect(second, 3)
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no publish receipt")
		}
	}
}

func TestChatActivityFailureRecordedLatePostsOnce(t *testing.T) {
	s := storeServer(t)
	var restore func()
	s.Execute = func(_ context.Context, _ Principal, req Request, _ Streams) (int, error) {
		if req.Args[0] == "late" {
			restore = breakStore(t, s.Receipts.Dir)
		}
		return 2, errors.New("refused")
	}
	posted := make(chan string, 3)
	s.PostChatSystem = func(_ context.Context, post chatpublish.SystemPost) { posted <- post.Text }
	s.StartChatActivity(t.Context(), func(f ChatActivityFailure) (chatpublish.SystemPost, error) {
		return chatpublish.SystemPost{To: chatpublish.SystemTarget{All: true}, Text: f.ID}, nil
	})
	check := func(target string) {
		t.Helper()
		req := request("box.start")
		req.ID += "-" + target
		req.Args = []string{target}
		var exit *ExitError
		if err := invoke(t, s, req, nil, io.Discard, io.Discard); !errors.As(err, &exit) || exit.Status != 2 {
			t.Fatal(err)
		}
		select {
		case id := <-posted:
			if id != req.ID {
				t.Fatalf("post = %q, want %q", id, req.ID)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no post for", req.ID)
		}
	}
	check("late")
	restore()
	if err := s.repairStorage(t.Context()); err != nil {
		t.Fatal(err)
	}
	check("barrier")
}
