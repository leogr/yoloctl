package term

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/colorprofile"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// Options configures one tab session.
type Options struct {
	// TrustedView is only for the yoloctl CLI child, never arbitrary programs.
	TrustedView bool
	// HoldSetupInput is only for CLI children which may attach. They tell us
	// when their PTY is raw or a cooked question is accepting input.
	HoldSetupInput bool
	Argv           []string // command and args; runs under a fresh PTY
	Env            []string // base env; nil means os.Environ()

	Rows, Cols             int
	CellWidth, CellHeight  int
	ScrollbackLines        int // 0 → DefaultScrollbackLines
	Foreground, Background color.Color
	Palette                [256]color.Color
	LogPalette             prettylog.Palette

	// OnData wakes the renderer after each PTY read batch. Called from
	// I/O workers and on input rejection; must not block or reenter the terminal.
	OnData func()

	// OnOSC52 receives agent-to-host clipboard controls before the emulator
	// consumes them. Called serially from the pump goroutine.
	OnOSC52 func(termio.OSC52)
	// OnBell delivers a batch of native bell events from the output pump.
	OnBell func(int)
	// OnBrowser is installed only by the outer host frontend. It must queue
	// a model event; desktop I/O must not run on the session reader.
	OnBrowser func(*Session, session.BrowserRequest, <-chan struct{})
	// OnTabRequest gives a trusted child a private channel to ask for new
	// attach tabs; `space view` and native `chat` tabs get one. Called from a reader
	// goroutine and must only queue a model event.
	OnTabRequest func(termio.TabRequest)
	// ResumeTargetKind admits only typed metadata for this trusted CLI's
	// original command class. These classes cannot request new tabs; metadata
	// never opens a tab or launches an action.
	ResumeTargetKind termio.ResumeTargetKind
	// OnImage gives a native chat session the private image control channel
	// (chatimage.ChannelFDEnv) and receives its validated child frames
	// (preview requests, releases). Called from a reader goroutine; it must
	// only queue work. A malformed frame closes the channel: previews stop,
	// the session continues. Close never joins a blocked callback.
	OnImage func(*Session, chatimage.Frame)
	// StepClicks gives the child the private step click channel
	// (termio.StepClickFDEnv): the TUI writes a click on the child's steps
	// block there, never into its input.
	StepClicks bool
	// ChannelWriteBound bounds one image or step-click write, and the reading
	// of an ended child's requests; 0 means channelWriteFailSafe. For tests.
	ChannelWriteBound time.Duration
	// ImageCopy marks a native chat session: copying its local selection maps
	// preview image cells back to attachment chips instead of exporting the
	// placeholder characters. Other sessions copy plain native text.
	ImageCopy bool
	// DrainOnClose lets native chat flush accepted local drafts after its pane closes.
	DrainOnClose bool
	// ChatStartAfter holds a native chat's startup until its preceding panes finish.
	ChatStartAfter []<-chan struct{}
	// EndHint, when set, extends the end banner's close hint with one more
	// plain-text action (for example how to re-attach). The TUI sets it
	// only for panes that offer that action.
	EndHint string
	// InlineHolderClose explains an exitless managed stream in the tab banner.
	InlineHolderClose bool
}

// Session is one PTY child rendered through the emulator: the unit a
// TUI tab embeds. Commands run via the yoloctl binary as subprocesses.
type Session struct {
	*emulator
	ptmx      *os.File
	cmd       *exec.Cmd
	writer    *inputQueue
	managed   *managedView
	onBrowser func(*Session, session.BrowserRequest, <-chan struct{})
	endHint   string
	imageCopy bool

	chatClosing chan struct{}
	closeOnce   sync.Once

	done    chan struct{} // closed when pump finishes (status written)
	exited  chan struct{} // closed when the direct child has been reaped
	waitErr error         // set before exited closes; read after
	release func(time.Time)
	// drainBy bounds the whole post-reap drain (slave release plus reader
	// join); set before exited closes.
	drainBy time.Time

	requestFile *os.File
	stepFile    *os.File
	imageConn   *chatimage.Conn
	imageFile   *os.File
	// Each private channel has its own queue and writer, so a child that
	// stops reading one holds neither the other nor other panes.
	writeBound  time.Duration
	imageQueue  chan chatimage.Frame
	stepQueue   chan int
	requestDone chan struct{}
	resumeMu    sync.Mutex
	resume      *termio.TabRequest
}

