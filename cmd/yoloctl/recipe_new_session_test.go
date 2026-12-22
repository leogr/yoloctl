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
	"github.com/leogr/yoloctl/internal/container"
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
		{name: "manual", status: &agentsession.Status{Policy: "unmanaged"},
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
			if !tt.status.Tracked {
				view.State.Session.LaunchPolicy = agentbox.AgentSessionUnmanaged
				view.RecipeSelector = observe.LaunchSelector(strings.Repeat("a", 32))
				expected.Launch.Selector = view.RecipeSelector
			}
			fresh, err := readRecipeNewSession(t.Context(), target, cfg.Name, expected, "")
			if err != nil || fresh.Foreground.ID != snapshot.Session || fresh.Binding.PID != snapshot.ListenerPID ||
				fresh.Binding.Foreground != fresh.Foreground || !fresh.Binding.Since.Equal(at) {
				t.Fatalf("New session lost the Pi listener: %+v, %v", fresh, err)
			}
			view.State.Session.Holder = "replacement"
			expected.Launch = tt.launch
			if _, err := readRecipeConversation(t.Context(), target, cfg.Name, expected); err == nil {
				t.Fatal("Compact accepted a replacement holder")
			}
			expected.Launch.Selector = view.RecipeSelector
			if _, err := readRecipeNewSession(t.Context(), target, cfg.Name, expected, ""); err == nil {
				t.Fatal("New session accepted a replacement holder")
			}
		})
	}
}

func TestNewSessionUntrackedSourceNeedsThisLaunch(t *testing.T) {
	previous := resolveChatSessionBox
	t.Cleanup(func() { resolveChatSessionBox = previous })
	for _, agent := range []string{"claude", "codex", "pi", "agy", "opencode"} {
		t.Run(agent, func(t *testing.T) {
			// A saved policy edit and a previous tracked record must not
			// change the identity of this untracked holder.
			box := exactBox(3, exactHolder, exactHolder)
			box.Config = &agentbox.Config{ID: agentbox.NewIdentity(), Agent: agent}
			box.Session.LaunchPolicy = agentbox.AgentSessionUnmanaged
			box.Session.LaunchToken = strings.Repeat("a", 32)
			box.Session.Tracked = false
			v := controllerBoxView{State: box, Config: box.Config, RecipeSelector: untrackedRecipeSelector(box)}
			l := newSessionRecipeLaunch(v)
			if l.Generation != 0 || l.Holder != exactHolder || l.Declaration != box.Config.ID || l.Selector == "" {
				t.Fatalf("incorrect source %+v", l)
			}
			from := newSessionRestartTarget{BoxID: l.Declaration, Holder: l.Holder, Selector: l.Selector, Enrollment: "enrolled"}
			cmd := newAgentboxAttachCmd()
			cmd.SetContext(t.Context())
			for key, val := range map[string]string{"box-use": "true", "chat-holder": l.Holder, recipeDeclarationFlag: l.Declaration + ":" + l.Selector} {
				if err := cmd.Flags().Set(key, val); err != nil {
					t.Fatal(err)
				}
			}
			resolveChatSessionBox = func(context.Context, string, string) (boxstate.Box, error) { return v.State, nil }
			for _, tc := range []struct {
				name   string
				change func(*boxstate.Box)
			}{
				{"original", nil},
				{"missing selector", func(b *boxstate.Box) { b.Session.LaunchToken = "" }},
				{"replaced launch", func(b *boxstate.Box) { b.Session.LaunchToken = strings.Repeat("b", 32) }},
				{"missing proof", func(b *boxstate.Box) { b.Session.LaunchPolicy = "" }},
				{"tracked", func(b *boxstate.Box) { b.Session.Tracked = true }},
				{"uncertain", func(b *boxstate.Box) { b.Session.State = boxstate.SessionUnknown }},
				{"changed holder", func(b *boxstate.Box) { b.Session.Holder = "other" }},
				{"stopped", func(b *boxstate.Box) { b.Runtime = boxstate.RuntimeStopped }},
			} {
				v.State = box
				if tc.change != nil {
					tc.change(&v.State)
				}
				attach := validateChatAttachCommand(cmd, "dev", []string{box.Name})
				stop := checkNewSessionRestartTarget(v, from, true)
				if (attach == nil) != (tc.change == nil) || (stop == nil) != (tc.change == nil) {
					t.Errorf("%s: attach %v, stop %v", tc.name, attach, stop)
				}
			}
		})
	}
}

