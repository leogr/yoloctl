package agentbox

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"golang.org/x/sys/unix"
)

const (
	// LabelTeamText records the frozen version selected at container creation.
	LabelTeamText      = "yoloctl.team_text"
	teamTextRecordFile = "installed.json"
	teamTextHookFile   = "hook"
	teamTextFactsFile  = "facts.json"
	teamTextEnabled    = "enabled"
	teamTextDisabled   = "disabled"
)

// TeamLaunch contains the guest paths selected for one managed launch. A
// version with no paths is an installed box whose default prompt is disabled.
type TeamLaunch struct {
	Version  string
	File     string
	Selector string
}

type teamTextRecord struct {
	Version     string  `json:"version"`
	Space       string  `json:"space"`
	Box         string  `json:"box"`
	Declaration *string `json:"declaration"`
	Agent       string  `json:"agent"`
	Selection   string  `json:"selection"`
	Chat        bool    `json:"chat"`
}

type teamTextInstallation struct {
	root   string
	rel    string
	record teamTextRecord
	inputs teamTextInputs
	hook   []byte
}

type teamTextSelector struct {
	Box     string `json:"box"`
	Root    string `json:"root"`
	Role    string `json:"role"`
	Adapter string `json:"adapter"`
}

// TeamTextDamage is the shared removal/recreation remedy for a verified private
// installation whose metadata, bind or files disagree.
type TeamTextDamage struct{ Box, Space string }

func (e *TeamTextDamage) Error() string {
	return fmt.Sprintf("The team instructions in %s are damaged. Save files kept only in the container before running yoloctl box recreate %s --space %s.", e.Box, e.Box, e.Space)
}

func teamTextDamaged(c *Config) error { return &TeamTextDamage{Box: c.Name, Space: c.Space} }

func teamTextWriteError(c *Config, location string, cause error) error {
	var pe *fs.PathError
	if errors.As(cause, &pe) && filepath.IsAbs(pe.Path) && pathWithin(pe.Path, filepath.Dir(location)) {
		location = pe.Path
	}
	return fmt.Errorf("Could not write team instructions for %s at %s. %w. Resolve the write error at that path before starting the box.", c.Name, location, cause) //nolint:staticcheck // shown to the person as written
}

func teamTextEligible(c *Config) bool {
	return !c.NoTeamSkill && agentprofile.BuiltinTeamAdapter(agentprofile.AdapterOf(c.Agent)) != agentprofile.TeamNone
}

func validTeamTextVersion(ver string) bool {
	if len(ver) != 12 || strings.ToLower(ver) != ver {
		return false
	}
	_, err := hex.DecodeString(ver)
	return err == nil
}

func teamTextRecordFor(c *Config, ver string) teamTextRecord {
	id := c.ID
	return teamTextRecord{Version: ver, Space: c.Space, Box: c.Name, Declaration: &id, Agent: c.Agent, Selection: teamTextDisabled}
}

func (p teamTextInstallation) guestRel(rel string) string {
	return filepath.Join(p.rel, boxskills.PromptSet, p.record.Box, rel)
}

func (p teamTextInstallation) readFile(rel string) ([]byte, error) {
	return safepath.ReadFile(p.root, rel, modelcatalog.ImageMetadataLimit)
}

func (p teamTextInstallation) writeFile(rel string, data []byte, mode fs.FileMode) error {
	return safepath.WriteFile(p.root, rel, data, mode)
}

func (p teamTextInstallation) writeRecord() error {
	body, err := json.Marshal(p.record)
	if err != nil {
		return err
	}
	return p.writeFile(filepath.Join(p.rel, teamTextRecordFile), body, 0o600)
}

func teamTextHook(adapter agentprofile.TeamAdapter) (source, guest string) {
	switch adapter {
	case agentprofile.TeamOpenCode:
		return "opencode.mjs", "opencode.mjs"
	case agentprofile.TeamPi:
		return "pi.mjs", "pi.mjs"
	case agentprofile.TeamAgy:
		return "agy-hooks.json", ".agents/hooks.json"
	}
	return "", ""
}

// ObserveTeamText checks a fully inspected private installation for the box
// views. Summary views use the observed version label without opening files.
func ObserveTeamText(c *Config, d *container.Details) error {
	if c == nil || d == nil || !d.MountsObserved || !spaceenv.Native() {
		return nil
	}
	observed := *c
	observed.Agent = d.Labels[LabelAgent]
	_, err := loadObservedTeamText(boxskills.Root, &observed, d)
	return err
}

// PrepareTeamLaunch renders the next managed launch from the container's
// frozen inputs. The caller has verified the expected run.
func PrepareTeamLaunch(c *Config, d *container.Details) (TeamLaunch, error) {
	return prepareTeamLaunch(boxskills.Root, c, d)
}

