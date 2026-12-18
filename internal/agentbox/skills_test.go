package agentbox

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/sandbox"
)

func TestSkillMountsAndRecreate(t *testing.T) {
	for _, tc := range []struct {
		name, agent, set string
		optOut, operator bool
	}{
		{name: "ordinary agent", agent: "codex", set: "team"},
		{name: "agent opting out", agent: "codex", optOut: true, set: "none"},
		{name: "operator agent", agent: "codex", operator: true, set: "both"},
		{name: "operator shell", operator: true, set: "operator"},
		{name: "ordinary shell"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{Name: "writer", Agent: tc.agent, NoTeamSkill: tc.optOut}
			if tc.operator {
				cfg.Capabilities = []string{operator.Capability}
			}
			var opts container.RunOptions
			if err := addBoxSkillMounts(cfg, tc.operator, &opts); err != nil {
				t.Fatal(err)
			}
			if tc.set == "" {
				if len(opts.Mounts) != 0 {
					t.Fatalf("ordinary shell got %v", opts.Mounts)
				}
				return
			}
			wantCount := 1
			if cfg.HasAgent() {
				wantCount++
			}
			if len(opts.Mounts) != wantCount || opts.Mounts[0] != (container.Mount{
				Source: filepath.Join(boxskills.Root, tc.set), Destination: boxskills.Skills, ReadOnly: true,
			}) {
				t.Fatalf("wanted %s skills, got %v", tc.set, opts.Mounts)
			}
			if wantCount == 2 && opts.Mounts[1] != (container.Mount{
				Source: filepath.Join(boxskills.Root, "prompt"), Destination: boxskills.Prompt, ReadOnly: true,
			}) {
				t.Fatalf("wrong prompt mount: %v", opts.Mounts[1])
			}
			observation := ActualState{
				Exists: true, OperatorEnabled: tc.operator, ReadOnlyWD: true, SkillMountsKnown: true,
			}
			if got := Diff(cfg, observation, "", nil); !got.NeedsRecreate || got.RecreateReason != "yoloctl skill mounts changed" {
				t.Fatalf("old box lacks recreate remedy: %+v", got)
			}
			for _, m := range opts.Mounts {
				if m.Destination == boxskills.Prompt && cfg.HasAgent() && !tc.optOut {
					m.Source = boxskills.TeamPromptSource(boxskills.Root, cfg.Name)
				}
				observation.SkillMounts = append(observation.SkillMounts, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
			}
			if got := Diff(cfg, observation, "", nil); got.HasChanges() {
				t.Fatalf("current box has drift: %+v", got)
			}
			if cfg.HasAgent() {
				cfg.NoTeamSkill = !cfg.NoTeamSkill
				if got := Diff(cfg, observation, "", nil); !got.NeedsRecreate {
					t.Fatalf("changing the skill set was missed: %+v", got)
				}
			}
		})
	}
}

func TestOperatorSkillDiscoveryInRuntimeImage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		feature bool
		grant   bool
		optOut  bool
	}{
		{name: "capability", grant: true},
		{name: "capability without team skill", grant: true, optOut: true},
		{name: "feature", feature: true},
		{name: "ordinary box"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validConfig()
			cfg.Agent, cfg.Account = "codex", "fixture"
			cfg.Features, cfg.Capabilities = nil, nil
			cfg.NoTeamSkill = tc.optOut
			if tc.feature {
				cfg.Features = []string{operator.Capability}
			}
			if tc.grant {
				cfg.Capabilities = []string{operator.Capability}
			}
			names, err := RuntimeFeatures(cfg)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := cfg.FeaturePlan()
			if err != nil {
				t.Fatal(err)
			}
			ref, recipe, _, err := agentboximage.ComposedImageRef(cfg.Image, names, plan)
			if err != nil {
				t.Fatal(err)
			}
			if want := mustResolveImage(t, cfg); ref != want {
				t.Fatalf("runtime recipe ref = %s, want %s", ref, want)
			}
			wantOperator := tc.feature || tc.grant
			for _, path := range []string{
				"/etc/codex/skills/yolo-space-operator",
				"/etc/claude-code/.claude/skills/yolo-space-operator",
				"/home/sandbox/.agents/skills/yolo-space-operator",
			} {
				link := boxskills.Skills + "/yolo-space-operator " + path
				if strings.Contains(recipe, link) != wantOperator {
					t.Errorf("operator discovery link at %s, want present=%v", path, wantOperator)
				}
			}
			enabled, err := OperatorEnabled(cfg)
			if err != nil || enabled != wantOperator {
				t.Fatalf("operator grant = %v, err = %v, want %v", enabled, err, wantOperator)
			}
			mounts := boxSkillMounts(cfg, enabled)
			wantSource := boxskills.Root + "/" + boxskills.Set(!tc.optOut, wantOperator)
			if len(mounts) != 2 || mounts[0].Source != wantSource || !mounts[0].ReadOnly {
				t.Fatalf("skill mounts = %+v, want read-only %s", mounts, wantSource)
			}
		})
	}
}

func TestLiveInspectorKeepsDeclaredSkillPathMounts(t *testing.T) {
	for _, target := range []string{boxskills.Skills, boxskills.Prompt} {
		t.Run(target, func(t *testing.T) {
			cfg := validConfig()
			cfg.Agent, cfg.Account, cfg.Features = "", "none", nil
			cfg.Mounts = []Mount{{Source: "/host/docs", Target: target, ReadOnly: true}}
			opts := container.RunOptions{Mounts: mustBuildMounts(cfg)}
			if err := addBoxSkillMounts(cfg, false, &opts); err != nil {
				t.Fatal(err)
			}
			inspector := fixtureLiveInspector(t, cfg, sandbox.EntrypointArgs(cfg.Workdir.ContainerPath(), false, "sleep", "infinity"), opts.Mounts)
			actual, err := inspector.Inspect(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			if len(actual.SkillMounts) != 0 || len(actual.Mounts) != 1 || actual.Mounts[0] != cfg.Mounts[0] {
				t.Fatalf("declared mount = %v, managed mounts = %v", actual.Mounts, actual.SkillMounts)
			}
			policy, err := ComposePolicyForContainer(cfg, actual)
			if err != nil {
				t.Fatal(err)
			}
			if plan := Diff(cfg, actual, mustResolveImage(t, cfg), policy); plan.HasChanges() {
				t.Fatalf("unchanged box has drift: %+v", plan)
			}
		})
	}
}
