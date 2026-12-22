package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
)

func TestPiRecipesUseUnmanagedLaunchOverride(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", "")
	profile, err := agentprofile.Lookup("pi")
	if err != nil {
		t.Fatal(err)
	}
	prev := resolveChatSessionBox
	t.Cleanup(func() { resolveChatSessionBox = prev })
	for _, saved := range []string{"unmanaged", "keep", "new"} {
		t.Run(saved, func(t *testing.T) {
			b := exactBox(0, "", exactHolder)
			b.Space = "work"
			b.Config = &agentbox.Config{
				Space: b.Space, Name: b.Name, ID: agentbox.NewIdentity(), Agent: "pi", Account: "main",
				AgentSession: &agentbox.AgentSession{Default: saved}, Workdir: agentbox.NewEphemeralWorkdir(),
			}
			b.Declaration = boxstate.DeclarationDeclared
			tracking, mode, err := trackingForLaunch(b.Config, sessionStartOptions{Override: "unmanaged"})
			if err != nil || tracking != nil || mode.Tracked() {
				t.Fatalf("launch %v %v", mode, err)
			}
			b.Session.LaunchPolicy = string(mode.Policy)
			b.Session.Tracked = mode.Tracked()
			b.Session.LaunchToken = strings.Repeat("a", 32)
			b.Conversation = agentsession.DescribeLaunchContext(t.Context(), b.Config, profile, true, b.Session.LaunchToken, b.Session.LaunchPolicy, b.Session.Tracked)
			if b.Conversation == nil || b.Conversation.LaunchPolicy != "unmanaged" || b.Conversation.Launch != nil {
				t.Fatalf("control: %+v", b.Conversation)
			}
			target := controllerTarget{Space: b.Space, Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
				if req.Method != "box.inventory" {
					t.Fatalf("unexpected method %s", req.Method)
				}
				return json.NewEncoder(streams.Out).Encode([]controllerBoxView{{State: b, Config: b.Config, RecipeSelector: untrackedRecipeSelector(b)}})
			}}
			_, replacement, err := recipeBoxFields(t.Context(), target, b.Name, true)
			if err != nil || replacement.Launch.Selector == "" {
				t.Fatalf("new-session control %+v %v", replacement.Launch, err)
			}
			_, rt, err := recipeBoxFields(t.Context(), target, b.Name, false)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"compact", "arm-chat-listener"} {
				if res, ok := recipeSessionPrecheck(target, b.Name, "pi", rt, name); !ok {
					t.Errorf("%s refused: %s (%s)", name, res.Outcome, res.Reason)
				}
			}
			resolveChatSessionBox = func(context.Context, string, string) (boxstate.Box, error) { return b, nil }
			cmd := newAgentboxAttachCmd()
			cmd.SetContext(t.Context())
			for flag, v := range map[string]string{"box-use": "true", "chat-holder": exactHolder, "recipe-declaration-id": b.Config.ID} {
				if err := cmd.Flags().Set(flag, v); err != nil {
					t.Fatal(err)
				}
			}
			if err := validateChatAttachCommand(cmd, b.Space, []string{b.Name}); err != nil {
				t.Errorf("worker check refused unchanged Pi holder: %v", err)
			}
			// A tracked holder without a proven generation must not fall
			// back to the saved unmanaged default.
			b.Session.LaunchPolicy, b.Session.Tracked = "new", true
			if got := existingPiRecipeLaunch(b, b.Config); got != (recipeLaunch{}) {
				t.Errorf("tracked holder accepted without a generation: %+v", got)
			}
			if saved != "unmanaged" {
				b.Session.LaunchPolicy, b.Session.Tracked = "", false
				if got := existingPiRecipeLaunch(b, b.Config); got != (recipeLaunch{}) {
					t.Errorf("missing generation mistaken for unmanaged launch: %+v", got)
				}
			}
		})
	}
}

func TestRestartOfferUsesSavedDefaultAfterTrackedOverride(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", "")
	f := newIdentityFixture(t)
	cfg := claudeBox()
	cfg.ID = agentbox.NewIdentity()
	cfg.AgentSession = &agentbox.AgentSession{Default: "unmanaged"}
	opts := sessionStartOptions{Override: "new"}
	tr, mode, err := trackingForLaunch(cfg, opts)
	if err != nil || tr == nil || !mode.Tracked() {
		t.Fatalf("fixture %v %v", mode, err)
	}
	l, err := beginTrackedSession(held(t.Context()), tr, cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	kind, err := l.plan(opts, &f.notices)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.launch(f.launchCtx, container.New(cfg.Space), cfg, kind, f.start(cfg.Name)); err != nil {
		t.Fatal(err)
	}
	marker := f.marker[cfg.Name]
	b := runningSession(cfg.Name, boxstate.SessionBuildOther, marker.Identity())
	b.Space = cfg.Space
	b.Runtime = boxstate.RuntimeRunning
	b.Session.LaunchToken = marker.LaunchToken
	b.Session.LaunchPolicy = string(mode.Policy)
	b.Session.Tracked = mode.Tracked()
	b.Conversation = agentsession.DescribeLaunchContext(t.Context(), cfg, tr.profile, true, b.Session.LaunchToken, b.Session.LaunchPolicy, b.Session.Tracked)
	if b.Conversation == nil || b.Conversation.ID == "" || b.Conversation.Note != "" || b.Conversation.Launch == nil {
		t.Fatalf("view: %+v", b.Conversation)
	}
	raw, err := json.Marshal(controllerBoxView{State: b, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	var view controllerBoxView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	view.State.Config = view.Config
	o, restarted, logs := sessionOfferFixture(t, false, "")
	o.inventory = func(context.Context) ([]boxstate.Box, error) { return []boxstate.Box{view.State}, nil }
	if err := offerSessionRestarts(t.Context(), cfg.Space, *o, true); err != nil {
		t.Fatal(err)
	}
	if len(*restarted) != 1 {
		t.Fatalf("restart count %d %q", len(*restarted), logs.String())
	}
	req := sessionRestartRequest(cfg.Space, cfg.Name, b.Session.Holder, false)
	if len(req.Flags[sessionFlag]) != 0 {
		t.Fatal("unexpected override")
	}
	next, policy, err := trackingForLaunch(cfg, sessionStartOptions{})
	if err != nil || next != nil || string(policy.Policy) != "unmanaged" {
		t.Fatalf("next policy: %+v %v", policy, err)
	}
	if !strings.Contains(logs.String(), "Restarting box "+cfg.Name+": with --agent-session-default=unmanaged, the agent chooses the conversation") {
		t.Errorf("saved %s, live %s, next %s, notice %s", cfg.SessionDefault(), mode.Policy, policy.Policy, logs.String())
	}
}
