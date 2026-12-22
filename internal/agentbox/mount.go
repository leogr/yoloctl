package agentbox

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxcache"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/resources"
	"github.com/leogr/yoloctl/internal/sandbox"
	"gopkg.in/yaml.v3"
)

// Mount kinds. An absent type and an explicit bind mean the same thing.
const (
	MountTypeBind  = "bind"
	MountTypeTmpfs = "tmpfs"
)

const (
	bindMountShape  = "{type: bind, source: /host, target: /box}"
	tmpfsMountShape = "{type: tmpfs, target: /tmp/yolo-ci, size: 8g}"
)

// Mount is one extra mount beyond the implicit /workdir: a host bind by
// default, or a private tmpfs of a fixed size that exists only for one
// container run. Use sparingly — extra mounts widen the agentbox's filesystem
// surface and force a container recreate when added or removed.
type Mount struct {
	Type     string `yaml:"type,omitempty" json:",omitempty"`
	Source   string `yaml:"source,omitempty"`
	Target   string `yaml:"target"`
	ReadOnly bool   `yaml:"read_only,omitempty"`
	// Size keeps the declaration's spelling; SizeBytes gives its value.
	Size string `yaml:"size,omitempty" json:",omitempty"`
}

// IsTmpfs reports the effective kind; every other valid mount is a host bind.
func (m Mount) IsTmpfs() bool { return m.Type == MountTypeTmpfs }

// SizeBytes returns a tmpfs mount's positive size in bytes.
func (m Mount) SizeBytes() (int64, error) {
	n, err := resources.BoxMemory(m.Size)
	if m.Size == "" || m.Size == "shared" || err != nil || n <= 0 {
		return 0, fmt.Errorf("size %q is not a positive size such as 8g", m.Size)
	}
	return n, nil
}

// SameMount reports whether two mounts expose the same thing: kind, target,
// mode, and the bind source or the tmpfs size in bytes.
func SameMount(a, b Mount) bool {
	if a.IsTmpfs() != b.IsTmpfs() || a.Target != b.Target || a.ReadOnly != b.ReadOnly {
		return false
	}
	if !a.IsTmpfs() {
		return a.Source == b.Source
	}
	x, errX := a.SizeBytes()
	y, errY := b.SizeBytes()
	return errX == nil && errY == nil && x == y
}

// ValueProblem returns the first invalid field of m and what is wrong with it,
// or "" when its own values are valid. Bind source and target keep their
// existing checks in Config.Validate.
func (m Mount) ValueProblem() (field, problem string) {
	switch m.Type {
	case "", MountTypeBind:
		if m.Size != "" {
			return "size", "applies only to tmpfs"
		}
		return "", ""
	case MountTypeTmpfs:
	default:
		return "type", fmt.Sprintf("%q must be bind or tmpfs", m.Type)
	}
	switch {
	case m.Source != "":
		return "source", "does not apply to tmpfs"
	case m.ReadOnly:
		return "read_only", "does not apply to tmpfs"
	case m.Target == "":
		return "target", "is required"
	case !path.IsAbs(m.Target):
		return "target", fmt.Sprintf("%q must be an absolute path", m.Target)
	case strings.ContainsAny(m.Target, ":\x00"):
		return "target", fmt.Sprintf("%q contains ':' or NUL, which start the runtime option list", m.Target)
	case path.Clean(m.Target) != m.Target:
		return "target", fmt.Sprintf("%q is not clean; use %q", m.Target, path.Clean(m.Target))
	case m.Target == "/":
		return "target", "\"/\" would hide the whole filesystem"
	}
	if _, err := m.SizeBytes(); err != nil {
		if m.Size == "" {
			return "size", "is required"
		}
		return "size", err.Error()
	}
	return "", ""
}

// shape is the corrected form shown beside a refusal of m.
func (m Mount) shape() string {
	switch m.Type {
	case "", MountTypeBind:
		return bindMountShape
	case MountTypeTmpfs:
		return tmpfsMountShape
	}
	return bindMountShape + " or " + tmpfsMountShape
}

func validateMount(i int, m Mount) error {
	field, problem := m.ValueProblem()
	if field == "" {
		return nil
	}
	if field == "target" && m.Target != "" && !path.IsAbs(m.Target) {
		return fmt.Errorf("mounts[%d]: target %q must be an absolute path", i, m.Target)
	}
	return fmt.Errorf("mounts[%d].%s %s; expected %s", i, field, problem, m.shape())
}

// CheckMountFieldPresence refuses what decoded values cannot show: an
// explicitly empty type, a source or read_only on a tmpfs (even "", null or
// false), and any size on a bind. present reports a key of the decoded
// mapping, merged keys included.
func CheckMountFieldPresence(i int, m Mount, present func(string) bool) error {
	if present("type") && m.Type == "" {
		return fmt.Errorf("mounts[%d].type is empty; expected %s or %s", i, bindMountShape, tmpfsMountShape)
	}
	if m.IsTmpfs() {
		for _, field := range []string{"source", "read_only"} {
			if present(field) {
				return fmt.Errorf("mounts[%d].%s does not apply to tmpfs; expected %s", i, field, tmpfsMountShape)
			}
		}
	} else if present("size") {
		return fmt.Errorf("mounts[%d].size applies only to tmpfs; expected %s", i, m.shape())
	}
	return nil
}

