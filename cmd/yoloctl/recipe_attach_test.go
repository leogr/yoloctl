package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

func TestRecipeExactExistingPiHolder(t *testing.T) {
	previous := resolveChatSessionBox
	t.Cleanup(func() { resolveChatSessionBox = previous })
	const id = "0123456789abcdef0123456789abcdef"
	const otherID = "1123456789abcdef0123456789abcdef"
	for _, tt := range []struct {
		name        string
		agent       string
		id          string
		holder      string
		session     boxstate.SessionState
		status      *agentsession.Status
		changeFlag  string
		flagValue   string
		wantChanged bool
	}{
		{name: "running Pi", agent: "pi", id: id, holder: exactHolder, session: boxstate.SessionRunning},
		{name: "retained pretracking Pi", agent: "pi", id: id, holder: exactHolder, session: boxstate.SessionRunning,
			status: &agentsession.Status{Tracked: true, Note: agentsession.Untracked}},
		{name: "tracked Pi", agent: "pi", id: id, holder: exactHolder, session: boxstate.SessionRunning, wantChanged: true,
			status: &agentsession.Status{Tracked: true, Launch: &agentsession.LaunchView{Holder: exactHolder, Generation: 3, State: agentsession.StateLaunched}}},
		{name: "tracking unavailable", agent: "pi", id: id, holder: exactHolder, session: boxstate.SessionRunning, wantChanged: true,
			status: &agentsession.Status{Tracked: true, Note: "record unavailable"}},
		{name: "replacement holder", agent: "pi", id: id, holder: "different", session: boxstate.SessionRunning, wantChanged: true},
		{name: "holder lost", agent: "pi", id: id, session: boxstate.SessionLost, wantChanged: true},
		{name: "replacement box", agent: "pi", id: otherID, holder: exactHolder, session: boxstate.SessionRunning, wantChanged: true},
		{name: "tracked agent", agent: "codex", id: id, holder: exactHolder, session: boxstate.SessionRunning, wantChanged: true},
		{name: "new session refused", agent: "pi", id: id, holder: exactHolder, session: boxstate.SessionRunning, changeFlag: sessionFlag, flagValue: "new"},
		{name: "start consent refused", agent: "pi", id: id, holder: exactHolder, session: boxstate.SessionRunning, changeFlag: "chat-allow-start", flagValue: "true"},
		{name: "plain attach refused", agent: "pi", id: id, holder: exactHolder, session: boxstate.SessionRunning, changeFlag: "box-use", flagValue: "false"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reads := 0
			resolveChatSessionBox = func(context.Context, string, string) (boxstate.Box, error) {
				reads++
				status := tt.status
				if status == nil {
					status = &agentsession.Status{Policy: "unmanaged"}
				}
				return boxstate.Box{
					Name: "pi-box", Runtime: boxstate.RuntimeRunning,
					Config:       &agentbox.Config{ID: tt.id, Agent: tt.agent},
					Session:      boxstate.SessionInfo{State: tt.session, Holder: tt.holder},
					Conversation: status,
				}, nil
			}
			cmd := newAgentboxAttachCmd()
			cmd.SetContext(t.Context())
			for key, value := range map[string]string{
				"box-use": "true", "chat-holder": exactHolder, "recipe-declaration-id": id,
			} {
				if err := cmd.Flags().Set(key, value); err != nil {
					t.Fatal(err)
				}
			}
			if tt.changeFlag != "" {
				if err := cmd.Flags().Set(tt.changeFlag, tt.flagValue); err != nil {
					t.Fatal(err)
				}
			}
			if !chatAttachGuardPresent(cmd) {
				t.Fatal("expected guarded attach")
			}
			err := validateChatAttachCommand(cmd, "dev", []string{"pi-box"})
			switch {
			case tt.changeFlag != "":
				if err == nil || reads != 0 {
					t.Fatalf("malformed request: %v, reads=%d", err, reads)
				}
			case tt.wantChanged:
				if !errors.Is(err, errExactSessionChanged) || reads != 1 {
					t.Fatalf("changed: %v, reads=%d", err, reads)
				}
			default:
				if err != nil || reads != 1 {
					t.Fatalf("existing holder: %v, reads=%d", err, reads)
				}
			}
		})
	}
}