// Start launches argv under a PTY of the given size and begins pumping
// its output through the emulator. The child's TERM is always
// xterm-256color, independently of the host's TERM. This is an advertised
// contract, not proof that all of its capabilities are implemented.
// YOLOCTL_TUI=1 marks the
// nesting (insurance only; recursion is structurally impossible).
// termio.HostColorsEnv gives a host's lower color depth (childEnv).
func Start(opts Options) (*Session, error) {
	if len(opts.Argv) == 0 {
		return nil, fmt.Errorf("term: session needs an argv")
	}
	if opts.Rows <= 0 || opts.Cols <= 0 {
		return nil, fmt.Errorf("term: session needs a positive PTY size")
	}
	cmd := exec.Command(opts.Argv[0], opts.Argv[1:]...)
	env := opts.Env
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = dropEnv(childEnv(env), termio.SetupInputEnv)
	emu := newEmulator(opts.Rows, opts.Cols, nil, opts.ScrollbackLines)
	if emu.err != nil {
		return nil, emu.err
	}
	emu.onFrame = opts.OnData
	size := terminal.Geometry{Rows: opts.Rows, Cols: opts.Cols, CellWidth: opts.CellWidth, CellHeight: opts.CellHeight}
	if err := emu.ResizeGeometry(size); err != nil {
		_ = emu.Close()
		return nil, err
	}

	var viewParent, viewChild *os.File
	if opts.TrustedView {
		var err error
		viewParent, viewChild, err = termio.ViewPair()
		if err != nil {
			_ = emu.Close()
			return nil, err
		}
		cmd.ExtraFiles = []*os.File{viewChild}
		cmd.Env = forceEnv(cmd.Env, termio.ViewFDEnv+"=3")
	}
	var requestParent, requestChild *os.File
	if opts.OnTabRequest != nil || (opts.TrustedView && (opts.ResumeTargetKind != termio.ResumeTargetNone || opts.HoldSetupInput)) {
		var err error
		requestParent, requestChild, err = termio.TabRequestPair()
		if err != nil {
			if viewParent != nil {
				_ = viewParent.Close()
				_ = viewChild.Close()
			}
			_ = emu.Close()
			return nil, err
		}
		cmd.ExtraFiles = append(cmd.ExtraFiles, requestChild)
		cmd.Env = forceEnv(cmd.Env, fmt.Sprintf("%s=%d", termio.TabRequestFDEnv, 2+len(cmd.ExtraFiles)))
		if opts.TrustedView && opts.HoldSetupInput {
			cmd.Env = forceEnv(cmd.Env, termio.SetupInputEnv+"=1")
		}
	}
	var imageParent, imageChild *os.File
	if opts.OnImage == nil {
		// Never pass on a channel name this session was not given: a chat child
		// would otherwise claim whatever descriptor it happens to name.
		cmd.Env = dropEnv(cmd.Env, chatimage.ChannelFDEnv)
	} else {
		var err error
		imageParent, imageChild, err = chatimage.ChannelPair()
		if err != nil {
			for _, f := range []*os.File{viewParent, viewChild, requestParent, requestChild} {
				if f != nil {
					_ = f.Close()
				}
			}
			_ = emu.Close()
			return nil, err
		}
		cmd.ExtraFiles = append(cmd.ExtraFiles, imageChild)
		cmd.Env = forceEnv(cmd.Env, fmt.Sprintf("%s=%d", chatimage.ChannelFDEnv, 2+len(cmd.ExtraFiles)))
	}
	var stepParent, stepChild *os.File
	if !opts.StepClicks {
		cmd.Env = dropEnv(cmd.Env, termio.StepClickFDEnv)
	} else {
		var err error
		stepParent, stepChild, err = termio.StepClickPair()
		if err != nil {
			for _, f := range []*os.File{viewParent, viewChild, requestParent, requestChild, imageParent, imageChild} {
				if f != nil {
					_ = f.Close()
				}
			}
			_ = emu.Close()
			return nil, err
		}
		cmd.ExtraFiles = append(cmd.ExtraFiles, stepChild)
		cmd.Env = forceEnv(cmd.Env, fmt.Sprintf("%s=%d", termio.StepClickFDEnv, 2+len(cmd.ExtraFiles)))
	}
	ptmx, releaseSlave, err := startPTYGeometry(cmd, size)
	if stepChild != nil {
		_ = stepChild.Close()
	}
	if imageChild != nil {
		_ = imageChild.Close()
	}
	if viewChild != nil {
		_ = viewChild.Close()
	}
	if requestChild != nil {
		_ = requestChild.Close()
	}
	if err != nil {
		if viewParent != nil {
			_ = viewParent.Close()
		}
		if requestParent != nil {
			_ = requestParent.Close()
		}
		if imageParent != nil {
			_ = imageParent.Close()
		}
		if stepParent != nil {
			_ = stepParent.Close()
		}
		_ = emu.Close()
		return nil, fmt.Errorf("term: start %s: %w", opts.Argv[0], err)
	}
	writer := newInputQueue(ptmx, opts.OnData)
	writer.setHeld(opts.TrustedView && opts.HoldSetupInput)
	emu.input.setTarget(writer)
	s := &Session{
		// Replies and user input enter the same ordered PTY queue.
		emulator:   emu,
		ptmx:       ptmx,
		cmd:        cmd,
		writer:     writer,
		onBrowser:  opts.OnBrowser,
		endHint:    opts.EndHint,
		imageCopy:  opts.ImageCopy,
		release:    releaseSlave,
		done:       make(chan struct{}),
		exited:     make(chan struct{}),
		stepFile:   stepParent,
		writeBound: opts.ChannelWriteBound,
	}
	if opts.TrustedView && opts.DrainOnClose {
		s.chatClosing = make(chan struct{})
	}
	if s.writeBound <= 0 {
		s.writeBound = channelWriteFailSafe
	}
	if stepParent != nil {
		s.stepQueue = make(chan int, stepQueueCap)
		go s.writeQueued(func() bool {
			select {
			case offset := <-s.stepQueue:
				_ = s.SendStepClick(offset) // a click that cannot be written is dropped
				return true
			case <-s.done:
				return false
			}
		})
	}
	if requestParent != nil {
		s.requestFile = requestParent
		if opts.ResumeTargetKind != termio.ResumeTargetNone {
			s.requestDone = make(chan struct{})
		}
		go func() {
			if s.requestDone != nil {
				defer close(s.requestDone)
			}
			defer func() { _ = requestParent.Close() }()
			_ = termio.ReadTabRequests(requestParent, func(r termio.TabRequest) {
				if r.Op == termio.InputHold || r.Op == termio.InputRead {
					if opts.TrustedView && opts.HoldSetupInput && r == (termio.TabRequest{Op: r.Op}) {
						writer.setHeld(r.Op == termio.InputHold)
						// Acknowledge before the child leaves its prompt or
						// restores cooked settings. The output pump and this
						// request reader are independent.
						_, _ = requestParent.Write([]byte{termio.InputAck})
					}
					return
				}
				if r.Op == "resume-target" {
					if opts.TrustedView && r.ValidateResumeTarget(opts.ResumeTargetKind) == nil {
						s.resumeMu.Lock()
						if s.resume == nil {
							s.resume = &r // first valid target is immutable for this session
						}
						s.resumeMu.Unlock()
					}
					return
				}
				// Metadata-only command classes cannot request new tabs. Ordinary
				// view callbacks may block until the UI consumes their model event.
				if opts.ResumeTargetKind == termio.ResumeTargetNone && opts.OnTabRequest != nil {
					opts.OnTabRequest(r)
				}
			})
		}()
	}
	if imageParent != nil {
		s.imageConn = chatimage.NewConn(imageParent, true)
		s.imageFile = imageParent
		s.imageQueue = make(chan chatimage.Frame, imageQueueCap)
		go s.writeQueued(func() bool {
			select {
			case f := <-s.imageQueue:
				if err := s.SendImage(f); err != nil {
					// A failed or timed-out write may have left half a
					// frame: the channel is unusable, later frames fail.
					s.CloseImageChannel()
				}
				return true
			case <-s.done:
				return false
			}
		})
		go func() {
			defer func() { _ = s.imageConn.Close() }()
			for {
				f, err := s.imageConn.Receive()
				if err != nil {
					return // EOF, close or a malformed frame: previews end here
				}
				opts.OnImage(s, f)
			}
		}()
	}
	s.SetOSC52Handler(opts.OnOSC52)
	s.SetBellHandler(opts.OnBell)
	s.SetColors(opts.Foreground, opts.Background)
	s.SetPalette(opts.Palette)
	s.SetLogPalette(opts.LogPalette)
	if viewParent != nil {
		if s.chatClosing != nil {
			if len(opts.ChatStartAfter) != 0 {
				_, _ = s.writeOutput([]byte("Waiting for the previous chat to save its draft…\r\n"), true)
			}
			go s.startChatView(viewParent, opts.ChatStartAfter)
		} else {
			s.startView(viewParent)
		}
	}
	go s.waitChild()
	go s.pump(opts.OnData, opts.InlineHolderClose)
	return s, nil
}

