package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leogr/yoloctl/internal/sshtransport"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/leogr/yoloctl/internal/termio"
	"golang.org/x/crypto/ssh"
)

// HolderOptions configures one session holder run. Zero values take the
// package defaults where one exists.
type HolderOptions struct {
	Agentbox      string
	SSHSocket     string // sandbox SSH unix socket (sandbox.SocketHostPath)
	AttachSocket  string // attach socket to serve (SocketPath)
	MarkerPath    string
	TombstonePath string
	// LaunchToken is copied into the marker and the tombstone (see
	// Marker.LaunchToken). Empty writes neither.
	LaunchToken    string
	LaunchPolicy   string
	Tracked        bool
	PiResumeSpace  string
	CodexListener  *CodexResumeListener
	ModelSelection *ModelSelection

	Argv []string // agent command and args, run inside the sandbox

	Term       string // TERM for the agent's PTY (default xterm-256color)
	Cols, Rows int    // initial PTY size; the first client RESIZE corrects it

	RingBytes         int
	KeepaliveInterval time.Duration

	// TitleTemplate seeds the initial title and composes agent-set OSC 0/1/2 titles: an
	// EXPANDED tui.yaml box_title_template (ExpandBoxTitleTemplate's
	// output — literal text plus at most one {title}), forwarded by
	// StartHolderUnit. Empty keeps the default "<agentbox>: <title>".
	TitleTemplate string
	// TitleStrip is removed, with the spaces after it, from the front of
	// each agent-set title: the agent icon when the template shows
	// {agent-icon}. Empty strips nothing.
	TitleStrip string
	// HostIntegration enables the optional mounted browser bridge and
	// sandbox image uploads. Host clients retain all desktop authorization.
	HostIntegration bool
	BrowserMount    bool // the controller verified this run has its packaged read-only peers
	ImagePasteMount bool // the controller verified this run has its read-only image helper
	// Canonical host workdir for optional image reuse; empty for ephemeral boxes.
	HostWorkdir string
	// Run is the box container run whose processes the browser reply
	// check may read; zero leaves that check unavailable.
	Run RunIdentity
	// StartMain starts the session as the box's main process (stop-box
	// route M-b, section 3): attach to openshell-main with every key
	// forwarded, then hand the launch to the box's launcher. Otherwise the
	// session starts with today's exec.
	StartMain bool
	// RefusalPath receives the startup refusal record (directive 61).
	RefusalPath string
	// MainRecord and MainRecordSHA256 name a main start's selected
	// generation: when the main channel ends without an exit status, PID 1's
	// runtime status for exactly that generation supplies the exit code.
	MainRecord       string
	MainRecordSHA256 string
	// MarkMain marks a privileged box's session as its main session (contract
	// section 7) before today's exec; its endpoint stops the box after it.
	MarkMain bool

	Logf func(format string, args ...any) // optional progress/diagnostic log
}

// sandboxConnectTimeout lets a standalone holder fail if its sandbox never
// answers. One budget covers the dial and SSH handshake.
const sandboxConnectTimeout = 2 * time.Minute

var dialHolderSandbox = (&net.Dialer{}).DialContext