// The exact-attach guard, one rule (archyFable, #14 slice 3 plan): with all
// three chat identities it is the chat's attachment as before; with none of
// them, launch and holder together and no start consent mean the exact
// session only; every other mix is refused.
func TestExactAttachGuardRule(t *testing.T) {
	previous := resolveChatSessionBox
	t.Cleanup(func() { resolveChatSessionBox = previous })
	reads := 0
	current := exactBox(3, exactHolder, exactHolder)
	resolveChatSessionBox = func(context.Context, string, string) (boxstate.Box, error) {
		reads++
		return current, nil
	}
	const refused = "managed chat attachment requires room, member and box identities"
	for _, c := range []struct {
		name  string
		flags map[string]string
		want  string // "" admits; else the error text
		reads int    // reads of the box's own session
	}{
		{"none, the pair", map[string]string{"chat-generation": "3", "chat-holder": exactHolder}, "", 1},
		{"none, the pair, another holder now", map[string]string{"chat-generation": "3", "chat-holder": "old-holder"}, errExactSessionChanged.Error(), 1},
		{"none, the pair, another launch now", map[string]string{"chat-generation": "2", "chat-holder": exactHolder}, errExactSessionChanged.Error(), 1},
		{"none, generation only", map[string]string{"chat-generation": "3"}, refused, 0},
		{"none, holder only", map[string]string{"chat-holder": exactHolder}, refused, 0},
		{"none, the pair and start consent", map[string]string{"chat-generation": "3", "chat-holder": exactHolder, "chat-allow-start": "true"}, refused, 0},
		{"none, start consent only", map[string]string{"chat-allow-start": "true"}, refused, 0},
		{"one identity and the pair", map[string]string{"chat-room-id": "0123456789abcdef0123456789abcdef", "chat-generation": "3", "chat-holder": exactHolder}, refused, 0},
		{"two identities and the pair", map[string]string{"chat-room-id": "0123456789abcdef0123456789abcdef", "chat-member-id": "0123456789abcdef0123456789abcdef", "chat-generation": "3", "chat-holder": exactHolder}, refused, 0},
		{"an explicitly empty identity and the pair", map[string]string{"chat-room-id": "", "chat-generation": "3", "chat-holder": exactHolder}, refused, 0},
		{"three empty identities", map[string]string{"chat-room-id": "", "chat-member-id": "", "chat-box-id": "", "chat-generation": "3", "chat-holder": exactHolder}, refused, 0},
	} {
		reads = 0
		cmd := newAgentboxAttachCmd()
		cmd.SetContext(t.Context())
		for k, v := range c.flags {
			if err := cmd.Flags().Set(k, v); err != nil {
				t.Fatal(c.name, err)
			}
		}
		if !chatAttachGuardPresent(cmd) {
			t.Fatalf("%s: not guarded", c.name)
		}
		err := validateChatAttachCommand(cmd, "work", []string{"coder"})
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want || reads != c.reads {
			t.Errorf("%s: %q (%d reads), want %q (%d)", c.name, got, reads, c.want, c.reads)
		}
	}
}