func TestNewSessionUntrackedWitnessNeverFallsBackToSavedConversation(t *testing.T) {
	for _, agent := range []string{"claude", "agy"} {
		t.Run(agent, func(t *testing.T) {
			now := time.Now().UTC()
			b := exactBox(3, exactHolder, exactHolder)
			b.Config = &agentbox.Config{Name: b.Name, Agent: agent, ID: agentbox.NewIdentity()}
			b.Declaration = boxstate.DeclarationDeclared
			b.Session.LaunchPolicy, b.Session.LaunchToken = agentbox.AgentSessionUnmanaged, strings.Repeat("a", 32)
			b.Conversation.Current = &agentsession.CurrentView{ID: "previous", Generation: 3, At: now}
			b.Conversation.Observed = &agentsession.ObservedView{Live: "current", Health: string(observe.HealthOK), Generation: 3}
			view := controllerBoxView{State: b, Config: b.Config, RecipeSelector: untrackedRecipeSelector(b), RecipeReadAt: now}
			target := controllerTarget{Space: "dev", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
				switch req.Method {
				case "box.inventory":
					if !slices.Equal(req.Flags["recipe-conversation"], []string{"true"}) {
						return fmt.Errorf("missing named recipe refresh")
					}
					return json.NewEncoder(streams.Out).Encode([]controllerBoxView{view})
				case "chat.status":
					return json.NewEncoder(streams.Out).Encode(managedchat.Status{})
				default:
					return fmt.Errorf("unexpected %s", req.Method)
				}
			}}
			_, rt, err := recipeBoxFields(t.Context(), target, b.Name, true)
			if err != nil {
				t.Fatal(err)
			}
			if res, ok := recipeSessionPrecheck(target, b.Name, agent, rt, "new-session"); ok || !strings.Contains(res.Reason, "verified running agent session") {
				t.Fatalf("missing witness allowed attachment: %+v", res)
			}
			view.RecipeForeground = &observe.RecipeForeground{Session: "live", ForegroundAt: now, State: "permission", StateAt: now}
			_, rt, err = recipeBoxFields(t.Context(), target, b.Name, true)
			if err != nil || rt.Launch.Selector == "" {
				t.Fatal("no launch proof", err)
			}
			e, err := readRecipeNewSession(t.Context(), target, b.Name, rt, "")
			if err != nil || e.Foreground.ID != "live" || !e.ForegroundAt.Equal(now) || agent == "agy" && e.ForegroundState != "permission" {
				t.Fatalf("wrong foreground: %+v, %v", e, err)
			}
			view.RecipeForeground = nil
			e, err = readRecipeNewSession(t.Context(), target, b.Name, rt, "")
			if err != nil || e.Foreground.ID != "" || e.Home {
				t.Fatalf("borrowed saved conversation: %+v, %v", e, err)
			}
		})
	}
}

