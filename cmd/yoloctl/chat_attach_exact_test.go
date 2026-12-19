package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/termio"
)

const exactHolder = "4242@2026-11-28T10:00:00.123456789Z"

func exactBox(gen uint64, launchHolder, sessionHolder string) boxstate.Box {
	return boxstate.Box{Name: "coder", Runtime: boxstate.RuntimeRunning,
		Session:      boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: sessionHolder},
		Conversation: &agentsession.Status{Launch: &agentsession.LaunchView{Generation: gen, State: agentsession.StateLaunched, Holder: launchHolder}}}
}

// The exact session must be the recorded launch, bound to the holder whose
// marker the running session carries.
func TestChatAttachSessionMustBeTheObservedRun(t *testing.T) {
	for _, tc := range []struct {
		name string
		box  boxstate.Box
		ok   bool
	}{
		{"same run", exactBox(3, exactHolder, exactHolder), true},
		{"later launch", exactBox(4, exactHolder, exactHolder), false},
		{"replaced holder", exactBox(3, exactHolder, "9@2026-11-28T11:00:00Z"), false},
		{"launch bound elsewhere", exactBox(3, "9@2026-11-28T11:00:00Z", exactHolder), false},
		{"stopped", func() boxstate.Box {
			b := exactBox(3, exactHolder, exactHolder)
			b.Runtime = boxstate.RuntimeStopped
			return b
		}(), false},
		{"untracked holder", func() boxstate.Box {
			b := exactBox(3, exactHolder, exactHolder)
			b.Conversation.Note = "untracked"
			return b
		}(), false},
		{"no record", func() boxstate.Box { b := exactBox(3, exactHolder, exactHolder); b.Conversation = nil; return b }(), false},
	} {
		err := validateChatAttachSession([]boxstate.Box{tc.box}, "coder", 3, exactHolder)
		if (err == nil) != tc.ok || err != nil && !errors.Is(err, errChatSessionChanged) {
			t.Fatalf("%s: %v", tc.name, err)
		}
	}
	if err := validateChatAttachSession(nil, "coder", 3, exactHolder); !errors.Is(err, errChatSessionChanged) {
		t.Fatal("a missing box is a changed session")
	}
}

// The exact branch of box attach dials the running holder and nothing else:
// a holder gone between validation and dial is a refusal, never an ensure,
// start or restart.
func TestExactChatAttachNeverStartsASession(t *testing.T) {
	previousDial := dialSessionVMFn
	t.Cleanup(func() { dialSessionVMFn = previousDial })
	dials := 0
	dialSessionVMFn = func(ctx context.Context, space, name string) (io.ReadWriteCloser, error) {
		dials++
		if expectedHolder(ctx) != exactHolder {
			t.Fatal("the dial context lost the expected holder")
		}
		return nil, errors.New("holder socket is gone")
	}
	cmd := newAgentboxAttachCmd()
	for name, value := range map[string]string{"chat-room-id": "room", "chat-member-id": "member", "chat-box-id": "box", "chat-generation": "3", "chat-holder": exactHolder, "space": "work"} {
		if err := cmd.Flags().Set(name, value); err != nil {
			t.Fatal(err)
		}
	}
	if gen, holder := chatAttachExpected(cmd); gen != 3 || holder != exactHolder || !chatAttachGuardPresent(cmd) {
		t.Fatal("the exact guard is present and parsed")
	}
	cmd.SetContext(t.Context())
	err := cmd.RunE(cmd, []string{"coder"})
	if !errors.Is(err, errChatSessionChanged) || dials != 1 {
		t.Fatalf("exact attach: err %v, dials %d", err, dials)
	}
	for _, name := range []string{"chat-generation", "chat-holder"} {
		if f := cmd.Flags().Lookup(name); f == nil || !f.Hidden {
			t.Fatalf("%s is a hidden guard flag", name)
		}
	}
}

func TestTabRequestCarriesTheExactSession(t *testing.T) {
	base := termio.TabRequest{Op: "attach", Space: "work", Box: "coder", ChatRoomID: "00112233445566778899aabbccddeeff", ChatMemberID: "10112233445566778899aabbccddeeff", ChatBoxID: "20112233445566778899aabbccddeeff"}
	exact := base
	exact.ChatGeneration, exact.ChatHolder = 3, exactHolder
	if err := exact.ValidateChat(); err != nil {
		t.Fatal(err)
	}
	args := exact.ChatAttachArgs()
	if got := args[len(args)-4:]; got[0] != "--chat-generation" || got[1] != "3" || got[2] != "--chat-holder" || got[3] != exactHolder {
		t.Fatalf("argv: %v", args)
	}
	for name, r := range map[string]termio.TabRequest{
		"holder without launch": func() termio.TabRequest { r := base; r.ChatHolder = exactHolder; return r }(),
		"launch without holder": func() termio.TabRequest { r := base; r.ChatGeneration = 3; return r }(),
		"exact with start":      func() termio.TabRequest { r := exact; r.ChatAllowStart = true; return r }(),
		"holder with a space":   func() termio.TabRequest { r := exact; r.ChatHolder = "1@x y"; return r }(),
	} {
		if r.ValidateChat() == nil {
			t.Fatalf("%s must be refused", name)
		}
	}
}

