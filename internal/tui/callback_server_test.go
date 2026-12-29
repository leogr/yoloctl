package tui

import (
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/session"
)

type fakeCallbackHost struct {
	mu        sync.Mutex
	submitted []string // target and authority, per submission
	cancelled int
	replies   chan session.CallbackReply
}

func (f *fakeCallbackHost) SubmitCallback(id, target, authority string) (<-chan session.CallbackReply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.submitted = append(f.submitted, target+" "+authority)
	return f.replies, nil
}

func (f *fakeCallbackHost) CancelCallback(string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelled++
	return nil
}

func (f *fakeCallbackHost) submissions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.submitted...)
}

type callbackTestListener struct {
	net.Listener
	once   sync.Once
	closed chan struct{}
}

func (l *callbackTestListener) Close() error {
	err := l.Listener.Close()
	if err == nil {
		l.once.Do(func() { close(l.closed) })
	}
	return err
}

// startTestCallback binds a free loopback port and serves an AWS-shaped
// intent on it; launched marks the page as opened.
func startTestCallback(t *testing.T, launched bool) (*callbackServer, *fakeCallbackHost, string) {
	t.Helper()
	listener, err := bindCallback(0)
	if err != nil {
		t.Fatal(err)
	}
	ln := &callbackTestListener{Listener: listener, closed: make(chan struct{})}
	port := ln.Addr().(*net.TCPAddr).Port
	intent := hostintegration.CallbackIntent{Host: "127.0.0.1", Port: port, Path: "/oauth/callback", State: "s", HasState: true}
	host := &fakeCallbackHost{replies: make(chan session.CallbackReply, 16)}
	s := newCallbackServer("0123456789abcdefg", "gh", intent, host, host.replies, ln)
	if launched {
		s.markLaunched()
	}
	t.Cleanup(func() { s.stop(callbackOutcome{kind: "cancelled"}) })
	return s, host, "http://127.0.0.1:" + strconv.Itoa(port)
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 5 * time.Second}