// The root-owned Unix socket identifies the sandbox SSH endpoint. It uses
// auth_none because access to the socket is already restricted.
func connectHolderSandbox(ctx context.Context, socket string) (*ssh.Client, error) {
	conn, err := dialHolderSandbox(ctx, "unix", socket)
	if err != nil {
		return nil, fmt.Errorf("session: dial sandbox socket: %w", err)
	}
	client, err := sshtransport.ConnectWithContextDeadline(ctx, conn, &ssh.ClientConfig{
		User:            "sandbox",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		return nil, fmt.Errorf("session: ssh handshake: %w", err)
	}
	return client, nil
}

// ErrHolderConnLost reports that the SSH channel to the sandbox died
// without delivering an agent exit status (sandbox crash, VM trouble, or
// a dropped channel). The agent's state is unknown: the marker is left
// in place so the CLI treats the box as possibly-orphaned (spike F2).
var ErrHolderConnLost = errors.New("session: connection to sandbox lost without an exit status")

// RunHolder runs the session holder until the agent exits, the context
// is canceled, or the sandbox connection is lost.
//
// Returns (agent exit status, nil) when the agent exited through the
// holder — including nonzero statuses; the tombstone is written and the
// marker removed before returning. Returns (0, ctx.Err()) on context
// cancellation (unit stop): per spike F1 the agent is deliberately left
// running and the marker stays. Returns (-1, ErrHolderConnLost) when the
// channel died statusless: the marker stays (possible orphan).
func RunHolder(ctx context.Context, opts HolderOptions) (int, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if opts.Agentbox == "" || opts.SSHSocket == "" || opts.AttachSocket == "" ||
		opts.MarkerPath == "" || opts.TombstonePath == "" || len(opts.Argv) == 0 {
		return -1, errors.New("session: holder needs agentbox, sockets, marker, tombstone and argv")
	}
	// The persistent parser owns the advertised terminal identity.
	opts.Term = "xterm-256color"
	if opts.Cols <= 0 {
		opts.Cols = 80
	}
	if opts.Rows <= 0 {
		opts.Rows = 24
	}
	if opts.RingBytes <= 0 {
		opts.RingBytes = DefaultRingBytes
	}
	if opts.KeepaliveInterval <= 0 {
		opts.KeepaliveInterval = DefaultKeepaliveInterval
	}
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}

	h := &holder{
		hostCtx:       ctx,
		run:           opts.Run,
		ring:          NewRing(opts.RingBytes),
		terminalInput: &terminalInputState{},
		logf:          logf,
		input:         make(chan []byte, 128),
	}
	if opts.HostIntegration && h.run.Valid() {
		// One read of the container task's own stat, so a later check can
		// compare the exact run without a clock; no box process is read.
		if h.run.Tick = observeRunTick(h.run); h.run.Tick == 0 {
			logf("browser callback check: box run unavailable for the browser reply check")
		}
	}
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.cancelHoldLocked()
		h.terminalInput.Close()
		if h.vt != nil {
			_ = h.vt.Close()
		}
	}()
	logf("initializing terminal")
	if err := h.terminalInput.Init(); err != nil {
		return -1, fmt.Errorf("session: initialize input replay: %w", err)
	}

	if err := h.initView(opts.Rows, opts.Cols); err != nil {
		return -1, err
	}
	logf("terminal initialized; connecting sandbox")

	var imageEndpoint os.FileInfo
	imagesEnabled := opts.HostIntegration && opts.ImagePasteMount
	if imagesEnabled {
		imageEndpoint, _ = os.Stat(opts.SSHSocket)
	}
	connect, cancelConnect := context.WithTimeout(ctx, sandboxConnectTimeout)
	client, err := connectHolderSandbox(connect, opts.SSHSocket)
	cancelConnect()
	if err != nil {
		return -1, err
	}
	logf("sandbox connected; preparing session")
	defer func() { _ = client.Close() }()
	command := shellJoin(opts.Argv)
	// The main process's command is today's command made to replace the
	// login shell; the browser launch already ends in exec.
	mainCommand := "exec " + command
	if imagesEnabled {
		images := sandboxImages{socket: opts.SSHSocket, endpoint: imageEndpoint, slots: make(chan struct{}, 2)}
		h.upload = images.upload
		h.reuse = func(ctx context.Context, probe imageProbe) (string, error) {
			return images.reuse(ctx, opts.HostWorkdir, probe)
		}
	}
	if opts.HostIntegration && opts.BrowserMount {
		bridge, err := h.startBrowserBridge(client)
		if err != nil {
			logf("browser integration unavailable: %v", err)
		} else {
			defer func() { _ = bridge.session.Close() }()
			command = browserLaunch(opts.Argv, bridge.dir)
			mainCommand = command
		}
	}

	// With a PTY the agent's stderr is merged into the PTY stream, so
	// stdout is the whole story.
	var (
		sess   *ssh.Session
		main   *mainChannel
		stdin  io.WriteCloser
		stdout io.Reader
		wait   func() (status int, lost error)
	)
	if opts.StartMain {
		// The box's main process, on a raw session channel: ssh.Session
		// cannot wait for a subsystem. Every key reaches it (patch 0005);
		// a refused switch or attachment means nothing else is done.
		if main, err = openMainChannel(client, opts.Term, terminal.Geometry{Rows: opts.Rows, Cols: opts.Cols}); err != nil {
			return -1, err
		}
		defer func() { _ = main.ch.Close() }()
		stdin, stdout, wait = main.ch, main.ch, main.wait
		h.pty = main.ch
	} else {
		sess, err = client.NewSession()
		if err != nil {
			return -1, fmt.Errorf("session: open channel: %w", err)
		}
		defer func() { _ = sess.Close() }()
		if err := requestPTY(sess, opts.Term, terminal.Geometry{Rows: opts.Rows, Cols: opts.Cols}); err != nil {
			return -1, fmt.Errorf("session: request pty: %w", err)
		}
		if stdin, err = sess.StdinPipe(); err != nil {
			return -1, fmt.Errorf("session: stdin pipe: %w", err)
		}
		if stdout, err = sess.StdoutPipe(); err != nil {
			return -1, fmt.Errorf("session: stdout pipe: %w", err)
		}
		wait = func() (int, error) { return sessionWait(sess.Wait()) }
		h.pty = sess
	}
	h.stdin = stdin
	// Client input reaches the session only once it has started: with a
	// main start, after the hand-over was delivered. Input typed before
	// waits here, in order, on the one input path.
	inputOpen := make(chan struct{})
	inputCtx, inputCancel := context.WithCancel(ctx)
	defer inputCancel()
	go func() {
		select {
		case <-inputCtx.Done():
			return
		case <-inputOpen:
		}
		for {
			select {
			case <-inputCtx.Done():
				return
			case p := <-h.input:
				if _, err := stdin.Write(p); err != nil {
					return
				}
			}
		}
	}()

	// Marker before Start: if the holder dies in between, the worst case
	// is a false "possible orphan" hint (cleared by recreate). The other
	// order risks an agent running with no marker — an undetected orphan
	// that a later run/attach could double-spawn against (spike F2).
	marker := Marker{StartedAt: time.Now(), HolderPID: os.Getpid(), LaunchToken: opts.LaunchToken,
		LaunchPolicy: opts.LaunchPolicy, Tracked: opts.Tracked, Run: opts.Run,
		ModelSelection: opts.ModelSelection, ModelStatsSession: sessionDigest(h.incarnation)}
	if err := WriteMarker(opts.MarkerPath, marker); err != nil {
		return -1, fmt.Errorf("session: write marker: %w", err)
	}
	identity := marker.Identity()
	h.identity.Store(&identity)
	if opts.StartMain {
		if err := handOver(client, opts, []byte(mainCommand)); err != nil {
			if !errors.Is(err, ErrHolderConnLost) {
				_ = RemoveMarker(opts.MarkerPath) // proven: nothing was delivered
			}
			if errors.Is(err, ErrNoMkfifo) && opts.RefusalPath != "" {
				if werr := WriteRefusal(opts.RefusalPath, Refusal{Reason: RefusalNoMkfifo}); werr != nil {
					logf("write refusal: %v", werr)
				}
			}
			return -1, err
		}
	} else if err := markMainSession(sess, opts.MarkMain); err != nil {
		_ = RemoveMarker(opts.MarkerPath) // refused before any start
		return -1, err
	} else if err := sess.Start(command); err != nil {
		_ = RemoveMarker(opts.MarkerPath) // no agent was started
		return -1, fmt.Errorf("session: start agent: %w", err)
	}
	close(inputOpen)
	// Never log the argv itself: agent arguments may carry prompts or
	// tokens. The program name and the argument count identify the launch.
	logf("agent started: %s", agentLaunchSummary(opts.Argv))

	if opts.CodexListener != nil {
		go h.runCodexResumeListener(client, *opts.CodexListener)
	}

	tr := newTitleRewriter(opts.Agentbox)
	if opts.TitleTemplate != "" {
		tr = newTemplateTitleRewriter(opts.TitleTemplate, opts.TitleStrip)
	}
	// Publish identity before draining PTY output or admitting clients. Agents
	// that never set a title still identify their box; an immediate application
	// title wins, and quiet startup snapshots/compatibility replay have a title.
	if initial := tr.InitialTitle(); len(initial) > 0 {
		h.broadcast(initial)
	}

	// Start draining the PTY before serving attach clients so detached
	// startup output lands in the replay ring even when the agent speaks
	// immediately after exec.
	outputDone := make(chan struct{})
	go func() {
		defer close(outputDone)
		buf := make([]byte, maxPayload)
		for {
			n, rerr := stdout.Read(buf)
			if n > 0 {
				h.ptyOutput.Add(uint64(n))
				h.broadcast(tr.Rewrite(buf[:n]))
			}
			if rerr != nil {
				break
			}
		}
		if tail := tr.Flush(); len(tail) > 0 {
			h.broadcast(tail)
		}
	}()

	if err := os.MkdirAll(filepath.Dir(opts.AttachSocket), 0o700); err != nil {
		return -1, fmt.Errorf("session: socket dir: %w", err)
	}
	_ = os.Remove(opts.AttachSocket) // stale socket from a dead holder
	ln, err := net.Listen("unix", opts.AttachSocket)
	if err != nil {
		return -1, fmt.Errorf("session: listen attach socket: %w", err)
	}
	defer func() {
		_ = ln.Close()
		_ = os.Remove(opts.AttachSocket)
	}()
	admissionCtx, cancelAdmissions := context.WithCancel(ctx)
	defer cancelAdmissions()
	acceptDone := make(chan struct{})
	go func() { defer close(acceptDone); h.acceptLoop(admissionCtx, ln) }()

	// Keepalive (spike F3): any client→server packet resets russh's
	// inactivity timer; a global request is the cheapest one.
	kaCtx, kaCancel := context.WithCancel(ctx)
	defer kaCancel()
	go func() {
		t := time.NewTicker(opts.KeepaliveInterval)
		defer t.Stop()
		for {
			select {
			case <-kaCtx.Done():
				return
			case <-t.C:
				if _, _, err := client.SendRequest("keepalive@yoloctl.dev", true, nil); err != nil {
					logf("keepalive failed: %v", err)
					return
				}
			}
		}
	}()

	// Context cancellation (systemd stop → SIGTERM → main's signal
	// context). Per spike F1 we do NOT signal the agent (no-op upstream)
	// and do not want to: holder stop must leave the agent running.
	// Closing the connection unblocks the pump below.
	stopping := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			close(stopping)
			logf("stopping (context canceled); agent stays running")
			_ = client.Close()
		case <-h.failed:
			h.mu.Lock()
			err := h.viewErr
			h.mu.Unlock()
			logf("authoritative terminal failed: %v", err)
			_ = client.Close()
		case <-h.done():
		}
	}()

	<-outputDone
	// Stop admission before draining writers. No client can register after
	// closeClients takes its final inventory and before the holder exits.
	_ = ln.Close()
	<-acceptDone
	cancelAdmissions()
	h.admissions.Wait()

	select {
	case <-stopping:
		// Deliberate stop: agent left running, marker left in place.
		h.closeClients(nil)
		return 0, ctx.Err()
	default:
	}

	status, werr := wait()
	// Output drained and the status in hand: end the SSH connection now,
	// before local viewer finalization, so the box's supervisor sees this
	// attachment end promptly (section 5's main-attachments-ended).
	_ = client.Close()
	if werr != nil && opts.StartMain && opts.MainRecord != "" {
		// The exit status never depends on the connection: PID 1's runtime
		// status for this exact generation holds the main process's code.
		if code, ok, err := mainExitFn(opts.MainRecord, opts.MainRecordSHA256); ok {
			logf("the connection ended without an exit status (%v); PID 1 recorded the main process's exit code %d", werr, code)
			status, werr = code, nil
		} else if err != nil {
			logf("PID 1's exit record unavailable: %v", err)
		}
	}
	connLost := werr != nil
	var piRefusal PiResumeRefusal
	if !connLost && opts.PiResumeSpace != "" && status == 1 {
		h.mu.Lock()
		piRefusal = piResumeDiagnostic(opts.LaunchToken, h.ring.buf)
		h.mu.Unlock()
		if remedy := piRefusal.Remedy(opts.Agentbox, opts.PiResumeSpace); remedy != "" {
			// Pi already supplies its saved-conversation advice in passthrough.
			h.broadcastOutput([]byte("\r\n"+remedy+"\r\n"), piRefusal == PiResumeUnverified)
		}
	}
	h.markDone()

	if connLost {
		// Agent state unknown — keep the marker so the CLI can flag a
		// possible orphan; no tombstone (there is no status to record).
		logf("sandbox connection lost: %v", werr)
		h.closeClients(nil)
		return -1, fmt.Errorf("%w: %v", ErrHolderConnLost, werr)
	}

	logf("agent exited with status %d", status)
	if err := WriteTombstone(opts.TombstonePath, Tombstone{
		ExitCode: status, ExitedAt: time.Now(), LaunchToken: opts.LaunchToken, PiResumeRefusal: piRefusal,
	}); err != nil {
		logf("write tombstone: %v", err)
	}
	if err := RemoveMarker(opts.MarkerPath); err != nil {
		logf("remove marker: %v", err)
	}
	h.closeClients(encodeExit(status))
	return status, nil
}

