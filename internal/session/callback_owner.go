package session

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// boxProcess is a process as the bridge sees it inside the box.
type boxProcess struct {
	PID   int    `json:"pid"`
	Start uint64 `json:"start"`
}

// ownerReport records each read separately. Values: ok, mismatch, refused
// (permission denied), absent, ambiguous, inconclusive, gone (the caller
// exited or was replaced), replaced, timeout, error, unavailable.
type ownerReport struct {
	Run, Bridge, Helper, Caller, NetNS, Table, Files, Listen string
	Client, Accepted                                         string
	Start                                                    string // the box's and the VM's start times: match, or not compared
	Levels                                                   int    // NSpid levels of the helper
	pins                                                     pinnedProcesses
}

type procEntry struct {
	pid   int
	ppid  int
	tick  uint64
	nspid []int
}

// line is the holder's log line for one checked request: each read's
// outcome, never the URL.
func (r ownerReport) line(port int) string {
	v := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	return fmt.Sprintf("browser callback check: port=%d run=%s bridge=%s helper=%s caller=%s netns=%s table=%s files=%s listen=%s client=%s accepted=%s start=%s nspid_levels=%d",
		port, v(r.Run), v(r.Bridge), v(r.Helper), v(r.Caller), v(r.NetNS), v(r.Table), v(r.Files), v(r.Listen), v(r.Client), v(r.Accepted), v(r.Start), r.Levels)
}

// bridgeResult answers one bridge line: an error, the approval of one reply
// check, or the verdict on the bridge's zero-byte connection.
type bridgeResult struct {
	Error    string `json:"error,omitempty"`
	Callback string `json:"callback,omitempty"`
	Verdict  string `json:"verdict,omitempty"`
}

// callbackProof is the one approved sign-in reply of a holder (h.callback,
// under h.mu). It belongs to the view that chose Receive and lapses with that
// view, with the session, when a newer request replaces it, or on use; no
// clock ends it. Its pinned processes stay open across redirect hops.
type callbackProof struct {
	id       string
	port     int
	reader   callbackChecker
	owner    *holderClient
	consumed bool // the view's request was dispatched (one time only)

	ctx    context.Context // ends every check of this reply
	cancel context.CancelFunc
	stop   func() bool // releases the view watch

	mu     sync.Mutex // one check at a time; guards report
	report ownerReport
}

func (p *callbackProof) close() {
	if p == nil {
		return
	}
	if p.cancel != nil {
		p.cancel()
	}
	if p.stop != nil {
		p.stop()
	}
	// A running check ends with the cancelled context; close the pins
	// after it, without making the caller wait.
	go func() {
		p.mu.Lock()
		p.report.pins.close()
		p.mu.Unlock()
	}()
}

// callbackDecision logs the person's choice and keeps the approval. Only
// Receive makes the holder read the run's processes: no view, a failed open,
// Open only and Cancel make zero reads.
func (h *holder) callbackDecision(out browserOutcome, bridge boxProcess, helper *boxProcess, port int, err error) bool {
	decision := "receive"
	switch {
	case errors.Is(err, errNoBrowserView):
		decision = "no-view"
	case err != nil:
		decision = "not-opened"
	case !out.receive:
		decision = "open-only"
	}
	if decision != "receive" {
		h.logf("browser callback decision: port=%d decision=%s reads=0", port, decision)
		return false
	}
	// The approval lives with the view that gave it: a view that is already
	// gone approves no read.
	owner := out.owner
	if owner == nil || owner.ctx.Err() != nil || h.hostCtx.Err() != nil {
		h.logf("browser callback decision: port=%d decision=receive approval=lapsed reads=0", port)
		return false
	}
	p := &callbackProof{id: out.id, port: port, reader: newCallbackReader(h.run), owner: owner}
	p.ctx, p.cancel = context.WithCancel(owner.ctx)
	if helper == nil {
		p.report = ownerReport{Run: "unavailable", Helper: "unavailable"}
	} else {
		p.report = p.reader.checkListener(bridge, *helper, port)
	}
	h.logf("browser callback decision: port=%d decision=receive", port)
	h.logf("%s phase=listener", p.report.line(port))
	h.mu.Lock()
	previous := h.callback
	h.callback = p
	h.mu.Unlock()
	previous.close()
	stopView := context.AfterFunc(owner.ctx, func() {
		h.mu.Lock()
		mine := h.callback == p
		h.mu.Unlock()
		if mine {
			h.dropCallback("the window closed")
		}
	})
	stopHost := context.AfterFunc(h.hostCtx, p.cancel)
	p.stop = func() bool { return stopView() && stopHost() }
	return true
}

// callbackConnection checks the bridge's zero-byte connection from local to
// port for the approved request, and returns the accepted-socket verdict.
// Without the approving view, after its deadline or for another port it reads
// nothing.
func (h *holder) callbackConnection(p *callbackProof, port, local int) string {
	defer p.close()
	if p == nil || p.port != port || local < 0 || local > 65535 {
		h.logf("browser callback check: port=%d phase=connection approval=none reads=0", port)
		return "unexpected"
	}
	if p.owner == nil || p.owner.ctx.Err() != nil || h.hostCtx.Err() != nil {
		h.logf("browser callback check: port=%d phase=connection approval=lapsed reads=0", port)
		return "lapsed"
	}
	if p.report.pins.caller != nil {
		// The one wait for the program to accept keeps the single-wait
		// fail-safe; the view or the session ending cancels it sooner.
		ctx, cancel := context.WithTimeout(p.ctx, holderWaitFailSafe)
		stop := context.AfterFunc(h.hostCtx, cancel)
		p.reader.checkConnection(ctx, &p.report, port, local)
		stop()
		cancel()
	}
	// No success is reported for a view that went away during the check.
	if p.report.Accepted == "ok" && (p.owner.ctx.Err() != nil || h.hostCtx.Err() != nil) {
		p.report.Accepted = "lapsed"
	}
	h.logf("%s phase=connection", p.report.line(port))
	if p.report.Accepted == "" {
		return "unverified"
	}
	return p.report.Accepted
}

// newCallbackReader is replaced by tests that count or script reads.
var newCallbackReader = func(run RunIdentity) callbackChecker { return newOwnerReader(run) }
