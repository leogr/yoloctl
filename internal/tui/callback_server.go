package tui

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/session"
)

// callbackHost is the part of the view's HostClient the listener uses.
type callbackHost interface {
	SubmitCallback(id, target, authority string) (<-chan session.CallbackReply, error)
	CancelCallback(id string) error
}

// callbackOutcome is how one waiting browser reply ended, for the window's notice.
type callbackOutcome struct {
	kind   string // delivered, too-large, unshown, unknown, refused, cancelled, detached
	reason string
}

// callbackServer is the host's one-shot listener on 127.0.0.1:P for one
// approved browser reply. The first request that MatchCallback accepts
// claims it: the listener and every other connection close, the request
// goes to the box through the holder, and the box's answer is written back
// on that same connection. Every other request gets a short page and
// nothing is sent to the box.
type callbackServer struct {
	id      string
	box     string
	intent  hostintegration.CallbackIntent
	host    callbackHost
	replies <-chan session.CallbackReply
	ln      net.Listener
	srv     *http.Server

	launched chan struct{} // closed once the page was opened: early requests wait
	stopped  chan struct{} // closed when the browser reply ends for any reason
	claimed  atomic.Bool
	// submitted: the request went to the holder, so the program may have
	// received it; an end after that is never reported as not delivered.
	submitted atomic.Bool
	inbox     chan session.CallbackReply
	done      chan callbackOutcome // exactly one outcome

	mu      sync.Mutex
	conns   map[net.Conn]struct{}
	once    sync.Once
	outcome sync.Once
}

type callbackConnKey struct{}

// bindCallback binds the host side before the opener runs: a failed bind
// opens no page.
func bindCallback(port int) (net.Listener, error) {
	ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	switch {
	case err == nil:
		return ln, nil
	case errors.Is(err, syscall.EADDRINUSE):
		return nil, fmt.Errorf("Port %d is in use on this computer. No page was opened.", port) //nolint:staticcheck // shown to the person as written
	case errors.Is(err, syscall.EACCES):
		return nil, fmt.Errorf("Port %d may not be used on this computer (permission denied). No page was opened.", port) //nolint:staticcheck // shown to the person as written
	}
	return nil, fmt.Errorf("Port %d could not be opened on this computer. No page was opened.", port) //nolint:staticcheck // shown to the person as written
}

func newCallbackServer(id, box string, intent hostintegration.CallbackIntent, host callbackHost, replies <-chan session.CallbackReply, ln net.Listener) *callbackServer {
	s := &callbackServer{id: id, box: box, intent: intent, host: host, replies: replies, ln: ln,
		launched: make(chan struct{}), stopped: make(chan struct{}), inbox: make(chan session.CallbackReply, 160),
		done: make(chan callbackOutcome, 1), conns: make(map[net.Conn]struct{})}
	s.srv = &http.Server{Handler: s, MaxHeaderBytes: 16 << 10,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, callbackConnKey{}, c)
		},
		ConnState: s.track}
	s.srv.SetKeepAlivesEnabled(false)
	go func() { _ = s.srv.Serve(ln) }()
	go s.pump()
	return s
}

// markLaunched lets a request that arrived while the opener ran proceed.
func (s *callbackServer) markLaunched() { close(s.launched) }

// pump owns the reply channel: before a claim, an end of the reply (the
// view detached, the approval was replaced or cancelled) stops the
// listener; after it, replies go to the claimed request.
func (s *callbackServer) pump() {
	for {
		select {
		case r, ok := <-s.replies:
			if !ok {
				if s.submitted.Load() {
					// The request went to the box: its handler answers the
					// browser with the outcome unknown.
					close(s.inbox)
					return
				}
				s.stop(callbackOutcome{kind: "detached"})
				close(s.inbox)
				return
			}
			if r.Done && !s.claimed.Load() {
				s.stop(callbackOutcome{kind: "cancelled", reason: r.Reason})
				return
			}
			if r.Verified != "" {
				continue
			}
			s.inbox <- r
			if r.Done {
				return
			}
		case <-s.stopped:
			return
		}
	}
}

func (s *callbackServer) track(c net.Conn, state http.ConnState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch state {
	case http.StateNew:
		s.conns[c] = struct{}{}
	case http.StateClosed, http.StateHijacked:
		delete(s.conns, c)
	}
}

// closeOthers ends every connection but the claimed one: an idle or slow
// preconnection never holds the reply.
func (s *callbackServer) closeOthers(keep net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		if c != keep {
			_ = c.Close()
		}
	}
}

// stop ends the browser reply from outside a request (Cancel, the view gone):
// the listener and every connection close.
func (s *callbackServer) stop(o callbackOutcome) {
	s.finish(o)
	s.end()
	_ = s.srv.Close()
}

// complete ends the browser reply after its claimed request was answered: the
// listener is already closed and the answered connection closes itself
// (no keep-alive) once its response is written.
func (s *callbackServer) complete(o callbackOutcome) {
	s.finish(o)
	s.end()
}

func (s *callbackServer) end() {
	s.once.Do(func() {
		close(s.stopped)
		_ = s.ln.Close()
	})
}

func (s *callbackServer) finish(o callbackOutcome) {
	s.outcome.Do(func() { s.done <- o })
}

