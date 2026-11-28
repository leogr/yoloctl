package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/terminal"
)

// liveTestHandle is a handle whose frames land in got.
// liveFrames collects a handle's frames for a test, safely across the
// pump's goroutine.
type liveFrames struct {
	mu  sync.Mutex
	got []chatui.PeekFrameMsg
}

func (f *liveFrames) list() []chatui.PeekFrameMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]chatui.PeekFrameMsg(nil), f.got...)
}

func liveTestHandle(t *testing.T, queue int) (*liveHandle, *liveFrames) {
	t.Helper()
	frames := &liveFrames{}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	h := &liveHandle{cancel: cancel, stopFirst: func() {}, key: "k", inputs: make(chan []byte, queue)}
	h.frames = newPeekPump(ctx, func(msg tea.Msg) {
		frames.mu.Lock()
		frames.got = append(frames.got, msg.(chatui.PeekFrameMsg))
		frames.mu.Unlock()
	})
	return h, frames
}

func waitFrames(t *testing.T, f *liveFrames, n int) []chatui.PeekFrameMsg {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(f.list()) < n && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	return f.list()
}

func replicaFor(t *testing.T, setup string) *liveReplica {
	t.Helper()
	vt, err := terminal.New(24, 80, 100, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vt.Close() })
	if setup != "" {
		if _, err := vt.Write([]byte(setup)); err != nil {
			t.Fatal(err)
		}
	}
	return &liveReplica{vt: vt}
}

// Keys are encoded by the session terminal's own modes: a typed y is the
// byte y; a paste is bracketed only when the session asked for it.
func TestLiveInputIsEncodedByTheSessionsTerminal(t *testing.T) {
	h, _ := liveTestHandle(t, 8)
	h.replica.Store(replicaFor(t, ""))
	h.Send(chatui.PeekInput{Key: tea.Key{Code: 'y', Text: "y"}})
	h.Send(chatui.PeekInput{Key: tea.Key{Code: tea.KeyEnter}})
	h.Send(chatui.PeekInput{Paste: "a\tb"})
	h.replica.Store(replicaFor(t, "\x1b[?2004h"))
	h.Send(chatui.PeekInput{Paste: "a\tb"})
	var got []string
	for range 4 {
		got = append(got, string(<-h.inputs))
	}
	if want := "y|\r|a\tb|\x1b[200~a\tb\x1b[201~"; strings.Join(got, "|") != want {
		t.Fatalf("bytes %q, want %q", strings.Join(got, "|"), want)
	}
}

// Nothing is sent before the screen exists; a paste holding an escape is
// refused whole; a full queue refuses the whole input and keeps order;
// after any refusal nothing is taken, not even a following Enter, until
// a deliberate Act here.
func TestLiveInputRefusalsAreWholeAndSaid(t *testing.T) {
	h, frames := liveTestHandle(t, 2)
	h.Send(chatui.PeekInput{Key: tea.Key{Code: tea.KeyEnter}})
	got := waitFrames(t, frames, 1)
	if len(got) != 1 || got[0].InputErr == "" || len(h.inputs) != 0 {
		t.Fatalf("before the screen: %+v", got)
	}
	h.replica.Store(replicaFor(t, ""))
	h.Send(chatui.PeekInput{Key: tea.Key{Code: tea.KeyEnter}})
	if len(h.inputs) != 0 {
		t.Fatal("after a refusal Enter is not taken")
	}
	h.Activate()
	h.Send(chatui.PeekInput{Paste: "ok\x1b[31m"})
	h.Send(chatui.PeekInput{Key: tea.Key{Code: tea.KeyEnter}}) // immediately after
	got = waitFrames(t, frames, 2)
	if len(got) != 2 || !strings.Contains(got[1].InputErr, "escape") || len(h.inputs) != 0 {
		t.Fatalf("escape paste then Enter: %+v queued %d", got, len(h.inputs))
	}
	h.Activate()
	for _, r := range "abc" { // a blocked session: the queue holds two
		h.Send(chatui.PeekInput{Key: tea.Key{Code: r, Text: string(r)}})
	}
	<-h.inputs // one slot frees
	h.Send(chatui.PeekInput{Key: tea.Key{Code: tea.KeyEnter}})
	got = waitFrames(t, frames, 3)
	if len(h.inputs) != 1 || len(got) != 3 || got[2].InputErr == "" {
		t.Fatalf("full queue: queued %d frames %+v", len(h.inputs), got)
	}
	if b := string(<-h.inputs); b != "b" {
		t.Fatalf("order kept and the Enter refused: %q", b)
	}
}

// A refusal is never replaced by a newer screen.
func TestRefusalSurvivesANewerScreen(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	var got []chatui.PeekFrameMsg
	p := newPeekPump(t.Context(), func(msg tea.Msg) {
		<-release
		mu.Lock()
		got = append(got, msg.(chatui.PeekFrameMsg))
		mu.Unlock()
	})
	p.put(chatui.PeekFrameMsg{Lines: []string{"1"}})
	time.Sleep(30 * time.Millisecond) // the pump now blocks on "1"
	p.put(chatui.PeekFrameMsg{InputErr: "refused"})
	p.put(chatui.PeekFrameMsg{Lines: []string{"2"}})
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n == 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 3 || got[1].InputErr != "refused" || got[2].Lines[0] != "2" {
		t.Fatalf("frames %+v", got)
	}
}

