package session

import (
	"bufio"
	"errors"
	"io"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/features"
	"golang.org/x/crypto/ssh"
)

// CodexResumeListener binds one AIRC subscriber to this holder's requested
// saved conversation and its enrolled box's named client.
type CodexResumeListener struct {
	Thread   string
	Wake     string
	Account  string
	StateDir string
}

func (h *holder) runCodexResumeListener(client *ssh.Client, listener CodexResumeListener) {
	const inspect = "check airc status space and follow the installed Codex listener recipe"
	s, err := client.NewSession()
	if err != nil {
		if h.hostCtx.Err() == nil && !errors.Is(err, io.EOF) {
			h.logf("Codex chat listener could not open a sandbox channel: %v; %s", err, inspect)
		}
		return
	}
	defer func() { _ = s.Close() }()
	// Keeping this stdin open (without writing) gives the confined supervisor
	// a lifetime tied to the holder's connection, including on holder loss.
	if _, err := s.StdinPipe(); err != nil {
		return
	}
	out, err := s.StdoutPipe()
	if err != nil {
		return
	}
	if err := s.Start(shellJoin([]string{features.AgentNewSessionListener, "codex-resume",
		listener.StateDir, listener.Account, listener.Wake, listener.Thread})); err != nil {
		if h.hostCtx.Err() == nil && !errors.Is(err, io.EOF) {
			h.logf("Codex chat listener could not start: %v; %s", err, inspect)
		}
		return
	}
	// The helper's only output is a pending batch UUID. Never log shell output
	// or AIRC diagnostics, which can include content from the box or chat.
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 128), 128)
	var pending string
	if scanner.Scan() && agentprofile.ValidSessionID(agentprofile.SessionIDFormatUUID, scanner.Text()) {
		pending = scanner.Text()
	}
	_, _ = io.Copy(io.Discard, out)

	var status *ssh.ExitError
	if err := s.Wait(); !errors.As(err, &status) || h.hostCtx.Err() != nil {
		return
	}
	switch status.ExitStatus() {
	case 10:
		h.logf("Codex chat listener skipped: the named client already has a waiter or delivery consumer")
	case 11:
		h.logf("Codex chat listener skipped: the named client is not connected as this box's enrollment; %s", inspect)
	case 14:
		if pending != "" {
			h.logf("Codex chat listener found a pending batch. Run airc status space first. Leave any active consumer alone. If the batch is still pending after the consumer ends, run airc deliveries space --show %s and inspect the saved thread's queue before resolving it or arming again", pending)
			return
		}
		fallthrough
	default:
		h.logf("Codex chat listener unavailable (status %d); %s", status.ExitStatus(), inspect)
	}
}