func prepareTeamLaunch(root string, c *Config, d *container.Details) (TeamLaunch, error) {
	if d == nil || !d.MountsObserved {
		return TeamLaunch{}, fmt.Errorf("the container runtime did not report the box's mounts; inspect with yoloctl box inspect %s --space %s, then retry the session start", c.Name, c.Space)
	}
	p, err := loadObservedTeamText(root, c, d)
	if err != nil || p == nil {
		return TeamLaunch{}, err
	}
	index, err := liveWorkdirMount(d)
	if err != nil {
		return TeamLaunch{}, err
	}
	selected, err := p.publish(c, d.Mounts[index].Destination)
	if err != nil {
		return TeamLaunch{}, teamTextWriteError(c, filepath.Join(root, p.rel), err)
	}
	return selected, nil
}

func loadObservedTeamText(root string, c *Config, d *container.Details) (*teamTextInstallation, error) {
	ver := d.Labels[LabelTeamText]
	prompt := boxskills.TeamPromptSource(root, c.Name)
	privateRoot := filepath.Join(root, boxskills.TeamTextSet)
	mounts := 0
	matching, private := false, ver != ""
	for _, mount := range d.Mounts {
		if mount.Destination != boxskills.Prompt {
			continue
		}
		mounts++
		matching = matching || mount.Source == prompt && mount.ReadOnly
		private = private || pathWithin(filepath.Clean(mount.Source), privateRoot)
	}
	if !private {
		return nil, nil
	}
	if mounts != 1 || !matching || !validTeamTextVersion(ver) ||
		d.Name != c.Name || d.Labels[LabelAgentbox] != c.Name || d.Labels[LabelSpace] != c.Space || d.Labels[LabelAgent] != c.Agent || !teamSkillMounted(root, d) {
		return nil, teamTextDamaged(c)
	}
	p, err := loadTeamText(root, c)
	chatInstalled := d.Labels[managedchat.LayoutLabel] == managedchat.FixedLayout || d.Labels[managedchat.RoleLabel] == "member"
	if err != nil || p == nil || p.record.Version != ver || p.record.Chat && !chatInstalled ||
		d.Labels[managedchat.LayoutLabel] == managedchat.FixedLayout && !p.record.Chat {
		return nil, teamTextDamaged(c)
	}
	if _, err := verifyEnabledTeamText(c, p); err != nil {
		return nil, err
	}
	return p, nil
}

func teamSkillMounted(root string, d *container.Details) bool {
	mounts := 0
	team := false
	for _, m := range d.Mounts {
		if m.Destination == boxskills.Skills {
			mounts++
			team = m.ReadOnly && (m.Source == filepath.Join(root, "team") || m.Source == filepath.Join(root, "both"))
		}
	}
	return mounts == 1 && team
}

func loadTeamText(root string, c *Config) (*teamTextInstallation, error) {
	if err := layout.ValidateName("agentbox", c.Name); err != nil {
		return nil, err
	}
	rel := filepath.Join(boxskills.TeamTextSet, c.Name)
	for _, directory := range []string{boxskills.TeamTextSet, rel} {
		if err := safepath.VerifyPrivateDirectory(root, directory, os.Geteuid(), os.Getegid()); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil
			}
			return nil, teamTextDamaged(c)
		}
	}
	p := teamTextInstallation{root: root, rel: rel}
	raw, err := p.readFile(filepath.Join(rel, teamTextRecordFile))
	if err != nil || json.Unmarshal(raw, &p.record) != nil || !validTeamTextVersion(p.record.Version) {
		return nil, teamTextDamaged(c)
	}
	// Declarations can start without an ID. The first assignment continues
	// the same box; once assigned an ID, only that declaration can use the copy.
	record := p.record
	if record.Space != c.Space || record.Box != c.Name || record.Agent != c.Agent ||
		record.Declaration == nil || *record.Declaration != "" && *record.Declaration != c.ID ||
		record.Selection != teamTextEnabled && record.Selection != teamTextDisabled {
		return nil, teamTextDamaged(c)
	}
	p.inputs, err = readTeamTextInputs(func(name string) ([]byte, error) { return p.readFile(filepath.Join(rel, name)) })
	if err != nil || p.inputs.version() != p.record.Version {
		return nil, teamTextDamaged(c)
	}
	source, guestHook := teamTextHook(agentprofile.BuiltinTeamAdapter(agentprofile.AdapterOf(c.Agent)))
	if source != "" {
		p.hook, err = p.readFile(filepath.Join(rel, teamTextHookFile))
		if err != nil || len(p.hook) == 0 {
			return nil, teamTextDamaged(c)
		}
	}
	publicDirs := []string{filepath.Join(root, rel, boxskills.PromptSet), filepath.Join(root, p.guestRel(""))}
	if parent := filepath.Dir(guestHook); parent != "." {
		publicDirs = append(publicDirs, filepath.Join(root, p.guestRel(parent)))
	}
	for _, dir := range publicDirs {
		if err := checkTeamPromptDirectory(dir); err != nil {
			return nil, teamTextDamaged(c)
		}
	}
	return &p, nil
}