// A structured outcome wins over an earlier diagnostic line.
func TestLiveOutcomeKeepsTheStructuredReason(t *testing.T) {
	note := "earlier bridge note"
	unknown := &controller.OutcomeUnknown{ID: "op-123", Cause: errors.New("lost reply"), Method: "box.attach", Space: "work"}
	for _, tc := range []struct {
		remote, front error
		want          string
	}{
		{&controller.ExitError{Status: 3}, nil, "the session ended with status 3"},
		{&controller.ExitError{Status: 2, Rendered: true, Outcome: session.SessionChangedReason}, fmt.Errorf("%w: %w", session.ErrHandshake, io.EOF), session.SessionChangedReason},
		{&controller.ExitError{Status: 2, Rendered: true}, fmt.Errorf("%w: %w", session.ErrHandshake, io.EOF), "the session ended with status 2"},
		{&controller.ExitError{Status: 1, Message: "no box qa", Rendered: true, Outcome: "no box qa in space dev"}, nil, "no box qa"},
		{nil, errors.New(session.SessionChangedReason), session.SessionChangedReason},
		{unknown, nil, unknown.Error()},
		{nil, nil, "the session ended"}, // EXIT(0): a clean end, not the note
		{nil, session.ErrSessionClosed, note},
		{errors.New("controller generation changed; reconnect before retrying"), errors.New("session handshake: EOF"), "controller generation changed; reconnect before retrying"},
	} {
		if err := liveOutcome(t.Context(), tc.remote, tc.front, note); err == nil || err.Error() != tc.want {
			t.Fatalf("%v/%v: %v, want %q", tc.remote, tc.front, err, tc.want)
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := liveOutcome(canceled, &controller.ExitError{Status: 3}, nil, note); err == nil || err.Error() != "the session ended with status 3" {
		t.Fatalf("a decoded receipt survives a later cancel: %v", err)
	}
	if err := liveOutcome(canceled, context.Canceled, context.Canceled, note); !errors.Is(err, context.Canceled) {
		t.Fatalf("a canceled call with no receipt: the cancel is the outcome: %v", err)
	}
	if err := liveOutcome(canceled, nil, context.Canceled, note); err == nil || err.Error() != "the session ended" {
		t.Fatalf("a decoded EXIT(0) survives a later cancel: %v", err)
	}
	detach := &controller.ClientDetached{ID: "op-7", Signal: 2}
	if err := liveOutcome(canceled, detach, context.Canceled, note); !errors.Is(err, detach) || !strings.Contains(err.Error(), "op-7") {
		t.Fatalf("a decoded detach keeps its request: %v", err)
	}
	if !strings.Contains(unknown.Error(), "op-123") {
		t.Skip("OutcomeUnknown does not print its ID")
	}
}

// A release is encoded only when the session asked for key releases.
func TestLiveReleaseFollowsTheSessionsKeyboardMode(t *testing.T) {
	h, _ := liveTestHandle(t, 8)
	h.replica.Store(replicaFor(t, ""))
	h.Send(chatui.PeekInput{Key: tea.Key{Code: tea.KeyRight}, Release: true})
	if len(h.inputs) != 0 {
		t.Fatal("no release for a legacy keyboard")
	}
	h.replica.Store(replicaFor(t, "\x1b[>3u"))
	h.Send(chatui.PeekInput{Key: tea.Key{Code: tea.KeyRight}, Release: true})
	if len(h.inputs) != 1 {
		t.Fatal("a session that asked for releases gets this one")
	}
}

// The live frontend exists only for an exact session.
func TestChatViewNeedsAnExactSession(t *testing.T) {
	cmd := newAgentboxAttachCmd()
	for name, value := range map[string]string{chatViewFlag: "true", "box-use": "true"} {
		_ = cmd.Flags().Set(name, value)
	}
	if f := cmd.Flags().Lookup(chatViewFlag); f == nil || !f.Hidden {
		t.Fatal("--chat-view is a hidden flag")
	}
	if err := cmd.ValidateFlagGroups(); err == nil {
		t.Fatal("--chat-view excludes --box-use")
	}
	plain := newAgentboxAttachCmd()
	_ = plain.Flags().Set(chatViewFlag, "true")
	plain.SetContext(t.Context())
	if err := callControllerTerminal(plain, controllerTarget{}, controller.Request{Method: "box.attach"}); err == nil || !strings.Contains(err.Error(), "exact session") {
		t.Fatalf("without an exact session: %v", err)
	}
}

// A receipt already received is the outcome; a canceled call is joined
// with the fail-safe, not a short limit.
func TestJoinLiveCallKeepsTheReceipt(t *testing.T) {
	req := controller.Request{ID: "op-9", Method: "box.attach", Space: "work"}
	done := make(chan error, 1)
	done <- &controller.ExitError{Status: 3}
	canceled := false
	err := joinLiveCall(done, func() { canceled = true }, req)
	var exit *controller.ExitError
	if !errors.As(err, &exit) || exit.Status != 3 || canceled {
		t.Fatalf("received receipt kept without canceling: %v canceled %v", err, canceled)
	}
	late := make(chan error, 1)
	go func() { time.Sleep(1500 * time.Millisecond); late <- &controller.ExitError{Status: 3} }()
	if err := joinLiveCall(late, func() {}, req); !errors.As(err, &exit) {
		t.Fatalf("a receipt arriving after more than a second is kept: %v", err)
	}
	previous := liveJoinFailSafe
	t.Cleanup(func() { liveJoinFailSafe = previous })
	liveJoinFailSafe = 50 * time.Millisecond
	var unknown *controller.OutcomeUnknown
	if err := joinLiveCall(make(chan error), func() {}, req); !errors.As(err, &unknown) || unknown.ID != "op-9" {
		t.Fatalf("after the fail-safe: %v", err)
	}
}