// waitChild reaps the direct child exactly once (the sole cmd.Wait
// caller), records its status, and signals exited. Close / Wait only
// signal the child and never call cmd.Wait themselves, so
// there's no double-reap.
func (s *Session) waitChild() {
	s.waitErr = s.cmd.Wait()
	s.drainBy = time.Now().Add(ptyDrainGrace)
	s.release(s.drainBy)
	close(s.exited)
}

// pump copies PTY output into the emulator. Completion is gated on the
// DIRECT child exiting (the exited signal), NOT on PTY EOF: a command
// that daemonizes a grandchild holding the slave open — e.g. an
// ensureSpace that runs `limactl start`, whose long-lived host-agent
// inherits this PTY as a controlling terminal — would otherwise never EOF,
// leaving the tab "running" forever.
func (s *Session) pump(onData func(), inlineHolderClose bool) {
	readDone := make(chan struct{})
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := s.ptmx.Read(buf)
			if n > 0 {
				_, _ = s.writeOutput(buf[:n], true) // atomic with publishing a snapshot
				if onData != nil {
					onData()
				}
			}
			if err != nil {
				break
			}
		}
		s.FlushOutputFilters()
		close(readDone)
	}()

	<-s.exited
	// Child reaped and the parent's slave released. The reader gets the rest
	// of the same post-reap budget to flush the final output (only matters
	// when a grandchild still holds the slave; otherwise the master EOFs).
	select {
	case <-readDone:
	case <-time.After(time.Until(s.drainBy)):
	}
	// The pollable master makes closing interrupt outstanding I/O. Join both
	// pumps before publishing completion so neither input nor output survives
	// into a completed tab. Descendants may still retain the slave.
	s.input.setTarget(nil)
	s.writer.Close()
	<-readDone
	if s.requestDone != nil {
		// Drain already-written metadata before publishing completion, even if
		// the child exited before Start returned. A descendant retaining the
		// socket cannot extend the existing post-reap drain budget.
		select {
		case <-s.requestDone:
		case <-time.After(time.Until(s.drainBy)):
			_ = s.requestFile.Close()
			<-s.requestDone
		}
	} else if f := s.requestFile; f != nil {
		// Never join this reader: its callback can wait for the UI. It takes all
		// the child wrote and ends at EOF. The timer ends it if another process
		// still holds the child's end.
		time.AfterFunc(s.writeBound, func() { _ = f.Close() })
	}
	if s.imageConn != nil {
		// Close the image channel and never join its reader either.
		_ = s.imageConn.Close()
	}
	if s.stepFile != nil {
		_ = s.stepFile.Close()
	}

	var reason string
	if s.managed != nil {
		// Only the private transport drain needs a fail-safe. A snapshot
		// already received keeps its own decoder budget until pane close.
		s.managed.startDrain()
		<-s.managed.done
		s.managed.cancel()
		s.finishView()
		// The reader retains its error after the UI has consumed TakeViewError.
		if inlineHolderClose && errors.Is(s.managed.err, session.ErrSessionClosed) {
			reason = "session ended without an exit status (the box stopped or restarted)"
		}
	}
	writeExitBanner(s.emulator, exitCode(s.cmd, s.waitErr), s.endHint, reason)
	s.EndRenderHold()
	if onData != nil {
		onData()
	}
	close(s.done)
}

