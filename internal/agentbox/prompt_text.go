package agentbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/operator"

	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"golang.org/x/sys/unix"
)

const (
	// LabelPromptText binds the container to its mode and frozen inputs.
	LabelPromptText      = "yoloctl.prompt_text"
	promptTextRecordFile = "installed.json"
	promptTextHookFile   = "hook"
	promptTextFactsFile  = "facts.json"
)

// PromptLaunch contains the guest paths and installed selection for a start.
type PromptLaunch struct {
	Version     string
	File        string
	Selector    string
	Role        string
	PendingRole bool
}

type PromptRecord struct {
	Version     string  `json:"version"`
	Mode        string  `json:"mode"`
	Space       string  `json:"space"`
	Box         string  `json:"box"`
	Declaration *string `json:"declaration"`
	Agent       string  `json:"agent"`
	Adapter     string  `json:"adapter"`
	Role        string  `json:"role"`
	RoleDigest  string  `json:"role_digest"`
	TextDigest  string  `json:"text_digest"`
	mismatched  bool
}

func (r PromptRecord) MatchesRole(c *Config) bool {
	return !r.mismatched && r.Role == c.Role && r.RoleDigest == roleDigest(c)
}

func roleDigest(c *Config) string {
	if !path.IsAbs(c.Role) || c.RoleText == nil {
		return ""
	}
	return promptDigest([]byte(*c.RoleText))
}

func promptDigest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func (r *PromptRecord) selectRole(c *Config, body []byte) {
	r.Role, r.RoleDigest, r.TextDigest = c.Role, roleDigest(c), promptDigest(body)
}

type promptTextInstallation struct {
	root   string
	rel    string
	record PromptRecord
	inputs promptInputs
	hook   []byte
}

type promptTextSelector struct {
	Box     string         `json:"box"`
	Root    string         `json:"root"`
	Role    string         `json:"role"`
	Adapter string         `json:"adapter"`
	Prompt  selectorPrompt `json:"prompt"`
}

type selectorPrompt struct {
	Mode      string `json:"mode"`
	Installed string `json:"installed"`
	Offered   string `json:"offered"`
}

// PromptTextDamage is the shared removal/recreation remedy for a verified private
// installation whose metadata, bind or files disagree.
type PromptTextDamage struct {
	Box, Space string
	role       *string
}

func (e *PromptTextDamage) Error() string {
	if e.role != nil {
		return fmt.Sprintf("the startup text of box %s does not match its record; select the role again: yoloctl box set %s --role %s --space %s", e.Box, e.Box, RoleArgument(*e.role), e.Space)
	}
	return fmt.Sprintf("The startup instructions in %s are damaged. Save files kept only in the container before running yoloctl box recreate %s --space %s.", e.Box, e.Box, e.Space)
}

func promptTextDamaged(c *Config) error { return &PromptTextDamage{Box: c.Name, Space: c.Space} }

func promptTextWriteError(c *Config, location string, cause error) error {
	var pe *fs.PathError
	if errors.As(cause, &pe) && filepath.IsAbs(pe.Path) && pathWithin(pe.Path, filepath.Dir(location)) {
		location = pe.Path
	}
	return fmt.Errorf("Could not write startup instructions for %s at %s. %w. Resolve the write error at that path before starting the box.", c.Name, location, cause) //nolint:staticcheck // shown to the person as written
}

func ParsePromptLabel(label string) (mode, version string, ok bool) {
	mode, version, ok = strings.Cut(label, ":")
	if !ok || (mode != ModeSolo && mode != ModeTeam) || !validPromptTextVersion(version) {
		return "", "", false
	}
	return mode, version, true
}

func validPromptTextVersion(ver string) bool {
	if len(ver) != 12 || strings.ToLower(ver) != ver {
		return false
	}
	_, err := hex.DecodeString(ver)
	return err == nil
}

func promptTextRecordFor(c *Config, in promptInputs) PromptRecord {
	id := c.ID
	return PromptRecord{Version: in.version(), Mode: in.mode, Space: c.Space, Box: c.Name, Declaration: &id, Agent: c.Agent, Adapter: agentprofile.AdapterOf(c.Agent)}
}

func (p promptTextInstallation) guestRel(rel string) string {
	return filepath.Join(p.rel, boxskills.PromptSet, p.record.Box, rel)
}

func (p promptTextInstallation) readFile(rel string) ([]byte, error) {
	return safepath.ReadFile(p.root, rel, math.MaxInt64-1)
}

func (p promptTextInstallation) writeFile(rel string, data []byte, mode fs.FileMode) error {
	return safepath.WriteFile(p.root, rel, data, mode)
}

func (p promptTextInstallation) writeRecord() error {
	body, err := json.Marshal(p.record)
	if err != nil {
		return err
	}
	return p.writeFile(filepath.Join(p.rel, promptTextRecordFile), body, 0o600)
}

// OpenCodeReminderFolder is the team reminder's plugin folder beside the
// installed instructions. Its server part is server.js.
const OpenCodeReminderFolder = "opencode"

