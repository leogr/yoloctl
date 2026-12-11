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
			got, selection := selectManagedModel(cfg, profile, tc.kind, argv)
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