func TestNewSessionRestartRequestOnceFromEitherLaunch(t *testing.T) {
	for _, source := range []recipeLaunch{
		{Holder: "old", Generation: 3},
		{Holder: "old", Declaration: "box-id", Selector: observe.LaunchSelector(strings.Repeat("a", 32))},
	} {
		current := recipeRuntime{BoxID: "box-id", Launch: source}
		calls := 0
		target := controllerTarget{Space: "dev", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
			calls++
			if req.Method != "box.restart" || !slices.Equal(req.Args, []string{"coder"}) ||
				!slices.Equal(req.Flags["no-attach"], []string{"true"}) || !slices.Equal(req.Flags["no-autoupdate"], []string{"true"}) ||
				!slices.Equal(req.Flags[sessionFlag], []string{agentbox.AgentSessionNew}) || len(req.Flags) != 4 {
				t.Fatal("not a scoped fresh detached restart")
			}
			var proof newSessionRestartTarget
			if err := json.Unmarshal([]byte(req.Flags[newSessionRestartFlag][0]), &proof); err != nil ||
				proof.Generation != source.Generation || proof.Holder != source.Holder || proof.Selector != source.Selector ||
				proof.BoxID != current.BoxID || proof.Enrollment != "member" || proof.ForegroundID != "before" {
				t.Fatal("lost original restart proof", err)
			}
			return json.NewEncoder(streams.Out).Encode(newSessionRestartResult{BoxID: current.BoxID,
				Launch: recipeLaunch{Holder: "other", Generation: source.Generation + 1},
				Run:    container.Run{ID: "replacement", PID: 29, StartedAt: "now"}})
		}}
		next, err := restartRecipeBox(t.Context(), target, "coder", current, recipe.NewSessionRestartProof{Enrollment: "member", ForegroundID: "before"})
		if err != nil || calls != 1 || next.Launch.Generation != source.Generation+1 || next.Launch.Holder != "other" || next.Launch.Selector != "" {
			t.Fatalf("replacement %+v, calls %d, error %v", next, calls, err)
		}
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

func TestNewSessionReplacementRequiresFreshLaunch(t *testing.T) {
	from := newSessionRestartTarget{BoxID: "declaration", Holder: "old", Generation: 7}
	run := container.Run{ID: "replacement", PID: 29, StartedAt: "now"}
	for _, tt := range []struct {
		name, kind, holder string
		generation         uint64
		ok                 bool
	}{
		{"assigned", agentsession.KindAssign, "new", 8, true},
		{"learned", agentsession.KindLearn, "new", 8, true},
		{"resumed", agentsession.KindResume, "new", 8, false},
		{"unknown kind", "", "new", 8, false},
		{"old holder", agentsession.KindLearn, "old", 8, false},
		{"old generation", agentsession.KindLearn, "new", 7, false},
		{"no generation", agentsession.KindAssign, "new", 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &agentbox.Config{ID: from.BoxID, Agent: "claude", AgentSession: &agentbox.AgentSession{Default: agentbox.AgentSessionUnmanaged}}
			v := controllerBoxView{Config: cfg, State: boxstate.Box{
				Runtime: boxstate.RuntimeRunning,
				Session: boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: tt.holder, Tracked: true, LaunchPolicy: agentbox.AgentSessionNew},
				Conversation: &agentsession.Status{Tracked: true, Launch: &agentsession.LaunchView{
					State: agentsession.StateLaunched, Kind: tt.kind, Holder: tt.holder, Generation: tt.generation,
				}},
			}}
			result, ok := newSessionReplacement(v, from, run)
			if ok != tt.ok || ok && (result.BoxID != from.BoxID || result.Launch != (recipeLaunch{Generation: tt.generation, Holder: tt.holder}) || result.Run != run) {
				t.Fatalf("replacement = %+v, ok = %v", result, ok)
			}
			v.State.Session.LaunchPolicy, v.State.Session.Tracked = agentbox.AgentSessionUnmanaged, false
			if _, ok := newSessionReplacement(v, from, run); ok {
				t.Fatal("an unmanaged holder borrowed an old tracked launch")
			}
		})
	}
}

