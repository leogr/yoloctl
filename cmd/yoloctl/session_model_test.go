package main

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/spf13/cobra"
)

func TestManagedModelClaudeLaunch(t *testing.T) {
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, kind, requested, reason string
		extra, flags                  []string
	}{
		{name: "native alias", kind: agentsession.KindAssign, requested: "opus", flags: []string{"--model", "opus", "--effort", "medium"}},
		{name: "literal", requested: "vendor:model/version", extra: []string{"--", "--model", "part of prompt"}, flags: []string{"--model", "vendor:model/version", "--effort", "medium"}},
		{name: "effort alone", flags: []string{"--effort", "medium"}},
		{name: "raw pair override", requested: "opus", extra: []string{"--effort=high"}, flags: []string{"--model", "opus", "--effort", "medium"}},
		{name: "managed resume", requested: "opus", kind: agentsession.KindResume, reason: "The saved request is for a new conversation. yoloctl asked the agent to resume the previous conversation."},
		{name: "native resume", requested: "opus", extra: []string{"-rconversation"}, flags: []string{"--model", "opus", "--effort", "medium"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &agentbox.Config{Agent: "claude", Model: tc.requested, Effort: "medium", AgentExtraArgs: tc.extra}
			argv := append([]string{"claude", "--dangerously-skip-permissions"}, tc.extra...)
			got, selection, _ := selectManagedModel(t.Context(), cfg, profile, tc.kind, argv)
			want := append([]string{"claude"}, tc.flags...)
			want = append(want, argv[1:]...)
			if !slices.Equal(got, want) {
				t.Fatalf("argv = %q, want %q", got, want)
			}
			if selection == nil || !strings.Contains(selection.Reason, tc.reason) {
				t.Fatalf("selection = %+v, want reason containing %q", selection, tc.reason)
			}
			if len(tc.flags) > 0 && (selection.Source != "claude argv" || selection.Model != cfg.Model || selection.Effort != cfg.Effort) {
				t.Fatalf("launch selection = %+v", selection)
			}
		})
	}
}

// A copied Claude profile keeps managed model and effort through its
// adapter; a profile without an adapter keeps its own launch settings.
func TestManagedModelFollowsTheAdapter(t *testing.T) {
	stock, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	copied := *stock
	copied.Name = "my-claude"
	cfg := &agentbox.Config{Agent: "my-claude", Model: "opus", Effort: "medium"}
	argv := []string{"claude", "--dangerously-skip-permissions"}
	got, selection, _ := selectManagedModel(t.Context(), cfg, &copied, agentsession.KindAssign, argv)
	if want := []string{"claude", "--model", "opus", "--effort", "medium", "--dangerously-skip-permissions"}; !slices.Equal(got, want) ||
		selection == nil || selection.Source != "claude argv" {
		t.Fatalf("copy: argv = %q, selection = %+v", got, selection)
	}
	copied.Adapter = ""
	got, selection, _ = selectManagedModel(t.Context(), cfg, &copied, agentsession.KindAssign, argv)
	if !slices.Equal(got, argv) || selection == nil || !strings.Contains(selection.Reason, "custom agent profile controls") {
		t.Fatalf("no adapter: argv = %q, selection = %+v", got, selection)
	}
}

func selectManagedModel(ctx context.Context, cfg *agentbox.Config, p *agentprofile.Profile, kind string, argv []string) ([]string, *session.ModelSelection, *agentprofile.Profile) {
	m := resolveLaunchModel(ctx, cfg, p, kind, argv, nil)
	return m.argv, m.selection, m.profile
}

func TestManagedModelTemplateClearAndSet(t *testing.T) {
	opts := agentboxCreateOptions{template: &resolvedCreateTemplate{
		origins: make(map[string]string), featureOrigins: make(map[string][]string),
	}}
	cmd := &cobra.Command{}
	registerAgentboxCreateFlags(cmd, &opts, &agentboxCreateSpecs{})
	if err := cmd.ParseFlags([]string{"--model=", "--effort=high"}); err != nil {
		t.Fatal(err)
	}
	applyTemplateSettings(cmd, &opts, boxtemplate.Settings{Model: "opus", Effort: "medium"})
	if opts.Model != "" || opts.Effort != "high" || opts.template.origins["model"] != "override" ||
		opts.template.origins["effort"] != "override" {
		t.Fatalf("explicit overrides were lost: %q, %q, %v", opts.Model, opts.Effort, opts.template.origins)
	}
	cfg := &agentbox.Config{Agent: "claude", Model: "opus", Effort: "medium"}
	changed, err := applySetOptions(cfg, setOptions{Model: &opts.Model, Effort: &opts.Effort})
	if err != nil || !changed || cfg.Model != "" || cfg.Effort != "high" {
		t.Fatalf("set did not apply exact request: %+v, changed=%t, err=%v", cfg, changed, err)
	}
}

