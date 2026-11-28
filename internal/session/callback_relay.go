package session

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/leogr/yoloctl/internal/hostintegration"
)

// callbackChecker is the VM-side ownership check (ownerReader on Linux);
// tests substitute a scripted one.
type callbackChecker interface {
	checkListener(bridge, helper boxProcess, port int) ownerReport
	checkConnection(ctx context.Context, rep *ownerReport, port, local int)
}

// bridgeOp is one tagged line from the in-box bridge during a delivery.
type bridgeOp struct {
	Op          string `json:"op"`
	ID          string `json:"id"`
	Conn        int    `json:"conn"`
	Port        int    `json:"port"`
	Local       int    `json:"local"`
	Data        string `json:"data"`
	Kind        string `json:"kind"`
	Status      int    `json:"status"`
	ContentType string `json:"content_type"`
	Location    string `json:"location"`
	TooLarge    bool   `json:"too_large"`
	Reason      string `json:"reason"`
}

// CallbackReply is one piece of the box's answer for the owning view: body
// chunks, then exactly one Done.
type CallbackReply struct {
	// Verified is set on the holder's verdict for ReplyBrowserVerify: "ok"
	// or "refused" (with Reason); the channel stays open after it.
	Verified string
	Body     []byte
	Done     bool
	// Kind is page or outward (delivered), unshown (delivered, its page not
	// shown), unknown (the request may have reached the program) or error
	// (nothing was written to the program).
	Kind        string
	Status      int
	ContentType string
	Location    string // outward redirects only, unchanged
	TooLarge    bool   // delivered; the program's page was too large to show
	Reason      string
}