// holder is the shared state between the output pump, the accept loop,
// and per-client read loops.
type holder struct {
	mu                  sync.Mutex
	resizeMu            sync.Mutex
	failed              chan struct{}
	pendingReplies      []byte
	holdTimer           *time.Timer
	holdEpoch           uint64
	ring                *Ring
	ringFilter          termio.OSC52Scanner
	terminalInput       *terminalInputState
	clients             []*holderClient
	closed              bool      // closeClients ran: acceptLoop must not register anyone
	exitPayload         []byte    // what closeClients sent, owed to clients accepted later
	pty                 requester // the session channel: window changes
	stdin               io.WriteCloser
	doneCh              chan struct{}
	once                sync.Once
	logf                func(string, ...any)
	vt                  *terminal.Terminal
	colors              *terminal.ColorQueries
	rawRingFilter       termio.OSC52Scanner
	sequence            uint64
	bundle, incarnation string
	// identity is this holder's marker identity once its marker is written
	// (Marker.Identity); a view expecting another holder is refused.
	identity       atomic.Pointer[string]
	viewErr        error
	input          chan []byte
	admissions     sync.WaitGroup
	hostCtx        context.Context
	run            RunIdentity     // the box run the callback check may read
	callback       *callbackProof  // the one approved browser reply, under mu
	bridgeSend     func(any) error // writes one line to the in-box bridge; nil without it
	browserPending map[string]browserPending
	activity       uint64
	lastInput      InputActivity
	lastNonFocus   InputActivity
	imageBytes     int
	upload         func(context.Context, []byte) (string, error)
	reuse          func(context.Context, imageProbe) (string, error)
	// Workload counters for read-only stats: bytes read from the agent's PTY
	// and accepted participant input bytes (activity counts the packets).
	// Synthetic titles, replay, snapshots, fan-out and query replies are not
	// workload bytes. ptyOutput is atomic so the output pump never waits.
	ptyOutput  atomic.Uint64
	inputBytes uint64
}

