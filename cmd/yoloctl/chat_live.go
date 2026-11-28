package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui"
	"github.com/spf13/cobra"
)

// The live view is a private frontend of `box attach` for the chat's On you
// view: it keeps its own copy of the session's terminal, draws it styled,
// and encodes keys and pastes in that terminal's current modes, as a pane
// does. It never sends a resize or colours, and it runs only with the
// exact-session guard flags, so it joins only the observed running holder.

const chatViewFlag = "chat-view"

// liveQueue bounds input waiting for the session; a full queue refuses the
// whole input rather than dropping part of it.
const liveQueue = 256

type chatViewIOKey struct{}

// chatViewIO connects the in-process frontend to the chat: frames out,
// input in, and input refusals back.
type chatViewIO struct {
	frame   func(chatui.PeekFrameMsg)
	inputs  <-chan []byte
	replica *liveReplica
}

// liveReplica is the frontend's terminal copy.
type liveReplica struct {
	mu sync.Mutex
	vt *terminal.Terminal
}

func (r *liveReplica) KeyboardFlags() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.vt == nil {
		return 0
	}
	return r.vt.Get(8)
}

func (r *liveReplica) EncodeKey(k terminal.Key) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.vt == nil {
		return nil, errors.New("the live screen has not started")
	}
	return r.vt.EncodeKey(k)
}

func (r *liveReplica) bracketedPaste() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.vt != nil && r.vt.Mode(2004)
}

// apply takes one view event, as the box-use frontend does: snapshot,
// canonical size and output; nothing else has an effect here.
func (r *liveReplica) apply(ctx context.Context, e session.ViewEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(e.Snapshot) > 0 {
		vt, err := terminal.RestoreSnapshot(ctx, e.Snapshot, func([]byte) {})
		if err != nil {
			return err
		}
		if r.vt != nil {
			_ = r.vt.Close()
		}
		r.vt = vt
	}
	if r.vt == nil {
		return errors.New("live view: missing initial snapshot")
	}
	if e.Size.Rows > 0 {
		if err := r.vt.ResizeGeometry(e.Size); err != nil {
			return err
		}
	}
	if e.EndHold {
		r.vt.EndHold()
	}
	if len(e.Data) > 0 {
		if _, err := r.vt.Write(e.Data); err != nil {
			return err
		}
	}
	return nil
}

// frame is the replica's live grid, styled, with its cursor.
func (r *liveReplica) frame() (chatui.PeekFrameMsg, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.vt == nil {
		return chatui.PeekFrameMsg{}, errors.New("no screen yet")
	}
	f, err := r.vt.Frame(false)
	if err != nil {
		return chatui.PeekFrameMsg{}, err
	}
	lines := f.Lines
	if f.GridStart >= 0 && f.GridStart <= len(lines) {
		lines = lines[f.GridStart:]
	}
	row := f.Cursor.Y - f.GridStart
	return chatui.PeekFrameMsg{Styled: true, Lines: append([]string(nil), lines...), Rows: f.Rows, Cols: f.Cols,
		CursorRow: row, CursorCol: f.Cursor.X, CursorVisible: f.Cursor.Visible && row >= 0 && row < len(lines)}, nil
}

func (r *liveReplica) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.vt != nil {
		_ = r.vt.Close()
		r.vt = nil
	}
}

