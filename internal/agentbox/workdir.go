package agentbox

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"gopkg.in/yaml.v3"
)

// Workdir modes. A "host" workdir binds a host directory into
// /workdir (Lima shares it into the VM at the same canonical path);
// an "ephemeral" workdir uses VM-local storage and adds no host mount.
const (
	WorkdirModeHost      = "host"
	WorkdirModeEphemeral = "ephemeral"
)

// Workdir is an agentbox's working-directory grant. Source is the
// user-supplied host path; Canonical is the absolute, symlink-resolved Source,
// the authoritative workdir identity used for grouping, the Lima mount, the
// in-container path (ContainerPath), and the space-default-workdir match.
// An ephemeral workdir has neither: Config.WorkdirSource derives its folder.
type Workdir struct {
	Mode      string `yaml:"mode"`
	Source    string `yaml:"source,omitempty"`
	Canonical string `yaml:"canonical,omitempty"`
}

// WorkdirSource returns the VM-side path bound into the container at
// Workdir.ContainerPath. An ephemeral workdir is always the box's own folder,
// derived from its name: no path in a declaration can select another one. A
// workdir without a mode selects none.
func (c *Config) WorkdirSource() string {
	switch c.Workdir.Mode {
	case WorkdirModeEphemeral:
		return sandbox.AgentboxDirHost(c.Name)
	case WorkdirModeHost:
		return c.Workdir.MountSource()
	}
	return ""
}

// MountSource returns a host workdir's symlink-resolved canonical path, which
// matches the Lima share location. It is empty for an ephemeral workdir; use
// Config.WorkdirSource where either mode can occur.
func (w Workdir) MountSource() string {
	if w.Mode == WorkdirModeEphemeral {
		return ""
	}
	if w.Canonical != "" {
		return w.Canonical
	}
	return w.Source
}

// ContainerPath returns the in-container destination where the workdir is
// bound — and the agent's working directory. A host workdir mirrors its
// canonical host path UNDER /workdir (e.g. /home/me/src/repo →
// /workdir/home/me/src/repo, dropping only the leading slash), so an
// agent that keys native repository-trust state by cwd sees a distinct path per
// host repo instead of the same bare /workdir. An ephemeral workdir has no
// host identity and binds at bare /workdir.
func (w Workdir) ContainerPath() string {
	if w.Mode == WorkdirModeEphemeral {
		return sandbox.WorkdirDir
	}
	src := w.MountSource()
	if src == "" {
		return sandbox.WorkdirDir
	}
	return filepath.Join(sandbox.WorkdirDir, strings.TrimPrefix(src, "/"))
}

// IsHost reports whether this is a host-shared workdir.
func (w Workdir) IsHost() bool { return w.Mode == WorkdirModeHost }

// CanonicalizeWorkdir turns a path into an absolute, symlink-resolved
// canonical form and reports whether it currently exists on disk.
//
// When the path exists, EvalSymlinks resolves it fully. When it does not
// yet exist, the deepest existing ancestor is resolved and the missing
// suffix re-appended, so a not-yet-created workdir still gets a stable
// identity that won't shift once the directory (or a symlink above it)
// is materialized. Tilde expansion is the CLI layer's job; the input
// should already be tilde-expanded.
//
// In the VM a name of the computer keeps its symlinks and never "exists": the
// VM has the folder at another place, or something else at that name. Only the
// computer can resolve it, and container.CheckFolderFn asks for the folder.
func CanonicalizeWorkdir(path string) (canonical string, exists bool, err error) {
	if spaceenv.Native() && strings.TrimSpace(path) != "" {
		abs, err := filepath.Abs(path)
		return abs, false, err
	}
	return ResolveFolder(path)
}

// ResolveFolder is CanonicalizeWorkdir for a folder of the system that yoloctl
// runs on, also in the VM.
func ResolveFolder(path string) (canonical string, exists bool, err error) {
	if strings.TrimSpace(path) == "" {
		return "", false, errors.New("workdir path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false, err
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, true, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", false, err
	}
	var missing []string
	cur := abs
	for {
		parent := filepath.Dir(cur)
		missing = append(missing, filepath.Base(cur))
		if parent == cur {
			// Reached the filesystem root without an existing ancestor.
			return abs, false, nil
		}
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			full := resolved
			for i := len(missing) - 1; i >= 0; i-- {
				full = filepath.Join(full, missing[i])
			}
			return full, false, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", false, err
		}
		cur = parent
	}
}

// NewHostWorkdir canonicalizes path into a host-mode workdir grant, returning
// whether the path currently exists on the computer so the CLI can create it /
// warn. path should be absolute / tilde-expanded already.
func NewHostWorkdir(path string) (wd Workdir, exists bool, err error) {
	canonical, exists, err := CanonicalizeWorkdir(path)
	if err != nil {
		return Workdir{}, false, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return Workdir{}, false, err
	}
	return Workdir{
		Mode:      WorkdirModeHost,
		Source:    filepath.Clean(abs),
		Canonical: canonical,
	}, exists, nil
}

