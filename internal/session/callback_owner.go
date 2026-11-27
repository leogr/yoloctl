package session

import (
	"context"
	"errors"
	"fmt"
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

// callbackProof is one approved reply check, owned by the bridge reader. It
// belongs to the view that chose Receive and lapses with that view, with the
// session, when a newer request replaces it, or on use; no clock ends it.
type callbackProof struct {
	port   int
	reader *ownerReader
	report ownerReport
	owner  *holderClient
}

func (p *callbackProof) close() {
	if p != nil {
		p.report.pins.close()
	}
}

// callbackDecision logs the person's choice. Only Receive makes the holder
// read the run's processes: no view, a failed open, Open only and Cancel
// make zero reads.
func (h *holder) callbackDecision(owner *holderClient, bridge boxProcess, helper *boxProcess, port int, receive bool, err error) *callbackProof {
	decision := "receive"
	switch {
	case errors.Is(err, errNoBrowserView):
		decision = "no-view"
	case err != nil:
		decision = "not-opened"
	case !receive:
		decision = "open-only"
	}
	if decision != "receive" {
		h.logf("browser callback decision: port=%d decision=%s reads=0", port, decision)
		return nil
	}
	// The approval lives with the view that gave it: a view that is already
	// gone approves no read.
	if owner == nil || owner.ctx.Err() != nil || h.hostCtx.Err() != nil {
		h.logf("browser callback decision: port=%d decision=receive approval=lapsed reads=0", port)
		return nil
	}
	p := &callbackProof{port: port, reader: newCallbackReader(h.run), owner: owner}
	if helper == nil {
		p.report = ownerReport{Run: "unavailable", Helper: "unavailable"}
	} else {
		p.report = p.reader.checkListener(bridge, *helper, port)
	}
	h.logf("browser callback decision: port=%d decision=receive", port)
	h.logf("%s phase=listener", p.report.line(port))
	return p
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
		ctx, cancel := context.WithTimeout(p.owner.ctx, holderWaitFailSafe)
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

// newCallbackReader is replaced by tests that count reads.
var newCallbackReader = newOwnerReader
