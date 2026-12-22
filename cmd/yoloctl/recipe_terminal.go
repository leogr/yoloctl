package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/spf13/cobra"
)

// recipeLaunch is the exact session read from inventory. Generation names
// a tracked launch. Declaration names an existing untracked holder's box.
// Selector binds a new-session origin to the verified launch without
// sending its private token to the caller.
type recipeLaunch struct {
	Generation  uint64
	Holder      string
	Declaration string
	Selector    string
}

// errRecipeSessionChanged is an exact attach refused because the session
// is no longer the launch the run read: the worker's marked outcome, or the
// holder's own refusal.
var errRecipeSessionChanged = errors.New("the box's session changed after this run read it; nothing was sent")

// boxUseTerminal drives one structured box use attachment through the same
// box.attach path a person's `box attach --box-use` takes, naming the exact
// session (never starting one). Its frames stay private to the run.
type boxUseTerminal struct {
	send     net.Conn
	replies  chan json.RawMessage
	done     chan error
	refused  *refusalRecords
	cancel   context.CancelFunc
	failSafe time.Duration
	mu       sync.Mutex
	next     int
	ended    error
}

// refusalRecords notices the worker's outcome record that marks an exact
// attachment refused because its session changed (ExactSessionRefusalKey).
type refusalRecords struct {
	mu      sync.Mutex
	changed bool
}

func (r *refusalRecords) Handle(_ context.Context, rec slog.Record) error {
	rec.Attrs(func(a slog.Attr) bool {
		if a.Key == ExactSessionRefusalKey {
			r.mu.Lock()
			r.changed = true
			r.mu.Unlock()
			return false
		}
		return true
	})
	return nil
}

func (r *refusalRecords) sessionChanged() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.changed
}

// boxUseLogKey carries a structured-record sink into callControllerBoxUse,
// so a caller reads the worker's typed outcome fields.
type boxUseLogKey struct{}

func boxUseLogSink(ctx context.Context) controller.LogSink {
	sink, _ := ctx.Value(boxUseLogKey{}).(controller.LogSink)
	return sink
}

// startBoxUseTerminal attaches and waits for the ready reply. Every refusal
// keeps its own reason; only a changed session is errRecipeSessionChanged.
// oneInput selects the private attachment whose every input is one holder
// packet and which can submit /status with Enter (recipe.OneInputStatus).
func startBoxUseTerminal(ctx context.Context, target controllerTarget, box string, launch recipeLaunch, failSafe time.Duration, oneInput bool) (*boxUseTerminal, error) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "/"
	}
	attachCtx, cancel := context.WithCancel(ctx)
	in, send := net.Pipe()
	out, write := io.Pipe()
	t := &boxUseTerminal{send: send, replies: make(chan json.RawMessage, 16), done: make(chan error, 1),
		refused: &refusalRecords{}, cancel: cancel, failSafe: failSafe}
	stop := context.AfterFunc(attachCtx, func() { _ = in.Close(); _ = out.Close() })
	cmd := &cobra.Command{}
	attachValues := context.WithValue(attachCtx, boxUseLogKey{}, controller.LogSink(t.refused))
	if oneInput {
		attachValues = context.WithValue(attachValues, boxUseRecipeInputKey{}, true)
	}
	cmd.SetContext(attachValues)
	cmd.SetIn(in)
	cmd.SetOut(write)
	var diag bytes.Buffer
	cmd.SetErr(&diag)
	flags := map[string][]string{
		"box-use":       {"true"},
		"no-autoupdate": {"true"},
		"chat-holder":   {launch.Holder},
	}
	if launch.Declaration == "" {
		flags["chat-generation"] = []string{strconv.FormatUint(launch.Generation, 10)}
	} else {
		identity := launch.Declaration
		if launch.Selector != "" {
			identity += ":" + launch.Selector
		}
		flags[recipeDeclarationFlag] = []string{identity}
	}
	req := controller.Request{ID: rand.Text(), Method: "box.attach", Space: target.Space, Args: []string{box}, Dash: -1, Cwd: cwd, Flags: flags}
	go func() {
		err := callControllerBoxUse(cmd, target, req)
		_ = write.CloseWithError(io.EOF)
		t.done <- err
	}()
	go func() {
		defer close(t.replies)
		defer func() {
			stop()
			_ = out.Close()
			_ = in.Close() // fail requests once the attachment ends
		}()
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			select {
			case t.replies <- append(json.RawMessage(nil), sc.Bytes()...):
			case <-attachCtx.Done():
				return
			}
		}
	}()
	var hello struct {
		Type string `json:"type"`
	}
	readyCtx, finishReady := recipe.ScreenWaitContext(ctx, failSafe)
	defer finishReady()
	raw, err := t.reply(readyCtx)
	if err == nil {
		err = json.Unmarshal(raw, &hello)
	}
	if err == nil && hello.Type != "ready" {
		err = fmt.Errorf("box use began with %q, not ready", hello.Type)
	}
	if err != nil {
		cause := t.close(readyCtx)
		switch {
		case readyCtx.Err() != nil:
			return nil, context.Cause(readyCtx)
		case t.refused.sessionChanged() || session.IsSessionChanged(cause) || errors.Is(cause, errExactSessionChanged):
			return nil, errRecipeSessionChanged
		case cause != nil:
			return nil, cause
		}
		return nil, err
	}
	return t, nil
}