// callControllerChatView runs the live frontend over the ordinary
// controller attach, like callControllerBoxUse: same request, private view
// pair, the request's stdin carrying only the bytes the chat sent.
func callControllerChatView(cmd *cobra.Command, target controllerTarget, req controller.Request) error {
	cio, ok := cmd.Context().Value(chatViewIOKey{}).(*chatViewIO)
	if !ok || req.Method != "box.attach" {
		return asUserError(errors.New("--chat-view is the chat's own live view"))
	}
	if !target.Operator {
		prefs, err := config.LoadTUI()
		if err != nil {
			return err
		}
		req.Session = &controller.SessionPreferences{RingBytes: prefs.Session.RingBufferBytes, TitleTemplate: prefs.GetBoxTitleTemplate(), AgentIcons: prefs.AgentIconGlyphs(), Terminal: termio.CurrentTerminalIdentity()}
	}
	local, remote, err := termio.ViewPair()
	if err != nil {
		return err
	}
	defer func() { _ = local.Close(); _ = remote.Close() }()
	input, send := io.Pipe()
	defer func() { _ = input.Close(); _ = send.Close() }()
	signals := make(chan int, 1)
	var detaching atomic.Bool
	view := &closingView{ReadWriteCloser: local, detaching: &detaching, signals: signals}
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	// The call drains its receipt after the view ends, as box use does, and
	// is then canceled: leaving never strands a call on a silent peer.
	callCtx, callCancel := context.WithCancel(context.WithoutCancel(cmd.Context()))
	defer callCancel()
	done := make(chan error, 1)
	req.View, req.Terminal, req.Term = true, false, "xterm-256color"
	var stderr peekStderr
	go func() {
		err := target.Call(callCtx, req, controller.ClientIO{In: input, Out: &stderr, Err: &stderr,
			View: &drainingView{ReadWriteCloser: remote, detaching: &detaching}, Signals: signals})
		_ = input.Close()
		_ = remote.Close()
		done <- err
	}()
	stop := context.AfterFunc(ctx, func() { _ = send.Close(); _ = view.Close() })
	defer stop()
	replica := cio.replica
	defer replica.close()
	// One writer, in order, apart from the frames: a blocked session never
	// stops the screen from updating.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case b, ok := <-cio.inputs:
				if !ok {
					return
				}
				if _, err := send.Write(b); err != nil {
					return
				}
			}
		}
	}()
	frontErr := session.Attach(ctx, view, session.AttachIO{OnEvent: func(e session.ViewEvent) error {
		if err := replica.apply(ctx, e); err != nil {
			return err
		}
		if f, err := replica.frame(); err == nil {
			cio.frame(f)
		}
		return nil
	}})
	_ = view.Close()
	_ = send.Close()
	// Wait for the call's own receipt as long as the caller does; only when
	// the caller leaves, cancel the call and join it, with the two-minute
	// fail-safe for that single detached wait. A receipt received at any
	// point is the outcome.
	var remoteErr error
	select {
	case remoteErr = <-done:
	case <-ctx.Done():
		remoteErr = joinLiveCall(done, callCancel, req)
	}
	return liveOutcome(ctx, remoteErr, frontErr, stderr.last())
}

// liveJoinFailSafe ends the single wait for a canceled call nothing else
// can end.
var liveJoinFailSafe = 2 * time.Minute

// joinLiveCall cancels the call and takes its receipt, or names the
// outcome unknown after the fail-safe.
func joinLiveCall(done <-chan error, cancel context.CancelFunc, req controller.Request) error {
	select {
	case err := <-done: // received already: kept, never replaced
		return err
	default:
	}
	cancel()
	select {
	case err := <-done:
		return err
	case <-time.After(liveJoinFailSafe):
		return &controller.OutcomeUnknown{ID: req.ID, Cause: errors.New("the live view's call did not end after it was canceled"), Method: req.Method, Space: req.Space}
	}
}

// liveOutcome names how a live view ended. A structured outcome comes
// first: an uncertain receipt with its operation ID, the controller's
// refusal, the session's exit status, the holder's refusal. A diagnostic line explains only an end
// nothing else explains.
func liveOutcome(ctx context.Context, remoteErr, frontErr error, diagnostic string) error {
	var exit *controller.ExitError
	var unknown *controller.OutcomeUnknown
	unexplained := frontErr != nil && (errors.Is(frontErr, session.ErrSessionClosed) || errors.Is(frontErr, io.EOF) || errors.Is(frontErr, io.ErrUnexpectedEOF))
	// The call's own result is known unless the call itself was canceled:
	// success, an exit, a detach or an uncertain receipt all outlast a
	// caller who left during cleanup.
	canceledCall := errors.Is(remoteErr, context.Canceled) || errors.Is(remoteErr, context.DeadlineExceeded)
	switch {
	case errors.As(remoteErr, &unknown):
		return remoteErr
	case errors.As(remoteErr, &exit) && exit.Message != "":
		return errors.New(exit.Message)
	case errors.As(remoteErr, &exit) && exit.Outcome != "":
		// A refusal the controller rendered as its outcome, such as a
		// session that changed before the holder was reached: box use shows
		// it in the log, the live view says it here.
		return errors.New(exit.Outcome)
	case errors.As(remoteErr, &exit):
		return fmt.Errorf("the session ended with status %d", exit.Status)
	case canceledCall && ctx.Err() != nil:
		return ctx.Err()
	case remoteErr != nil:
		// The controller's own reason, also when the holder was never
		// reached and the view saw only a closed handshake.
		return remoteErr
	case frontErr == nil || ctx.Err() != nil:
		return errors.New("the session ended") // the call ended cleanly
	case !unexplained && !errors.Is(frontErr, context.Canceled):
		return frontErr // the holder's refusal, with its reason
	case diagnostic != "":
		return errors.New(diagnostic)
	}
	return errors.New("the session ended")
}