func promptTextHook(adapter agentprofile.TeamAdapter) (source, guest string) {
	switch adapter {
	case agentprofile.TeamOpenCode:
		return "opencode.mjs", OpenCodeReminderFolder + "/server.js"
	case agentprofile.TeamPi:
		return "pi.mjs", "pi.mjs"
	case agentprofile.TeamAgy:
		return "agy-hooks.json", ".agents/hooks.json"
	}
	return "", ""
}

// ObservePromptText checks a fully inspected private installation for the box
// views. Summary views use the observed version label without opening files.
func ObservePromptText(c *Config, d *container.Details) error {
	if c == nil || d == nil || !d.MountsObserved || !spaceenv.Native() {
		return nil
	}
	observed := *c
	observed.Agent = d.Labels[LabelAgent]
	_, err := loadObservedPromptText(boxskills.Root, &observed, d)
	return err
}

// PreparePromptLaunch checks the installed text and prepares hooks from the
// frozen inputs. The caller has verified the expected run.
func PreparePromptLaunch(c *Config, d *container.Details) (PromptLaunch, error) {
	return preparePromptLaunch(boxskills.Root, c, d)
}

func preparePromptLaunch(root string, c *Config, d *container.Details) (PromptLaunch, error) {
	if d == nil || !d.MountsObserved {
		return PromptLaunch{}, fmt.Errorf("the container runtime did not report the box's mounts; inspect with yoloctl box inspect %s --space %s, then retry the session start", c.Name, c.Space)
	}
	p, err := loadObservedPromptText(root, c, d)
	if err != nil || p == nil {
		return PromptLaunch{}, err
	}
	index, err := liveWorkdirMount(d)
	if err != nil {
		return PromptLaunch{}, err
	}
	selected, err := p.prepareLaunch(c, d.Mounts[index].Destination)
	if err != nil {
		return PromptLaunch{}, promptTextWriteError(c, filepath.Join(root, p.rel), err)
	}
	return selected, nil
}

func loadObservedPromptText(root string, c *Config, d *container.Details) (*promptTextInstallation, error) {
	label, present := d.Labels[LabelPromptText]
	mode, ver, valid := ParsePromptLabel(label)
	prompt := boxskills.PromptSource(root, c.Name)
	privateRoot := filepath.Join(root, boxskills.PromptTextSet)
	mounts := 0
	matching, private := false, present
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
	if mounts != 1 || !matching || !valid ||
		d.Name != c.Name || d.Labels[LabelAgentbox] != c.Name || d.Labels[LabelSpace] != c.Space || d.Labels[LabelAgent] != c.Agent || !promptSkillsMounted(root, d, mode) {
		return nil, promptTextDamaged(c)
	}
	p, err := loadPromptText(root, c)
	if err != nil || p == nil || p.record.Mode != mode || p.record.Version != ver {
		return nil, promptTextDamaged(c)
	}
	if _, err := verifyPromptText(c, p); err != nil {
		return nil, err
	}
	return p, nil
}

func promptSkillsMounted(root string, d *container.Details, mode string) bool {
	hasOperator := slices.ContainsFunc(d.Mounts, func(m container.DetailMount) bool { return m.Destination == operator.Mount })
	want := filepath.Join(root, boxskills.Sets, boxskills.Set(true, mode == ModeTeam, hasOperator))
	mounts := 0
	for _, m := range d.Mounts {
		if m.Destination == boxskills.Skills {
			if !m.ReadOnly || m.Source != want {
				return false
			}
			mounts++
		}
	}
	return mounts == 1
}

func loadPromptText(root string, c *Config) (*promptTextInstallation, error) {
	if err := layout.ValidateName("agentbox", c.Name); err != nil {
		return nil, err
	}
	rel := filepath.Join(boxskills.PromptTextSet, c.Name)
	for _, directory := range []string{boxskills.PromptTextSet, rel} {
		if err := safepath.VerifyPrivateDirectory(root, directory, os.Geteuid(), os.Getegid()); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil
			}
			return nil, promptTextDamaged(c)
		}
	}
	p := promptTextInstallation{root: root, rel: rel}
	raw, err := p.readFile(filepath.Join(rel, promptTextRecordFile))
	if err != nil || json.Unmarshal(raw, &p.record) != nil || !validPromptTextVersion(p.record.Version) {
		return nil, promptTextDamaged(c)
	}
	// Declarations can start without an ID. The first assignment continues
	// the same box; once assigned an ID, only that declaration can use the copy.
	record := p.record
	if record.Space != c.Space || record.Box != c.Name || record.Agent != c.Agent ||
		record.Declaration == nil || *record.Declaration != "" && *record.Declaration != c.ID ||
		record.Adapter != agentprofile.AdapterOf(c.Agent) {
		return nil, promptTextDamaged(c)
	}
	p.inputs, err = readPromptInputs(record.Mode, func(name string) ([]byte, error) { return p.readFile(filepath.Join(rel, name)) })
	if err != nil || p.inputs.version() != p.record.Version {
		return nil, promptTextDamaged(c)
	}
	source, guestHook := promptTextHook(agentprofile.BuiltinTeamAdapter(record.Adapter))
	if source != "" {
		p.hook, err = p.readFile(filepath.Join(rel, promptTextHookFile))
		if err != nil || len(p.hook) == 0 {
			return nil, promptTextDamaged(c)
		}
	}
	publicDirs := []string{filepath.Join(root, rel, boxskills.PromptSet), filepath.Join(root, p.guestRel(""))}
	if parent := filepath.Dir(guestHook); parent != "." {
		publicDirs = append(publicDirs, filepath.Join(root, p.guestRel(parent)))
	}
	for _, dir := range publicDirs {
		if err := checkPromptDirectory(dir); err != nil {
			return nil, promptTextDamaged(c)
		}
	}
	return &p, nil
}