// cancel is the person's Cancel: the holder ends the reply and the
// listener closes. Once the request went to the box, its outcome is
// unknown.
func (s *callbackServer) cancel() {
	_ = s.host.CancelCallback(s.id)
	if s.submitted.Load() {
		s.stop(callbackOutcome{kind: "unknown", reason: "cancelled while it was being delivered"})
		return
	}
	s.stop(callbackOutcome{kind: "cancelled"})
}

// unshownPage is the browser's page when the program has the reply but its
// page cannot be shown.
func (s *callbackServer) unshownPage(w http.ResponseWriter) {
	s.page(w, http.StatusOK, fmt.Sprintf("The reply reached box %s; the program's page could not be shown. You can close this tab.", s.box))
}

// unknownPage is the browser's page when the program may have received the
// reply but its answer never came back.
func (s *callbackServer) unknownPage(w http.ResponseWriter) {
	s.page(w, http.StatusBadGateway, fmt.Sprintf("The program in box %s may have received the reply, but its answer could not be read. You can close this tab.", s.box))
}

func (s *callbackServer) page(w http.ResponseWriter, status int, text string) {
	body := fmt.Sprintf("<!doctype html><title>yoloctl</title><p>%s</p>\n", html.EscapeString(text))
	writeAnswer(w, status, hostintegration.CallbackResponseHeader(status, http.Header{"Content-Type": {"text/html; charset=utf-8"}}), []byte(body))
}

// writeAnswer writes a complete response with its length, so nothing is cut
// when the connection closes after it.
func writeAnswer(w http.ResponseWriter, status int, header http.Header, body []byte) {
	for k, v := range header {
		w.Header()[k] = v
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (s *callbackServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := hostintegration.MatchCallback(r, s.intent); err != nil {
		s.page(w, http.StatusBadRequest, fmt.Sprintf("This request doesn't belong to the reply waiting here; nothing was sent to box %s.", s.box))
		return
	}
	if !s.claimed.CompareAndSwap(false, true) {
		s.page(w, http.StatusConflict, "This page has already received its reply.")
		return
	}
	// One request only: nobody else can connect or keep a connection.
	_ = s.ln.Close()
	keep, _ := r.Context().Value(callbackConnKey{}).(net.Conn)
	s.closeOthers(keep)
	select {
	case <-s.launched:
	case <-s.stopped:
		s.page(w, http.StatusBadGateway, "The wait ended before the reply could be delivered.")
		return
	}
	s.submitted.Store(true) // before the frame: a racing Cancel errs on unknown
	if _, err := s.host.SubmitCallback(s.id, r.URL.RequestURI(), r.Host); err != nil {
		s.submitted.Store(false) // the frame was not sent
		s.page(w, http.StatusBadGateway, fmt.Sprintf("The reply couldn't be delivered to box %s. You can close this tab.", s.box))
		s.complete(callbackOutcome{kind: "refused", reason: err.Error()})
		return
	}
	var body []byte
	for {
		var reply session.CallbackReply
		var ok bool
		select {
		case reply, ok = <-s.inbox:
		case <-s.stopped:
			ok = false
		case <-r.Context().Done():
			// The browser went away: the reply may still reach the box.
			_ = s.host.CancelCallback(s.id)
			s.complete(callbackOutcome{kind: "unknown", reason: "the browser closed the connection while it was being delivered"})
			return
		}
		if !ok {
			// The request already went to the box: never "not delivered".
			s.unknownPage(w)
			s.complete(callbackOutcome{kind: "unknown", reason: "this window stopped waiting while it was being delivered"})
			return
		}
		if !reply.Done {
			body = append(body, reply.Body...)
			continue
		}
		s.respond(w, reply, body)
		return
	}
}

func (s *callbackServer) respond(w http.ResponseWriter, reply session.CallbackReply, body []byte) {
	switch {
	case reply.Kind == "page" && reply.TooLarge:
		s.page(w, http.StatusOK, "Delivered; the program's page was too large to show. You can close this tab.")
		s.complete(callbackOutcome{kind: "too-large"})
	case reply.Kind == "page" && reply.Status < 200:
		// The program answered, so it has the reply; an informational
		// status is never passed on (it would leave the browser waiting).
		s.unshownPage(w)
		s.complete(callbackOutcome{kind: "unshown", reason: "the program answered with an unusable status"})
	case reply.Kind == "page":
		writeAnswer(w, reply.Status, hostintegration.CallbackResponseHeader(reply.Status, http.Header{"Content-Type": {reply.ContentType}}), body)
		s.complete(callbackOutcome{kind: "delivered"})
	case reply.Kind == "outward":
		writeAnswer(w, reply.Status, hostintegration.CallbackResponseHeader(reply.Status, http.Header{"Location": {reply.Location}}), nil)
		s.complete(callbackOutcome{kind: "delivered"})
	case reply.Kind == "unshown":
		s.unshownPage(w)
		s.complete(callbackOutcome{kind: "unshown", reason: reply.Reason})
	case reply.Kind == "unknown":
		s.unknownPage(w)
		s.complete(callbackOutcome{kind: "unknown", reason: reply.Reason})
	default:
		s.page(w, http.StatusBadGateway, fmt.Sprintf("The reply couldn't be delivered to box %s. You can close this tab.", s.box))
		s.complete(callbackOutcome{kind: "refused", reason: reply.Reason})
	}
}
