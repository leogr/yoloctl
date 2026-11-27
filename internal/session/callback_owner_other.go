//go:build !linux

package session

import "context"

// The holder runs in a Linux VM; elsewhere the callback check is unavailable.
type ownerReader struct{ run RunIdentity }

func newOwnerReader(run RunIdentity) *ownerReader { return &ownerReader{run: run} }

func (r *ownerReader) checkListener(bridge, helper boxProcess, port int) ownerReport {
	return ownerReport{Run: "unavailable"}
}

func (r *ownerReader) checkConnection(ctx context.Context, rep *ownerReport, port, local int) {
	rep.Client, rep.Accepted = "unavailable", "unavailable"
}