// The launch is proven from the inventory alone, also when this read missed
// the agent's reports.
func TestVerifiedLaunchIsIndependentOfTheReportRead(t *testing.T) {
	b := currentObservation(&agentbox.Config{Name: "sol5", ID: "box-sol5", Agent: "codex"}, "gpt", "high")
	b.State.Session.Holder, b.State.Conversation.Launch.Holder = exactHolder, exactHolder
	want := chatui.LaunchIdentity{BoxID: "box-sol5", Generation: 3, Holder: exactHolder}
	if got := fixtureParticipantRuntime(b).Launch; got != want {
		t.Fatalf("launch %+v, want %+v", got, want)
	}
	b.State.Conversation.Observed.Live = "unread"
	if rt := fixtureParticipantRuntime(b); !rt.Unread || rt.Launch != want {
		t.Fatalf("a missed read keeps the proven launch: %+v", rt)
	}
	b.State.Session.Holder = "9@2026-11-28T11:00:00Z"
	if got := fixtureParticipantRuntime(b).Launch; got != (chatui.LaunchIdentity{}) {
		t.Fatalf("a holder that is not the recorded launch proves nothing: %+v", got)
	}
}

// The exact branch takes the no-image effect checkpoint before it dials, and
// keeps the checkpoint's own error, the person's cancellation and a guard
// refusal as they are: only a holder that is gone is a changed session.
func TestExactChatAttachCheckpointAndErrors(t *testing.T) {
	previousDial := dialSessionVMFn
	t.Cleanup(func() { dialSessionVMFn = previousDial })
	run := func(ctx context.Context, gate func() error, dial func(context.Context) (io.ReadWriteCloser, error)) ([]string, error) {
		var order []string
		dialSessionVMFn = func(ctx context.Context, space, name string) (io.ReadWriteCloser, error) {
			order = append(order, "dial")
			return dial(ctx)
		}
		cmd := newAgentboxAttachCmd()
		for name, value := range map[string]string{"chat-room-id": "room", "chat-member-id": "member", "chat-box-id": "box", "chat-generation": "3", "chat-holder": exactHolder, "space": "work"} {
			_ = cmd.Flags().Set(name, value)
		}
		if gate != nil {
			ctx = context.WithValue(ctx, warmGateKey{}, func() error { order = append(order, "begin"); return gate() })
		}
		cmd.SetContext(ctx)
		err := cmd.RunE(cmd, []string{"coder"})
		return order, err
	}
	gone := func(context.Context) (io.ReadWriteCloser, error) { return nil, errors.New("no socket") }
	order, err := run(t.Context(), func() error { return nil }, gone)
	if !errors.Is(err, errChatSessionChanged) || strings.Join(order, ",") != "begin,dial" {
		t.Fatalf("checkpoint then dial: %v %v", err, order)
	}
	checkpoint := errors.New("invalid worker setup checkpoint")
	if order, err := run(t.Context(), func() error { return checkpoint }, gone); !errors.Is(err, checkpoint) || len(order) != 1 {
		t.Fatalf("a checkpoint error stays itself and nothing is dialed: %v %v", err, order)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancelled := func(context.Context) (io.ReadWriteCloser, error) { cancel(); return nil, context.Canceled }
	if _, err := run(ctx, func() error { return nil }, cancelled); errors.Is(err, errChatSessionChanged) {
		t.Fatalf("cancellation is not a changed session: %v", err)
	}
}

// The exact check reads the selected box with its session details.
func TestExactChatSessionReadsTheBoxsOwnSession(t *testing.T) {
	previous := resolveChatSessionBox
	t.Cleanup(func() { resolveChatSessionBox = previous })
	called := ""
	resolveChatSessionBox = func(ctx context.Context, space, name string) (boxstate.Box, error) {
		called = space + "/" + name
		return exactBox(3, exactHolder, exactHolder), nil
	}
	b, err := resolveChatSessionBox(t.Context(), "work", "coder")
	if err != nil || called != "work/coder" || validateChatAttachSession([]boxstate.Box{b}, "coder", 3, exactHolder) != nil {
		t.Fatalf("an unchanged live session is admitted: %v %s", err, called)
	}
}

// The holder's refusal is the same sentence as the command's.
func TestHolderRefusalUsesTheSameSentence(t *testing.T) {
	if session.SessionChangedReason != errChatSessionChanged.Error() {
		t.Fatalf("%q vs %q", session.SessionChangedReason, errChatSessionChanged.Error())
	}
}