// ResumeTarget returns a copy of validated metadata from this session's own
// private channel, retained after completion. Replacement sessions are separate.
func (s *Session) ResumeTarget() (termio.TabRequest, bool) {
	s.resumeMu.Lock()
	defer s.resumeMu.Unlock()
	if s.resume == nil {
		return termio.TabRequest{}, false
	}
	return *s.resume, true
}

// writeExitBanner appends the exit banner once the child is reaped: the
// exit status or the reason for a failed managed stream, with the palette
// console’s result style and a dim "Press Enter to close" hint, so the
// tab reports how its command ended and how to dismiss it (the TUI closes
// the tab on Enter). A child killed mid-frame (box/VM stop under a
// full-screen agent) leaves a scroll region set and the cursor parked
// inside its dead UI — printing there splices the banner into leftover
// frame rows. SessionEndResetInPlace first normalizes and re-parks on the
// bottom row of whichever screen the child died on (never switching off the
// alt screen). The banner then relocates to the lowest visible content row
// before appending. That preserves short command output when unused rows are
// available while still scrolling a full dead frame enough to make room.
// Exactly one blank line separates the previous visible content and banner.
// A non-empty hint follows the close hint on the same line, after " · ".
func writeExitBanner(e *emulator, code int, hint, reason string) {
	if reason == "" {
		reason = fmt.Sprintf("exit %d", code)
	} else {
		code = 1 // The stream failed even if the local relay exited successfully.
	}
	status := e.logNotice(code, reason)
	_, _ = e.Write([]byte(termio.SessionEndResetInPlace))
	row, hasContent := e.lastContentRow()
	sep := "\r\n"
	if hasContent {
		sep += "\r\n"
	}
	closeHint := ExitCloseHint
	if hint != "" {
		closeHint += " · " + hint
	}
	_, _ = e.Write([]byte(fmt.Sprintf("\x1b[%d;1H", row+1) + sep + "\x1b[K" + status +
		"\r\n\x1b[K\x1b[38;5;243m" + closeHint + "\x1b[0m\r\n"))
}

