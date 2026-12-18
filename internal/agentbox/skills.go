package agentbox

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
)

const (
	ModeSolo = "solo"
	ModeTeam = "team"
)

// Mode is the startup prompt a new container gets. Agentless boxes have
// no startup prompt, even when they request the tools explicitly.
func Mode(c *Config) string {
	if c == nil || !c.HasAgent() {
		return ""
	}
	if slices.Contains(effectiveFeatures(c), boxskills.TeamFeature) {
		return ModeTeam
	}
	return ModeSolo
}

func boxSkillMounts(c *Config, operator bool) []container.Mount {
	mode := Mode(c)
	team := mode == ModeTeam || mode == "" && slices.Contains(c.Features, boxskills.TeamFeature)
	var mounts []container.Mount
	if set := boxskills.Set(mode != "", team, operator); set != "" {
		mounts = append(mounts, container.Mount{Source: filepath.Join(boxskills.Root, boxskills.Sets, set), Destination: boxskills.Skills, ReadOnly: true})
	}
	if mode != "" {
		mounts = append(mounts, container.Mount{Source: boxskills.PromptSource(boxskills.Root, c.Name), Destination: boxskills.Prompt, ReadOnly: true})
	}
	return mounts
}

func isBoxSkillMount(box string, m container.DetailMount) bool {
	switch m.Destination {
	case boxskills.Skills:
		if set, ok := strings.CutPrefix(m.Source, boxskills.Root+"/"+boxskills.Sets+"/"); ok {
			switch set {
			case "box", "box-team", "box-operator", "box-team-operator", "operator":
				return true
			}
		}
		switch m.Source {
		case boxskills.Root + "/none", boxskills.Root + "/team", boxskills.Root + "/operator", boxskills.Root + "/both":
			return true
		}
	case boxskills.Prompt:
		return m.Source == filepath.Join(boxskills.Root, boxskills.PromptSet) || m.Source == boxskills.PromptSource(boxskills.Root, box) || m.Source == filepath.Join(boxskills.Root, "team-text", box, boxskills.PromptSet)
	case boxskills.Role:
		return strings.HasPrefix(m.Source, boxskills.Root+"/roles/")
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
	// Retained containers can still carry their old frozen role bind. The
	// prompt does not use it, and role changes alone must keep the runtime.
	actual := slices.DeleteFunc(slices.Clone(a.SkillMounts), func(m Mount) bool {
		return m.Target == boxskills.Role && strings.HasPrefix(m.Source, boxskills.Root+"/roles/")
	})
	return extraMountsRecreateReason(want, actual) != ""
}

// A verified shared prompt mount is an earlier allocation where creation
// now gives the box its own private prompt mount.
func installedTeamPromptChanged(c *Config, actual ActualState) bool {
	if Mode(c) == "" || !actual.SkillMountsKnown {
		return false
	}
	oldSource := filepath.Join(boxskills.Root, boxskills.PromptSet)
	return slices.ContainsFunc(actual.SkillMounts, func(m Mount) bool {
		return m.Target == boxskills.Prompt && m.Source == oldSource && m.ReadOnly
	})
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