// A refused exact attach without chat identities reaches the recipe as its
// own field, through the worker's refusal handling, a real controller
// server and client and box use: the run sees errRecipeSessionChanged, and
// nothing it would type was written (archyFable point 3, archyAstra case 1).
func TestRecipeAttachRefusalIsToldApartByItsField(t *testing.T) {
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "dev", Generation: "gen"}
	server := controller.Server{Hello: hello, Operations: controllerOperations, Receipts: controller.Receipts{Dir: t.TempDir()}}
	var sawFlags map[string][]string
	server.Execute = func(ctx context.Context, _ controller.Principal, req controller.Request, streams controller.Streams) (int, error) {
		sawFlags = req.Flags
		var wire bytes.Buffer
		log := prettylog.New(&wire, prettylog.Options{Format: prettylog.FormatWire, Verbosity: prettylog.Normal})
		e := finishMissingBoxWorker(log, errExactSessionChanged)
		if err := log.Close(); err != nil {
			return 2, err
		}
		for _, rec := range readCLIRecords(t, &wire) {
			if err := streams.Log.Handle(ctx, rec); err != nil {
				return 2, err
			}
		}
		return controllerInternalStatus(streams.Err, e), nil
	}
	call := func(ctx context.Context, req controller.Request, cio controller.ClientIO) error {
		a, b := net.Pipe()
		done := make(chan struct{})
		go func() { defer close(done); server.ServeConn(ctx, b, controller.Principal{}) }()
		err := controller.Call(ctx, a, hello, req, cio)
		<-done
		return err
	}
	_, err := startBoxUseTerminal(t.Context(), controllerTarget{Operator: true, Space: "dev", Call: call}, "qa", recipeLaunch{Generation: 3, Holder: "old-holder"}, 0, false)
	if !errors.Is(err, errRecipeSessionChanged) {
		t.Fatalf("refusal: %v", err)
	}
	if res := recipeAttachResult(t.Context(), err); res.Outcome != "no_running_session" || strings.Contains(res.Reason, "Select its current wait") {
		t.Fatalf("result %+v", res)
	}
	// It asked for exactly that session, never with start consent or a room.
	if strings.Join(sawFlags["chat-holder"], "") != "old-holder" || strings.Join(sawFlags["chat-generation"], "") != "3" ||
		sawFlags["chat-allow-start"] != nil || sawFlags["chat-room-id"] != nil || sawFlags["box-use"] == nil {
		t.Fatalf("flags %v", sawFlags)
	}
}