// ExitCloseHint starts the end banner's last line; an EndHint follows it.
const ExitCloseHint = "Press Enter to close"

// SendInput shares one ordered queue with terminal query replies.
func (s *Session) SendInput(p []byte) error {
	// The cooked PTY would turn Ctrl+C into a signal during setup. A held
	// queue must not delay that interrupt behind the rest of the typeahead.
	if len(p) == 1 && p[0] == 3 && s.writer != nil &&
		s.writer.interruptHeld(func() { s.Signal(syscall.SIGINT) }) {
		return nil
	}
	_, err := s.input.Write(p)
	return err
}

func (s *Session) PrepareInput(prepare func(context.Context) ([]byte, error)) error {
	return s.writer.Transform(prepare)
}

func (s *Session) Host() *session.HostClient {
	if s.managed == nil {
		return nil
	}
	return s.managed.host
}

// TakeInputError consumes a pending input-queue error for the UI status line.
func (s *Session) TakeInputError() error {
	return s.writer.takeError()
}

// TakeViewError consumes a fatal managed-attachment diagnostic. Keep it
// separate from transient input notices so the TUI can show a command result
// in its palette, or defer presentation while a palette command is running.
func (s *Session) TakeViewError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.viewError
	s.viewError = nil
	return err
}

// Resize propagates a new geometry to both the PTY (SIGWINCH to the
// child) and the emulator grid.
func (s *Session) Resize(rows, cols int) error {
	g := s.LocalGeometry()
	g.Rows, g.Cols = max(rows, 1), max(cols, 1)
	return s.ResizeGeometry(g)
}

