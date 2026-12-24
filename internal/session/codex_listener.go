package session

import (
	"errors"
	"io"
	"time"

	"github.com/leogr/yoloctl/internal/features"
	"golang.org/x/crypto/ssh"
)

const (
	// codexClientUnread is the helper's status when it could not read the
	// client's status. It has started no subscriber then.
	codexClientUnread    = 12
	inspectCodexListener = "check airc status space and follow the installed Codex listener recipe"
)

// codexListenerWait limits how long a silent client is asked again; tests
// shorten it.
var codexListenerWait = 2 * time.Minute

// CodexResumeListener binds one AIRC subscriber to this holder's requested
// saved conversation and its enrolled box's named client.
type CodexResumeListener struct {
	Thread   string
	Wake     string
	Account  string
	StateDir string
}

func (h *holder) runCodexResumeListener(client *ssh.Client, listener CodexResumeListener) {
	until := time.Now().Add(codexListenerWait)
	status := h.startCodexResumeListener(client, listener)
	// On a busy machine the client can miss its own short limit. Nobody else
	// starts this listener, so the holder asks again within its wait.
	for status == codexClientUnread && time.Now().Before(until) {
		select {
		case <-h.hostCtx.Done():
			return
		case <-time.After(time.Second):
		}
		status = h.startCodexResumeListener(client, listener)
	}
	switch status {
	case 0:
	case 10:
		h.logf("Codex chat listener skipped: the named client already has a waiter or delivery consumer")
	case 11:
		h.logf("Codex chat listener skipped: the named client is not connected as this box's enrollment; %s", inspectCodexListener)
	default:
		h.logf("Codex chat listener unavailable (status %d); %s", status, inspectCodexListener)
	}
}

// startCodexResumeListener runs the helper once and returns its failed exit
// status. Zero leaves nothing to report.
func (h *holder) startCodexResumeListener(client *ssh.Client, listener CodexResumeListener) int {
	s, err := client.NewSession()
	if err != nil {
		if h.hostCtx.Err() == nil && !errors.Is(err, io.EOF) {
			h.logf("Codex chat listener could not open a sandbox channel: %v; %s", err, inspectCodexListener)
		}
		return 0
	}
	defer func() { _ = s.Close() }()
	// Keeping this stdin open (without writing) gives the confined supervisor
	// a lifetime tied to the holder's connection, including on holder loss.
	if _, err := s.StdinPipe(); err != nil {
		return 0
	}
	// Both output streams are discarded: shell output and AIRC diagnostics
	// can include content from the box or chat.
	if err := s.Start(shellJoin([]string{features.AgentNewSessionListener, "codex-resume",
		listener.StateDir, listener.Account, listener.Wake, listener.Thread})); err != nil {
		if h.hostCtx.Err() == nil && !errors.Is(err, io.EOF) {
			h.logf("Codex chat listener could not start: %v; %s", err, inspectCodexListener)
		}
		return 0
	}
	var exit *ssh.ExitError
	if err := s.Wait(); !errors.As(err, &exit) || h.hostCtx.Err() != nil {
		return 0
	}
	return exit.ExitStatus()
}