func TestManagedModelCopyResolvesDestination(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveSpaceForTest(t, "default", "/work")
	src := copySourceConfig(t, t.TempDir())
	src.Model, src.Effort = "opus", "medium"
	copied, _, err := copyOptionsFromSource(copyChanged(), agentboxCreateOptions{}, src, "default", "dest")
	if err != nil || copied.Model != src.Model || copied.Effort != src.Effort {
		t.Fatalf("copy lost the requested pair: %q, %q, %v", copied.Model, copied.Effort, err)
	}
	flags := agentboxCreateOptions{Agent: "none"}
	_, _, err = copyOptionsFromSource(copyChanged("agent"), flags, src, "default", "dest")
	if err == nil || !strings.Contains(err.Error(), "--model= --effort=") {
		t.Fatalf("agentless copy needs a remedy usable on the copy command, got %v", err)
	}
	copied, _, err = copyOptionsFromSource(copyChanged("agent", "model", "effort"), flags, src, "default", "dest")
	if err != nil || copied.Model != "" || copied.Effort != "" {
		t.Fatalf("cleared copy failed: %q, %q, %v", copied.Model, copied.Effort, err)
	}
}

func TestTrackedLaunchModelRequestFollowsResolvedTarget(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox("--", "prompt")
	cfg.Image = "yoloctl/agentbox:ubuntu-24.04"
	cfg.Workdir = agentbox.NewEphemeralWorkdir()
	cfg.Model, cfg.Effort = "opus", "medium"
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	first, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	marker := f.marker[cfg.Name]
	if marker.ModelSelection == nil || marker.ModelSelection.Model != "opus" || marker.ModelSelection.Effort != "medium" {
		t.Fatalf("fresh selection did not reach the same holder marker: %+v", marker)
	}
	cfg.Model, cfg.Effort = "sonnet", "high"
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureAgentSession(held(t.Context()), container.New(cfg.Space), cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(f.starts) != 1 || f.marker[cfg.Name] != marker {
		t.Fatalf("reattach changed the holder after the declaration edit: %+v", f.marker[cfg.Name])
	}

	f.exit(cfg.Name, 0)
	f.noteExit(cfg)
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	argv := f.starts[1]
	if !slices.Contains(argv, "--resume") || !slices.Contains(argv, first.Assigned.ID) ||
		slices.Contains(argv, "--model") || slices.Contains(argv, "--effort") ||
		!slices.Equal(argv[len(argv)-2:], []string{"--", "prompt"}) {
		t.Fatalf("actual resume did not retain the saved conversation and prompt: %q", argv)
	}
	selection := f.marker[cfg.Name].ModelSelection
	if selection == nil || selection.Model != "" || !strings.Contains(selection.Reason, "The saved request is for a new conversation. yoloctl asked the agent to resume the previous conversation.") {
		t.Fatalf("resume selection = %+v", selection)
	}

	f.exit(cfg.Name, 0)
	f.noteExit(cfg)
	resumeFilePresentFn = func(_ context.Context, _ *agentbox.Config, _ *agentprofile.SessionSpec, id string) (bool, error) {
		if id != first.Assigned.ID {
			t.Fatalf("checked the wrong saved conversation: %q", id)
		}
		return false, nil
	}
	fresh, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	selection = f.marker[cfg.Name].ModelSelection
	argv = f.starts[2]
	if fresh.Assigned.ID == first.Assigned.ID || fresh.Launch.Kind != agentsession.KindAssign ||
		!slices.Contains(argv, fresh.Assigned.ID) || slices.Contains(argv, "--resume") ||
		!slices.Contains(argv, "sonnet") || !slices.Contains(argv, "high") ||
		selection == nil || selection.Model != "sonnet" || selection.Effort != "high" {
		t.Fatalf("missing saved conversation: launch %+v, argv %q, selection %+v", fresh.Launch, argv, selection)
	}
}

func TestManagedModelInspectKeepsRequestLaunchAndObservationSeparate(t *testing.T) {
	box := boxstate.Box{
		Config: &agentbox.Config{Agent: "claude", Model: "sonnet", Effort: "high"},
		Session: boxstate.SessionInfo{
			ModelSelection: &session.ModelSelection{Model: "opus", Effort: "medium", Source: "claude argv"},
		},
		Conversation: &agentsession.Status{Observed: &agentsession.ObservedView{
			Generation: 3, Model: &agentsession.ObservedValueView{Value: "claude-opus-5"},
		}},
	}
	result := buildInspectModelResolution(box)
	if result.RequestedModel != "sonnet" || result.RequestedEffort != "high" ||
		result.Launch.Model != "opus" || result.Launch.Effort != "medium" ||
		result.Observed.Generation != 3 || result.Observed.Model.Value != "claude-opus-5" {
		t.Fatalf("inspect collapsed different model evidence: %+v", result)
	}
	box.Session.ModelSelection = nil
	if result := buildInspectModelResolution(box); result.Launch != nil {
		t.Fatalf("inspect treated the request as an accepted launch: %+v", result)
	}
}

func TestManagedModelAgyLaunch(t *testing.T) {
	profile, err := agentprofile.Lookup("agy")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, kind, requested, effort, reason string
		extra, flags                          []string
		models                                modelcatalog.AgyCatalog
		lookups                               int
	}{
		{name: "before login", requested: "neon", effort: "xhigh", flags: []string{"--model", "gemini-4-neon", "--effort", "xhigh"}, lookups: 1},
		{name: "template pair", requested: "hydrogen", effort: "high", flags: []string{"--model", "gemini-4-hydrogen", "--effort", "high"}, lookups: 1},
		{name: "account version", requested: "neon", effort: "xhigh", models: modelcatalog.AgyCatalog{{ID: "gemini-5-neon"}}, flags: []string{"--model", "gemini-5-neon", "--effort", "xhigh"}, lookups: 1},
		{name: "missing known family", requested: "hydrogen", effort: "high", models: modelcatalog.AgyCatalog{{ID: "gemini-5-neon"}}, flags: []string{"--model", "hydrogen", "--effort", "high"}, lookups: 1},
		{name: "literal missing from account", requested: "gemini-4-hydrogen", effort: "high", models: modelcatalog.AgyCatalog{{ID: "gemini-5-neon"}}, flags: []string{"--model", "gemini-4-hydrogen", "--effort", "high"}, lookups: 1},
		{name: "literal with effort", requested: "gemini-4-neon-high", effort: "xhigh", reason: "The agy model includes an effort. yoloctl left out the separate effort setting.", flags: []string{"--model", "gemini-4-neon-high"}, lookups: 1},
		{name: "raw pair override", requested: "hydrogen", effort: "high", extra: []string{"--effort=low"}, flags: []string{"--model", "gemini-4-hydrogen", "--effort", "high"}, lookups: 1},
		{name: "managed resume", requested: "neon", effort: "xhigh", kind: agentsession.KindResume, reason: "The saved request is for a new conversation. yoloctl asked the agent to resume the previous conversation."},
		{name: "native resume", requested: "neon", effort: "xhigh", extra: []string{"--conversation=saved"}, flags: []string{"--model", "gemini-4-neon", "--effort", "xhigh"}, lookups: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			ctx := context.WithValue(t.Context(), agyLaunchCatalogKey{}, agyCatalogLookup(func() (modelcatalog.AgyCatalog, string) {
				calls++
				return tc.models, "1.5.25"
			}))
			extra := append(slices.Clone(tc.extra), "--", "literal prompt")
			cfg := &agentbox.Config{Agent: "agy", Model: tc.requested, Effort: tc.effort, AgentExtraArgs: extra}
			argv := append([]string{"agy", "--sandbox=false"}, extra...)
			got, selection, _ := selectManagedModel(ctx, cfg, profile, tc.kind, argv)
			want := append([]string{"agy"}, tc.flags...)
			want = append(want, argv[1:]...)
			if !slices.Equal(got, want) || calls != tc.lookups {
				t.Fatalf("argv = %q with %d catalog lookups, want %q with %d", got, calls, want, tc.lookups)
			}
			if selection == nil || !strings.Contains(selection.Reason, tc.reason) {
				t.Fatalf("selection = %+v, want reason containing %q", selection, tc.reason)
			}
			if tc.lookups != 0 && selection.Version != "1.5.25" {
				t.Fatalf("launch did not preserve the selected installed version: %+v", selection)
			}
		})
	}
}

