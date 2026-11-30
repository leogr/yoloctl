package agentbox

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"

	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
)

func boxSkillMounts(c *Config, operator bool) []container.Mount {
	team := !c.NoTeamSkill && (c.HasAgent() || slices.Contains(c.Features, boxskills.TeamFeature))
	if !c.HasAgent() && !team && !operator {
		return nil
	}
	mounts := []container.Mount{{
		Source: filepath.Join(boxskills.Root, boxskills.Set(team, operator)), Destination: boxskills.Skills, ReadOnly: true,
	}}
	if c.HasAgent() {
		mounts = append(mounts, container.Mount{
			Source: filepath.Join(boxskills.Root, "prompt"), Destination: boxskills.Prompt, ReadOnly: true,
		})
	}
	return mounts
}

func isBoxSkillMount(m container.DetailMount) bool {
	switch m.Destination {
	case boxskills.Skills:
		switch m.Source {
		case boxskills.Root + "/none", boxskills.Root + "/team", boxskills.Root + "/operator", boxskills.Root + "/both":
			return true
		}
	case boxskills.Prompt:
		return m.Source == boxskills.Root+"/prompt"
	}
	return false
}

func skillMountsChanged(c *Config, a ActualState) bool {
	if !a.SkillMountsKnown {
		return false
	}
	var want []Mount
	for _, m := range boxSkillMounts(c, a.OperatorEnabled) {
		want = append(want, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
	}
	return extraMountsRecreateReason(want, a.SkillMounts) != ""
}

const skillMountRecreateReason = "yoloctl skill mounts changed"

// SkillMountChange is reported when reconciliation would replace a container
// to update its controller-owned skills or prompt binds.
type SkillMountChange struct {
	Box, Space string
}

func (e *SkillMountChange) Error() string {
	return fmt.Sprintf("%s; apply them with yoloctl box recreate %s --space %s", skillMountRecreateReason, e.Box, e.Space)
}

func addBoxSkillMounts(c *Config, operator bool, opts *container.RunOptions) error {
	skills := boxSkillMounts(c, operator)
	for _, mounted := range opts.Mounts {
		target := path.Clean(mounted.Destination)
		for _, skill := range skills {
			if pathWithin(target, skill.Destination) || pathWithin(skill.Destination, target) {
				return fmt.Errorf("mount target %s overlaps the yoloctl skill mount at %s", target, skill.Destination)
			}
		}
	}
	opts.Mounts = append(opts.Mounts, skills...)
	return nil
}
