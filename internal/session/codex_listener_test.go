package session

import (
	"fmt"
	"io"
	"slices"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestHolderStartsOneCodexListenerAndKeepsAttachUsable(t *testing.T) {
	opts, _ := testPaths(t)
	opts.CodexListener = &CodexResumeListener{
		Thread:   "7c9e6679-7425-40de-944b-e07fc1f90ae7",
		Wake:     "messages",
		Account:  "mfixture",
		StateDir: "/var/lib/yoloctl/box-data/airc",
	}
	unit, err := holderUnitArgs(UnitSpec{Agentbox: opts.Agentbox, Argv: opts.Argv, CodexListener: opts.CodexListener})
	if err != nil {
		t.Fatal(err)
	}
	at := slices.Index(unit, "--codex-resume-listener")
	if at < 0 || !slices.Contains(unit[at+1:], "--") {
		t.Fatalf("listener did not reach private holder arguments: %q", unit)
	}
	fs := startFakeSandbox(t, opts.SSHSocket)
	requested := make(chan struct{})
	fs.mu.Lock()
	fs.later = func() { close(requested) }
	fs.mu.Unlock()

	res := runHolderAsync(t.Context(), opts)
	first := attachWhenReady(t, opts.AttachSocket)
	second := attachWhenReady(t, opts.AttachSocket)
	select {
	case <-requested:
	case <-time.After(pipeReadFailSafe):
		t.Fatal("holder did not request its listener")
	}
	fs.mu.Lock()
	execs := slices.Clone(fs.execs)
	fs.mu.Unlock()
	want := "'/usr/local/libexec/yoloctl/agent-clear-listener' 'codex-resume' '/var/lib/yoloctl/box-data/airc' 'mfixture' 'messages' '7c9e6679-7425-40de-944b-e07fc1f90ae7'"
	if len(execs) != 2 || execs[1] != want {
		t.Fatalf("exec commands = %q", execs)
	}
	fs.emit("terminal works")
	waitFor(t, "both clients receive agent output", func() bool {
		return first.output() == "terminal works" && second.output() == "terminal works"
	})
	fs.exit(0)
	for _, a := range []*attachClient{first, second} {
		if err := a.wait(t); err != nil && err != io.EOF {
			t.Fatal(err)
		}
	}
	select {
	case <-res:
	case <-time.After(pipeReadFailSafe):
		t.Fatal("optional listener prevented the holder from exiting")
	}
	select {
	case <-fs.connClosed:
	case <-time.After(pipeReadFailSafe):
		t.Fatal("holder left the shared sandbox connection open")
	}
}

func TestCodexListenerPendingDiagnosticChecksConsumerFirst(t *testing.T) {
	const pending = "7e9f4b0d-505d-497b-8547-86c2f887dca6"
	opts, _ := testPaths(t)
	startFakeSandbox(t, opts.SSHSocket, func(channel ssh.NewChannel) {
		ch, requests, err := channel.Accept()
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = ch.Close() }()
		req, ok := <-requests
		if !ok || req.Type != "exec" {
			t.Error("expected a listener exec request")
			return
		}
		_ = req.Reply(true, nil)
		_, _ = io.WriteString(ch, pending+"\n")
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{14}))
	})
	client, err := connectHolderSandbox(t.Context(), opts.SSHSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	var got string
	h := &holder{hostCtx: t.Context(), logf: func(format string, args ...any) {
		got = fmt.Sprintf(format, args...)
	}}
	h.runCodexResumeListener(client, CodexResumeListener{})
	want := "Codex chat listener found a pending batch. Run airc status space first. Leave any active consumer alone. If the batch is still pending after the consumer ends, run airc deliveries space --show " + pending + " and inspect the saved thread's queue before resolving it or arming again"
	if got != want {
		t.Fatalf("diagnostic = %q, want %q", got, want)
	}
}