func TestManagedModelPiFreshArguments(t *testing.T) {
	profile, err := agentprofile.Lookup("pi")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		model, effort, provider, submitted string
		flags                              []string
	}{
		{"one/model-a", "high", "one", "model-a", []string{"--provider", "one", "--model", "model-a", "--thinking", "high"}},
		{"ONE/MODEL-A", "low", "ONE", "MODEL-A", []string{"--provider", "ONE", "--model", "MODEL-A", "--thinking", "low"}},
		{"gateway/one/model-a:high", "off", "gateway", "one/model-a:high", []string{"--provider", "gateway", "--model", "one/model-a:high", "--thinking", "off"}},
		{" one /Agent $A/Name ", " High ", " one ", "Agent $A/Name ", []string{"--provider", " one ", "--model", "Agent $A/Name ", "--thinking", " High "}},
		{"", "high", "", "", []string{"--thinking", "high"}},
	} {
		cfg := &agentbox.Config{Agent: "pi", Model: tc.model, Effort: tc.effort}
		extra := []string{"--", "auth", "--thinking", "message"}
		got, selection, _ := selectManagedModel(t.Context(), cfg, profile, agentsession.KindLearn, slices.Concat([]string{"pi"}, extra))
		want := session.ModelSelection{Source: "pi argv", Provider: tc.provider, Model: tc.submitted, Effort: tc.effort}
		if selection != nil {
			want.Reason = selection.Reason
		}
		if !slices.Equal(got, slices.Concat([]string{"pi"}, tc.flags, extra)) || selection == nil || *selection != want {
			t.Errorf("%q %q: argv %q, selection %+v, want %+v", tc.model, tc.effort, got, selection, want)
		}
	}
}