func (h *holder) done() chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.doneCh == nil {
		h.doneCh = make(chan struct{})
	}
	return h.doneCh
}

func (h *holder) markDone() {
	ch := h.done()
	h.once.Do(func() { close(ch) })
}

// broadcast appends p to the ring and queues DATA for each client without
// waiting for socket I/O. A full queue disconnects only that slow client.
func (h *holder) broadcast(p []byte) {
	h.broadcastOutput(p, false)
}

func (h *holder) broadcastOutput(p []byte, managedOnly bool) {
	h.mu.Lock()
	var dropped []*holderClient
	// Advance the authoritative parser even with no viewers. Queries go back
	// exactly once via its bounded input queue. Clipboard effects are separate
	// live events and never enter the native snapshot or raw replay ring.
	filtered, effects := h.ringFilter.Feed(p)
	if h.vt != nil && h.viewErr == nil {
		h.colors.Observe(filtered)
		if _, err := h.vt.Write(filtered); err != nil {
			h.failViewLocked(err)
		}
		h.flushRepliesLocked()
		dropped = append(dropped, h.emitLocked(frameData, filtered)...)
		for _, effect := range effects {
			payload, _ := json.Marshal(effect)
			if len(payload) > maxClipboardEvent {
				payload, _ = json.Marshal(termio.OSC52{Malformed: true})
			}
			dropped = append(dropped, h.emitLocked(frameClipboard, payload)...)
			dropped = append(dropped, h.emitLocked(frameClipboardEnd, []byte{0})...)
		}
	}
	if !managedOnly {
		raw, err := h.vt.FilterPassthrough(p)
		if err != nil {
			h.failViewLocked(err)
		}
		// The compatibility transcript has no queries, clipboard effects or bells.
		h.retainReplay(raw)
		p = bytes.Clone(raw)

		for i := 0; i < len(h.clients); i++ {
			c := h.clients[i]
			if !c.managed && !c.enqueue(p) {
				dropped = append(dropped, c)
				h.removeClientLocked(i)
				i--
			}
		}
	} else if h.vt != nil && h.viewErr == nil && h.vt.Mode(2026) {
		// This is final output. Publish it even if Pi exited during a redraw.
		dropped = append(dropped, h.endRenderHoldLocked()...)
	}
	h.mu.Unlock()
	for _, c := range dropped {
		h.logf("client dropped (output queue full or closed)")
		c.abort()
	}
}

