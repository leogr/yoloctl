package main

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxskills"
)

func TestSetPromptPreferencePreservesContainerBeforeSkillRollout(t *testing.T) {
	for _, tc := range []struct {
		name       string
		mounted    bool
		imageDrift bool
	}{
		{name: "current binds", mounted: true},
		{name: "binds missing"},
		{name: "image drift and binds missing", imageDrift: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReplacementFixture(t)
			image, _, err := agentbox.ResolvedImage(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			policy, err := agentbox.ComposePolicy(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			f.actual = agentbox.ActualState{
				Exists: true, ReadOnlyWD: !f.cfg.WorkdirWritable(), Image: image,
				PolicyContent: policy, SkillMountsKnown: true, BrowserMountVerified: true,
			}
			if tc.imageDrift {
				f.actual.Image = "img:before-skill-rollout"
			}
			if tc.mounted {
				f.actual.SkillMounts = []agentbox.Mount{
					{Source: boxskills.Root + "/team", Target: boxskills.Skills, ReadOnly: true},
					{Source: boxskills.Root + "/prompt", Target: boxskills.Prompt, ReadOnly: true},
				}
			}
			if p := agentbox.Diff(f.cfg, f.actual, image, policy); p.HasChanges() == tc.mounted ||
				(tc.imageDrift && (p.ImageRecreateReason == "" || p.RecreateReason != p.ImageRecreateReason)) {
				t.Fatalf("fixture plan = %+v", p)
			}
			cmd := newAgentboxSetCmd()
			cmd.SetArgs([]string{"coder", "--space", "work", "--no-default-prompt=false"})
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			err = cmd.ExecuteContext(t.Context())
			if tc.mounted {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				var skillChange *agentbox.SkillMountChange
				if !errors.As(err, &skillChange) || !strings.Contains(err.Error(), "yoloctl box recreate coder --space work") {
					t.Fatalf("expected explicit recreate remedy, got %v", err)
				}
			}
			if f.cleanups != 0 || len(f.inner.calls) != 0 {
				t.Fatalf("no-op setting affected the existing container: cleanups=%d calls=%v", f.cleanups, f.inner.calls)
			}
		})
	}
}