func TestManagedPiUnavailableMapKeepsLiteralAndIndependentEffort(t *testing.T) {
	profile, err := agentprofile.Lookup("pi")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{Agent: "pi", Model: "team/sol", Effort: "high"}
	got := resolveLaunchModel(t.Context(), cfg, profile, agentsession.KindLearn, []string{"pi"}, nil)
	if !slices.Equal(got.argv, []string{"pi", "--provider", "team", "--model", "sol", "--thinking", "high"}) || got.request.Level != "high" || got.request.Key != "" || got.selection.Reason != "Model team/sol is not mapped. yoloctl passed it unchanged." {
		t.Fatalf("Pi literal: %+v", got)
	}
}

func TestManagedPiPrefixBeforePersonalOptions(t *testing.T) {
	p, err := agentprofile.Lookup("pi")
	if err != nil {
		t.Fatal(err)
	}
	table := &modelcatalog.Catalog{Version: "1.10.0", Families: map[string]modelcatalog.Model{"provider/sol": {ID: "provider/route/ID:2"}}}
	for _, extra := range [][]string{{"mcp"}, {"--session", "personal"}, {"--model", "other", "--", "prompt"}, {"", " ", "a\\b"}} {
		cfg := &agentbox.Config{Agent: "pi", Model: "provider/sol", Effort: "high", AgentExtraArgs: extra}
		m := resolveLaunchModel(t.Context(), cfg, p, agentsession.KindLearn, []string{"pi", "-e", "extension"}, table)
		want := []string{"pi", "--provider", "provider", "--model", "route/ID:2", "--thinking", "high", "-e", "extension"}
		if !slices.Equal(m.argv, want) || m.request.Key != "provider/route/ID:2" || m.request.Level != "high" || m.selection.Provider != "provider" {
			t.Fatal(m)
		}
	}
}
func TestManagedModelOpenCodeFreshArguments(t *testing.T) {
	const missing = "yoloctl skipped the box effort. To request effort, use the full OpenCode model key in the form provider/model."
	for _, tc := range []struct {
		model, effort, source, submittedEffort, reason string
	}{
		{"opus", "", "opencode argv", "", ""},
		{"opus", "high", "opencode argv", "", missing},
		{"/opus", "high", "opencode argv", "", missing},
		{"anthropic/", "high", "opencode argv", "", missing},
		{"", "high", "", "", missing},
		{"gateway/one/model-a:high", "", "opencode argv", "", ""},
		{"gateway/one/model-a:high", "high", "opencode argv and agent.build config", "high", ""},
		{" ONE /Model Name ", " High ", "opencode argv and agent.build config", " High ", ""},
	} {
		p, err := agentprofile.Lookup("opencode")
		if err != nil {
			t.Fatal(err)
		}
		var log strings.Builder
		restore := bindCLITestLogger(t, &log)
		cfg := &agentbox.Config{Agent: "opencode", Model: tc.model, Effort: tc.effort}
		args := []string{"opencode", "--auto", "--prompt", "run", "--", "--variant", "low"}
		got, selection, launch := selectManagedModel(t.Context(), cfg, p, agentsession.KindLearn, args)
		restore()
		want := slices.Clone(args)
		if tc.model != "" {
			want = slices.Insert(want, 1, "--model", tc.model)
		}
		expected := session.ModelSelection{Model: tc.model, Effort: tc.submittedEffort, Source: tc.source, Reason: tc.reason}
		if !slices.Equal(got, want) || selection == nil || *selection != expected || log.Len() != 0 {
			t.Fatalf("%q %q: args %q selection %+v log %q; want %q %+v", tc.model, tc.effort, got, selection, log.String(), want, expected)
		}
		if (launch != p) != (tc.submittedEffort != "") {
			t.Fatalf("unexpected profile copy for %+v", tc)
		}
	}
}

