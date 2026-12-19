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
		{name: "raw pair override", requested: "opus", extra: []string{"--effort=high"}, reason: "overrides the requested model and effort"},
		{name: "managed resume", requested: "opus", kind: agentsession.KindResume, reason: "resuming with"},
		{name: "native resume", requested: "opus", extra: []string{"-rconversation"}, reason: "resuming with"},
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

func TestManagedModelRawCodexOptions(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-mgpt-6.2-sol"}, "-m"},
		{[]string{"--model", "gpt-6.2-sol"}, "--model"},
		{[]string{"--profile=custom"}, "--profile"},
		{[]string{"-c", "model=override"}, "-c"},
		{[]string{"-cmodel_reasoning_effort=high"}, "-c"},
		{[]string{"--config", "model_reasoning_effort=high"}, "--config"},
		{[]string{"--config=model=override"}, "--config"},
		{[]string{"--config", "other_key=\"--model\"", "--", "--config=model=prompt"}, ""},
	} {
		if got := rawModelOption("codex", tc.args); got != tc.want {
			t.Errorf("%q selects %q, want %q", tc.args, got, tc.want)
		}
	}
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
	cfg.Workdir = agentbox.NewEphemeralWorkdir(cfg.Name)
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
	if selection == nil || selection.Model != "" || !strings.Contains(selection.Reason, "resuming with") {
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
		{name: "account version", requested: "neon", effort: "xhigh", models: modelcatalog.AgyCatalog{"gemini-5-neon"}, flags: []string{"--model", "gemini-5-neon", "--effort", "xhigh"}, lookups: 1},
		{name: "missing known family", requested: "hydrogen", effort: "high", models: modelcatalog.AgyCatalog{"gemini-5-neon"}, reason: "no model for family \"hydrogen\"", lookups: 1},
		{name: "literal missing from account", requested: "gemini-4-hydrogen", effort: "high", models: modelcatalog.AgyCatalog{"gemini-5-neon"}, flags: []string{"--model", "gemini-4-hydrogen", "--effort", "high"}, lookups: 1},
		{name: "literal with effort", requested: "gemini-4-neon-high", effort: "xhigh", reason: "already includes its effort", flags: []string{"--model", "gemini-4-neon-high"}, lookups: 1},
		{name: "raw pair override", requested: "hydrogen", effort: "high", extra: []string{"--effort=low"}, reason: "overrides the requested model and effort"},
		{name: "managed resume", requested: "neon", effort: "xhigh", kind: agentsession.KindResume, reason: "resuming with"},
		{name: "native resume", requested: "neon", effort: "xhigh", extra: []string{"--conversation=saved"}, reason: "resuming with"},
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
		{"opus", "", "", "opus", []string{"--model", "opus"}},
		{"model-a", "off", "", "model-a", []string{"--model", "model-a", "--thinking", "off"}},
		{"missing", "unsupported", "", "missing", []string{"--model", "missing", "--thinking", "unsupported"}},
		{"one/model-a", "high", "one", "model-a", []string{"--provider", "one", "--model", "model-a", "--thinking", "high"}},
		{"ONE/MODEL-A", "low", "ONE", "MODEL-A", []string{"--provider", "ONE", "--model", "MODEL-A", "--thinking", "low"}},
		{"gateway/one/model-a:high", "off", "gateway", "one/model-a:high", []string{"--provider", "gateway", "--model", "one/model-a:high", "--thinking", "off"}},
		{" one /Agent $A/Name ", " High ", " one ", "Agent $A/Name ", []string{"--provider", " one ", "--model", "Agent $A/Name ", "--thinking", " High "}},
		{"/opus", "", "", "/opus", []string{"--model", "/opus"}},
		{"one/", "", "", "one/", []string{"--model", "one/"}},
		{"", "high", "", "", []string{"--thinking", "high"}},
	} {
		cfg := &agentbox.Config{Agent: "pi", Model: tc.model, Effort: tc.effort}
		extra := []string{"--", "auth", "--thinking", "message"}
		got, selection, _ := selectManagedModel(t.Context(), cfg, profile, agentsession.KindLearn, slices.Concat([]string{"pi"}, extra))
		want := session.ModelSelection{Source: "pi argv", Provider: tc.provider, Model: tc.submitted, Effort: tc.effort}
		if !slices.Equal(got, slices.Concat([]string{"pi"}, tc.flags, extra)) || selection == nil || *selection != want {
			t.Errorf("%q %q: argv %q, selection %+v, want %+v", tc.model, tc.effort, got, selection, want)
		}
	}
}