// Every other attach failure keeps its own reason, never no_running_session:
// the field decides, not the sentence.
func TestRecipeAttachOtherFailuresKeepTheirReason(t *testing.T) {
	for _, err := range []error{
		errors.New("box qa not found in space dev"),
		errors.New("invalid worker setup checkpoint"),
		errors.New(errChatSessionChanged.Error()), // the chat's sentence, without its type
	} {
		if res := recipeAttachResult(t.Context(), err); res.Outcome == "no_running_session" || !strings.Contains(res.Reason, err.Error()) {
			t.Errorf("%v: %+v", err, res)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if res := recipeAttachResult(ctx, context.Canceled); res.Outcome == "no_running_session" {
		t.Errorf("cancel: %+v", res)
	}
}

// Only a confirmed stop gets a start hint; a running session the inventory
// cannot tie to a tracked launch is unverifiable (archyAstra case 2).
func TestRecipeSessionPrecheck(t *testing.T) {
	target := controllerTarget{Space: "dev"}
	for _, c := range []struct {
		name    string
		agent   string
		rt      recipeRuntime
		outcome string
		remedy  bool
	}{
		{"a proven launch", "claude", recipeRuntime{Session: boxstate.SessionRunning, Launch: recipeLaunch{Generation: 1, Holder: "h"}}, "", false},
		{"running, untracked (manual)", "claude", recipeRuntime{Session: boxstate.SessionRunning}, "unconfirmed", false},
		{"no session", "claude", recipeRuntime{Session: boxstate.SessionNone}, "no_running_session", true},
		{"session exited", "codex", recipeRuntime{Session: boxstate.SessionExited}, "no_running_session", true},
		{"holder lost", "claude", recipeRuntime{Session: boxstate.SessionLost}, "no_running_session", true},
		{"unknown", "claude", recipeRuntime{Session: boxstate.SessionUnknown}, "unconfirmed", true},
		{"agentless without a session", "none", recipeRuntime{Session: boxstate.SessionNone}, "unsupported", false},
	} {
		res, ok := recipeSessionPrecheck(target, "qa", c.agent, c.rt, "")
		if ok != (c.outcome == "") || res.Outcome != c.outcome || (res.Remedy != "") != c.remedy {
			t.Errorf("%s: %+v ok=%v", c.name, res, ok)
		}
	}
}

func TestNewSessionPrecheckWithoutLaunchProof(t *testing.T) {
	const needSession = "The new-session recipe needs a verified running agent session. Check yoloctl box session qa --space dev. If no session is running, request a new conversation with yoloctl box start qa --space dev --agent-session=new and follow the installed listener instructions."
	target := controllerTarget{Space: "dev"}
	for _, tt := range []struct {
		name    string
		state   boxstate.SessionState
		refusal string
		want    string
		outcome string
	}{
		{"uncertain", boxstate.SessionUnknown, "", needSession, recipe.OutcomeUnconfirmed},
		{"running but no proof", boxstate.SessionRunning, "", needSession, recipe.OutcomeUnconfirmed},
		{"confirmed absence", boxstate.SessionNone, "", needSession, recipe.OutcomeNoRunningSession},
		{"lost holder", boxstate.SessionLost, "", "The session holder is gone. Run yoloctl box restart qa --space dev to recover. Restart interrupts running work and empties folders mounted as temporary storage (tmpfs).", recipe.OutcomeUnconfirmed},
		{"stronger remedy", boxstate.SessionUnknown, "Use space recreate.", "Use space recreate.", recipe.OutcomeUnconfirmed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rt := recipeRuntime{State: boxstate.RuntimeRunning, Session: tt.state, StartRefusal: tt.refusal, BoxID: "box"}
			res, ok := recipeSessionPrecheck(target, "qa", "claude", rt, "new-session")
			if ok || res.Outcome != tt.outcome || res.Reason != tt.want || res.Remedy != "" {
				t.Fatalf("precheck = %+v, allowed = %v", res, ok)
			}
		})
	}
}

func TestRecipeExactAttachAdmitsFreshOpenCodeLearnHolder(t *testing.T) {
	previous := resolveChatSessionBox
	t.Cleanup(func() { resolveChatSessionBox = previous })

	for _, tt := range []struct {
		name   string
		boxUse bool
		change func(*boxstate.Box)
		refuse bool
	}{
		{name: "fresh recipe holder", boxUse: true},
		{name: "plain exact attach stays strict", refuse: true},
		{name: "another generation", boxUse: true, refuse: true, change: func(b *boxstate.Box) { b.Conversation.Launch.Generation++ }},
		{name: "another holder", boxUse: true, refuse: true, change: func(b *boxstate.Box) { b.Session.Holder = "other" }},
		{name: "untracked note", boxUse: true, refuse: true, change: func(b *boxstate.Box) { b.Conversation.Note = agentsession.Untracked }},
		{name: "resume", boxUse: true, refuse: true, change: func(b *boxstate.Box) { b.Conversation.Launch.Kind = agentsession.KindResume }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			box := exactBox(2, exactHolder, exactHolder)
			box.Config = &agentbox.Config{ID: "declaration", Agent: "opencode"}
			box.Conversation.Provider = "opencode"
			box.Conversation.Tracked = true
			box.Conversation.Note = "OpenCode remembers the selected conversation after an accepted prompt"
			box.Conversation.Launch.Kind = agentsession.KindLearn
			if tt.change != nil {
				tt.change(&box)
			}
			resolveChatSessionBox = func(context.Context, string, string) (boxstate.Box, error) {
				return box, nil
			}
			cmd := newAgentboxAttachCmd()
			cmd.SetContext(t.Context())
			for name, val := range map[string]string{"chat-generation": "2", "chat-holder": exactHolder} {
				if err := cmd.Flags().Set(name, val); err != nil {
					t.Fatal(err)
				}
			}
			if tt.boxUse {
				if err := cmd.Flags().Set("box-use", "true"); err != nil {
					t.Fatal(err)
				}
			}
			err := validateChatAttachCommand(cmd, "dev", []string{"coder"})
			if tt.refuse {
				if !errors.Is(err, errExactSessionChanged) {
					t.Fatalf("expected exact holder refusal, got %v", err)
				}
			} else if err != nil {
				t.Fatalf("the exact new OpenCode holder should attach before its first prompt: %v", err)
			}
		})
	}
}