func verifyEnabledTeamText(c *Config, p *teamTextInstallation) (string, error) {
	if p.record.Selection == teamTextDisabled {
		return "", nil
	}
	body, err := p.readFile(p.guestRel(boxskills.PromptLeaf))
	text := string(body)
	prefix := "team-text v1 (" + p.record.Version + ")\n"
	if err != nil || !strings.HasPrefix(text, prefix) || len(text) == len(prefix) || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return "", teamTextDamaged(c)
	}
	return text, nil
}

// installedCodexTeamText reads the currently selected publication. Pending
// role/prompt edits take effect only when the managed launch selects them.
func installedCodexTeamText(c *Config) (string, error) {
	return installedCodexTeamTextAt(boxskills.Root, c)
}

func installedCodexTeamTextAt(root string, c *Config) (string, error) {
	p, err := loadTeamText(root, c)
	if err != nil || p == nil {
		return "", err
	}
	return verifyEnabledTeamText(c, p)
}

func (p *teamTextInstallation) publish(c *Config, project string) (TeamLaunch, error) {
	selected := TeamLaunch{Version: p.record.Version}
	adapter := agentprofile.BuiltinTeamAdapter(agentprofile.AdapterOf(p.record.Agent))
	role, _ := teamTextRole(c.Role)
	facts := role == "manager" || role == "coordinator"
	_, hook := teamTextHook(adapter)
	enabled := !c.NoDefaultPrompt
	recordChanged := *p.record.Declaration == "" && c.ID != ""
	if recordChanged {
		id := c.ID
		p.record.Declaration = &id
	}
	if !enabled && p.record.Selection == teamTextEnabled {
		// Deselect before removing the file so a later maintenance pass
		// never observes an enabled publication that opt-out has retired.
		p.record.Selection = teamTextDisabled
		if err := p.writeRecord(); err != nil {
			return TeamLaunch{}, err
		}
		recordChanged = false
	}
	var err error
	if enabled {
		body, err := renderTeamText(p.inputs, c.Role, p.record.Chat)
		if err != nil {
			return TeamLaunch{}, err
		}
		if err := p.writeFile(p.guestRel(boxskills.PromptLeaf), body, 0o644); err != nil {
			return TeamLaunch{}, err
		}
		selected.File = boxskills.PromptFile(c.Name)
	} else if err := p.removeGuestFile(boxskills.PromptLeaf); err != nil {
		return TeamLaunch{}, err
	}
	if enabled && facts {
		selector := teamTextSelector{Box: c.Name, Root: project, Role: role, Adapter: p.record.Agent}
		body, err := json.Marshal(selector)
		if err != nil {
			return TeamLaunch{}, err
		}
		if err := p.writeFile(p.guestRel(teamTextFactsFile), body, 0o644); err != nil {
			return TeamLaunch{}, err
		}
		selected.Selector = path.Join(boxskills.PromptDir(c.Name), teamTextFactsFile)
	} else if err := p.removeGuestFile(teamTextFactsFile); err != nil {
		return TeamLaunch{}, err
	}
	if hook != "" {
		if enabled && (facts || adapter == agentprofile.TeamPi) {
			err = p.writeFile(p.guestRel(hook), p.hook, 0o644)
		} else {
			err = p.removeGuestFile(hook)
		}
		if err != nil {
			return TeamLaunch{}, err
		}
	}
	if enabled && p.record.Selection == teamTextDisabled {
		p.record.Selection = teamTextEnabled
		recordChanged = true
	}
	if recordChanged {
		if err := p.writeRecord(); err != nil {
			return TeamLaunch{}, err
		}
	}
	return selected, nil
}

func (p teamTextInstallation) removeGuestFile(rel string) error {
	err := safepath.RemoveFile(p.root, p.guestRel(rel))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func checkTeamPromptDirectory(dir string) error {
	f, err := openTeamPromptDirectory(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Mode().Perm() != 0o755 {
		return &fs.PathError{Op: "verify", Path: dir, Err: errors.New("box prompt directory is not readable")}
	}
	return nil
}

func openTeamPromptDirectory(dir string) (*os.File, error) {
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: dir, Err: err}
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		_ = unix.Close(fd)
		return nil, &fs.PathError{Op: "stat", Path: dir, Err: err}
	}
	if stat.Uid != uint32(os.Geteuid()) || stat.Mode&0o022 != 0 {
		_ = unix.Close(fd)
		return nil, &fs.PathError{Op: "verify", Path: dir, Err: errors.New("unsafe box skills directory")}
	}
	return os.NewFile(uintptr(fd), dir), nil
}
