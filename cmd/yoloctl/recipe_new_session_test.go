package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/boxuse"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/spf13/cobra"
)

func TestPiRecipesUseForegroundAndListenerWithEitherAttachment(t *testing.T) {
	cfg := &agentbox.Config{Name: "pi", Agent: "pi", ID: "declaration"}
	at := time.Now().UTC()
	snapshot := &observe.PiRecipeEvidence{
		Session: "foreground-fingerprint", StartedAt: at, CompactedAt: at, NewSessionReady: true,
		ListenerPID: 71, ListenerSince: at,
	}
	for _, tt := range []struct {
		name   string
		status *agentsession.Status
		launch recipeLaunch
	}{
		{name: "manual", status: &agentsession.Status{Policy: "manual"},
			launch: recipeLaunch{Holder: "holder", Declaration: cfg.ID}},
		{name: "tracked", status: &agentsession.Status{Tracked: true,
			Launch:  &agentsession.LaunchView{State: agentsession.StateLaunched, Generation: 3, Holder: "holder"},
			Current: &agentsession.CurrentView{ID: "previous-saved-id", Generation: 3}},
			launch: recipeLaunch{Holder: "holder", Generation: 3}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			view := controllerBoxView{
				Config: cfg, PiRecipe: snapshot, RecipeReadAt: at,
				State: boxstate.Box{Name: cfg.Name, Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeRunning,
					Session: boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: "holder"}, Conversation: tt.status},
			}
			target := controllerTarget{Space: "dev", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
				switch req.Method {
				case "box.inventory":
					return json.NewEncoder(streams.Out).Encode([]controllerBoxView{view})
				case "chat.status":
					return json.NewEncoder(streams.Out).Encode(managedchat.Status{})
				default:
					return fmt.Errorf("unexpected %s", req.Method)
				}
			}}
			expected := recipeRuntime{BoxID: cfg.ID, Launch: tt.launch}
			compact, err := readRecipeConversation(t.Context(), target, cfg.Name, expected)
			if err != nil || compact.ID != snapshot.Session || !compact.CompactedAt.Equal(at) {
				t.Fatalf("Compact read the wrong foreground: %+v, %v", compact, err)
			}
			fresh, err := readRecipeNewSession(t.Context(), target, cfg.Name, expected, "")
			if err != nil || fresh.Foreground.ID != snapshot.Session || fresh.Binding.PID != snapshot.ListenerPID ||
				fresh.Binding.Foreground != fresh.Foreground || !fresh.Binding.Since.Equal(at) {
				t.Fatalf("New session lost the Pi listener: %+v, %v", fresh, err)
			}
			view.State.Session.Holder = "replacement"
			if _, err := readRecipeConversation(t.Context(), target, cfg.Name, expected); err == nil {
				t.Fatal("Compact accepted a replacement holder")
			}
			if _, err := readRecipeNewSession(t.Context(), target, cfg.Name, expected, ""); err == nil {
				t.Fatal("New session accepted a replacement holder")
			}
		})
	}
}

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
		{name: "work starts after idle proof", interrupt: func(f *recipe.Frame) { f.Lines[0] = "esc to interrupt" }, refusal: "working in the original conversation"},
		{name: "new screen held", interrupt: func(f *recipe.Frame) { f.Holding = true }, refusal: "holding output"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			frame := recipe.Frame{Rows: 2, Cols: 80, Lines: []string{"", "❯"}, CursorRow: 1, CursorCol: 2, LastNonFocus: 3}
			lastInput := frame.LastNonFocus
			check, err := buildNewSessionStopCheck("claude", "dev", "writer", newSessionRestartTarget{LastNonFocus: &lastInput}, func(context.Context) (recipe.Frame, error) {
				return frame, nil
			}, nil)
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

// The replacement accepts /status, then sends a box-use exit on the status
// wait's first screen request. The result should carry only read-only advice.
func TestNewSessionCodexStatusWaitAfterTerminalExit(t *testing.T) {
	const thread = "01a26284-af51-72f3-9f53-1b01fcf299f7"
	const remedy = "Run `yoloctl box session sample --space dev` from the host to inspect the current session before starting or arming anything."
	const reason = "the session ended or could not be read: the session ended"
	const step = "new-session.yaml:81"
	it, err := recipe.Lookup("new-session")
	if err != nil {
		t.Fatal(err)
	}
	r, err := recipe.ParseRecipe(it.Raw)
	if err != nil {
		t.Fatal(err)
	}
	attachment := func(replacement bool) (*boxUseTerminal, *[]map[string]any) {
		screen, revision := "idle", 1
		return fakeBoxUse(t, func(req map[string]any) map[string]any {
			switch req["op"] {
			case "screen":
				switch screen {
				case "draft":
					reply := screenReply(revision, "", "› /status")
					reply["screen"].(map[string]any)["cursor"].(map[string]any)["col"] = 9
					return reply
				case "panel", "session":
					var details []string
					if screen == "session" {
						details = []string{"  Collaboration mode:  Default", "  Session:             " + thread}
					}
					lines := append([]string{"  >_ Session status           v0.177.1", "", "   Overview   Configuration   Session", ""}, details...)
					lines = append(lines, "  ←/→ tabs · ↑/↓/j/k select · c copy all · esc close")
					reply := screenReply(revision, lines...)
					reply["screen"].(map[string]any)["cursor"].(map[string]any)["row"] = 3
					return reply
				case "exit":
					return map[string]any{"type": "exit"}
				default:
					return screenReply(revision, "", "› Ask Codex to do anything")
				}
			case "wait":
				return map[string]any{"type": "wait"}
			case "text":
				screen = "draft"
			case "key":
				switch req["key"] {
				case "enter":
					screen = "panel"
					if replacement {
						screen = "exit"
					}
				case "arrow_left":
					screen = "session"
				case "escape":
					screen = "idle"
				}
			}
			revision++
			return map[string]any{"type": "sent"}
		})
	}
	old, _ := attachment(false)
	fresh, requests := attachment(true)
	restarts, reads := 0, 0
	now := time.Now()
	run := recipe.Run{Recipe: r, Name: it.Name, Inputs: map[string]string{"wake": "mentions"}, Box: recipe.Box{
		Fields: map[string]string{"agent": "codex", "name": "sample", "space": "dev"}, Terminal: old,
		RestartNewSession: func(context.Context, recipe.NewSessionRestartProof) (recipe.Terminal, error) {
			restarts++
			return fresh, nil
		},
		NewSession: func(_ context.Context, id string) (recipe.NewSessionEvidence, error) {
			reads++
			if restarts != 0 || id != thread {
				t.Fatalf("unexpected evidence read after %d restarts for %q", restarts, id)
			}
			return recipe.NewSessionEvidence{Connected: true, StatusRead: true, Enrollment: "enrolled", CanRestart: true,
				ReadAt: now, Wake: "mentions", Kind: "subscribe", Foreground: recipe.NewSessionForeground{ID: id},
			}, nil
		},
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	res := run.Execute(ctx)
	wantSent := []string{"text", "enter", "key arrow_left", "key escape", "text", "enter"}
	wantOutputs := map[string]string{"cleared": "unconfirmed", "conversation": recipe.Unavailable, "listener": "unconfirmed"}
	if res.Outcome != recipe.OutcomeUnconfirmed || res.Reason != reason || res.Step != step || res.Remedy != remedy ||
		!slices.Equal(res.Sent, wantSent) || !reflect.DeepEqual(res.Outputs, wantOutputs) ||
		restarts != 1 || reads != 2 || len(res.Commands) != 1 || res.Commands[0].Exit == nil || *res.Commands[0].Exit != 0 {
		t.Fatalf("status wait result = %+v, restarts = %d, evidence reads = %d", res, restarts, reads)
	}
	var gotOps []string
	for _, req := range *requests {
		gotOps = append(gotOps, req["op"].(string))
	}
	if want := []string{"screen", "screen", "text", "wait", "screen", "screen", "key", "screen"}; !slices.Equal(gotOps, want) {
		t.Fatalf("replacement attachment requests = %q, want %q", gotOps, want)
	}
	var buf bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.SetOut(&buf)
	if err := printRecipeResult(cmd, it, res, r.Outputs, false); err == nil {
		t.Fatal("text printing made a failed run succeed")
	}
	for _, line := range []string{"outcome=unconfirmed", "reason=" + reason, "step=" + step, "remedy=" + remedy,
		"cleared=unconfirmed", "conversation=unavailable", "listener=unconfirmed", "sent=" + strings.Join(wantSent, ", ")} {
		if !slices.Contains(strings.Split(buf.String(), "\n"), line) {
			t.Fatalf("text output lacks %q:\n%s", line, buf.String())
		}
	}
	if strings.Count(buf.String(), "remedy=") != 1 || strings.Contains(buf.String(), "generic capture remedy") {
		t.Fatalf("extra recovery advice in text output:\n%s", buf.String())
	}
	buf.Reset()
	if err := printRecipeResult(cmd, it, res, r.Outputs, true); err == nil {
		t.Fatal("JSON printing made a failed run succeed")
	}
	var jsonResult recipe.Result
	if err := json.Unmarshal(buf.Bytes(), &jsonResult); err != nil || !reflect.DeepEqual(jsonResult, res) || strings.Count(buf.String(), `"remedy"`) != 1 {
		t.Fatalf("JSON output = %s, decode error = %v", buf.String(), err)
	}
}

func TestNewSessionWorkerCountsCompactingEvenOnEmptyCodexPrompt(t *testing.T) {
	// This is the overlap in the saved Codex frame: the empty composer remains
	// visible during context compaction.
	for _, interrupt := range []bool{false, true} {
		for _, peer := range []bool{false, true} {
			lastInput := uint64(3)
			frame := recipe.Frame{
				Rows: 5, Cols: 80, CursorRow: 3, CursorCol: 2, LastNonFocus: lastInput,
				Lines: []string{"", "• Compacting context (0s • esc to interrupt)", "────────", "› Ask Codex to do anything", "────────"},
			}
			if peer {
				frame.LastNonFocus++
			}
			target := newSessionRestartTarget{LastNonFocus: &lastInput, Interrupt: interrupt, WakeOverride: "messages"}
			check, err := buildNewSessionStopCheck("codex", "dev", "writer", target, func(context.Context) (recipe.Frame, error) {
				return frame, nil
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = check(t.Context())
			switch {
			case peer:
				if err == nil || !strings.Contains(err.Error(), "input reached") {
					t.Fatalf("interrupt=%v peer=%v: %v", interrupt, peer, err)
				}
			case !interrupt:
				if err == nil || !strings.Contains(err.Error(), "--input interrupt=yes --input wake=messages") {
					t.Fatalf("interrupt=%v peer=%v: %v", interrupt, peer, err)
				}
			case err != nil:
				t.Fatalf("interrupt=%v peer=%v: %v", interrupt, peer, err)
			}
		}
	}
}

func TestNewSessionWorkerChecksNativeActivityOnEditableComposer(t *testing.T) {
	frame := recipe.Frame{Rows: 4, Cols: 80, Lines: []string{"? for shortcuts", "────────", ">", "────────"}, CursorRow: 2, CursorCol: 2}
	for _, tt := range []struct {
		id, state string
		interrupt bool
		refusal   string
	}{
		{id: "old", state: "idle"},
		{id: "old", state: "working", refusal: "--input interrupt=yes"},
		{id: "old", state: "working", interrupt: true},
		{id: "old", state: "waiting_permission", refusal: "resolve the permission prompt"},
		{id: "old", state: "waiting_permission", interrupt: true, refusal: "resolve the permission prompt"},
		{id: "old", state: "waiting_input", interrupt: true, refusal: "resolve the input prompt"},
		{id: "old", state: "waiting_dialog", interrupt: true, refusal: "resolve the dialog prompt"},
		{id: "old", state: "unknown", interrupt: true, refusal: "box session"},
		{id: "different", state: "idle", interrupt: true, refusal: "old foreground"},
	} {
		t.Run(fmt.Sprintf("%s/%s/%v", tt.id, tt.state, tt.interrupt), func(t *testing.T) {
			target := newSessionRestartTarget{ForegroundID: "old", LastNonFocus: &frame.LastNonFocus, Interrupt: tt.interrupt}
			check, err := buildNewSessionStopCheck("agy", "dev", "writer", target,
				func(context.Context) (recipe.Frame, error) { return frame, nil },
				func(context.Context) (string, string) { return tt.id, tt.state })
			if err != nil {
				t.Fatal(err)
			}
			err = check(t.Context())
			if tt.refusal == "" && err != nil || tt.refusal != "" && (err == nil || !strings.Contains(err.Error(), tt.refusal)) {
				t.Fatalf("check = %v, want refusal %q", err, tt.refusal)
			}
		})
	}
}

func TestNewSessionStopCheckRechecksCursorRendition(t *testing.T) {
	seq := uint64(33)
	for _, interrupt := range []bool{false, true} {
		frame := recipe.Frame{Full: true, Rows: 3, Cols: 80, CursorRow: 1, CursorCol: 2, CursorVisible: true, LastNonFocus: seq,
			Lines:             []string{"────────", "❯\u00a0Try something", "────────"},
			CursorSuffixStyle: boxuse.CursorSuffixStyle{Row: 1, Start: 2, End: 15, Style: boxuse.CellStyle{Faint: true}}}
		target := newSessionRestartTarget{LastNonFocus: &seq, Interrupt: interrupt}
		check, err := buildNewSessionStopCheck("claude", "dev", "box", target, func(context.Context) (recipe.Frame, error) {
			return frame, nil
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := check(t.Context()); err != nil {
			t.Fatalf("the startup composer was refused: %v", err)
		}
		frame.CursorSuffixStyle.Style = boxuse.CellStyle{}
		if err := check(t.Context()); err == nil || !strings.Contains(err.Error(), "prompt_draft") {
			t.Fatalf("interrupt = %t: the same-row draft was not protected: %v", interrupt, err)
		}
	}
}
