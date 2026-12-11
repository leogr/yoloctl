package agentbox

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/boxrole"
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
	if c.DefaultRole != nil {
		mounts = append(mounts, container.Mount{
			Source: filepath.Join(boxskills.Root, boxRoleDirectory(c)), Destination: boxskills.Role, ReadOnly: true,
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
	if c.DefaultRole != nil {
		if err := publishDefaultRole(boxskills.Root, c); err != nil {
			return err
		}
	}
	opts.Mounts = append(opts.Mounts, skills...)
	return nil
}

func boxRoleDirectory(c *Config) string {
	return filepath.Join("roles", c.Name, c.DefaultRole.Digest)
}

func validateRoleMountTargets(c *Config) error {
	if c.DefaultRole == nil {
		return nil
	}
	for _, mount := range c.Mounts {
		target := path.Clean(mount.Target)
		if pathWithin(target, boxskills.Role) || pathWithin(boxskills.Role, target) {
			return fmt.Errorf("mount target %s overlaps the managed role at %s", target, boxskills.Role)
		}
	}
	return nil
}

func publishDefaultRole(root string, c *Config) error {
	if err := c.DefaultRole.Validate(); err != nil {
		return err
	}
	dir := boxRoleDirectory(c)
	uid, gid := spaceenv.Identity()
	// The native parent remains controller-owned. The sandbox user can
	// traverse its own leaf through the read-only directory bind.
	if err := safepath.PrivateDirectory(root, dir, uid, gid); err != nil {
		return err
	}
	roleFile := filepath.Join(dir, boxrole.FileName)
	return safepath.WriteFileOwned(root, roleFile, []byte(c.DefaultRole.Text), 0400, uid, gid)
}

// RetireLegacyRolePrompt removes the obsolete prompt from the verified role
// mount of a reused container. The bound directory and role stay in place.
func RetireLegacyRolePrompt(root string, c *Config, details *container.Details) error {
	if details == nil || !details.MountsObserved {
		return fmt.Errorf("the container runtime did not report the box's mounts; inspect with yoloctl box inspect %s --space %s, then retry the session start", c.Name, c.Space)
	}
	dir := boxRoleDirectory(c)
	want := container.DetailMount{
		Source: filepath.Join(root, dir), Destination: boxskills.Role, ReadOnly: true,
	}
	if !slices.Contains(details.Mounts, want) {
		return &SkillMountChange{Box: c.Name, Space: c.Space}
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