func get(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	resp, err := noRedirect.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func waitSubmit(t *testing.T, host *fakeCallbackHost, n int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for len(host.submissions()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("%d submissions, want %d", len(host.submissions()), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestCallbackServerDeliversTheMatchingReplyOnce(t *testing.T) {
	s, host, base := startTestCallback(t, true)
	// Another browser reply's reply never reaches the box and the listener waits.
	if resp, body := get(t, base+"/oauth/callback?code=c&state=late"); resp.StatusCode != 400 || !strings.Contains(body, "nothing was sent to box gh") || len(host.submissions()) != 0 {
		t.Fatalf("mismatch: %d %q %v", resp.StatusCode, body, host.submissions())
	}
	// An idle preconnection cannot hold the reply.
	idle, err := net.Dial("tcp4", strings.TrimPrefix(base, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = idle.Close() }()
	result := make(chan string, 1)
	go func() {
		resp, body := get(t, base+"/oauth/callback?code=c&state=s")
		result <- strconv.Itoa(resp.StatusCode) + " " + resp.Header.Get("Cache-Control") + " " + body
	}()
	waitSubmit(t, host, 1)
	if got := host.submissions()[0]; got != "/oauth/callback?code=c&state=s "+strings.TrimPrefix(base, "http://") {
		t.Fatalf("submitted %q", got)
	}
	host.replies <- session.CallbackReply{Body: []byte("signed in")}
	host.replies <- session.CallbackReply{Done: true, Kind: "page", Status: 200, ContentType: "text/html"}
	if got := <-result; got != "200 no-store signed in" {
		t.Fatalf("answer %q", got)
	}
	if o := <-s.done; o.kind != "delivered" {
		t.Fatalf("outcome %+v", o)
	}
	// The idle connection was closed, and the port is free again.
	_ = idle.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := idle.Read(make([]byte, 1)); err == nil {
		t.Fatal("idle preconnection kept open")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		again, err := bindCallback(s.intent.Port)
		if err == nil {
			_ = again.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("port not released: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCallbackServerEarlyRequestWaitsForLaunch(t *testing.T) {
	s, host, base := startTestCallback(t, false)
	result := make(chan int, 1)
	go func() {
		resp, _ := get(t, base+"/oauth/callback?code=c&state=s")
		result <- resp.StatusCode
	}()
	time.Sleep(100 * time.Millisecond)
	if len(host.submissions()) != 0 {
		t.Fatal("submitted before the page was opened")
	}
	s.markLaunched()
	waitSubmit(t, host, 1)
	host.replies <- session.CallbackReply{Done: true, Kind: "outward", Status: 302, Location: "https://idp.example/done"}
	if code := <-result; code != 302 {
		t.Fatalf("status %d", code)
	}
}

func TestCallbackServerOutcomes(t *testing.T) {
	t.Run("outward redirect", func(t *testing.T) {
		_, host, base := startTestCallback(t, true)
		done := make(chan *http.Response, 1)
		go func() { resp, _ := get(t, base+"/oauth/callback?error=access_denied&state=s"); done <- resp }()
		waitSubmit(t, host, 1)
		host.replies <- session.CallbackReply{Done: true, Kind: "outward", Status: 302, Location: "https://idp.example/done"}
		if resp := <-done; resp.StatusCode != 302 || resp.Header.Get("Location") != "https://idp.example/done" {
			t.Fatalf("%d %q", resp.StatusCode, resp.Header.Get("Location"))
		}
	})
	t.Run("page too large", func(t *testing.T) {
		s, host, base := startTestCallback(t, true)
		done := make(chan string, 1)
		go func() { _, body := get(t, base+"/oauth/callback?code=c&state=s"); done <- body }()
		waitSubmit(t, host, 1)
		host.replies <- session.CallbackReply{Done: true, Kind: "page", Status: 200, TooLarge: true}
		if body := <-done; !strings.Contains(body, "too large to show") {
			t.Fatalf("%q", body)
		}
		if o := <-s.done; o.kind != "too-large" {
			t.Fatalf("%+v", o)
		}
	})
	t.Run("window detached before the browser came back", func(t *testing.T) {
		s, host, _ := startTestCallback(t, true)
		close(host.replies)
		if o := <-s.done; o.kind != "detached" {
			t.Fatalf("%+v", o)
		}
		// The outcome is published before Close. A new dial could also
		// reach a different listener that has reused this port.
		select {
		case <-s.ln.(*callbackTestListener).closed:
		case <-time.After(3 * time.Second):
			t.Fatal("listener kept after detach")
		}
	})
	t.Run("cancel", func(t *testing.T) {
		s, host, _ := startTestCallback(t, true)
		s.cancel()
		if o := <-s.done; o.kind != "cancelled" || host.cancelled != 1 {
			t.Fatalf("%+v %d", o, host.cancelled)
		}
	})
	t.Run("informational status: delivered, its page not shown", func(t *testing.T) {
		s, host, base := startTestCallback(t, true)
		done := make(chan int, 1)
		go func() { resp, _ := get(t, base+"/oauth/callback?code=c&state=s"); done <- resp.StatusCode }()
		waitSubmit(t, host, 1)
		host.replies <- session.CallbackReply{Done: true, Kind: "page", Status: 101}
		// The program answered: delivered, its page not shown, and 101 is
		// never passed to the browser.
		if code := <-done; code != 200 {
			t.Fatalf("status %d", code)
		}
		if o := <-s.done; o.kind != "unshown" {
			t.Fatalf("%+v", o)
		}
	})
	t.Run("answer lost after delivery: outcome unknown", func(t *testing.T) {
		s, host, base := startTestCallback(t, true)
		done := make(chan string, 1)
		go func() {
			resp, body := get(t, base+"/oauth/callback?code=c&state=s")
			done <- strconv.Itoa(resp.StatusCode) + " " + body
		}()
		waitSubmit(t, host, 1)
		host.replies <- session.CallbackReply{Done: true, Kind: "unknown", Reason: "the program's answer could not be read"}
		if got := <-done; !strings.HasPrefix(got, "502 ") || !strings.Contains(got, "may have received the reply") || strings.Contains(got, "couldn't be delivered") {
			t.Fatalf("%q", got)
		}
		if o := <-s.done; o.kind != "unknown" || o.reason != "the program's answer could not be read" {
			t.Fatalf("%+v", o)
		}
	})
	t.Run("delivered, its page not shown", func(t *testing.T) {
		s, host, base := startTestCallback(t, true)
		done := make(chan string, 1)
		go func() { _, body := get(t, base+"/oauth/callback?code=c&state=s"); done <- body }()
		waitSubmit(t, host, 1)
		host.replies <- session.CallbackReply{Done: true, Kind: "unshown", Reason: "the program redirected in a loop"}
		if body := <-done; !strings.Contains(body, "The reply reached box gh") {
			t.Fatalf("%q", body)
		}
		if o := <-s.done; o.kind != "unshown" {
			t.Fatalf("%+v", o)
		}
	})
	t.Run("window stops waiting after the request went to the box", func(t *testing.T) {
		s, host, base := startTestCallback(t, true)
		done := make(chan string, 1)
		go func() { _, body := get(t, base+"/oauth/callback?code=c&state=s"); done <- body }()
		waitSubmit(t, host, 1)
		close(host.replies)
		if body := <-done; !strings.Contains(body, "may have received the reply") {
			t.Fatalf("%q", body)
		}
		if o := <-s.done; o.kind != "unknown" {
			t.Fatalf("%+v", o)
		}
	})
	t.Run("cancel after the request went to the box: outcome unknown, not sent again", func(t *testing.T) {
		s, host, base := startTestCallback(t, true)
		go func() {
			if resp, err := noRedirect.Get(base + "/oauth/callback?code=c&state=s"); err == nil {
				_ = resp.Body.Close()
			}
		}()
		waitSubmit(t, host, 1)
		s.cancel()
		if o := <-s.done; o.kind != "unknown" || host.cancelled != 1 || len(host.submissions()) != 1 {
			t.Fatalf("%+v cancelled=%d submissions=%d", o, host.cancelled, len(host.submissions()))
		}
	})
	t.Run("port busy", func(t *testing.T) {
		held, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = held.Close() }()
		port := held.Addr().(*net.TCPAddr).Port
		if _, err := bindCallback(port); err == nil || err.Error() != "Port "+strconv.Itoa(port)+" is in use on this computer. No page was opened." {
			t.Fatalf("%v", err)
		}
	})
}