func (s *Session) ResizeGeometry(g terminal.Geometry) error {
	// Remember this viewer's geometry even while the live replica waits for
	// canonical resize events. Completed tabs resize locally without a PTY.
	if err := s.emulator.ResizeGeometry(g); err != nil {
		return err
	}
	select {
	case <-s.done:
		return nil
	default:
	}
	if s.managed != nil {
		select {
		case <-s.managed.sizes:
		default:
		}
		select {
		case s.managed.sizes <- g:
		default:
		}
		if s.managed.active.Load() {
			return nil
		}
	}
	err := resizePTYGeometry(s.ptmx, g)
	// The pump closes the PTY only after the child exits, before Done: a
	// resize in that window is local, as for a completed tab.
	select {
	case <-s.exited:
		return nil
	default:
	}
	return err
}

// Done closes when the PTY stream has ended (child exited or killed).
func (s *Session) Done() <-chan struct{} { return s.done }

// HolderView reports whether the session is a managed view whose holder
// handshake is established: its agent session outlives this client.
func (s *Session) HolderView() bool { return s.managed != nil && s.managed.active.Load() }

// RequestDetach passes the detach keys on to a yoloctl client that has no
// session yet. Only an attach in progress listens (see forwardDetachRequests
// in cmd/yoloctl); a Go program takes no action on this signal otherwise.
func (s *Session) RequestDetach() { s.Signal(syscall.SIGUSR1) }

// Signal sends sig to the direct child only.
func (s *Session) Signal(sig os.Signal) {
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Signal(sig)
	}
}

// Wait blocks until the pump finishes (child exited + status written) or
// timeout elapses — on timeout the child is killed, which makes the pump
// finish. Returns the child's exit error.
func (s *Session) Wait(timeout time.Duration) error {
	select {
	case <-s.done:
	case <-time.After(timeout):
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		<-s.done
	}
	if s.managed != nil {
		return errors.Join(s.waitErr, s.managed.err)
	}
	return s.waitErr
}

// Close releases the pane's terminal. Ordinary subprocesses are force-
// terminated. Native chat gets one asynchronous drain of its accepted writes
// before the host kills an unresponsive child.
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		if s.managed != nil {
			s.managed.cancel()
		}
		if s.cmd != nil && s.cmd.Process != nil {
			if s.chatClosing != nil {
				close(s.chatClosing)
				if s.cmd.Process.Signal(syscall.SIGUSR1) == nil {
					go func() {
						_ = s.Wait(2 * time.Minute)
						_ = s.emulator.Close()
					}()
					return
				}
			}
			_ = s.cmd.Process.Kill()
		}
		<-s.done
		_ = s.emulator.Close()
	})
}

