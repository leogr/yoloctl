package agentbox

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func boxSkillMounts(c *Config, operator bool) []container.Mount {
	team := !c.NoTeamSkill && (c.HasAgent() || slices.Contains(c.Features, boxskills.TeamFeature))
	var mounts []container.Mount
	if c.HasAgent() || team || operator {
		mounts = append(mounts, container.Mount{
			Source: filepath.Join(boxskills.Root, boxskills.Set(team, operator)), Destination: boxskills.Skills, ReadOnly: true,
		})
	}
	if c.HasAgent() {
		mounts = append(mounts, container.Mount{
			Source: filepath.Join(boxskills.Root, boxskills.PromptSet), Destination: boxskills.Prompt, ReadOnly: true,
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
		return m.Source == filepath.Join(boxskills.Root, boxskills.PromptSet)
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
		if m.Destination == boxskills.Prompt && teamTextEligible(c) {
			m.Source = boxskills.TeamPromptSource(boxskills.Root, c.Name)
		}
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
// now gives the box its own private team prompt mount.
func installedTeamPromptChanged(c *Config, actual ActualState) bool {
	if !teamTextEligible(c) || !actual.SkillMountsKnown {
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

// RetireLegacyRolePrompt removes the obsolete prompt from the verified role
// mount of a reused container, including after its role snapshot is cleared.
func RetireLegacyRolePrompt(root string, c *Config, details *container.Details) error {
	if details == nil || !details.MountsObserved {
		return fmt.Errorf("the container runtime did not report the box's mounts; inspect with yoloctl box inspect %s --space %s, then retry the session start", c.Name, c.Space)
	}
	legacyRoot := filepath.Join(root, "roles") + string(filepath.Separator)
	boxRoot := filepath.Join(legacyRoot, c.Name) + string(filepath.Separator)
	var dir string
	for _, mount := range details.Mounts {
		if mount.Destination != boxskills.Role || !strings.HasPrefix(mount.Source, legacyRoot) {
			continue
		}
		digest, owned := strings.CutPrefix(mount.Source, boxRoot)
		decoded, err := hex.DecodeString(digest)
		if dir != "" || !mount.ReadOnly || !owned || err != nil || len(decoded) != sha256.Size ||
			digest != strings.ToLower(digest) || (c.DefaultRole != nil && digest != c.DefaultRole.Digest) {
			return &SkillMountChange{Box: c.Name, Space: c.Space}
		}
		dir = filepath.Join("roles", c.Name, digest)
	}
	if dir == "" {
		return nil
	}
	uid, gid := spaceenv.Identity()
	if err := safepath.VerifyPrivateDirectory(root, dir, uid, gid); err != nil {
		return fmt.Errorf("verify the mounted role directory %s: %w", filepath.Join(root, dir), err)
	}
	if err := safepath.RemoveFile(root, filepath.Join(dir, boxskills.PromptLeaf)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