type callbackFrame struct {
	ID          string `json:"id"`
	Op          string `json:"op"`
	Data        string `json:"data,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Status      int    `json:"status,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Location    string `json:"location,omitempty"`
	TooLarge    bool   `json:"too_large,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

type callbackSubmit struct {
	ID        string `json:"id"`
	Target    string `json:"target"`
	Authority string `json:"authority"`
}

func printableASCII(s string, limit int) bool {
	if len(s) == 0 || len(s) > limit {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r > '~' {
			return false
		}
	}
	return true
}

// bridgeLine handles one line from the in-box bridge. It never waits: an
// open request (which waits for a person) and every ownership check run in
// their own goroutine, so a delivery and another prompt proceed together.
func (h *holder) bridgeLine(line []byte, bridge boxProcess, send func(any) error) error {
	if bytes.Contains(line, []byte(`"op"`)) {
		var op bridgeOp
		if decodeJSON(line, &op) != nil || !validHostID(op.ID) {
			return errors.New("invalid bridge delivery line")
		}
		switch op.Op {
		case "connect":
			go h.callbackVerdict(op, send)
		case "body", "done":
			h.callbackForward(op)
		default:
			return errors.New("unknown bridge delivery line")
		}
		return nil
	}
	var request struct {
		URL string `json:"url"`
		// CallbackPort is the explicit `open-url --callback-port`.
		CallbackPort int         `json:"callback_port"`
		Helper       *boxProcess `json:"helper"`
	}
	if decodeJSON(line, &request) != nil || request.CallbackPort < 0 || request.CallbackPort > 65535 {
		return errors.New("invalid bridge request")
	}
	switch {
	case callbackPort(request.URL, request.CallbackPort) != 0:
		// A page that asks for a browser reply: the explicit port, or the page's own loopback
		// redirect_uri. A new one replaces any earlier approval.
		port := callbackPort(request.URL, request.CallbackPort)
		h.dropCallback("replaced by a newer request")
		go func() {
			verify := func(owner *holderClient, id string) (bool, string) {
				return h.callbackVerify(owner, id, bridge, request.Helper, port)
			}
			out, err := h.openBrowserRequest(request.URL, port, verify)
			result := bridgeResult{Callback: "declined"}
			if err != nil {
				result.Error = err.Error()
			}
			approved := h.callbackDecision(out, bridge, request.Helper, port, err)
			if approved {
				result.Callback, result.Port = "approved", port
			}
			_ = send(result)
			if approved {
				// Only now may a delivery follow, behind the approval line.
				h.callbackApproved(out.id)
			}
		}()
	default:
		go func() {
			var result bridgeResult
			if err := h.openBrowser(request.URL); err != nil {
				result.Error = err.Error()
			}
			_ = send(result)
		}()
	}
	return nil
}

// callbackPort is the port a request offers a browser reply on: the
// explicit --callback-port, else the authorization URL's own loopback
// redirect_uri when it can be received; 0 for an ordinary page.
func callbackPort(url string, flag int) int {
	if flag != 0 {
		return flag
	}
	if intent, err := hostintegration.ParseCallbackIntent(url, 0); err == nil {
		return intent.Port
	}
	return 0
}

// dropCallback ends the pending reply: before delivery nothing was sent; a
// delivery in progress is cancelled in the bridge. Its view hears why: not
// delivered while nothing can have been written, outcome unknown after.
func (h *holder) dropCallback(reason string) { h.endCallbackOf(nil, "", reason) }

// endCallbackOf ends expect (nil: whichever is current) in one step under
// h.mu, so ending an old approval can never end its replacement; kind ""
// decides from where the delivery stands. Notices go out after the lock.
func (h *holder) endCallbackOf(expect *callbackProof, kind, reason string) {
	h.mu.Lock()
	p := h.callback
	if p == nil || (expect != nil && p != expect) {
		h.mu.Unlock()
		return
	}
	h.callback = nil
	p.pending = nil
	send := h.bridgeSend
	written := p.consumed && p.written
	h.mu.Unlock()
	if kind == "" {
		kind = "error"
		if written {
			kind = "unknown"
		}
	}
	if p.consumed && send != nil {
		_ = send(map[string]any{"op": "cancel", "id": p.id})
	}
	h.logf("browser callback relay: port=%d outcome=cancelled (%s)", p.port, reason)
	p.reply(callbackFrame{Op: "done", Kind: kind, Reason: reason})
	p.close()
}

// callbackSubmit takes the owning view's claimed browser request. The
// one-time ID is consumed under the holder lock before anything is written
// to the box; a duplicate, another view, a lapsed or replaced approval
// dispatches nothing.
func (h *holder) callbackSubmit(c *holderClient, payload []byte) error {
	var s callbackSubmit
	if decodeJSON(payload, &s) != nil || !validHostID(s.ID) || !strings.HasPrefix(s.Target, "/") || !printableASCII(s.Target, 8192) {
		return errors.New("invalid browser reply submission")
	}
	h.mu.Lock()
	p, send := h.callback, h.bridgeSend
	ok := p != nil && p.id == s.ID && p.owner == c && !p.consumed && c.ctx.Err() == nil && send != nil &&
		(s.Authority == "127.0.0.1:"+strconv.Itoa(p.port) || s.Authority == "localhost:"+strconv.Itoa(p.port))
	now := ok && p.approved
	if ok {
		p.consumed = true
		if !now {
			// The view may submit before the bridge has the approval line:
			// it goes right after it (callbackApproved), never before.
			p.pending = &s
		}
	}
	h.mu.Unlock()
	if !ok {
		h.logf("browser callback relay: submission refused, nothing sent")
		reply, _ := json.Marshal(callbackFrame{ID: s.ID, Op: "done", Kind: "error", Reason: "no pending browser reply for this window"})
		c.enqueueFrame(frameCallbackReply, reply)
		return nil
	}
	if now {
		h.callbackDeliver(p, send, s)
	}
	return nil
}

// callbackApproved runs once the bridge was sent this approval: from now on
// a submission goes straight to it, and one that waited goes now.
func (h *holder) callbackApproved(id string) {
	h.mu.Lock()
	p, send := h.callback, h.bridgeSend
	var pending *callbackSubmit
	if p != nil && p.id == id {
		p.approved = true
		pending, p.pending = p.pending, nil
	}
	h.mu.Unlock()
	if pending != nil && send != nil {
		h.callbackDeliver(p, send, *pending)
	}
}

func (h *holder) callbackDeliver(p *callbackProof, send func(any) error, s callbackSubmit) {
	if err := send(map[string]any{"op": "deliver", "id": p.id, "port": p.port, "target": s.Target, "authority": s.Authority}); err != nil {
		h.endCallbackOf(p, "", "the box's browser bridge is gone")
	}
}

// callbackCancel ends the view's own pending reply.
func (h *holder) callbackCancel(c *holderClient, id string) {
	h.mu.Lock()
	p := h.callback
	if p == nil || p.owner != c || p.id != id {
		p = nil
	}
	h.mu.Unlock()
	if p != nil {
		// Ends p only: if a newer request replaced it meanwhile, that one stays.
		h.endCallbackOf(p, "", "cancelled in the window")
	}
}

// callbackVerdict checks one bridge connection of the delivery and answers
// ok only when the original caller holds its accepted side.
func (h *holder) callbackVerdict(op bridgeOp, send func(any) error) {
	h.mu.Lock()
	p := h.callback
	ok := p != nil && p.id == op.ID && p.consumed && op.Port == p.port && op.Local > 0 && op.Local <= 65535
	h.mu.Unlock()
	verdict := false
	if ok {
		p.mu.Lock()
		if p.report.pins.caller != nil && p.ctx.Err() == nil {
			p.report.Client, p.report.Accepted = "", ""
			// The one wait for the program to accept keeps the single-wait
			// fail-safe; the view, the session or a cancel ends it sooner.
			ctx, cancel := context.WithTimeout(p.ctx, holderWaitFailSafe)
			p.reader.checkConnection(ctx, &p.report, p.port, op.Local)
			cancel()
			verdict = p.report.Accepted == "ok" && p.ctx.Err() == nil
		}
		if verdict {
			// Under h.mu with endCallback: either this approval is still
			// current and is marked written before the bridge may write, or
			// it ended first and the bridge writes nothing.
			h.mu.Lock()
			if verdict = h.callback == p; verdict {
				p.written = true
			}
			h.mu.Unlock()
		}
		h.logf("%s phase=connection conn=%d", p.report.line(p.port), op.Conn)
		p.mu.Unlock()
	} else {
		h.logf("browser callback check: phase=connection approval=none reads=0")
	}
	_ = send(map[string]any{"op": "verdict", "id": op.ID, "conn": op.Conn, "ok": verdict})
}

// callbackForward passes the box's answer to the owning view. A view that
// cannot take it ends the delivery.
func (h *holder) callbackForward(op bridgeOp) {
	h.mu.Lock()
	p := h.callback
	ok := p != nil && p.id == op.ID && p.consumed
	written := ok && p.written
	if ok && op.Op == "done" {
		h.callback = nil
	}
	h.mu.Unlock()
	if !ok {
		return
	}
	f := callbackFrame{Op: op.Op}
	switch op.Op {
	case "body":
		if raw, err := base64.StdEncoding.DecodeString(op.Data); err != nil || len(raw) == 0 || len(raw) > 8192 {
			// A page is only sent after the program answered.
			h.endCallbackOf(p, "unshown", "the box's answer was malformed")
			return
		}
		f.Data = op.Data
	case "done":
		f.Kind, f.Status, f.TooLarge = op.Kind, op.Status, op.TooLarge
		switch op.Kind {
		case "page":
			if op.Status < 100 || op.Status > 599 || len(op.ContentType) > 256 || strings.IndexFunc(op.ContentType, unicode.IsControl) >= 0 {
				f = callbackFrame{Op: "done", Kind: "unshown", Reason: "the box's answer was malformed"}
			} else {
				f.ContentType = op.ContentType
			}
		case "outward":
			// The browser follows this like any page the box asks to open,
			// so it passes the same rule: an absolute web address without
			// credentials.
			if op.Status < 300 || op.Status > 399 || !printableASCII(op.Location, 8192) || hostintegration.ValidateURL(op.Location) != nil {
				f = callbackFrame{Op: "done", Kind: "unshown", Reason: "the program redirected to an address the browser may not open"}
			} else {
				f.Location = op.Location
			}
		default:
			// The bridge says how far it got: error (nothing written),
			// unknown (written, no answer) or unshown (answered). Anything
			// else after a verified connection cannot be called undelivered.
			kind := op.Kind
			if kind != "error" && kind != "unknown" && kind != "unshown" {
				kind = "error"
				if written {
					kind = "unknown"
				}
			}
			f = callbackFrame{Op: "done", Kind: kind, Reason: safeHostError(errors.New(op.Reason)).Error()}
			if len(f.Reason) > 256 {
				f.Reason = "the reply could not be delivered"
			}
		}
		h.logf("browser callback relay: port=%d outcome=%s", p.port, f.Kind)
		defer p.close()
	}
	if !p.reply(f) && op.Op == "body" {
		h.endCallbackOf(p, "", "the window could not take the answer")
	}
}

// reply sends one frame to the owning view.
func (p *callbackProof) reply(f callbackFrame) bool {
	if p.owner == nil {
		return false
	}
	f.ID = p.id
	payload, _ := json.Marshal(f)
	return p.owner.enqueueFrame(frameCallbackReply, payload)
}

// ExpectCallback registers the channel for request id before the view asks
// to verify it: the verdict, then (after SubmitCallback) the box's answer,
// and any end of the reply (cancel, detach, a replaced approval) arrive on it.
func (c *HostClient) ExpectCallback(id string) (<-chan CallbackReply, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ready || !validHostID(id) || c.callbacks[id] != nil {
		return nil, errors.New("browser reply unavailable or already expected")
	}
	// Chunks are at most 8 KiB of an answer of at most 1 MiB, plus the
	// verdict and Done.
	ch := make(chan CallbackReply, 160)
	c.callbacks[id] = ch
	return ch, nil
}

// SubmitCallback hands the view's claimed browser request for id to the
// holder; the box's answer arrives on the channel (ExpectCallback's, or a
// new one): body chunks, then one Done. It is the view's only way to reach
// the program.
func (c *HostClient) SubmitCallback(id, target, authority string) (<-chan CallbackReply, error) {
	c.mu.Lock()
	if !c.ready {
		c.mu.Unlock()
		return nil, errors.New("browser reply unavailable")
	}
	ch := c.callbacks[id]
	if ch == nil {
		ch = make(chan CallbackReply, 160)
		c.callbacks[id] = ch
	}
	send := c.send
	c.mu.Unlock()
	payload, _ := json.Marshal(callbackSubmit{ID: id, Target: target, Authority: authority})
	if err := send(frameCallbackSubmit, payload); err != nil {
		c.mu.Lock()
		delete(c.callbacks, id)
		c.mu.Unlock()
		return nil, err
	}
	return ch, nil
}

// CancelCallback ends the view's pending or running browser reply.
func (c *HostClient) CancelCallback(id string) error {
	c.mu.Lock()
	ready, send := c.ready, c.send
	c.mu.Unlock()
	if !ready || !validHostID(id) {
		return errors.New("no browser reply to cancel")
	}
	return send(frameCallbackCancel, []byte(id))
}

func (c *HostClient) receiveCallback(p []byte) error {
	var f callbackFrame
	if decodeJSON(p, &f) != nil || !validHostID(f.ID) {
		return errors.New("invalid browser reply frame")
	}
	ch := c.callbacks[f.ID]
	if ch == nil {
		return nil // nothing submitted, or already finished
	}
	r := CallbackReply{}
	switch f.Op {
	case "verified":
		if f.Kind != "ok" && f.Kind != "refused" {
			return errors.New("invalid browser reply verdict")
		}
		r.Verified, r.Reason = f.Kind, f.Reason
	case "body":
		raw, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			return fmt.Errorf("invalid browser reply chunk: %w", err)
		}
		r.Body = raw
	case "done":
		r = CallbackReply{Done: true, Kind: f.Kind, Status: f.Status, ContentType: f.ContentType, Location: f.Location,
			TooLarge: f.TooLarge, Reason: f.Reason}
	default:
		return errors.New("unknown browser reply frame")
	}
	select {
	case ch <- r:
	default:
		r = CallbackReply{Done: true, Kind: "error", Reason: "the window could not take the answer"}
		f.Op = "done"
	}
	if f.Op == "done" {
		delete(c.callbacks, f.ID)
		close(ch)
	}
	return nil
}