// reply is the next reply, or why none will come.
func (t *boxUseTerminal) reply(ctx context.Context) (json.RawMessage, error) {
	select {
	case raw, ok := <-t.replies:
		if !ok {
			return nil, errors.New("the box use attachment ended")
		}
		return raw, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

type boxUseReply struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Error    string `json:"error"`
	TimedOut bool   `json:"timed_out"`
}

// boxUseUnsent marks a request that put no bytes on the stream.
type boxUseUnsent struct{ error }

func (e boxUseUnsent) Unwrap() error { return e.error }

// call sends one request and returns its reply (replies come in order).
func (t *boxUseTerminal) call(ctx context.Context, fields map[string]any) (json.RawMessage, boxUseReply, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended != nil {
		return nil, boxUseReply{}, boxUseUnsent{t.ended}
	}
	t.next++
	id := "r" + strconv.Itoa(t.next)
	fields["id"] = id
	line, err := json.Marshal(fields)
	if err != nil {
		return nil, boxUseReply{}, boxUseUnsent{err}
	}
	ctx, cancel := recipe.ScreenWaitContext(ctx, t.failSafe)
	defer cancel()
	if err := t.writeRequest(ctx, append(line, '\n')); err != nil {
		return nil, boxUseReply{}, err
	}
	for {
		raw, err := t.reply(ctx)
		if err != nil {
			if ctx.Err() == nil {
				t.ended = err // the attachment ended
			}
			// A step's deadline leaves the attachment usable: its late
			// reply is skipped by request ID.
			return nil, boxUseReply{}, err
		}
		var r boxUseReply
		if err := json.Unmarshal(raw, &r); err != nil {
			t.ended = err
			return nil, boxUseReply{}, err
		}
		if r.Type == "exit" {
			t.ended = errors.New("the session ended")
			return nil, r, t.ended
		}
		if r.ID != id {
			continue // a reply to no request of this run
		}
		return raw, r, nil
	}
}

// A deadline before any byte is written leaves the stream usable. If only
// part of a request was written, close the stream before another can follow.
func (t *boxUseTerminal) writeRequest(ctx context.Context, line []byte) error {
	if ctx.Err() != nil {
		return boxUseUnsent{context.Cause(ctx)}
	}
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = t.send.SetWriteDeadline(time.Now())
		close(interrupted)
	})
	n, err := t.send.Write(line)
	if !stop() {
		<-interrupted
		_ = t.send.SetWriteDeadline(time.Time{})
	}
	if err == nil {
		return nil
	}
	if n == 0 && ctx.Err() != nil {
		return boxUseUnsent{context.Cause(ctx)}
	}
	_ = t.send.Close()
	t.ended = fmt.Errorf("the box use attachment ended: %w", err)
	if n == 0 {
		return boxUseUnsent{t.ended}
	}
	return t.ended
}

func (t *boxUseTerminal) screen(ctx context.Context) (recipe.Frame, error) {
	raw, r, err := t.call(ctx, map[string]any{"op": "screen"})
	if err != nil {
		return recipe.Frame{}, err
	}
	if r.Type == "error" {
		return recipe.Frame{}, errors.New(r.Error)
	}
	f, ok, err := recipe.ScreenFrame(raw)
	if err != nil || !ok {
		return recipe.Frame{}, fmt.Errorf("box use gave no full screen: %v", err)
	}
	return f, nil
}

func (t *boxUseTerminal) Look(ctx context.Context) (recipe.Frame, error) { return t.screen(ctx) }

func (t *boxUseTerminal) Wait(ctx context.Context, since uint64, timeout time.Duration) (recipe.Frame, error) {
	ms := int(timeout / time.Millisecond)
	if d, ok := ctx.Deadline(); ok {
		ms = min(ms, int(time.Until(d)/time.Millisecond))
	}
	ms = max(0, min(ms, 60000))
	_, r, err := t.call(ctx, map[string]any{"op": "wait", "since": since, "timeout_ms": ms})
	if err != nil {
		return recipe.Frame{}, err
	}
	if r.Type == "error" {
		return recipe.Frame{}, errors.New(r.Error)
	}
	if r.TimedOut && ctx.Err() != nil {
		return recipe.Frame{}, ctx.Err()
	}
	return t.screen(ctx)
}

// input sends text or a key. An unacknowledged written request has unknown
// delivery. Only a proven unsent request or an explicit refusal is definite.
func (t *boxUseTerminal) input(ctx context.Context, fields map[string]any) error {
	_, r, err := t.call(ctx, fields)
	var unsent boxUseUnsent
	switch {
	case errors.As(err, &unsent):
		return unsent.error
	case err != nil:
		return fmt.Errorf("%w: %v", recipe.ErrInputUnknown, err)
	case r.Type == "sent":
		return nil
	case r.Type == "error":
		return errors.New(r.Error) // refused before sending: nothing went
	}
	return fmt.Errorf("%w: %s", recipe.ErrInputUnknown, r.Error)
}

func (t *boxUseTerminal) Key(ctx context.Context, name string) error {
	return t.input(ctx, map[string]any{"op": "key", "key": name})
}

func (t *boxUseTerminal) Text(ctx context.Context, text string) error {
	return t.input(ctx, map[string]any{"op": "text", "text": text})
}

// SubmitStatus sends /status and Enter in one request on the private
// attachment: one write the holder queues whole, or nothing.
func (t *boxUseTerminal) SubmitStatus(ctx context.Context) error {
	return t.input(ctx, map[string]any{"op": "submit_status"})
}

// close detaches (the end of its requests detaches box use after them) and
// returns how the attachment ended.
func (t *boxUseTerminal) close(ctx context.Context) error {
	defer t.cancel()
	ctx, cancel := recipe.ScreenWaitContext(ctx, t.failSafe)
	defer cancel()
	_ = t.send.Close()
	for replies := t.replies; ; {
		select {
		case err := <-t.done:
			return err
		case _, ok := <-replies:
			if !ok {
				replies = nil
			}
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}