func TestNewSessionRestartRechecksClientAndSelectedWake(t *testing.T) {
	consumer := recipe.NewSessionConsumer{Kind: "subscribe", PID: 50, Since: time.Now().UTC(), Wake: "mentions"}
	for _, tt := range []struct {
		name, agent, role, wake, override string
		update                            func(*recipe.NewSessionEvidence)
		want                              string
	}{
		{name: "Pi original owner", agent: "pi", wake: "mentions"},
		{name: "Pi replaced owner", agent: "pi", wake: "mentions", update: func(e *recipe.NewSessionEvidence) { e.Consumer.PID++ }, want: "named client changed"},
		{name: "Pi occupied", agent: "pi", wake: "mentions", update: func(e *recipe.NewSessionEvidence) { e.Waiter = true }, want: "named client changed"},
		{name: "pending delivery", agent: "codex", wake: "mentions", update: func(e *recipe.NewSessionEvidence) { e.Pending = true }, want: "delivery is pending"},
		{name: "role changed", agent: "pi", role: "manager", wake: "mentions", want: "named client changed"},
		{name: "Codex override", agent: "codex", role: "manager", wake: "mentions", override: "mentions"},
		{name: "Claude original monitor", agent: "claude", role: "manager", wake: "mentions", override: "mentions"},
		{name: "invalid override", agent: "codex", wake: "unknown", override: "unknown", want: "invalid new-session restart identity"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &agentbox.Config{Agent: tt.agent, Role: tt.role}
			from := newSessionRestartTarget{Wake: tt.wake, WakeOverride: tt.override, Consumer: consumer}
			e := recipe.NewSessionEvidence{StatusRead: true, Connected: true, Consumer: consumer}
			if tt.update != nil {
				tt.update(&e)
			}
			err := checkNewSessionRestartClient(cfg, from, e)
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Fatalf("restart client check = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestNewSessionStatusComparesTheEnrolledAccountAndLiveConsumer(t *testing.T) {
	const (
		header  = "connected; sample(enrolled); epoch=fixture; unread=0\nconnected; no automatic reconnect or resend\n"
		p       = "7e9f4b0d-505d-497b-8547-86c2f887dca6"
		n       = "22222222-2222-4222-8222-222222222222"
		live    = "subscribe pid=51 since=2026-12-11T00:00:00.001Z last_request=2026-12-11T00:00:00.001Z wake=mentions max-bytes=8192 wrap=off min-interval=0"
		pendP   = "delivery: cursor=7 pending=" + p + " since=2026-12-11T00:00:00.000Z events=8..10 last=none"
		goodRow = "delivery: cursor=1 pending=none last=none"
	)
	report := func(delivery, waiter, consumer string) string {
		return header + delivery + "\nwaiter: " + waiter + "\ndelivery consumer: " + consumer + "\n"
	}
	fresh := report("delivery: unused", "none", "none")
	armed := report("delivery: cursor=1 pending=none", "none", live)
	// The real stopped report keeps saved rows with an unknown waiter and no
	// consumer row.
	stopped := "stopped; sample(enrolled); epoch=fixture; unread=0\nPrevious connection ended without a recorded shutdown; inspect pending send receipts before retrying.\n" +
		pendP + "\nReconnect explicitly: airc connect SESSION --config FILE. Nothing will be resent.\nwaiter: unknown (worker not running)\n"
	type want struct {
		read, connected, stopped, pending, waiterUnknown bool
		pid                                              int
	}
	cases := []struct {
		name   string
		status string
		want   want
	}{
		{"never delivered", fresh, want{read: true, connected: true}},
		{"registered", armed, want{read: true, connected: true, pid: 51}},
		{"no pending", report(goodRow, "none", "none"), want{read: true, connected: true}},
		{"pending batch", report(pendP, "none", "none"), want{read: true, connected: true, pending: true}},
		{"skip notice", report("delivery: cursor=7 pending="+n+" since=2026-12-11T00:00:01.000Z events=8..10 last="+p+" skipped=2026-12-11T00:00:01.000Z", "none", "none"),
			want{read: true, connected: true, pending: true}},
		{"fast acceptance", report("delivery: cursor=10 pending=none last="+n+" accepted=2026-12-11T00:00:02.000Z", "none", "none"), want{read: true, connected: true}},
		{"receipt fields", report("delivery: cursor=7 pending="+p+" since=2026-12-11T00:00:00.000Z events=8..10 receipt-scope="+n+" received=none last=none\ndelivery receipt: hold=none last="+n+" released=accepted at=2026-12-11T00:00:00.000Z received=none", "none", "none"),
			want{read: true, connected: true, pending: true}},
		{"occupied client with pending batch", report(pendP, "none", live), want{read: true, connected: true, pending: true, pid: 51}},
		{"armed waiter", report(pendP, "armed wake=mentions since=2026-12-11T00:00:00.000Z deadline=2026-12-11T00:01:00.000Z", "none"),
			want{read: true, connected: true, pending: true}},
		{"unknown waiter", report(goodRow, "unknown (worker unavailable)", "none"), want{read: true, connected: true, waiterUnknown: true}},
		{"other account", strings.Replace(armed, "(enrolled)", "(other)", 1), want{}},
		{"stopped", stopped, want{stopped: true}},
		{"stopped other account", strings.Replace(stopped, "(enrolled)", "(other)", 1), want{}},
		{"informational line only", strings.TrimPrefix(fresh, "connected; sample(enrolled); epoch=fixture; unread=0\n"), want{}},
		{"unavailable worker", "! Session is starting/stopping or unavailable; saved state follows.\nunavailable; sample(enrolled); epoch=fixture; unread=0\nwaiter: unknown (worker unavailable)\n", want{}},
		{"no consumer row", strings.Split(fresh, "delivery consumer:")[0], want{connected: true}},
		{"no waiter row", strings.Replace(fresh, "waiter: none\n", "", 1), want{connected: true}},
		{"no delivery row", strings.Replace(fresh, "delivery: unused\n", "", 1), want{connected: true}},
		{"duplicate consumer row", armed + "delivery consumer: none\n", want{connected: true, pid: 51}},
		{"duplicate waiter row", strings.Replace(fresh, "waiter: none\n", "waiter: none\nwaiter: none\n", 1), want{connected: true}},
		{"duplicate delivery row", strings.Replace(fresh, "delivery: unused\n", "delivery: unused\ndelivery: unused\n", 1), want{connected: true}},
		{"malformed first delivery row", strings.Replace(fresh, "delivery: unused\n", "delivery: cursor=1 pending=batch\n"+goodRow+"\n", 1), want{connected: true}},
		{"missing subscriber PID", strings.Replace(armed, "pid=51", "pid=unknown", 1), want{connected: true}},
		{"repeated PID", strings.Replace(armed, "pid=51", "pid=51 pid=52", 1), want{connected: true}},
		{"repeated since", strings.Replace(armed, " last_request=", " since=2026-12-11T00:00:00.002Z last_request=", 1), want{connected: true}},
		{"repeated wake", strings.Replace(armed, "wake=mentions", "wake=mentions wake=messages", 1), want{connected: true}},
	}
	// A second identity or a malformed listener row before the good rows.
	for _, line := range []string{
		"stopped; other(foreign); epoch=b; unread=0",
		"connected; other(foreign); epoch=b; unread=0",
		"connected; sample(enrolled); epoch=again; unread=0",
		"unavailable; sample(enrolled); epoch=b; unread=0",
		"delivery:",
		"delivery:pending=broken",
		"waiter:none",
		"delivery consumer:none",
	} {
		cases = append(cases, struct {
			name   string
			status string
			want   want
		}{"ambiguous " + line, strings.Replace(fresh, "delivery: unused\n", line+"\ndelivery: unused\n", 1), want{connected: true}})
	}
	for _, delivery := range []string{
		"cursor=1 pending=batch",
		"cursor=1 pending=held last=none",
		"cursor=1 pending= last=none",
		"cursor=1 pending=" + strings.ToUpper(p),
		"cursor=1 pending=none pending=" + p,
		"cursor=1 pending=" + p + " pending=none",
		"cursor=1 pending=" + p + " pending=" + p,
		"cursor=1 pending=none pending=none",
		"cursor=1 xpending=none last=none",
		"cursor=1 pending_id=" + p + " last=none",
		"cursor=1 last=pending=none",
		"cursor=1 last=none",
		"unused cursor=1 pending=none",
		"cursor=1 pending=none unused",
		"pending=none cursor=1",
		"cursor=x pending=none",
		"cursor=1 cursor=1 pending=none",
		"cursor=1  pending=none",
		"",
	} {
		cases = append(cases, struct {
			name   string
			status string
			want   want
		}{"malformed delivery " + delivery, report("delivery: "+delivery, "none", "none"), want{connected: true}})
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			var e recipe.NewSessionEvidence
			parseNewSessionStatus(&e, tt.status, "enrolled")
			got := want{read: e.StatusRead, connected: e.Connected, stopped: e.Stopped, pending: e.Pending,
				waiterUnknown: e.WaiterUnknown, pid: e.Consumer.PID}
			if got != tt.want {
				t.Fatalf("status = %+v, want %+v", got, tt.want)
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
	const step = "new-session.yaml:66"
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
		Fields: map[string]string{"agent": "codex", "adapter": "codex", "name": "sample", "space": "dev"}, Terminal: old,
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

func TestNewSessionUsesLiveHolderAfterDefaultEdit(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, agent := range []string{"claude", "codex", "pi", "agy", "opencode"} {
		for _, saved := range []string{agentbox.AgentSessionKeep, agentbox.AgentSessionUnmanaged} {
			t.Run(agent+"/saved-"+saved, func(t *testing.T) {
				box := exactBox(3, exactHolder, exactHolder)
				cfg := &agentbox.Config{ID: agentbox.NewIdentity(), Space: "dev", Name: box.Name, Agent: agent, Account: "main",
					AgentSession: &agentbox.AgentSession{Default: saved}}
				box.Config = cfg
				box.Session.LaunchToken = strings.Repeat("a", 32)
				box.Session.LaunchPolicy, box.Session.Tracked = agentbox.AgentSessionKeep, true
				if agent == "opencode" {
					// Before the first report the launch still has this note.
					// Status.Tracked follows the saved default, not the launch.
					box.Conversation.Provider, box.Conversation.Launch.Kind = agent, agentsession.KindLearn
					box.Conversation.Tracked = saved != agentbox.AgentSessionUnmanaged
					box.Conversation.Note = "OpenCode remembers the selected conversation after an accepted prompt"
				}
				want := recipeLaunch{Holder: exactHolder, Generation: 3}
				if saved == agentbox.AgentSessionKeep {
					box.Session.LaunchPolicy, box.Session.Tracked = agentbox.AgentSessionUnmanaged, false
					box.Conversation.Launch = nil
					want = recipeLaunch{Holder: exactHolder, Declaration: cfg.ID, Selector: observe.LaunchSelector(box.Session.LaunchToken)}
				}
				view := controllerBoxView{Config: cfg, State: box, RecipeSelector: untrackedRecipeSelector(box)}
				if got := newSessionRecipeLaunch(view); got != want {
					t.Fatalf("live launch = %+v, want %+v", got, want)
				}
				tracking, policy, err := trackingForLaunch(cfg, sessionStartOptions{Override: agentbox.AgentSessionNew})
				if err != nil || policy.Policy != agentsession.PolicyNew || cfg.SessionDefault() != saved {
					t.Fatalf("replacement policy = %+v, saved = %s, error = %v", policy, cfg.SessionDefault(), err)
				}
				from := newSessionRestartTarget{BoxID: cfg.ID, Holder: want.Holder, Generation: want.Generation, Selector: want.Selector, Enrollment: "enrolled"}
				if err := checkNewSessionRestartTarget(view, from, tracking != nil); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestOpenCodeRestartChecksTheOriginalHome(t *testing.T) {
	now := time.Now().UTC()
	box := boxstate.Box{Conversation: &agentsession.Status{Observed: &agentsession.ObservedView{
		Live: "current", Health: string(observe.HealthOK), Generation: 7,
		OpenCodeHome: true, OpenCodeDirectory: "/work", OpenCodeRouteAt: now,
	}}}
	from := newSessionRestartTarget{Generation: 7, ForegroundDirectory: "/work", ForegroundHome: true, ForegroundAt: now}
	if err := checkOpenCodeRestartRoute(box, from); err != nil {
		t.Fatal(err)
	}
	box.Conversation.Observed.OpenCodeRouteAt = now.Add(time.Second)
	if err := checkOpenCodeRestartRoute(box, from); err != nil {
		t.Fatalf("new sample for same Home: %v", err)
	}
	for _, change := range []func(*agentsession.ObservedView){
		func(o *agentsession.ObservedView) { o.OpenCodeDirectory = "/other" },
		func(o *agentsession.ObservedView) { o.OpenCodeRouteAt = now.Add(-time.Second) },
		func(o *agentsession.ObservedView) { o.OpenCodeHome, o.OpenCodeRoot = false, "ses_0123456789abcdef" },
		func(o *agentsession.ObservedView) { o.Generation++ },
		func(o *agentsession.ObservedView) { o.Live = "stale" },
	} {
		saved := *box.Conversation.Observed
		change(box.Conversation.Observed)
		if err := checkOpenCodeRestartRoute(box, from); err == nil {
			t.Fatalf("changed Home was accepted: %+v", box.Conversation.Observed)
		}
		*box.Conversation.Observed = saved
	}
}

func TestOpenCodeUnmanagedRecipeDoesNotBorrowTrackedForeground(t *testing.T) {
	now := time.Now().UTC()
	box := exactBox(3, exactHolder, exactHolder)
	box.Config = &agentbox.Config{ID: agentbox.NewIdentity(), Agent: "opencode"}
	box.Session.LaunchPolicy, box.Session.LaunchToken = agentbox.AgentSessionUnmanaged, strings.Repeat("a", 32)
	box.Session.Tracked = false
	box.Conversation.Observed = &agentsession.ObservedView{Live: "current", Health: string(observe.HealthOK), Generation: 3,
		OpenCodeRoot: "ses_0123456789abCdEf0123456789", OpenCodeDirectory: "/old", OpenCodeRouteAt: now.Add(-time.Hour)}
	view := controllerBoxView{State: box, Config: box.Config, RecipeSelector: untrackedRecipeSelector(box)}
	launch := newSessionRecipeLaunch(view)
	if launch.Generation != 0 || launch.Selector == "" || launch.Holder != exactHolder {
		t.Fatalf("unmanaged launch = %+v", launch)
	}
	private := &observe.RecipeForeground{Home: true, Directory: "/work", ForegroundAt: now}
	if got := openCodeRecipeForeground(box, launch, private); !got.Home || got.Foreground.ID != "" ||
		got.Foreground.Directory != "/work" || !got.ForegroundAt.Equal(now) {
		t.Fatalf("unmanaged Home = %+v", got)
	}
	if got := openCodeRecipeForeground(box, launch, nil); got.Home || got.Foreground.ID != "" {
		t.Fatalf("borrowed tracked root: %+v", got)
	}
}

func TestOpenCodeRecipeStopsOnlyForWorkAndDecisions(t *testing.T) {
	now := time.Now().UTC()
	for state, want := range map[string]string{
		"": "idle", "idle": "idle", "failed": "idle", "working": "working",
		"waiting_permission": "waiting_permission", "waiting_input": "waiting_input",
	} {
		seen := &agentsession.ObservedView{Live: "current", Health: string(observe.HealthOK), Generation: 3,
			OpenCodeRoot: "ses_0123456789abcdef", OpenCodeDirectory: "/work", OpenCodeRouteAt: now}
		if state != "" {
			seen.State = &agentsession.StateView{Kind: state}
		}
		box := boxstate.Box{Conversation: &agentsession.Status{Observed: seen}}
		if got := openCodeRecipeForeground(box, recipeLaunch{Generation: 3}, nil).ForegroundState; got != want {
			t.Errorf("tracked %q = %q; want %q", state, got, want)
		}
		private := &observe.RecipeForeground{Session: "ses_0123456789abcdef", Directory: "/work", ForegroundAt: now, State: state}
		if got := openCodeRecipeForeground(box, recipeLaunch{Selector: "s"}, private).ForegroundState; got != want {
			t.Errorf("unmanaged %q = %q; want %q", state, got, want)
		}
	}
}