// chatLiveViewer starts live views for the On you view, in this process.
func chatLiveViewer(ctx context.Context, space string, resolve func(ctx context.Context, account string) tea.Msg, send func(tea.Msg)) func(chatui.PeekRequest) chatui.PeekHandle {
	return func(req chatui.PeekRequest) chatui.PeekHandle {
		ctx, cancel := context.WithCancel(ctx)
		frames := newPeekPump(ctx, send)
		h := &liveHandle{cancel: cancel, key: req.Key, frames: frames, inputs: make(chan []byte, liveQueue)}
		first := time.AfterFunc(peekFirstScreen, func() {
			frames.put(chatui.PeekFrameMsg{Key: req.Key, Err: "no screen within a minute"})
			cancel()
		})
		h.stopFirst = func() { first.Stop() }
		go func() {
			err := runChatLive(ctx, space, resolve, req, func(f chatui.PeekFrameMsg) {
				first.Stop()
				f.Key = req.Key
				frames.put(f)
			}, h)
			if err != nil && ctx.Err() == nil {
				first.Stop()
				frames.put(chatui.PeekFrameMsg{Key: req.Key, Err: err.Error()})
			}
		}()
		return h
	}
}

// liveHandle is one running live view. Its replica encodes the input; the
// queue keeps it in order and refuses, whole, what does not fit.
type liveHandle struct {
	cancel    context.CancelFunc
	stopFirst func()
	key       string
	frames    *peekPump
	inputs    chan []byte
	replica   atomic.Pointer[liveReplica]
	mu        sync.Mutex
	// refused: an input was refused; nothing more is taken until the
	// person chooses Act here again (Activate).
	refused bool
}

func (h *liveHandle) Stop() { h.stopFirst(); h.cancel() }

// Activate is a deliberate new Act here: input is taken again.
func (h *liveHandle) Activate() {
	h.mu.Lock()
	h.refused = false
	h.mu.Unlock()
}

// Send encodes one key or paste with the session terminal's current modes
// and queues it. Nothing is sent before the screen exists; an input that
// cannot be encoded or queued is refused, whole, with its reason.
func (h *liveHandle) Send(in chatui.PeekInput) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.refused {
		return false // after a refusal nothing is taken until Act here again
	}
	refuse := func(why string) {
		h.refused = true
		h.frames.put(chatui.PeekFrameMsg{Key: h.key, InputErr: why})
	}
	r := h.replica.Load()
	if r == nil {
		refuse("the live screen has not started")
		return false
	}
	var b []byte
	switch {
	case in.Paste != "":
		if strings.ContainsRune(in.Paste, 0x1b) {
			refuse("a paste holding an escape sequence is not sent")
			return false
		}
		b = tui.PasteBytes(in.Paste, r.bracketedPaste())
	default:
		var err error
		if b, err = tui.ChildKeyBytes(r, in.Key, in.Release); err != nil {
			refuse(err.Error())
			return false
		}
	}
	if len(b) == 0 {
		return true // nothing to send (a release the session does not ask for)
	}
	select {
	case h.inputs <- b:
		return true
	default:
		refuse("input is not being taken; nothing more was sent")
		return false
	}
}

// runChatLive resolves the member again, refuses another or stopped box,
// and runs the live frontend in this process on the exact session.
func runChatLive(ctx context.Context, space string, resolve func(context.Context, string) tea.Msg, req chatui.PeekRequest, put func(chatui.PeekFrameMsg), h *liveHandle) error {
	msg, ok := resolve(ctx, req.Account).(chatui.AttachTargetMsg)
	switch {
	case !ok:
		return errors.New("the participant lookup gave no answer")
	case msg.Err != nil:
		return msg.Err
	case msg.Target.State != "running":
		return fmt.Errorf("the box is %s", msg.Target.State)
	case msg.Target.BoxID != req.Launch.BoxID:
		return errors.New("this session changed")
	}
	t := msg.Target
	tab := termio.TabRequest{Op: "attach", Space: space, Box: t.Box, ChatRoomID: t.RoomID, ChatMemberID: t.MemberID, ChatBoxID: t.BoxID,
		ChatGeneration: req.Launch.Generation, ChatHolder: req.Launch.Holder}
	if err := tab.ValidateChat(); err != nil {
		return err
	}
	replica := &liveReplica{}
	h.replica.Store(replica)
	cio := &chatViewIO{frame: put, inputs: h.inputs, replica: replica}
	root := newClientRootCmd()
	args := tab.ChatAttachArgs()
	// box attach BOX … → box attach --chat-view … -- BOX
	argv := append([]string{"box", "attach", "--" + chatViewFlag, "--no-autoupdate=true"}, args[3:]...)
	root.SetArgs(append(argv, "--", t.Box))
	root.SetIn(eofReader{})
	root.SetOut(io.Discard)
	var stderr peekStderr
	root.SetErr(&stderr)
	root.SilenceErrors, root.SilenceUsage = true, true
	err := root.ExecuteContext(context.WithValue(ctx, chatViewIOKey{}, cio))
	if err == nil && ctx.Err() == nil {
		if reason := stderr.last(); reason != "" {
			return errors.New(reason)
		}
	}
	return err
}

// eofReader is an empty stdin: the live view's input comes only from Send.
type eofReader struct{}

func (eofReader) Read([]byte) (int, error) { return 0, io.EOF }