// replay requires h.mu. Advancing an unexportable continuation also advances
// the ring boundary, so its bytes are never applied twice by future attaches.
func (h *holder) retainReplay(p []byte) {
	ringBytes, _ := h.rawRingFilter.Feed(p)
	h.terminalInput.Feed(h.ring.Write(h.terminalInput.FilterBells(ringBytes)))
}

func (h *holder) replay() ([]byte, error) {
	prelude, err := h.terminalInput.Replay()
	if errors.Is(err, terminal.ErrReplayContinuation) {
		// Recovery copies these bytes into the tracker before Discard moves them.
		n, advanceErr := h.terminalInput.Recover(h.ring.buf)
		h.ring.Discard(n)
		if advanceErr != nil {
			return nil, advanceErr
		}
		prelude, err = h.terminalInput.Replay()
	}
	if err != nil {
		return nil, err
	}
	prelude = append(prelude, h.ring.buf...)
	// Withheld OSC/UTF-8 bytes precede their live continuation. A clipboard
	// sequence completed after this attach is a live effect, not a replay.
	return append(prelude, h.rawRingFilter.Pending()...), nil
}

// acceptLoop admits each client independently: handshake, snapshot or
// compatibility replay, then ordered live events until the connection drops.
func (h *holder) acceptLoop(ctx context.Context, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		h.admissions.Add(1)
		go func() { defer h.admissions.Done(); h.admitView(ctx, conn) }()
	}
}