// checkManifestMountFields applies CheckMountFieldPresence to a strictly
// decoded manifest. The second decode only reads key sets: aliases and merge
// keys resolve as they did for the values.
func checkManifestMountFields(raw []byte, mounts []Mount) error {
	if len(mounts) == 0 {
		return nil
	}
	var keys struct {
		Mounts []map[string]any `yaml:"mounts"`
	}
	if err := yaml.Unmarshal(raw, &keys); err != nil {
		return err
	}
	if len(keys.Mounts) != len(mounts) {
		return fmt.Errorf("mounts: decoded %d entries, found %d mappings", len(mounts), len(keys.Mounts))
	}
	for i, fields := range keys.Mounts {
		if err := CheckMountFieldPresence(i, mounts[i], func(key string) bool {
			_, ok := fields[key]
			return ok
		}); err != nil {
			return err
		}
	}
	return nil
}

// infrastructureTargets are the destinations yoloctl binds into a box itself.
// A tmpfs never supplies, hides or sits inside one of them.
var infrastructureTargets = []string{
	sandbox.BinaryDirContainerPath, sandbox.PolicyContainerYAMLPath, sandbox.PolicyContainerRegoPath, sandbox.SocketDirContainer,
	"/.openshell", openshell.HelperDirectory, boxendpoint.BinaryDir, browserbridge.Mount, observe.ContainerDir,
	operator.Mount, operator.HelperMount, operator.CodexSkill, operator.ClaudeSkill, operator.GeminiSkill,
	boxskills.Skills, boxskills.Prompt, boxskills.Role, boxcache.Target, layout.BoxDataGuestRoot,
	"/run/yoloctl/chat", "/run/yoloctl/chat-server", managedchat.ControlMount,
	agentnpm.Prefix, agentnpm.Home, agentnpm.CodexRequirementsPath,
}

// validateMountPlacement refuses a tmpfs that masks, or is masked by, the
// workdir, another declared mount or yoloctl's own infrastructure. Binds keep
// their existing behavior.
func validateMountPlacement(c *Config) error {
	workdir := c.Workdir.ContainerPath()
	for i, m := range c.Mounts {
		if !m.IsTmpfs() {
			continue
		}
		target := path.Clean(m.Target)
		if workdir != "" && pathsOverlap(target, path.Clean(workdir)) {
			return mountConflict(target, path.Clean(workdir))
		}
		for _, reserved := range infrastructureTargets {
			if pathsOverlap(target, reserved) {
				return mountConflict(target, reserved)
			}
		}
		for j, other := range c.Mounts {
			if j != i && other.Target != "" && pathsOverlap(target, path.Clean(other.Target)) {
				return mountConflict(target, path.Clean(other.Target))
			}
		}
	}
	return nil
}

// ValidateMounts runs Validate's mount checks alone, for callers that must
// refuse a declaration before its save or any runtime effect.
func ValidateMounts(c *Config) error {
	for i, m := range c.Mounts {
		if err := validateMount(i, m); err != nil {
			return err
		}
	}
	return validateMountPlacement(c)
}

// ValidateTmpfsTarget refuses a tmpfs at or around a destination that yoloctl
// derives itself, such as the agent's account-state mount, before
// normalization replaces whatever declaration sits there.
func ValidateTmpfsTarget(c *Config, reserved string) error {
	if reserved == "" {
		return nil
	}
	for _, m := range c.Mounts {
		if m.IsTmpfs() && pathsOverlap(path.Clean(m.Target), path.Clean(reserved)) {
			return mountConflict(path.Clean(m.Target), path.Clean(reserved))
		}
	}
	return nil
}

// ValidateBindTarget refuses a bind at reserved, the destination of the
// agent's account-state mount: normalization would replace it without a word.
// saved holds the mounts that may stay there.
func ValidateBindTarget(binds, saved []Mount, reserved string) error {
	if reserved == "" {
		return nil
	}
	for _, m := range binds {
		if !m.IsTmpfs() && path.Clean(m.Target) == path.Clean(reserved) && !slices.ContainsFunc(saved, func(s Mount) bool { return SameMount(s, m) }) {
			return mountConflict(path.Clean(m.Target), path.Clean(reserved))
		}
	}
	return nil
}

func pathsOverlap(a, b string) bool { return pathWithin(a, b) || pathWithin(b, a) }

func mountConflict(target, other string) error {
	return fmt.Errorf("mount target %s conflicts with %s; choose another target", target, other)
}

// FormatSize renders bytes in the largest exact integral IEC unit.
func FormatSize(n int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	unit := 0
	for n > 0 && n%1024 == 0 && unit < len(units)-1 {
		n /= 1024
		unit++
	}
	return fmt.Sprintf("%d %s", n, units[unit])
}