func TestManagedModelPiNativeOptions(t *testing.T) {
	const (
		command  = "yoloctl skipped the box model and effort for this Pi command"
		manual   = "yoloctl skipped the box model and effort because a native session option was supplied"
		resume   = "resuming with the conversation's native selection"
		override = " in the native agent arguments overrides the requested model and effort"
		id       = "0f8fad5b-d9cb-469f-a165-70867728950e"
	)
	check := func(kind, reason string, defaults []string, extra ...string) {
		t.Helper()
		var log strings.Builder
		defer bindCLITestLogger(t, &log)()
		profile := &agentprofile.Profile{Name: "copy", Adapter: "pi", Command: "pi", DefaultArgs: defaults}
		cfg := &agentbox.Config{Agent: profile.Name, Model: "one/model-a", Effort: "high", AgentExtraArgs: extra}
		args := slices.Concat([]string{profile.Command}, defaults, extra)
		want := session.ModelSelection{Reason: reason}
		wantArgs := slices.Clone(args)
		if reason == "" {
			want = session.ModelSelection{Provider: "one", Model: "model-a", Effort: "high", Source: "pi argv"}
			wantArgs = slices.Insert(wantArgs, 1, "--provider", "one", "--model", "model-a", "--thinking", "high")
		}
		got, selection, _ := selectManagedModel(t.Context(), cfg, profile, kind, args)
		if !slices.Equal(got, wantArgs) || selection == nil || *selection != want {
			t.Fatalf("%s %q: got %q %+v, want %q %+v", kind, args, got, selection, wantArgs, want)
		}
		if strings.HasSuffix(reason, override) {
			if strings.Count(log.String(), reason) != 1 || strings.Count(log.String(), override) != 1 {
				t.Fatalf("%v warning %q", args, log.String())
			}
		} else if log.Len() != 0 {
			t.Fatalf("%v unexpected warning %q", args, log.String())
		}
	}
	for _, name := range []string{"auth", "mcp", "config", "install", "remove", "uninstall", "update", "list"} {
		check("", command, nil, name, "--model", "raw")
		check("", command, []string{"--agent-dir", "dir"}, name, "--help")
		check("", "", nil, "--system-prompt", name)
		check("", "", nil, "--", name)
	}
	for _, flag := range []string{"-h", "--help", "-v", "--version", "--list-models"} {
		check("", command, nil, flag)
		check("", command, nil, "--model", "raw", flag)
		check("", "", nil, "--", flag)
		check("", "", nil, "-e", flag)
		check("", "", nil, "--system-prompt", flag)
	}
	check("", command, nil, "--list-models", "opus")
	check("", command, nil, "--model", "raw", "--export", "session.jsonl")
	check("", command, nil, "--export", "--models", "foo")
	check("", command, nil, "--export", "session.jsonl", "--export")
	check("", command, nil, "--export", "", "--export", "session.jsonl", "--", "out.html")
	check("", "", nil, "--export")
	check("", "", nil, "--export", "")
	check("", "", nil, "--export", "session.jsonl", "--export", "")
	check("", "", nil, "--export", "--version", "--export", "")
	check("", "", nil, "--system-prompt", "--export", "session.jsonl")
	check("", "", nil, "--", "--export", "session.jsonl")
	for _, option := range []string{"--model", "--models", "--provider", "--thinking"} {
		check("", option+override, []string{option, "foo:high"}, "-r", "--model", "other")
		check(agentsession.KindResume, option+override, nil, "--session", id, option, "*")
		check("", "", nil, option)
		check("", "", nil, option+"=foo")
		check("", "", nil, "--", option, "foo")
	}
	for _, operand := range []string{"--api-key", "--system-prompt", "--append-system-prompt", "--name", "-n", "--session-dir", "--tools", "-t", "--exclude-tools", "-xt", "--extension", "-e", "--skill", "--prompt-template", "--theme"} {
		check("", "", nil, operand, "--models", "foo")
		check("", "", nil, operand, "--continue")
	}
	check("", "--models"+override, nil, "--system-prompt", "--", "--models", "*")
	check("", "--models"+override, nil, "--extension", "addon", "--extra-flag", "--models", "foo")
	check("", "--models"+override, nil, "--agent-dir", "--", "--models", "foo")
	check("", "", nil, "--agent-dir", "--model", "prompt")
	check("", command, nil, "--agent-dir", "one", "--agent-dir", "two", "auth")
	check("", "", nil, "say", "auth")
	check(agentsession.KindResume, resume, nil, "--session", id)
	for _, opt := range []string{"--continue", "-c", "--resume", "-r"} {
		check("", manual, nil, opt)
	}
	for _, opt := range []string{"--session", "--session-id", "--fork"} {
		check("", manual, []string{opt, id})
	}
	for _, args := range [][]string{{"--no-session"}, {"--no-session", "--session-id", id}, {"--session-id", id, "--no-session"}} {
		check("", "", nil, args...)
		check("", "--model"+override, []string{"--model", "raw"}, args...)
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
		if strings.HasSuffix(reason, override) {
			if strings.Count(log.String(), reason) != 1 || strings.Count(log.String(), override) != 1 {
				t.Fatalf("warning %q", log.String())
			}
		} else if log.Len() != 0 {
			t.Fatalf("unexpected warning %q", log.String())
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

func TestManagedModelManualContinuationOnCopies(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const resume = "resuming with the conversation's native selection"
	for _, agent := range []string{"claude", "agy"} {
		selector, model := "-rID", "opus"
		if agent == "agy" {
			selector, model = "--conversation=ID", "neon"
		}
		for _, tc := range []struct {
			name            string
			defaults, extra []string
			reason          string
		}{
			{"profile", []string{"--continue"}, nil, resume},
			{"box", nil, []string{"--continue"}, resume},
			{"attached", []string{selector}, nil, resume},
			{"native override", []string{"--continue"}, []string{"--model", "raw"}, "--model in the native agent arguments overrides the requested model and effort"},
			{"prompt", []string{"--"}, []string{"--continue"}, ""},
		} {
			t.Run(agent+"/"+tc.name, func(t *testing.T) {
				p, err := agentprofile.Lookup(agent)
				if err != nil {
					t.Fatal(err)
				}
				p.Name = "manual-" + agent
				p.DefaultArgs = append(p.DefaultArgs, tc.defaults...)
				if err := p.Save(); err != nil {
					t.Fatal(err)
				}
				calls := 0
				ctx := context.WithValue(t.Context(), agyLaunchCatalogKey{}, agyCatalogLookup(func() (modelcatalog.AgyCatalog, string) { calls++; return nil, "" }))
				cfg := &agentbox.Config{Agent: p.Name, AgentSession: &agentbox.AgentSession{Resume: agentbox.AgentSessionResumeManual}, AgentExtraArgs: tc.extra}
				native, _, err := resolveSessionArgv(ctx, cfg)
				if err != nil {
					t.Fatal(err)
				}
				cfg.Model, cfg.Effort = model, "high"
				got, selection, err := resolveSessionArgv(ctx, cfg)
				if err != nil || selection == nil {
					t.Fatalf("launch %q: %+v %v", got, selection, err)
				}
				if tc.reason != "" {
					if !slices.Equal(native, got) || calls != 0 || *selection != (session.ModelSelection{Reason: tc.reason}) {
						t.Fatalf("changed %q to %q (%+v), lookups=%d", native, got, selection, calls)
					}
					return
				}
				wantModel := model
				if agent == "agy" {
					wantModel = "gemini-4-neon"
				}
				want := slices.Insert(native, slices.Index(native, p.Command)+1, "--model", wantModel, "--effort", "high")
				if !slices.Equal(got, want) || selection.Model != wantModel || selection.Effort != "high" || (agent == "agy" && calls != 1) {
					t.Fatalf("fresh %q %+v, want %q", got, selection, want)
				}
			})
		}
	}
}
