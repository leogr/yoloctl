//go:build linux

package boxendpoint

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
)

// These tests signal only groups created by the endpoint fixture. No root,
// PID-1 mode, namespace-wide signal or live box is involved.
func TestExitedLeaderRetainsIgnoringDescendantThroughEscalation(t *testing.T) {
	for _, natural := range []bool{true, false} {
		t.Run(fmt.Sprintf("natural-exit=%v", natural), func(t *testing.T) {
			ctx := cleanupWatchdog(t)
			sock, srv := startEndpoint(t, func(c *Config) {
				// On disconnect the reaper must first observe the leader's
				// actual HUP exit before groupDone can examine the descendants.
				c.HangupGrace = 2 * time.Second
				if natural {
					c.HangupGrace = time.Nanosecond
				}
			})
			client := dialCleanupEndpoint(t, ctx, sock)
			sibling := startEchoSession(t, client)
			ch, reports, p, child := startIgnoringDescendant(t, client, srv, natural)
			var goneEarly atomic.Bool
			var release func()
			if natural {
				observing := make(chan struct{})
				proceed := make(chan struct{})
				release = sync.OnceFunc(func() { close(proceed) })
				t.Cleanup(release)
				p.mu.Lock()
				scans := 0
				p.live = func(group int) bool {
					scans++
					// The first scan after natural exit precedes SIGHUP.
					if scans == 2 {
						close(observing)
						<-proceed
					}
					return groupLive(group)
				}
				p.mu.Unlock()
				if _, err := io.WriteString(ch, "exit\n"); err != nil {
					t.Fatal(err)
				}
				awaitCleanupEvent(t, ctx, observing, "post-HUP group scan")
				if !liveProcess(child) || !reserved(p.pid) {
					t.Fatal("group lost before escalation")
				}
				select {
				case <-p.reaped:
					t.Fatal("leader reaped before escalation")
				default:
				}
				select {
				case got := <-reports:
					if len(got) != 1 || got[0] != 7 {
						t.Fatalf("exit reports = %v, want exactly [7]", got)
					}
				case <-ctx.Done():
					t.Fatal("exit report waited for group cleanup")
				}
				if ws := p.exitStatus(); !ws.Exited() || ws.ExitStatus() != 7 {
					t.Fatalf("leader status = %v", ws)
				}
			} else {
				// The channel cannot trigger teardown before this point.
				// A scan inside the grace runs before a valid KILL. A later
				// scan can see a group that has already been escalated.
				closing := time.Now()
				p.mu.Lock()
				p.live = func(group int) bool {
					if time.Since(closing) < srv.cfg.HangupGrace && !liveProcess(child) {
						goneEarly.Store(true)
					}
					return groupLive(group)
				}
				p.mu.Unlock()
				if err := ch.Close(); err != nil {
					t.Fatal(err)
				}
				// The reaper may observe the HUP exit after the grace expired.
				awaitCleanupEvent(t, ctx, p.exited, "disconnected leader exit")
				if ws := p.exitStatus(); !ws.Signaled() || ws.Signal() != unix.SIGHUP {
					t.Fatalf("disconnect status = %v, want HUP", ws)
				}
			}
			if err := sibling.echo(); err != nil {
				t.Fatal(err)
			}
			if release != nil {
				release()
			}
			awaitCleanupEvent(t, ctx, p.reaped, "group escalation and leader reap")
			if liveProcess(child) {
				t.Fatal("HUP-ignoring descendant survived escalation")
			}
			if goneEarly.Load() {
				t.Fatal("descendant gone inside the hangup grace after a disconnect")
			}
			assertReapedOnce(t, p)
			if err := sibling.echo(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The child mode is run inside the endpoint-owned group. A fresh exec resets
// caught dispositions to default, even when the test runner inherited SIG_IGN.
func TestBoxEndpointCleanupChild(t *testing.T) {
	i := slices.Index(os.Args, "--boxendpoint-cleanup-child")
	if i == -1 {
		return
	}
	mode, arg := os.Args[i+1], os.Args[i+2]
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, unix.SIGHUP)
	defer signal.Stop(hup)
	if mode == "default" {
		t.Fatal(unix.Exec("/bin/sh", []string{"sh", "-c", arg}, os.Environ()))
	}
	if err := os.WriteFile(arg+".ready", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	<-hup
	if err := os.WriteFile(arg+".hup", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for {
		_, err := os.Stat("cleanup-release")
		if err == nil {
			return
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func cleanupChildCommand(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return cleanupShellQuote(exe) + " -test.run=^TestBoxEndpointCleanupChild$ -- --boxendpoint-cleanup-child"
}

func cleanupShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func cleanupWatchdog(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func dialCleanupEndpoint(t *testing.T, ctx context.Context, sock string) *ssh.Client {
	t.Helper()
	client := dialEndpoint(t, sock)
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	t.Cleanup(func() { stop() })
	return client
}

func awaitCleanupEvent(t *testing.T, ctx context.Context, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatalf("cleanup watchdog waiting for %s: %v", what, ctx.Err())
	}
}

func waitForCleanup(t *testing.T, ctx context.Context, what string, observed func() bool) {
	t.Helper()
	deadline, _ := ctx.Deadline()
	if !waitFor(observed, time.Until(deadline)) {
		t.Fatalf("cleanup watchdog waiting for %s", what)
	}
}

func cleanupGate(t *testing.T, srv *Server) func() {
	t.Helper()
	release := func() {
		if err := os.WriteFile(filepath.Join(srv.cfg.Workdir, "cleanup-release"), nil, 0o600); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(release)
	return release
}

// Output waits for the SSH exit report while the child remains alive. The
// second marker proves this particular group has entered cleanup and got HUP.
func startGatedCleanupGroup(t *testing.T, ctx context.Context, srv *Server, client *ssh.Client, index int) *process {
	t.Helper()
	tag := fmt.Sprintf("cleanup-%d", index)
	command := fmt.Sprintf(`GORACE=atexit_sleep_ms=0 %s gate %s >/dev/null 2>&1 & child=$!; until [ -e %s.ready ]; do kill -0 "$child" || exit 1; sleep 0.01; done; printf '%%s %%s\n' "$$" "$child"`, cleanupChildCommand(t), tag, tag)
	out, err := mustSession(t, client).Output(command)
	if err != nil {
		t.Fatalf("cleanup group %d exit report: %v", index, err)
	}
	var leader, child int
	if _, err := fmt.Sscanf(string(out), "%d %d", &leader, &child); err != nil {
		t.Fatalf("cleanup group %d PIDs: %q: %v", index, out, err)
	}
	waitForCleanup(t, ctx, tag+" HUP receipt", func() bool {
		_, err := os.Stat(filepath.Join(srv.cfg.Workdir, tag+".hup"))
		return err == nil
	})
	p := requireCleanupGroup(t, srv, leader, child)
	if !liveProcess(child) || !reserved(leader) {
		t.Fatal("gated group lost before release")
	}
	return p
}

// Ready means the child has already ignored HUP, and both PIDs have been
// checked against the endpoint-owned process group before the test proceeds.
func startIgnoringDescendant(t *testing.T, client *ssh.Client, srv *Server, natural bool) (ssh.Channel, <-chan []uint32, *process, int) {
	t.Helper()
	ch, reqs, err := client.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ch.Close() })
	end := "exec sleep 300"
	if natural {
		end = "read -r release; exit 7"
	}
	command := `sh -c 'trap "" HUP; echo $$ > descendant.ready; exec sleep 300' >/dev/null 2>&1 & child=$!; until [ -s descendant.ready ]; do sleep 0.01; done; printf '%s %s\n' "$$" "$child"; ` + end
	if !natural {
		command = "exec " + cleanupChildCommand(t) + " default " + cleanupShellQuote(command)
	}
	reports := make(chan []uint32, 1)
	go func() {
		var statuses []uint32
		for req := range reqs {
			if req.Type == "exit-status" {
				var v struct{ Status uint32 }
				if ssh.Unmarshal(req.Payload, &v) == nil {
					statuses = append(statuses, v.Status)
				}
			}
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
		reports <- statuses
	}()
	ok, err := ch.SendRequest("exec", true, ssh.Marshal(struct{ Command string }{command}))
	if err != nil || !ok {
		t.Fatalf("exec = %v, %v", ok, err)
	}
	line, err := bufio.NewReader(ch).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var leader, child int
	if _, err = fmt.Sscanf(line, "%d %d", &leader, &child); err != nil {
		t.Fatal(err)
	}
	owned := requireCleanupGroup(t, srv, leader, child)
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", child))
	if err != nil {
		t.Fatal(err)
	}
	ignored := false
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "SigIgn:") {
			mask, e := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(line, "SigIgn:")), 16, 64)
			ignored = e == nil && mask&1 != 0
		}
	}
	if !ignored {
		t.Fatal("descendant readiness did not establish SIGHUP ignored")
	}
	return ch, reports, owned, child
}

func requireCleanupGroup(t *testing.T, srv *Server, leader, child int) *process {
	t.Helper()
	var owned *process
	for _, p := range srv.reaper.tracked() {
		if p.pid == leader {
			owned = p
		}
	}
	if owned == nil {
		t.Fatal("leader not owned by fixture")
	}
	found := false
	for _, st := range processTable() {
		if st.pid == child && st.pgrp == leader {
			found = true
		}
	}
	if !found {
		t.Fatal("descendant is not in the fixture leader's group")
	}
	return owned
}

func liveProcess(pid int) bool {
	for _, st := range processTable() {
		if st.pid == pid {
			return st.state != 'Z' && st.state != 'X'
		}
	}
	return false
}
func awaitClosed(t *testing.T, done <-chan struct{}, within time.Duration, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(within):
		t.Fatalf("timed out waiting for %s", what)
	}
}
func assertReapedOnce(t *testing.T, p *process) {
	t.Helper()
	var ws unix.WaitStatus
	if _, err := unix.Wait4(p.pid, &ws, unix.WNOHANG, nil); !errors.Is(err, unix.ECHILD) {
		t.Fatalf("leader not reaped: %v", err)
	}
	if p.signalGroup(0) {
		t.Fatal("released group remains signalable through ownership")
	}
}

type echoSession struct {
	in  io.WriteCloser
	out *bufio.Reader
}

func startEchoSession(t *testing.T, c *ssh.Client) echoSession {
	t.Helper()
	s := mustSession(t, c)
	in, err := s.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start("cat"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return echoSession{in, bufio.NewReader(out)}
}
func checkEchoSession(t *testing.T, s echoSession) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.echo() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("live sibling stopped responding")
	}
}

func (s echoSession) echo() error {
	if _, err := io.WriteString(s.in, "still-live\n"); err != nil {
		return err
	}
	line, err := s.out.ReadString('\n')
	if err == nil && line != "still-live\n" {
		return fmt.Errorf("echo = %q", line)
	}
	return err
}

func TestConcurrentDisconnectAndShutdownReapOwnedGroups(t *testing.T) {
	sock, srv := startEndpoint(t, nil)
	client := dialEndpoint(t, sock)
	ch, _, p, child := startIgnoringDescendant(t, client, srv, false)
	// A separate fixture must remain usable even when this whole server stops.
	otherSock, _ := startEndpoint(t, nil)
	other := startEchoSession(t, dialEndpoint(t, otherSock))
	gate := make(chan struct{})
	done := make(chan struct{})
	go func() { <-gate; _ = ch.Close() }()
	go func() { defer close(done); <-gate; srv.Shutdown(nil, 2*time.Second) }()
	close(gate)
	awaitClosed(t, done, 5*time.Second, "shutdown")
	awaitClosed(t, p.reaped, time.Second, "leader reap")
	if liveProcess(child) {
		t.Fatal("owned descendant survived shutdown")
	}
	assertReapedOnce(t, p)
	waitConnections(t, srv, 0, time.Second)
	checkEchoSession(t, other)
}

// writeGateConn is a deterministic transport stall, not an SSH window stall:
// after arming, net.Conn.Write cannot progress until that connection is closed.
// Closing a session/channel alone deliberately cannot release it.
type writeGateConn struct {
	net.Conn
	armed                atomic.Bool
	entered              chan struct{}
	closed               chan struct{}
	enterOnce, closeOnce sync.Once
}

func (c *writeGateConn) Write(b []byte) (int, error) {
	if c.armed.Load() {
		c.enterOnce.Do(func() { close(c.entered) })
		<-c.closed
		return 0, net.ErrClosed
	}
	return c.Conn.Write(b)
}
func (c *writeGateConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

type writeGateListener struct {
	net.Listener
	accepted chan *writeGateConn
}

func (l *writeGateListener) Accept() (net.Conn, error) {
	c, e := l.Listener.Accept()
	if e != nil {
		return nil, e
	}
	gate := &writeGateConn{Conn: c, entered: make(chan struct{}), closed: make(chan struct{})}
	l.accepted <- gate
	return gate, nil
}
func startWriteGatedEndpoint(t *testing.T) (string, *Server, <-chan *writeGateConn) {
	t.Helper()
	dir := endpointTestDir(t)
	env, err := ChildEnvironment(dir, SandboxUser, os.Getenv("PATH"), "")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(Config{Workdir: dir, Env: env, HangupGrace: 100 * time.Millisecond, DrainTimeout: 100 * time.Millisecond, CloseTimeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "ssh.sock")
	ln, err := ListenPrivate(sock)
	if err != nil {
		t.Fatal(err)
	}
	wrapped := &writeGateListener{Listener: ln, accepted: make(chan *writeGateConn, 8)}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(wrapped) }()
	t.Cleanup(func() {
		srv.Shutdown([]net.Listener{wrapped}, 2*time.Second)
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return sock, srv, wrapped.accepted
}

func TestControlWriteFallbackReleasesRepeatedFaults(t *testing.T) {
	sock, srv, accepted := startWriteGatedEndpoint(t)
	healthy := dialEndpoint(t, sock)
	<-accepted
	sibling := startEchoSession(t, healthy)
	for i := 0; i < 3; i++ {
		client := dialEndpoint(t, sock)
		gate := <-accepted
		s := mustSession(t, client)
		input, err := s.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Start("read -r release; exit 9"); err != nil {
			t.Fatal(err)
		}
		// The exec success reply was read. No output is generated: the next
		// server write is post-exit EOF/status/close control traffic.
		gate.armed.Store(true)
		if _, err = io.WriteString(input, "exit\n"); err != nil {
			t.Fatal(err)
		}
		awaitClosed(t, gate.entered, time.Second, "blocked control write")
		// These assertions precede client/test rescue. serveConn returns only
		// after stream/control workers, owned-group cleanup and session release.
		awaitClosed(t, gate.closed, 2*time.Second, "server connection fallback")
		waitConnections(t, srv, 1, 2*time.Second)
		checkEchoSession(t, sibling)
		_ = client.Close()
	}
	_ = healthy.Close()
	waitConnections(t, srv, 0, 2*time.Second)
	waitUntracked(t, srv, 2*time.Second)
}

// Completed SSH channels must not let a client admit more than the session
// bound while their process groups are still completing cleanup.
func TestSessionLimitIncludesGroupsAwaitingCleanup(t *testing.T) {
	ctx := cleanupWatchdog(t)
	sock, srv := startEndpoint(t, func(c *Config) { c.HangupGrace = 2 * time.Minute })
	client := dialCleanupEndpoint(t, ctx, sock)
	release := cleanupGate(t, srv)
	groups := make([]*process, 0, maxSessionsPerConn)
	for i := 0; i < maxSessionsPerConn; i++ {
		groups = append(groups, startGatedCleanupGroup(t, ctx, srv, client, i))
	}
	if got := len(srv.reaper.tracked()); got != maxSessionsPerConn {
		t.Fatalf("tracked cleanup = %d, want %d", got, maxSessionsPerConn)
	}
	extra, err := client.NewSession()
	if err == nil {
		_ = extra.Close()
		t.Fatal("admitted a session past the cleanup capacity bound")
	}
	var refused *ssh.OpenChannelError
	if !errors.As(err, &refused) || refused.Reason != ssh.ResourceShortage {
		t.Fatalf("admission error = %v", err)
	}
	release()
	for _, p := range groups {
		awaitCleanupEvent(t, ctx, p.reaped, "released session group reap")
		assertReapedOnce(t, p)
	}
	// Reaping precedes the serve goroutine's last step; wait for admission to
	// return without manufacturing capacity or replacing the connection.
	var next *ssh.Session
	waitForCleanup(t, ctx, "session admission to return", func() bool {
		next, err = client.NewSession()
		return err == nil
	})
	if out, err := next.Output("echo reusable"); err != nil || string(out) != "reusable\n" {
		t.Fatalf("reused session = %q, %v", out, err)
	}
}

// A controlled observation represents a member whose exit is not yet visible
// after escalation. The real fixture child still exits normally on SIGKILL;
// this does not create a D-state process or interfere with the kernel.
func TestExitedLeaderKeepsCapacityUntilPostKillGroupCompletion(t *testing.T) {
	sock, srv := startEndpoint(t, func(c *Config) { c.HangupGrace = 100 * time.Millisecond })
	client := dialEndpoint(t, sock)
	ch, reports, p, child := startIgnoringDescendant(t, client, srv, true)
	healthy := dialEndpoint(t, sock)
	sibling := startEchoSession(t, healthy)
	var hold atomic.Bool
	hold.Store(true)
	t.Cleanup(func() { hold.Store(false) })
	actualDone := make(chan struct{})
	var observed sync.Once
	p.mu.Lock()
	p.live = func(group int) bool {
		actual := groupLive(group)
		if !actual {
			observed.Do(func() { close(actualDone) })
		}
		return actual || hold.Load()
	}
	p.mu.Unlock()
	if _, err := io.WriteString(ch, "exit\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-reports:
		if len(got) != 1 || got[0] != 7 {
			t.Fatalf("exit reports = %v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("exit reporting waited for group completion")
	}
	awaitClosed(t, actualDone, 2*time.Second, "real fixture group exit after escalation")
	if liveProcess(child) {
		t.Fatal("fixture descendant still live")
	}
	_ = client.Close()
	// Outlast the former post-KILL timeout. Returning ownership merely because
	// that deadline passed would close reaped and release this connection.
	select {
	case <-p.reaped:
		t.Fatal("leader reaped while group completion unavailable")
	case <-time.After(killWait + 200*time.Millisecond):
	}
	if !reserved(p.pid) {
		t.Fatal("leader identity released while completion unavailable")
	}
	waitConnections(t, srv, 2, time.Second)
	checkEchoSession(t, sibling)
	hold.Store(false)
	awaitClosed(t, p.reaped, 2*time.Second, "release after observed group completion")
	assertReapedOnce(t, p)
	waitConnections(t, srv, 1, 2*time.Second)
	replacement := dialEndpoint(t, sock)
	if out, err := mustSession(t, replacement).Output("echo reusable"); err != nil || string(out) != "reusable\n" {
		t.Fatalf("replacement = %q, %v", out, err)
	}
	_ = replacement.Close()
	waitConnections(t, srv, 1, 2*time.Second)
	checkEchoSession(t, sibling)
}
