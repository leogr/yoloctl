package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/termio"
)

// peekFirstScreen is the allowance for an optional source: a preview with
// no screen within a minute is shown as unavailable.
const peekFirstScreen = time.Minute

// peekScreen is the part of a box-use reply the preview reads.
type peekScreen struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	TimedOut bool   `json:"timed_out"`
	Error    string `json:"error"`
	Status   *int   `json:"status"`
	Screen   *struct {
		Revision uint64   `json:"revision"`
		Rows     int      `json:"rows"`
		StartRow int      `json:"start_row"`
		Lines    []string `json:"lines"`
		Cursor   struct {
			Row     int  `json:"row"`
			Col     int  `json:"col"`
			Visible bool `json:"visible"`
		} `json:"cursor"`
	} `json:"screen"`
}

// chatPeeker starts read-only screens for the Your call view. Each one is a
// `box attach --box-use` child bound to the exact session (the guard flags
// of an exact chat attachment: existing holder only, never a start): the
// preview only ever asks it for the screen and waits for changes, so it
// sends no input and no resize.
func chatPeeker(ctx context.Context, space string, resolve func(ctx context.Context, account string) tea.Msg, send func(tea.Msg)) func(chatui.PeekRequest) chatui.PeekHandle {
	return func(req chatui.PeekRequest) chatui.PeekHandle {
		ctx, cancel := context.WithCancel(ctx)
		frames := newPeekPump(ctx, send)
		// The one-minute allowance starts at selection and covers the
		// member lookup as well as the first screen.
		first := time.AfterFunc(peekFirstScreen, func() {
			frames.put(chatui.PeekFrameMsg{Key: req.Key, Err: "no screen within a minute"})
			cancel()
		})
		go func() {
			err := runChatPeek(ctx, space, resolve, req, func(f chatui.PeekFrameMsg) {
				if f.Err == "" {
					first.Stop()
				}
				frames.put(f)
			})
			if err != nil && ctx.Err() == nil {
				first.Stop()
				frames.put(chatui.PeekFrameMsg{Key: req.Key, Err: err.Error()})
			}
		}()
		return readOnlyPeek(func() { first.Stop(); cancel() })
	}
}

// readOnlyPeek is the read-only preview's handle: it takes no input.
type readOnlyPeek func()

func (stop readOnlyPeek) Stop()                 { stop() }
func (readOnlyPeek) Send(chatui.PeekInput) bool { return false }
func (readOnlyPeek) Activate()                  {}

// peekPump delivers a peek's frames to the view, at most one waiting: a
// newer frame replaces one the view has not taken yet.
type peekPump struct {
	mu      sync.Mutex
	pending *chatui.PeekFrameMsg
	// refusals are never replaced by a newer screen; they go first.
	refusals []chatui.PeekFrameMsg
	ready    chan struct{}
}

func newPeekPump(ctx context.Context, send func(tea.Msg)) *peekPump {
	p := &peekPump{ready: make(chan struct{}, 1)}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-p.ready:
			}
			p.mu.Lock()
			frame, refusals := p.pending, p.refusals
			p.pending, p.refusals = nil, nil
			p.mu.Unlock()
			for _, r := range refusals {
				send(r)
			}
			if frame != nil {
				send(*frame)
			}
		}
	}()
	return p
}

func (p *peekPump) put(frame chatui.PeekFrameMsg) {
	p.mu.Lock()
	if frame.InputErr != "" {
		p.refusals = append(p.refusals, frame)
	} else {
		p.pending = &frame
	}
	p.mu.Unlock()
	select {
	case p.ready <- struct{}{}:
	default:
	}
}

