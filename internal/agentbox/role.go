package agentbox

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// SelectEditedRole ignores supplied text on a new selection. An unrelated
// edit must preserve the selection, including an old, as-yet unread path.
func SelectEditedRole(old, next *Config) error {
	if old == nil || old.Role != next.Role {
		return SelectRole(next)
	}
	if !SameRoleText(old.RoleText, next.RoleText) {
		return fmt.Errorf("role_text is written by yoloctl; to refresh it run yoloctl box set %s --role %s", next.Name, RoleArgument(next.Role))
	}
	return nil
}

func SameRoleText(a, b *string) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func RoleArgument(role string) string {
	if role == "" {
		return `""`
	}
	if strings.ContainsAny(role, " \t'\"$;&|<>\\`*?[]{}()!#~") {
		return "'" + strings.ReplaceAll(role, "'", "'\\''") + "'"
	}
	return role
}

func checkRoleName(c *Config) error {
	if err := boxrole.Validate(c.Role); err != nil {
		return err
	}
	if name := boxrole.RetiredName(c.Role); name != "" {
		return fmt.Errorf("role path %s was the built-in %s; select it by name: yoloctl box set %s --role %s --space %s", c.Role, name, c.Name, name, c.Space)
	}
	return nil
}

// SelectRole resolves the destination box's own view, including copies. A
// pointer distinguishes a selected empty file from an old path-only manifest.
func SelectRole(c *Config) error {
	if err := checkRoleName(c); err != nil {
		return err
	}
	if !filepath.IsAbs(c.Role) {
		c.RoleText = nil
		return nil
	}
	source, rel := roleSource(c)
	if source != "" {
		body, err := safepath.ReadFile(source, rel, math.MaxInt64-1)
		if err == nil && utf8.Valid(body) && !strings.ContainsRune(string(body), 0) {
			text := string(body)
			c.RoleText = &text
			return nil
		}
	}
	return fmt.Errorf("role folder %s has no ROLE.md that the space can read; put the role in the project folder and select that folder", c.Role)
}

// The most specific mount wins, even when it hides a readable outer
// directory. Never read a container path as an absolute controller path.
func roleSource(c *Config) (string, string) {
	file := filepath.Join(c.Role, boxrole.FileName)
	if p := workloadProfile(c); p != nil && p.StateContainerPath != "" && pathWithin(file, p.StateContainerPath) {
		return "", ""
	}
	var target, source string
	ephemeral := false
	if wd := c.Workdir.ContainerPath(); pathWithin(file, wd) {
		target, source = wd, c.Workdir.MountSource()
		ephemeral = c.Workdir.Mode == WorkdirModeEphemeral
		if ephemeral && source != NewEphemeralWorkdir(c.Name).Source {
			return "", ""
		}
	}
	for _, m := range c.Mounts {
		if len(m.Target) >= len(target) && m.Target != "" && pathWithin(file, m.Target) {
			target, source, ephemeral = m.Target, m.Source, false
			if m.IsTmpfs() {
				source = ""
			}
		}
	}
	if native := spaceenv.Current(); native != nil {
		if native.Space != c.Space {
			return "", ""
		}
		if pathWithin(file, layout.BoxDataGuestRoot) {
			return dataRoleSource(c, file)
		}
		if !ephemeral {
			if !filepath.IsAbs(source) || source != filepath.Clean(source) {
				return "", ""
			}
			for _, grant := range native.Mounts {
				if pathWithin(source, grant.Source) {
					rel, err := filepath.Rel(grant.Source, filepath.Join(source, strings.TrimPrefix(file, target)))
					if err == nil {
						return grant.Source, rel
					}
				}
			}
			return "", ""
		}
	}
	if !filepath.IsAbs(source) || source != filepath.Clean(source) {
		return "", ""
	}
	return source, strings.TrimPrefix(file, target+"/")
}

func dataRoleSource(c *Config, file string) (string, string) {
	data, err := ResolveDataMounts(c)
	if err != nil {
		return "", ""
	}
	for _, mount := range data {
		if !pathWithin(file, mount.Target) {
			continue
		}
		storage, err := dataStorage(c)
		if err != nil || storage.Verify(c.Name, []string{mount.Folder}) != nil {
			return "", ""
		}
		leaf, err := layout.BoxDataLeafRelative(c.Name, mount.Folder)
		if err != nil {
			return "", ""
		}
		return storage.Disk, filepath.Join(leaf, strings.TrimPrefix(file, mount.Target))
	}
	return "", ""
}

// EnsureRoleSelected runs only for an admitted allocation. It reads a
// pre-prompt custom role once, before retiring a previous container.
func EnsureRoleSelected(c *Config) error {
	if err := checkRoleName(c); err != nil {
		return err
	}
	if !filepath.IsAbs(c.Role) || c.RoleText != nil {
		return nil
	}
	if err := SelectRole(c); err != nil {
		return err
	}
	return c.Save()
}