// Unresolved reports whether an edit of previous chose a host folder and left
// Canonical, which decides what the box gets, missing or as it was.
func (w Workdir) Unresolved(previous Workdir) bool {
	return w.IsHost() && w != previous && (w.Canonical == "" || w.Canonical == previous.Canonical)
}

// NewEphemeralWorkdir returns a VM-local ephemeral workdir (no host mount).
func NewEphemeralWorkdir() Workdir {
	return Workdir{Mode: WorkdirModeEphemeral}
}

// EphemeralSourceError refuses an edit that gives an ephemeral workdir a path.
type EphemeralSourceError struct{}

func (EphemeralSourceError) Error() string {
	return "An ephemeral workdir cannot have a source: yoloctl always uses the box's own folder. Remove the source line under workdir. To use a host folder, set mode to host."
}

// ParseEditedManifest reads a declaration a person or an operator edited. A
// stored one may still hold the ephemeral source line older builds wrote;
// an edited one may not, whatever its value.
func ParseEditedManifest(raw []byte) (*Config, error) {
	c, err := ParseManifest(raw)
	if err != nil || c.Workdir.Mode != WorkdirModeEphemeral {
		return c, err
	}
	var keys struct {
		Workdir map[string]any `yaml:"workdir"`
	}
	if err := yaml.Unmarshal(raw, &keys); err != nil {
		return nil, err
	}
	if _, ok := keys.Workdir["source"]; ok {
		return nil, EphemeralSourceError{}
	}
	return c, nil
}

// EditableManifest is the copy of a stored declaration an editor opens. It
// leaves out the source older builds wrote for an ephemeral workdir, since an
// edit may not hold one, also when another setting makes the declaration
// unreadable. Only a file in a form yoloctl never wrote is reformatted.
func EditableManifest(raw []byte) []byte {
	root, err := singleUpgradeDocument(raw)
	if err != nil {
		return raw
	}
	_, workdir := mappingField(root, "workdir")
	_, mode := mappingField(workdir, "mode")
	i, source := mappingField(workdir, "source")
	if mode == nil || mode.Value != WorkdirModeEphemeral || source == nil {
		return raw
	}
	// The parser also counts these as line breaks, and reads them in UTF-16.
	lines := bytes.SplitAfter(raw, []byte("\n"))
	if source.Line <= len(lines) && !bytes.ContainsAny(raw, "\r\u0085\u2028\u2029") &&
		string(bytes.TrimSpace(lines[source.Line-1])) == "source: "+source.Value {
		return bytes.Join(slices.Delete(lines, source.Line-1, source.Line), nil)
	}
	workdir.Content = slices.Delete(workdir.Content, i, i+2)
	edited, err := yaml.Marshal(root)
	if err != nil {
		return raw
	}
	return edited
}

// mappingField returns a mapping's value for name and the index of its key.
func mappingField(node *yaml.Node, name string) (int, *yaml.Node) {
	if node != nil && node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == name {
				return i, node.Content[i+1]
			}
		}
	}
	return -1, nil
}

// dropEphemeralPaths clears the paths a stored ephemeral workdir may hold and
// remembers a source that named another folder than the box's own.
func (c *Config) dropEphemeralPaths() {
	if c.Workdir.Mode != WorkdirModeEphemeral {
		return
	}
	if source := c.Workdir.Source; source != "" && filepath.Clean(source) != c.WorkdirSource() {
		c.ignoredWorkdirSource = source
	}
	c.Workdir = NewEphemeralWorkdir()
}

// IgnoredWorkdirSource is the other folder a stored ephemeral workdir named,
// or "". Nothing uses it except the message that says so.
func (c *Config) IgnoredWorkdirSource() string { return c.ignoredWorkdirSource }

// validateWorkdir checks the workdir block's internal consistency.
// An unset mode ("") is allowed at this layer: the CLI fills the block in at
// create time and LiveApplier.Create is the hard enforcement that a runnable
// agentbox has a workdir. Validate only rejects a malformed block.
func (c *Config) validateWorkdir() error {
	w := c.Workdir
	switch w.Mode {
	case "":
		return nil
	case WorkdirModeEphemeral:
		return nil // WorkdirSource derives its folder
	case WorkdirModeHost:
		if w.Source == "" {
			return fmt.Errorf("workdir.source is required for %s mode", w.Mode)
		}
		if !filepath.IsAbs(w.Source) {
			return fmt.Errorf("workdir.source %q must be an absolute path", w.Source)
		}
		if w.Canonical != "" && !filepath.IsAbs(w.Canonical) {
			return fmt.Errorf("workdir.canonical %q must be an absolute path", w.Canonical)
		}
	default:
		return fmt.Errorf("unknown workdir.mode %q; valid: %s|%s", w.Mode, WorkdirModeHost, WorkdirModeEphemeral)
	}
	return nil
}