// runChatPeek resolves the member again, refuses anything but the observed
// running box, and streams the child's screens until ctx ends.
func runChatPeek(ctx context.Context, space string, resolve func(context.Context, string) tea.Msg, req chatui.PeekRequest, put func(chatui.PeekFrameMsg)) error {
	_, attach, err := chatPeekAttach(ctx, space, resolve, req)
	if err != nil {
		return err
	}
	self, err := peekExecutable()
	if err != nil {
		return err
	}
	args := append(attach, "--box-use", "--no-autoupdate")
	c := exec.CommandContext(ctx, self, args...)
	c.Env = viewChildEnv()
	in, err := c.StdinPipe()
	if err != nil {
		return err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr peekStderr
	c.Stderr = &stderr
	if err := c.Start(); err != nil {
		return err
	}
	defer func() { _ = in.Close(); _ = c.Wait() }()
	err = peekLoop(out, in, func(f chatui.PeekFrameMsg) {
		f.Key = req.Key
		put(f)
	})
	var outcome peekOutcome
	if err != nil && ctx.Err() == nil && !errors.As(err, &outcome) {
		// The child ended without saying why on its protocol, possibly
		// before it read a request (a closed request pipe): its own last
		// line says why, such as a holder refusal. A structured outcome is
		// kept as it is.
		_ = in.Close()
		_ = c.Wait()
		if reason := stderr.last(); reason != "" {
			return errors.New(reason)
		}
	}
	return err
}

// chatPeekAttach is the guarded `box attach` argv that a screen of req
// joins, and the box it names: a member's after resolving its membership
// again (refusing anything but the observed running box), or a box outside
// the room's by its exact session, with no lookup (its final admission
// checks the space's disk, declaration ID, generation and holder).
func chatPeekAttach(ctx context.Context, space string, resolve func(context.Context, string) tea.Msg, req chatui.PeekRequest) (string, []string, error) {
	if req.Launch.Box != "" {
		tab := termio.TabRequest{Op: "attach", Space: space, Box: req.Launch.Box, ChatDiskID: req.Launch.Disk, ChatDeclarationID: req.Launch.BoxID,
			ChatGeneration: req.Launch.Generation, ChatHolder: req.Launch.Holder}
		if err := tab.ValidateExactSession(); err != nil {
			return "", nil, err
		}
		return tab.Box, tab.ExactSessionArgs(), nil
	}
	msg, ok := resolve(ctx, req.Account).(chatui.AttachTargetMsg)
	switch {
	case !ok:
		return "", nil, errors.New("the participant lookup gave no answer")
	case msg.Err != nil:
		return "", nil, msg.Err // the lookup's own reason
	case msg.Target.State != "running":
		return "", nil, fmt.Errorf("the box is %s", msg.Target.State)
	case msg.Target.BoxID != req.Launch.BoxID:
		return "", nil, errors.New("this session changed")
	}
	t := msg.Target
	tab := termio.TabRequest{Op: "attach", Space: space, Box: t.Box, ChatRoomID: t.RoomID, ChatMemberID: t.MemberID, ChatBoxID: t.BoxID,
		ChatGeneration: req.Launch.Generation, ChatHolder: req.Launch.Holder}
	if err := tab.ValidateChat(); err != nil {
		return "", nil, err
	}
	return t.Box, tab.ChatAttachArgs(), nil
}

// peekExecutable is the yoloctl the preview child runs.
var peekExecutable = os.Executable

// peekOutcome is the child's own structured end: an error, an exit or a
// detach it reported on its protocol.
type peekOutcome string

func (o peekOutcome) Error() string { return string(o) }

// errPeekEnded is a child that ended without saying why on its protocol.
var errPeekEnded = errors.New("the preview ended")

// peekStderr keeps the child's last diagnostic line, bounded.
type peekStderr struct {
	mu  sync.Mutex
	buf []byte
}

func (s *peekStderr) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(s.buf, p...)
	if len(s.buf) > 4096 {
		s.buf = s.buf[len(s.buf)-4096:]
	}
	return len(p), nil
}

func (s *peekStderr) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(s.buf)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// peekLoop asks for the screen, then waits for each change and asks again.
// It sends only screen and wait requests.
func peekLoop(out io.Reader, in io.Writer, frame func(chatui.PeekFrameMsg)) error {
	request := func(id, op string, since uint64) error {
		r := map[string]any{"id": id, "op": op}
		if op == "wait" {
			r["since"], r["timeout_ms"] = since, 30000
		}
		b, _ := json.Marshal(r)
		_, err := in.Write(append(b, '\n'))
		return err
	}
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	n, revision := 0, uint64(0)
	// A closed request pipe stops the writing only: the child may already
	// have written its outcome, so stdout is read to its end first.
	var writeErr error
	next := func(op string) {
		if writeErr != nil {
			return
		}
		n++
		writeErr = request(fmt.Sprintf("%d", n), op, revision)
	}
	next("screen")
	for scanner.Scan() {
		var r peekScreen
		if json.Unmarshal(scanner.Bytes(), &r) != nil {
			continue
		}
		switch {
		case r.Error != "":
			return peekOutcome(r.Error)
		case r.Type == "exit" && r.Status != nil && *r.Status != 0:
			return peekOutcome(fmt.Sprintf("the session ended with status %d", *r.Status))
		case r.Type == "exit":
			return peekOutcome("the session ended")
		case r.Type == "detached":
			return peekOutcome("the preview was detached")
		case r.Type == "screen" && r.Screen != nil:
			s := r.Screen
			revision = s.Revision
			frame(chatui.PeekFrameMsg{Lines: s.Lines, Rows: s.Rows, StartRow: s.StartRow, CursorRow: s.Cursor.Row, CursorCol: s.Cursor.Col, CursorVisible: s.Cursor.Visible})
			next("wait")
		case r.Type == "wait":
			// Changed or timed out: take the whole bounded screen again.
			next("screen")
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	// No outcome on the protocol: the caller asks the child's stderr.
	return errPeekEnded
}
