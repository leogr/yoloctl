package main

import (
	"context"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/recipe"
)

func TestScopedNewSessionRestartRejectsReplacedHolderAndUntracked(t *testing.T) {
	cfg := &agentbox.Config{ID: "declaration", Agent: "claude"}
	v := controllerBoxView{
		Config: cfg,
		State: boxstate.Box{
			Runtime: boxstate.RuntimeRunning,
			Session: boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: "holder"},
			Conversation: &agentsession.Status{Launch: &agentsession.LaunchView{
				State: agentsession.StateLaunched, Generation: 7, Holder: "holder",
			}},
		},
	}
	from := newSessionRestartTarget{BoxID: cfg.ID, Generation: 7, Holder: "holder", Enrollment: "enrolled"}
	if err := checkNewSessionRestartTarget(v, from, true); err != nil {
		t.Fatalf("the exact tracked holder was refused: %v", err)
	}
	for _, tt := range []struct {
		name    string
		target  newSessionRestartTarget
		tracked bool
	}{
		{name: "untracked before stop", target: from},
		{name: "reused name", target: newSessionRestartTarget{BoxID: "another", Generation: 7, Holder: "holder", Enrollment: "enrolled"}, tracked: true},
		{name: "replaced holder", target: newSessionRestartTarget{BoxID: cfg.ID, Generation: 7, Holder: "another", Enrollment: "enrolled"}, tracked: true},
		{name: "replaced generation", target: newSessionRestartTarget{BoxID: cfg.ID, Generation: 8, Holder: "holder", Enrollment: "enrolled"}, tracked: true},
		{name: "missing enrollment", target: newSessionRestartTarget{BoxID: cfg.ID, Generation: 7, Holder: "holder", Enrollment: ""}, tracked: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := checkNewSessionRestartTarget(v, tt.target, tt.tracked); err == nil {
				t.Fatal("restart admitted a target other than the exact tracked enrollment")
			}
		})
	}
}

func TestNewSessionStatusComparesTheEnrolledAccountAndLiveConsumer(t *testing.T) {
	const fresh = "connected; sample(enrolled); epoch=fixture; unread=0\ndelivery: unused\nwaiter: none\ndelivery consumer: none\n"
	const armed = "connected; sample(enrolled); epoch=fixture; unread=0\ndelivery: cursor=1 pending=none\nwaiter: none\ndelivery consumer: subscribe pid=51 since=2026-12-11T00:00:00.001Z last_request=2026-12-11T00:00:00.001Z wake=mentions max-bytes=8192 wrap=off min-interval=0\n"
	for _, tt := range []struct {
		name      string
		status    string
		read      bool
		connected bool
		pid       int
		pending   bool
	}{
		{name: "never delivered", status: fresh, read: true, connected: true},
		{name: "registered", status: armed, read: true, connected: true, pid: 51},
		{name: "other account", status: strings.Replace(armed, "(enrolled)", "(other)", 1), read: true, pid: 51},
		{name: "pending batch", status: strings.Replace(armed, "pending=none", "pending=batch", 1), read: true, connected: true, pid: 51, pending: true},
		{name: "no consumer row", status: strings.Split(fresh, "delivery consumer:")[0], connected: true},
		{name: "duplicate consumer row", status: armed + "delivery consumer: none\n", connected: true, pid: 51},
		{name: "missing subscriber PID", status: strings.Replace(armed, "pid=51", "pid=unknown", 1), connected: true, pid: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var e recipe.NewSessionEvidence
			parseNewSessionStatus(&e, tt.status, "enrolled")
			if e.StatusRead != tt.read || e.Connected != tt.connected || e.Consumer.PID != tt.pid || e.Pending != tt.pending {
				t.Fatalf("status = %+v", e)
			}
		})
	}
}

func TestNewSessionRechecksTheHolderAfterRestartPreflight(t *testing.T) {
	const unit = "fixture-holder"
	for _, tt := range []struct {
		name      string
		interrupt func(*recipe.Frame)
		refusal   string
	}{
		{name: "unchanged idle holder"},
		{name: "peer submits after idle proof", interrupt: func(f *recipe.Frame) { f.LastNonFocus++ }, refusal: "input reached"},
		{name: "work starts after idle proof", interrupt: func(f *recipe.Frame) { f.Lines[0] = "esc to interrupt" }, refusal: "idle composer"},
		{name: "new screen held", interrupt: func(f *recipe.Frame) { f.Holding = true }, refusal: "idle composer"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			frame := recipe.Frame{Rows: 2, Cols: 80, Lines: []string{"", "❯"}, CursorRow: 1, CursorCol: 2, LastNonFocus: 3}
			check, err := buildNewSessionStopCheck("claude", frame.LastNonFocus, func(context.Context) (recipe.Frame, error) {
				return frame, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.WithValue(t.Context(), newSessionStopCheckKey{}, check)
			stopped := false
			reads := 0
			err = withdrawNativeHolderWith(ctx, unit, func(context.Context) ([]string, error) {
				reads++
				if reads != 1 {
					return nil, nil
				}
				// Preflight has the new-session proof already. Model the new peer
				// acceptance or screen change during the inventory RPC.
				if tt.interrupt != nil {
					tt.interrupt(&frame)
				}
				return []string{unit}, nil
			}, func(context.Context, string) error {
				stopped = true
				return nil
			})
			if tt.refusal == "" {
				if err != nil || !stopped {
					t.Fatalf("idle holder stop = %t, %v", stopped, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.refusal) || stopped {
				t.Fatalf("holder stop = %t, %v", stopped, err)
			}
		})
	}
}

func TestNewSessionUsesTheLaunchedOpenCodeHolderBeforeItsFirstPrompt(t *testing.T) {
	cfg := &agentbox.Config{ID: "declaration", Agent: "opencode"}
	view := controllerBoxView{
		Config: cfg,
		State: boxstate.Box{
			Runtime: boxstate.RuntimeRunning,
			Session: boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: "new-holder"},
			Conversation: &agentsession.Status{Provider: "opencode", Tracked: true,
				Note: "OpenCode remembers the selected conversation after an accepted prompt",
				Launch: &agentsession.LaunchView{
					State: agentsession.StateLaunched, Kind: agentsession.KindLearn, Generation: 2, Holder: "new-holder",
				}},
		},
	}
	want := recipeLaunch{Holder: "new-holder", Generation: 2}
	if got := recipeBoxLaunch(view); got != want {
		t.Fatalf("the launched holder is available before OpenCode names its root: got %+v, want %+v", got, want)
	}
	for _, tt := range []struct {
		name   string
		change func(*controllerBoxView)
	}{
		{"untracked", func(v *controllerBoxView) { v.State.Conversation.Note = agentsession.Untracked }},
		{"other holder", func(v *controllerBoxView) { v.State.Session.Holder = "unrelated" }},
		{"resume", func(v *controllerBoxView) { v.State.Conversation.Launch.Kind = agentsession.KindResume }},
		{"other agent", func(v *controllerBoxView) { v.Config.Agent = "claude" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := view
			config, conversation, launch := *view.Config, *view.State.Conversation, *view.State.Conversation.Launch
			v.Config, v.State.Conversation, conversation.Launch = &config, &conversation, &launch
			tt.change(&v)
			if got := recipeBoxLaunch(v); got != (recipeLaunch{}) {
				t.Fatalf("unexpected recipe launch %+v", got)
			}
		})
	}
}