func verifyPromptText(c *Config, p *promptTextInstallation) (string, error) {
	body, err := p.readFile(p.guestRel(boxskills.PromptLeaf))
	prefix := "yoloctl prompt v1 (" + p.record.Mode + ", " + p.record.Version + ")\n"
	if err != nil || !bytes.HasPrefix(body, []byte(prefix)) || len(body) == len(prefix) || !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 || promptDigest(body) != p.record.TextDigest {
		return "", &PromptTextDamage{Box: c.Name, Space: c.Space, role: &c.Role}
	}
	return string(body), nil
}

func installedCodexPromptText(c *Config) (string, error) {
	return installedCodexPromptTextAt(boxskills.Root, c)
}

func installedCodexPromptTextAt(root string, c *Config) (string, error) {
	p, err := loadPromptText(root, c)
	if err != nil || p == nil {
		return "", err
	}
	return verifyPromptText(c, p)
}

func (p *promptTextInstallation) prepareLaunch(c *Config, project string) (PromptLaunch, error) {
	r := &p.record
	selected := PromptLaunch{Version: r.Version, File: boxskills.PromptFile(c.Name), Role: r.Role, PendingRole: !r.MatchesRole(c)}
	if *r.Declaration == "" && c.ID != "" {
		id := c.ID
		r.Declaration = &id
		if err := p.writeRecord(); err != nil {
			return PromptLaunch{}, err
		}
	}
	if r.wantsSelector() {
		selector := promptTextSelector{Box: r.Box, Root: project, Role: r.Role, Adapter: r.Adapter}
		if err := p.writeSelector(selector); err != nil {
			return PromptLaunch{}, err
		}
		selected.Selector = path.Join(boxskills.PromptDir(c.Name), promptTextFactsFile)
	} else if err := p.removeGuestFile(promptTextFactsFile); err != nil {
		return PromptLaunch{}, err
	}
	adapter := agentprofile.BuiltinTeamAdapter(r.Adapter)
	if _, hook := promptTextHook(adapter); hook != "" {
		var err error
		if r.wantsSelector() || adapter == agentprofile.TeamPi {
			err = p.writeFile(p.guestRel(hook), p.hook, 0o644)
		} else {
			err = p.removeGuestFile(hook)
		}
		if err != nil {
			return PromptLaunch{}, err
		}
	}
	return selected, nil
}

func (r PromptRecord) wantsSelector() bool {
	return r.Mode == ModeTeam && (r.Role == "manager" || r.Role == "coordinator")
}

func (p promptTextInstallation) writeSelector(selector promptTextSelector) error {
	selector.Prompt = selectorPrompt{Mode: p.record.Mode, Installed: p.record.Version, Offered: PromptTextVersion(p.record.Mode)}
	body, err := json.Marshal(selector)
	if err != nil {
		return err
	}
	return p.writeFile(p.guestRel(promptTextFactsFile), body, 0o644)
}

// RefreshPromptSelectors updates only existing readable selectors. A running
// box keeps its original workdir, adapter and role across a controller update.
func RefreshPromptSelectors(root string) {
	entries, _ := os.ReadDir(filepath.Join(root, boxskills.PromptTextSet))
	for _, entry := range entries {
		if !entry.IsDir() || layout.ValidateName("agentbox", entry.Name()) != nil {
			continue
		}
		p := promptTextInstallation{root: root, rel: filepath.Join(boxskills.PromptTextSet, entry.Name())}
		record, err := p.readFile(filepath.Join(p.rel, promptTextRecordFile))
		if err != nil || json.Unmarshal(record, &p.record) != nil || p.record.Box != entry.Name() || !p.record.wantsSelector() {
			continue
		}
		raw, err := p.readFile(p.guestRel(promptTextFactsFile))
		var s promptTextSelector
		if err != nil || json.Unmarshal(raw, &s) != nil || s.Box != p.record.Box || s.Adapter != p.record.Adapter || s.Role != p.record.Role || s.Root == "" {
			continue
		}
		if s.Prompt.Offered != PromptTextVersion(p.record.Mode) || s.Prompt.Mode != p.record.Mode || s.Prompt.Installed != p.record.Version {
			_ = p.writeSelector(s)
		}
	}
}

func (p promptTextInstallation) removeGuestFile(rel string) error {
	err := safepath.RemoveFile(p.root, p.guestRel(rel))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func checkPromptDirectory(dir string) error {
	f, err := openPromptDirectory(dir)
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

func openPromptDirectory(dir string) (*os.File, error) {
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