func (h *holder) clientWriteLoop(c *holderClient, snapshot []byte) {
	defer close(c.done)
	h.logf("client attached")
	if err := c.writeLoop(snapshot); err != nil {
		h.logf("client output closed: %v", err)
	}
	h.logf("client detached")
	h.mu.Lock()
	for i, cl := range h.clients {
		if cl == c {
			h.removeClientLocked(i)
			break
		}
	}
	dropped, _ := h.selectColorsLocked()
	h.mu.Unlock()
	h.abortDropped(dropped)
}

func (h *holder) removeClientLocked(i int) {
	copy(h.clients[i:], h.clients[i+1:])
	h.clients[len(h.clients)-1] = nil
	h.clients = h.clients[:len(h.clients)-1]
}

// focusedLocked says whether any attached view last reported focus.
func (h *holder) focusedLocked() bool {
	return slices.ContainsFunc(h.clients, func(c *holderClient) bool { return c.focused })
}

// clientReadLoop relays one client's frames: DATA to the agent's stdin,
// RESIZE to the PTY (mirror semantics: any client's resize applies).
func (h *holder) clientReadLoop(c *holderClient) {
	defer c.abort()
	inputOpen := true
	var images imageReceiver
	for {
		f, err := readFrame(c.conn)
		if err != nil {
			return
		}
		switch f.Type {
		case frameData:
			if inputOpen {
				focusOnly := onlyFocusReports(f.Payload)
				h.mu.Lock()
				// The last report in the packet counts, also one beside typing.
				if in, out := bytes.LastIndex(f.Payload, []byte("\x1b[I")), bytes.LastIndex(f.Payload, []byte("\x1b[O")); in != out {
					c.focused = in > out
				}
				// The agent has one terminal, focused while any view is. Another
				// view's lost focus still counts as input but is not passed on.
				accepted := focusOnly && h.focusedLocked() && !c.focused || h.queueInput(f.Payload)
				var dropped []*holderClient
				if accepted && len(f.Payload) > 0 {
					h.activity++
					h.inputBytes += uint64(len(f.Payload))
					c.activity = h.activity
					c.accepted += uint64(len(f.Payload))
					h.lastInput = InputActivity{Sequence: h.activity, Source: c.id, Bytes: c.accepted, FocusOnly: focusOnly}
					if !h.lastInput.FocusOnly {
						h.lastNonFocus = h.lastInput
					}
					p, _ := json.Marshal(h.lastInput)
					dropped = h.emitLocked(frameActivity, p)
				}
				h.mu.Unlock()
				h.abortDropped(dropped)
				if !accepted {
					// The child may have closed stdin before its final output
					// and EXIT drain. Keep reading this attach until its socket
					// closes; failing input must not abort the output writer.
					inputOpen = false
					c.enqueueFrame(frameError, []byte("session input buffer full; input was not accepted; reattach before retrying"))
					c.finish(nil, time.Now().Add(holderWaitFailSafe))
				}
			}
		case frameResize:
			size, err := decodeResize(f.Payload)
			if err != nil {
				h.logf("bad resize frame: %v", err)
				return
			}
			if err := h.resizeView(size); err != nil {
				return
			}
		case frameColors:
			if !c.managed || h.updateColors(c, f.Payload) != nil {
				return
			}
		case frameBrowserResult:
			if !c.managed || h.browserResult(c, f.Payload) != nil {
				return
			}
		case frameCallbackSubmit:
			if !c.managed || h.callbackSubmit(c, f.Payload) != nil {
				return
			}
		case frameCallbackCancel:
			if !c.managed || !validHostID(string(f.Payload)) {
				return
			}
			h.callbackCancel(c, string(f.Payload))
		case frameImageStart, frameImageChunk, frameImageEnd, frameImageProbe:
			if images.receive(h, c, f) != nil {
				return
			}
		default:
			// Unknown frame from a newer client: skip — the length
			// field already consumed the payload.
		}
	}
}

// closeClients optionally sends a final EXIT payload to every client,
// then closes them all. It ends the session for good: acceptLoop gives a
// client it picks up afterwards the same ending instead of registering it.
func (h *holder) closeClients(exitPayload []byte) {
	h.mu.Lock()
	h.closed = true
	h.cancelHoldLocked()
	h.exitPayload = exitPayload
	clients := h.clients
	h.clients = nil
	h.mu.Unlock()
	deadline := time.Now().Add(holderWaitFailSafe)
	for _, c := range clients {
		c.finish(exitPayload, deadline)
	}
	for _, c := range clients {
		<-c.done
	}
}

// shellJoin renders argv as a single-quoted shell command line — the
// form openshell-sandbox's exec request expects (it runs the string
// through a shell). Same quoting as the CLI's shellQuote.
func shellJoin(argv []string) string {
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}

// agentLaunchSummary names the agent program and counts its arguments
// without revealing them.
func agentLaunchSummary(argv []string) string {
	if len(argv) == 0 {
		return "no command"
	}
	n := len(argv) - 1
	unit := "arguments"
	if n == 1 {
		unit = "argument"
	}
	return fmt.Sprintf("%s (%d %s)", filepath.Base(argv[0]), n, unit)
}
