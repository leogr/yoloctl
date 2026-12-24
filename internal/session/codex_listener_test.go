package session

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"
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

func TestCodexListenerFailureLogsOnceWithoutChildOutput(t *testing.T) {
	const pending = "7e9f4b0d-505d-497b-8547-86c2f887dca6"
	for _, code := range []uint32{13, 14} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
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
				// An older helper printed the pending ID; child text is private.
				_, _ = io.WriteString(ch, pending+"\nchat text from the box\n")
				_, _ = io.WriteString(ch.Stderr(), "! private AIRC diagnostic "+pending+"\n")
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{code}))
			})
			client, err := connectHolderSandbox(t.Context(), opts.SSHSocket)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Close() }()
			var logs []string
			h := &holder{hostCtx: t.Context(), logf: func(format string, args ...any) {
				logs = append(logs, fmt.Sprintf(format, args...))
			}}
			h.runCodexResumeListener(client, CodexResumeListener{})
			want := fmt.Sprintf("Codex chat listener unavailable (status %d); check airc status space and follow the installed Codex listener recipe", code)
			if !slices.Equal(logs, []string{want}) {
				t.Fatalf("logs = %q, want %q", logs, want)
			}
		})
	}
}

// The helper's 12 means that the client's status could not be read, for
// example on a busy machine, and that no subscriber was started.
func TestCodexListenerAsksASilentClientAgain(t *testing.T) {
	const inspect = "; check airc status space and follow the installed Codex listener recipe"
	for name, tc := range map[string]struct {
		codes  []uint32 // one per start; the last one repeats
		wait   time.Duration
		starts int
		want   string
	}{
		"answers later":  {[]uint32{12, 12, 0}, time.Minute, 3, ""},
		"then fails":     {[]uint32{12, 13}, time.Minute, 2, "Codex chat listener unavailable (status 13)" + inspect},
		"stays silent":   {[]uint32{12}, 500 * time.Millisecond, 2, "Codex chat listener unavailable (status 12)" + inspect},
		"already served": {[]uint32{10}, time.Minute, 1, "Codex chat listener skipped: the named client already has a waiter or delivery consumer"},
		"disconnected":   {[]uint32{11}, time.Minute, 1, "Codex chat listener skipped: the named client is not connected as this box's enrollment" + inspect},
	} {
		t.Run(name, func(t *testing.T) {
			opts, _ := testPaths(t)
			var starts atomic.Int32
			helper := func(channel ssh.NewChannel) {
				ch, requests, err := channel.Accept()
				if err != nil {
					t.Error(err)
					return
				}
				defer func() { _ = ch.Close() }()
				if req, ok := <-requests; !ok || req.Type != "exec" {
					t.Error("expected a listener exec request")
					return
				} else {
					_ = req.Reply(true, nil)
				}
				n := int(starts.Add(1))
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{tc.codes[min(n, len(tc.codes))-1]}))
			}
			startFakeSandbox(t, opts.SSHSocket, slices.Repeat([]func(ssh.NewChannel){helper}, 5)...)
			client, err := connectHolderSandbox(t.Context(), opts.SSHSocket)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Close() }()
			saved := codexListenerWait
			codexListenerWait = tc.wait
			defer func() { codexListenerWait = saved }()
			var logs []string
			h := &holder{hostCtx: t.Context(), logf: func(format string, args ...any) {
				logs = append(logs, fmt.Sprintf(format, args...))
			}}
			h.runCodexResumeListener(client, CodexResumeListener{})
			if got := strings.Join(logs, "\n"); got != tc.want || int(starts.Load()) != tc.starts {
				t.Fatalf("%d starts, logs = %q; want %d and %q", starts.Load(), logs, tc.starts, tc.want)
			}
		})
	}
}

// A session that ends during the wait starts nothing more and logs nothing.
func TestCodexListenerWaitEndsWithItsSession(t *testing.T) {
	for _, name := range []string{"holder stops", "connection ends"} {
		t.Run(name, func(t *testing.T) {
			opts, _ := testPaths(t)
			var starts atomic.Int32
			helper := func(channel ssh.NewChannel) {
				ch, requests, err := channel.Accept()
				if err != nil {
					t.Error(err)
					return
				}
				defer func() { _ = ch.Close() }()
				if req, ok := <-requests; ok {
					_ = req.Reply(true, nil)
				}
				starts.Add(1)
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{12}))
			}
			startFakeSandbox(t, opts.SSHSocket, slices.Repeat([]func(ssh.NewChannel){helper}, 5)...)
			client, err := connectHolderSandbox(t.Context(), opts.SSHSocket)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Close() }()
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			end := stop
			if name == "connection ends" {
				end = func() { _ = client.Close() }
			}
			time.AfterFunc(300*time.Millisecond, end)
			h := &holder{hostCtx: ctx, logf: func(format string, args ...any) { t.Errorf(format, args...) }}
			h.runCodexResumeListener(client, CodexResumeListener{})
			if starts.Load() != 1 {
				t.Fatalf("%d starts", starts.Load())
			}
		})
	}
}