// dropEnv returns base without any KEY=... entry for key.
func dropEnv(base []string, key string) []string {
	out := make([]string, 0, len(base))
	for _, kv := range base {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return out
}

// hostColors is the host's reduced color depth for termio.HostColorsEnv,
// detected once as the TUI's own program detects it (its output is
// os.Stdout); empty when the host shows 256 colors or more.
var hostColors = sync.OnceValue(func() string {
	return termio.HostColors(colorprofile.Detect(os.Stdout, os.Environ()))
})

// childEnv is a tab child's environment: the embedded terminal's TERM, the
// nesting mark, and the host's real color depth when it is lower, so a
// native view draws what the host can show. An inherited value is replaced.
func childEnv(base []string) []string {
	return forceEnv(base, "TERM=xterm-256color", "YOLOCTL_TUI=1", termio.HostColorsEnv+"="+hostColors())
}

// forceEnv returns base with each KEY=VALUE in forced applied,
// replacing any existing KEY entry.
func forceEnv(base []string, forced ...string) []string {
	out := make([]string, 0, len(base)+len(forced))
	for _, kv := range base {
		drop := false
		for _, f := range forced {
			if eq := strings.IndexByte(f, '='); eq > 0 && strings.HasPrefix(kv, f[:eq+1]) {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return append(out, forced...)
}

// CopiesImages reports whether copying this session's selection maps preview
// image cells to attachment chips (native chat sessions only).
func (s *Session) CopiesImages() bool { return s.imageCopy }

// SendImage sends a host frame (capability, ready, error) on the session's
// image control channel. It fails when the session has no channel or the
// channel has closed.
func (s *Session) SendImage(f chatimage.Frame) error {
	if s.imageConn == nil {
		return errors.New("term: session has no image channel")
	}
	// A child that stops reading holds this pane's image writer only, up to
	// the bound.
	_ = s.imageFile.SetWriteDeadline(time.Now().Add(s.writeBound))
	return s.imageConn.Send(f)
}

// QueueImage queues a frame for the session's image writer without waiting;
// false when the session has no image channel or the queue is full (the
// pane keeps its chip).
func (s *Session) QueueImage(f chatimage.Frame) bool {
	if s.imageQueue == nil {
		return false
	}
	select {
	case s.imageQueue <- f:
		return true
	default:
		return false
	}
}

// QueueStepClick queues a step click for the session's step writer without
// waiting; a full queue drops it.
func (s *Session) QueueStepClick(offset int) bool {
	if s.stepQueue == nil {
		return false
	}
	select {
	case s.stepQueue <- offset:
		return true
	default:
		return false
	}
}

// writeQueued runs one channel writer until next reports the session ended.
func (s *Session) writeQueued(next func() bool) {
	for next() {
	}
}

// CloseImageChannel closes the session's image channel (the session goes on);
// later sends fail at once.
func (s *Session) CloseImageChannel() {
	if s.imageConn != nil {
		_ = s.imageConn.Close()
	}
}

// SendStepClick tells the child that a row of its steps block was clicked,
// as that row's offset from the cursor row. A child that is not drawing
// steps ignores it; one that stops reading never holds the sender.
func (s *Session) SendStepClick(offset int) error {
	if s.stepFile == nil {
		return errors.New("term: session has no step click channel")
	}
	// Only a child that stopped reading with a full socket buffer reaches
	// the bound; the queue in front of it keeps the event loop free.
	_ = s.stepFile.SetWriteDeadline(time.Now().Add(s.writeBound))
	return termio.WriteStepClick(s.stepFile, offset)
}

// HasImageChannel reports whether the session was given an image channel.
func (s *Session) HasImageChannel() bool { return s.imageConn != nil }

// channelWriteFailSafe bounds one image or step-click write, or the reading of
// an ended child's requests, when nothing else ends it (the sweep's 2-minute
// fail-safe): a child stopped briefly, as with Ctrl+Z, keeps its channels.
const channelWriteFailSafe = 2 * time.Minute

// Queue bounds of a session's private channel writers: overflow is dropped.
const (
	imageQueueCap = 64
	stepQueueCap  = 8
)
