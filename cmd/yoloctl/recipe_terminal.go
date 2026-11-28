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
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/spf13/cobra"
)

// recipeLaunch is the running launch a run read from the inventory: it
// attaches to exactly that session or to nothing.
type recipeLaunch struct {
	Generation uint64
	Holder     string
}

// errRecipeSessionChanged is an exact attach refused because the session
// is no longer the launch the run read: the worker's marked outcome, or the
// holder's own refusal.
var errRecipeSessionChanged = errors.New("the box's session changed after this run read it; nothing was sent")

// boxUseTerminal drives one structured box use attachment through the same
// box.attach path a person's `box attach --box-use` takes, naming the exact
// session (never starting one). Its frames stay private to the run.
type boxUseTerminal struct {
	send    *io.PipeWriter
	replies chan json.RawMessage
	done    chan error
	refused *refusalRecords
	mu      sync.Mutex
	next    int
	ended   error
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
func startBoxUseTerminal(ctx context.Context, target controllerTarget, box string, launch recipeLaunch) (*boxUseTerminal, error) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "/"
	}
	in, send := io.Pipe()
	out, write := io.Pipe()
	t := &boxUseTerminal{send: send, replies: make(chan json.RawMessage, 16), done: make(chan error, 1), refused: &refusalRecords{}}
	cmd := &cobra.Command{}
	cmd.SetContext(context.WithValue(ctx, boxUseLogKey{}, controller.LogSink(t.refused)))
	cmd.SetIn(in)
	cmd.SetOut(write)
	var diag bytes.Buffer
	cmd.SetErr(&diag)
	req := controller.Request{ID: rand.Text(), Method: "box.attach", Space: target.Space, Args: []string{box}, Dash: -1, Cwd: cwd,
		Flags: map[string][]string{
			"box-use":         {"true"},
			"no-autoupdate":   {"true"},
			"chat-generation": {strconv.FormatUint(launch.Generation, 10)},
			"chat-holder":     {launch.Holder},
		}}
	go func() {
		err := callControllerBoxUse(cmd, target, req)
		_ = write.CloseWithError(io.EOF)
		t.done <- err
	}()
	go func() {
		defer close(t.replies)
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			t.replies <- append(json.RawMessage(nil), sc.Bytes()...)
		}
		_ = out.Close()
		// Nobody reads requests once the attachment ended: fail any write.
		_ = in.CloseWithError(errors.New("the box use attachment ended"))
	}()
	var hello struct {
		Type string `json:"type"`
	}
	raw, err := t.reply(ctx)
	if err == nil {
		err = json.Unmarshal(raw, &hello)
	}
	if err == nil && hello.Type != "ready" {
		err = fmt.Errorf("box use began with %q, not ready", hello.Type)
	}
	if err != nil {
		cause := t.close()
		switch {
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
		return nil, ctx.Err()
	}
}

type boxUseReply struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Error    string `json:"error"`
	TimedOut bool   `json:"timed_out"`
}

// call sends one request and returns its reply (replies come in order).
func (t *boxUseTerminal) call(ctx context.Context, fields map[string]any) (json.RawMessage, boxUseReply, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended != nil {
		return nil, boxUseReply{}, t.ended
	}
	t.next++
	id := "r" + strconv.Itoa(t.next)
	fields["id"] = id
	line, err := json.Marshal(fields)
	if err != nil {
		return nil, boxUseReply{}, err
	}
	if _, err := t.send.Write(append(line, '\n')); err != nil {
		t.ended = fmt.Errorf("the box use attachment ended: %w", err)
		return nil, boxUseReply{}, t.ended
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

// input sends text or a key; anything but the holder's acceptance after
// the request was written is an unknown delivery, never resent.
func (t *boxUseTerminal) input(ctx context.Context, fields map[string]any) error {
	_, r, err := t.call(ctx, fields)
	switch {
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

// close detaches (the end of its requests detaches box use after them) and
// returns how the attachment ended.
func (t *boxUseTerminal) close() error {
	t.mu.Lock()
	_ = t.send.Close()
	t.mu.Unlock()
	go func() {
		for range t.replies {
		}
	}()
	return <-t.done
}