func TestManagedModelOpenCodeNativeOptions(t *testing.T) {
	const (
		command  = "yoloctl skipped the box model and effort for this OpenCode command"
		manual   = "yoloctl skipped the box model and effort because a native session option was supplied"
		resume   = "resuming with the conversation's native selection"
		override = " in the native agent arguments overrides the requested model and effort"
	)
	p, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	check := func(kind, reason string, extra ...string) {
		t.Helper()
		var log strings.Builder
		defer bindCLITestLogger(t, &log)()
		cfg := &agentbox.Config{Agent: "opencode", Model: "one/model-a", Effort: "high", AgentExtraArgs: extra}
		args := slices.Concat([]string{"opencode", "--auto"}, extra)
		want := session.ModelSelection{Reason: reason}
		wantArgs := slices.Clone(args)
		if reason == "" {
			want = session.ModelSelection{Model: "one/model-a", Effort: "high", Source: "opencode argv and agent.build config"}
			wantArgs = slices.Insert(wantArgs, 1, "--model", cfg.Model)
		}
		got, selection, launch := selectManagedModel(t.Context(), cfg, p, kind, args)
		if !slices.Equal(got, wantArgs) || selection == nil || *selection != want || (launch != p) != (reason == "") {
			t.Fatalf("%q: got %q %+v; want %q %+v", args, got, selection, wantArgs, want)
		}
		if log.Len() != 0 {
			t.Fatalf("resolution must defer notices to dispatch: %q", log.String())
		}
	}
	for _, opt := range []string{"-m", "--m", "--model", "--variant"} {
		check("", opt+override, opt, "raw", "--continue")
		check("", opt+override, opt+"=raw")
		check("", "", "--", opt, "raw")
	}
	check("", "-m"+override, "-mc")
	check("", "-m"+override, "-cm")
	check("", "-m"+override, "-cm", "run")
	check("", manual, "-cs", "run")
	check(agentsession.KindResume, "--variant"+override, "--variant", "low")
	for _, opt := range []string{"-s", "--s", "--session", "-c", "--c", "--continue", "--fork", "-cs", "-sc"} {
		check("", manual, opt)
	}
	check("", manual, "--s=root")
	check(agentsession.KindResume, resume, "--session", "root")
	for _, opt := range []string{"run", "attach", "serve", "models", "auth", "session", "--mini", "-h", "--h", "--help", "-v", "--v", "--version"} {
		check("", command, opt, "--model", "raw")
		if strings.HasPrefix(opt, "-") {
			check("", "", "--prompt="+opt)
		} else {
			check("", "", "--prompt", opt)
		}
		check("", "", "--", opt)
	}
	check("", "", "run=notes")
	check("", "", "run=demo")
	check("", "", "help=notes")
	check("", command, "--agent=plan", "help")
	check("", command, "--agent=plan", "help", "--model", "raw")
	check("", command, "--v", "--model", "raw")
	check("", "", "--prompt", "help")
	check("", "", "--", "help")
	check("", "", "--port", "4097", "--hostname", "localhost")
	check("", "", "--prompt=--model", "--mini=false")
}

func TestManagedModelUnmanagedPreservesPersonalSuffix(t *testing.T) {
	for _, agent := range []string{"claude", "agy", "pi", "codex"} {
		extra := []string{"--continue", "--model", "personal", "--", "", " "}
		cfg := &agentbox.Config{Agent: agent, AgentSession: &agentbox.AgentSession{Default: agentbox.AgentSessionUnmanaged}, AgentExtraArgs: extra, Model: "team/model", Effort: "high"}
		got, selection, err := resolveSessionArgv(t.Context(), cfg)
		if err != nil || selection == nil || selection.Reason != "For this launch, --agent-session=unmanaged was in effect. yoloctl left out the saved model and effort." || len(got) < len(extra) || !slices.Equal(got[len(got)-len(extra):], extra) || slices.Contains(got, "team/model") {
			t.Fatalf("%s: %q %+v %v", agent, got, selection, err)
		}
	}
}
