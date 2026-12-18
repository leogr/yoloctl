package agentbox

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/pelletier/go-toml/v2"
)

const (
	codexProjectionStateSuffix = ".codex-model-resolution.json"
	codexProjectionOrigin      = "managed Codex"
	codexProjectionEnabled     = agentnpm.CodexRequirementsEnv + "=1"
	codexProjectionDisabled    = agentnpm.CodexRequirementsEnv + "=0"
)

var (
	errCodexRequirementsExplicitMount = errors.New("The Codex default prompt needs data_mounts.model-resolution. To keep your mount, set --no-default-prompt.")                                                                                                                                                                                                                                                                                                                     //nolint:staticcheck // shown to the person as written
	errCodexRequirementsMasked        = errors.New("A mount covers /etc/codex/requirements.toml. To keep your mount, set --no-default-prompt.")                                                                                                                                                                                                                                                                                                                                     //nolint:staticcheck // shown to the person as written
	errCodexRequirementsIncompatible  = errors.New("The image requirements cannot be combined with the Codex default prompt. To use this image without the prompt, set --no-default-prompt.")                                                                                                                                                                                                                                                                                       //nolint:staticcheck // shown to the person as written
	ErrCodexRequirementsUnsupported   = errors.New("The image does not support managed Codex requirements. To use this image without the prompt, set --no-default-prompt.")                                                                                                                                                                                                                                                                                                         //nolint:staticcheck // shown to the person as written
	ErrCodexRequirementsOccupied      = errors.New("Retained Codex requirements cannot be verified as controller-generated. Save files kept only in the container before each recreation. In one box edit, set no_default_prompt to true and data_mounts.model-resolution to rw. Recreate the box and move /var/lib/yoloctl/box-data/model-resolution/requirements.toml aside. Remove the mount and restore the previous prompt setting in one edit, then recreate the box again.") //nolint:staticcheck // shown to the person as written
)

func canBindCodexProjection(c *Config) bool {
	if agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) != agentprofile.ModelCodex || codexProjectionMountOverlap(c.Workdir.ContainerPath()) {
		return false
	}
	for _, mount := range c.Mounts {
		if codexProjectionMountOverlap(mount.Target) {
			return false
		}
	}
	return true
}

func codexProjectionMountOverlap(target string) bool {
	return checkDataMountTarget(target) != nil || codexRequirementsPathOverlap(target)
}

func codexRequirementsPathOverlap(target string) bool {
	return target != "" && chatTargetsOverlap(path.Clean(target), agentnpm.CodexRequirementsPath)
}

// RequiresCodexRequirements reports whether the declaration enables managed team text in Codex.
func (c *Config) RequiresCodexRequirements() bool {
	return agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) == agentprofile.ModelCodex && !c.NoDefaultPrompt && !c.NoTeamSkill
}

func CodexProjectionMountSelected(c *Config) (bool, error) {
	mounts, err := resolveDataMounts(c, true)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(mounts, func(m DataMount) bool { return m.Origin == codexProjectionOrigin }), nil
}

func codexRequirementsOwnershipChanged(c *Config, labels map[string]string, env []string) bool {
	if labels[LabelTeamText] == "" || env == nil ||
		agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) != agentprofile.ModelCodex {
		return false
	}
	selected, err := CodexProjectionMountSelected(c)
	if err != nil {
		return false
	}
	if slices.Contains(env, codexProjectionEnabled) {
		return !selected
	}
	return selected && c.RequiresCodexRequirements()
}

// CodexProjection records the prep or maintenance selection behind one
// box's requirements file. It lives in controller state outside the bind.
type CodexProjection struct {
	Image           string `json:"image"`
	Platform        string `json:"platform"`
	Declaration     string `json:"declaration,omitempty"`
	ContainerID     string `json:"container_id,omitempty"`
	RuntimeTable    string `json:"runtime_table,omitempty"`
	RuntimeUpdate   bool   `json:"runtime_update,omitempty"`
	Version         string `json:"version,omitempty"`
	Model           string `json:"model,omitempty"`
	Effort          string `json:"effort,omitempty"`
	Reason          string `json:"reason,omitempty"`
	RequestedModel  string `json:"requested_model,omitempty"`
	RequestedEffort string `json:"requested_effort,omitempty"`
	NativeOption    string `json:"native_option,omitempty"`
	RequirementsSHA string `json:"requirements_sha256"`
	TeamText        bool   `json:"team_text,omitempty"`

	// Set only by a matching inspection of the retained private bind.
	acceptUnassignedOwner bool
}

func codexProjectionPaths(c *Config) (boxdata.Storage, string, string, error) {
	storage, err := dataStorage(c)
	if err != nil {
		return boxdata.Storage{}, "", "", err
	}
	bundle, err := layout.SpaceBundleDir(c.Space)
	if err != nil {
		return boxdata.Storage{}, "", "", err
	}
	path, state, err := codexProjectionPathsAt(storage.Disk, bundle, c.Name)
	return storage, path, state, err
}

func codexProjectionPathsAt(disk, bundle, name string) (path, state string, err error) {
	leaf, err := layout.BoxDataLeafRelative(name, agentnpm.CodexDataFolder)
	if err != nil {
		return "", "", err
	}
	session, err := layout.BoxSessionPathAt(bundle, name)
	if err != nil {
		return "", "", err
	}
	state = filepath.Join(filepath.Dir(session), name+codexProjectionStateSuffix)
	state, err = filepath.Rel(disk, state)
	return filepath.Join(leaf, agentnpm.CodexRequirementsFile), state, err
}

// GeneratedCodexRequirements reports whether a stopped source box's
// requirements can be regenerated after import. Unverified files stay in the
// archive, including a file now owned by an explicit mount.
func GeneratedCodexRequirements(disk, bundle string, c *Config) bool {
	selected, err := CodexProjectionMountSelected(c)
	if err != nil || !selected {
		return false
	}
	path, state, err := codexProjectionPathsAt(disk, bundle, c.Name)
	if err != nil {
		return false
	}
	hash, err := ownedCodexRequirements(c, boxdata.Storage{Disk: disk}, path, codexRequirementsOwnerPath(state))
	return err == nil && hash != ""
}

func removeCodexProjection(c *Config) error {
	storage, _, state, err := codexProjectionPaths(c)
	if err != nil {
		return err
	}
	if err := safepath.RemoveFile(storage.Disk, state); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// The publication receipt records the selected run and catalog. The separate
// owner record lets recreation recover when only the publication receipt is
// missing. Ownership ends when the declaration gives the folder to the user.
type codexRequirementsOwner struct {
	Declaration         *string `json:"declaration"`
	AssignedDeclaration string  `json:"assigned_declaration,omitempty"`
	AssignedSHA         string  `json:"assigned_sha256,omitempty"`
	SHA                 string  `json:"sha256"`
	PreviousSHA         string  `json:"previous_sha256,omitempty"`
}

func (owner codexRequirementsOwner) matchesDeclaration(id, hash string, acceptUnassigned bool) bool {
	if owner.Declaration == nil {
		return false
	}
	if *owner.Declaration == id {
		return true
	}
	if *owner.Declaration != "" {
		return false
	}
	if owner.AssignedDeclaration != "" {
		return owner.AssignedDeclaration == id && owner.AssignedSHA == hash
	}
	return acceptUnassigned
}

func (c *Config) CodexRequirementsMountsError() error {
	if damage := DamagedProgramSet(c.Space); damage != nil {
		return damage
	}
	return fmt.Errorf("Save files kept only in the container before running yoloctl box recreate %s --space %s to apply the saved mounts.", c.Name, c.Space) //nolint:staticcheck // shown to the person as written
}

func (c *Config) CodexRequirementsVerificationError() error {
	if damage := DamagedProgramSet(c.Space); damage != nil {
		return damage
	}
	return fmt.Errorf("Could not verify the Codex requirements for %s. Save files kept only in the container before running yoloctl box reconcile %s --space %s --rebuild.", c.Name, c.Name, c.Space) //nolint:staticcheck // shown to the person as written
}

func (c *Config) CodexRequirementsOccupiedError() error {
	if damage := DamagedProgramSet(c.Space); damage != nil {
		return damage
	}
	return ErrCodexRequirementsOccupied
}

func releaseCodexProjection(c *Config) error {
	storage, _, state, err := codexProjectionPaths(c)
	if err != nil {
		return err
	}
	err = safepath.RemoveFile(storage.Disk, codexRequirementsOwnerPath(state))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return errors.Join(err, removeCodexProjection(c))
}

func codexRequirementsOwnerPath(statePath string) string {
	return statePath + ".owner"
}

func codexRequirementsDigest(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func ownedCodexRequirements(c *Config, storage boxdata.Storage, path, ownerPath string) (string, error) {
	hash, _, err := verifiedCodexRequirements(c, storage, path, ownerPath, false)
	return hash, err
}

func verifiedCodexRequirements(c *Config, storage boxdata.Storage, path, ownerPath string, acceptUnassigned bool) (string, codexRequirementsOwner, error) {
	var owner codexRequirementsOwner
	data, err := safepath.ReadFile(storage.Disk, path, modelcatalog.ImageMetadataLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return "", owner, nil
	}
	if err != nil {
		return "", owner, ErrCodexRequirementsOccupied
	}
	hash := codexRequirementsDigest(data)
	raw, err := safepath.ReadFile(storage.Disk, ownerPath, modelcatalog.ImageMetadataLimit)
	if err != nil || json.Unmarshal(raw, &owner) != nil || !owner.matchesDeclaration(c.ID, hash, acceptUnassigned) ||
		hash != owner.SHA && hash != owner.PreviousSHA {
		return "", owner, ErrCodexRequirementsOccupied
	}
	return hash, owner, nil
}

// Record both identities while Save still holds the old declaration. If the
// manifest write fails, the empty owner remains valid and a later assignment
// can replace the prospective ID. The next publication finalizes ownership.
func (c *Config) recordCodexIdentityAssignment(manifest, previousAgent string) error {
	if !spaceenv.Native() || c.ID == "" || c.Agent != previousAgent || agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) != agentprofile.ModelCodex {
		return nil
	}
	state, err := readCodexProjection(c)
	if err != nil || state == nil || state.Declaration != "" {
		// The ordinary projection refresh handles unavailable receipts.
		return nil
	}
	previous, err := Open(manifest)
	if err != nil {
		return err
	}
	if previous.ID != "" || previous.Name != c.Name || previous.Space != c.Space || previous.Agent != c.Agent {
		return nil
	}
	selected, err := CodexProjectionMountSelected(previous)
	if err != nil || !selected {
		return err
	}
	storage, file, receipt, err := codexProjectionPaths(c)
	if err != nil {
		return err
	}
	if err := storage.Verify(c.Name, []string{agentnpm.CodexDataFolder}); err != nil {
		return dataStorageError(c, err)
	}
	ownerPath := codexRequirementsOwnerPath(receipt)
	hash, owner, err := verifiedCodexRequirements(previous, storage, file, ownerPath, false)
	if err != nil || hash == "" || hash != state.RequirementsSHA {
		// Keep an unknown file intact and let the next publication refuse it.
		return nil
	}
	if _, _, err := codexProjectionImage(c, *state); err != nil {
		return err
	}
	owner.AssignedDeclaration = c.ID
	owner.AssignedSHA = hash
	return writeCodexRequirementsOwner(c, storage, ownerPath, owner)
}

var codexRegistryRoot = layout.CacheRoot
var readInstalledCodexTeamText = installedCodexTeamText
var observeCodexTeamText = ObserveTeamText
var requireCodexTeamInstallation = func(c *Config) error {
	return requireCodexTeamInstallationAt(boxskills.Root, c)
}

func requireCodexTeamInstallationAt(root string, c *Config) error {
	installed, err := loadTeamText(root, c)
	if err != nil {
		return err
	}
	if installed == nil {
		return teamTextDamaged(c)
	}
	return nil
}

func codexImageRegistry() (modelcatalog.Registry, error) {
	root, err := codexRegistryRoot()
	return modelcatalog.Registry{Root: root}, err
}

func prepareCodexProjection(c *Config, opts *container.RunOptions, models *modelcatalog.PreparedModels) error {
	if !spaceenv.Native() || agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) != agentprofile.ModelCodex && (models == nil || !models.CodexRequirements) {
		return nil
	}
	opts.Env = slices.DeleteFunc(opts.Env, func(entry string) bool {
		return strings.HasPrefix(entry, agentnpm.CodexRequirementsEnv+"=")
	})
	opts.Env = append(opts.Env, codexProjectionDisabled)
	if agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) != agentprofile.ModelCodex {
		return releaseCodexProjection(c)
	}
	for _, mount := range opts.Mounts {
		if codexRequirementsPathOverlap(mount.Destination) {
			if c.RequiresCodexRequirements() {
				return errCodexRequirementsMasked
			}
			return releaseCodexProjection(c)
		}
	}
	selected, err := CodexProjectionMountSelected(c)
	if err != nil {
		return err
	}
	if !selected {
		return releaseCodexProjection(c)
	}
	if models == nil || !models.CodexRequirements {
		team, err := readInstalledCodexTeamText(c)
		if err != nil {
			return err
		}
		if team != "" {
			return ErrCodexRequirementsUnsupported
		}
		return removeCodexProjection(c)
	}
	state := CodexProjection{Image: opts.Image, Platform: models.Platform, Declaration: c.ID}
	if models.CodexInputs == nil {
		team, err := readInstalledCodexTeamText(c)
		if err != nil {
			return err
		}
		if team == "" {
			opts.Env[len(opts.Env)-1] = agentnpm.CodexRequirementsTooLarge
			return removeCodexProjection(c)
		}
	}
	image, table, err := codexPreparedInputs(c, state, models)
	if err != nil {
		return err
	}
	if err := writeCodexProjection(c, state, image, table, ""); err != nil {
		if errors.Is(err, ErrCodexRequirementsOccupied) {
			team, readErr := readInstalledCodexTeamText(c)
			if readErr != nil {
				return readErr
			}
			if team != "" {
				return c.CodexRequirementsOccupiedError()
			}
			opts.Env[len(opts.Env)-1] = agentnpm.CodexRequirementsOccupied
			return releaseCodexProjection(c)
		}
		return err
	}
	opts.Env[len(opts.Env)-1] = codexProjectionEnabled
	return nil
}

func codexPreparedInputs(c *Config, state CodexProjection, models *modelcatalog.PreparedModels) (*modelcatalog.ImageModels, *modelcatalog.Catalog, error) {
	if inputs := models.CodexInputs; inputs != nil {
		return &modelcatalog.ImageModels{
			CodexVersion: models.CodexVersion, CodexSystemRequirements: &inputs.SystemRequirements,
		}, inputs.Catalog, nil
	}
	_, image, err := codexProjectionImage(c, state)
	if err != nil {
		return nil, nil, err
	}
	return image, image.Codex, nil
}

func ReadCodexProjection(c *Config) (*CodexProjection, error) {
	state, err := readCodexProjection(c)
	if state != nil && state.Declaration != c.ID {
		return nil, nil
	}
	return state, err
}

func readCodexProjection(c *Config) (*CodexProjection, error) {
	if c == nil || agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) != agentprofile.ModelCodex || !spaceenv.Native() {
		return nil, nil
	}
	storage, _, statePath, err := codexProjectionPaths(c)
	if err != nil {
		return nil, err
	}
	raw, err := safepath.ReadFile(storage.Disk, statePath, modelcatalog.ImageMetadataLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var state CodexProjection
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, err
	}
	return &state, nil
}

// ReadMatchingCodexProjection only reports a publication still backed by
// the requirements bytes and the container that was selected for it.
func ReadMatchingCodexProjection(c *Config, image, id string) (*CodexProjection, error) {
	return matchingCodexProjection(c, image, id, false, false)
}

func matchingCodexProjection(c *Config, image, id string, resumePublication, retainedRun bool) (*CodexProjection, error) {
	state, err := readCodexProjection(c)
	if err != nil || state == nil {
		return nil, err
	}
	if state.Image != image || state.ContainerID != "" && state.ContainerID != id {
		return nil, nil
	}
	if state.Declaration != c.ID {
		if state.Declaration != "" || layout.ValidateIdentity(c.ID) != nil {
			return nil, nil
		}
		state.acceptUnassignedOwner = retainedRun
	}
	storage, path, receipt, err := codexProjectionPaths(c)
	if err != nil {
		return nil, err
	}
	hash, owner, err := verifiedCodexRequirements(c, storage, path, codexRequirementsOwnerPath(receipt), state.acceptUnassignedOwner)
	if err != nil {
		return nil, err
	}
	if hash == "" {
		return nil, nil
	}
	if hash != state.RequirementsSHA {
		// If only the last receipt write failed, the owner record links the
		// observed complete file to this verified image and old selection.
		if !resumePublication || owner.SHA != hash || owner.PreviousSHA != state.RequirementsSHA {
			return nil, nil
		}
	}
	return state, nil
}

func retainedCodexTeamRun(c *Config, details *container.Details) bool {
	return details.ID != "" && details.ImageID != "" && details.Name == c.Name &&
		details.MountsObserved && details.Labels[LabelTeamText] != "" &&
		details.Labels[LabelSpace] == c.Space && details.Labels[LabelAgentbox] == c.Name &&
		details.Labels[LabelAgent] == c.Agent
}

// RefreshCodexTeam republishes after the managed launch selects the private
// prompt. An opted-out box without a managed link has nothing to publish.
func RefreshCodexTeam(c *Config, details *container.Details) error {
	if details == nil || details.ID == "" || details.ImageID == "" || !details.MountsObserved {
		return c.CodexRequirementsVerificationError()
	}
	if err := ValidateCodexRequirementsDeclaration(c); err != nil {
		return err
	}
	if err := observeCodexTeamText(c, details); err != nil {
		return err
	}
	if err := VerifyDataMountRuntime(c, details); err != nil {
		return err
	}
	if !slices.Contains(details.Env, codexProjectionEnabled) {
		if c.RequiresCodexRequirements() {
			return c.CodexRequirementsMountsError()
		}
		return nil
	}
	state, err := matchingCodexProjection(c, details.ImageID, details.ID, true, retainedCodexTeamRun(c, details))
	if errors.Is(err, ErrCodexRequirementsOccupied) {
		return c.CodexRequirementsOccupiedError()
	}
	if err != nil || state == nil {
		return c.CodexRequirementsVerificationError()
	}
	return c.RepublishCodexProjection(*state)
}

// ObserveCodexTeam checks a known v1 container against the
// publication and the installed selection without writing either of them.
func ObserveCodexTeam(c *Config, details *container.Details) error {
	if c.NoDefaultPrompt {
		return nil
	}
	_, err := ReadCodexTeamProjection(c, details)
	return err
}

// ReadCodexTeamProjection also returns the verified model selection for
// the full inspection report.
func ReadCodexTeamProjection(c *Config, details *container.Details) (*CodexProjection, error) {
	if details == nil || !details.MountsObserved || details.Env == nil || details.Labels[LabelTeamText] == "" ||
		agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) != agentprofile.ModelCodex {
		return nil, nil
	}
	c.ObserveChatLayout(details)
	if err := observeCodexTeamText(c, details); err != nil {
		return nil, err
	}
	if slices.Contains(details.Env, agentnpm.CodexRequirementsOccupied) {
		return nil, c.CodexRequirementsOccupiedError()
	}
	if slices.Contains(details.Env, agentnpm.CodexRequirementsTooLarge) {
		return nil, c.CodexRequirementsVerificationError()
	}
	selected, err := CodexProjectionMountSelected(c)
	if err != nil {
		return nil, c.CodexRequirementsVerificationError()
	}
	if !selected || !slices.Contains(details.Env, codexProjectionEnabled) {
		return nil, c.CodexRequirementsMountsError()
	}
	if err := VerifyDataMountRuntime(c, details); err != nil {
		return nil, err
	}
	state, err := matchingCodexProjection(c, details.ImageID, details.ID, false, retainedCodexTeamRun(c, details))
	if errors.Is(err, ErrCodexRequirementsOccupied) {
		return nil, c.CodexRequirementsOccupiedError()
	}
	if err != nil || state == nil {
		return nil, c.CodexRequirementsVerificationError()
	}
	if err := verifyCodexTeamRequirements(c, *state); err != nil {
		return nil, err
	}
	return state, nil
}

// verifyCodexTeamRequirements checks whether a verified publication still
// represents the private instructions selected for the managed launch.
func verifyCodexTeamRequirements(c *Config, state CodexProjection) error {
	team, err := readInstalledCodexTeamText(c)
	if err != nil {
		return err
	}
	_, image, err := codexProjectionImage(c, state)
	if err != nil {
		return err
	}
	requirements, err := composeCodexRequirements([]byte(*image.CodexSystemRequirements), state.Model, state.Effort, team)
	if err != nil {
		return errCodexRequirementsIncompatible
	}
	if codexRequirementsDigest(requirements) != state.RequirementsSHA {
		return c.CodexRequirementsVerificationError()
	}
	return nil
}

func (c *Config) refreshSavedCodexProjection() error {
	if agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) != agentprofile.ModelCodex || !spaceenv.Native() {
		return nil
	}
	selected, err := CodexProjectionMountSelected(c)
	if err != nil {
		return err
	}
	if !selected {
		return releaseCodexProjection(c)
	}
	state, err := readCodexProjection(c)
	if err != nil {
		return c.CodexRequirementsVerificationError()
	}
	if state == nil {
		return nil
	}
	if state.Declaration != c.ID {
		if state.Declaration != "" {
			return nil
		}
		state, err = matchingCodexProjection(c, state.Image, state.ContainerID, true, false)
		if errors.Is(err, ErrCodexRequirementsOccupied) {
			return c.CodexRequirementsOccupiedError()
		}
		if err != nil || state == nil {
			return c.CodexRequirementsVerificationError()
		}
	}
	if state.RequestedModel == c.Model && state.RequestedEffort == c.Effort &&
		state.NativeOption == modelcatalog.CodexModelOption(c.AgentExtraArgs) {
		return nil
	}
	return c.RepublishCodexProjection(*state)
}

// RepublishCodexProjection renders the current declaration against the
// selected image or the container's later verified installation.
func (c *Config) RepublishCodexProjection(state CodexProjection) error {
	registry, image, err := codexProjectionImage(c, state)
	if err != nil {
		return err
	}
	table := image.Codex
	unavailable := ""
	if state.RuntimeUpdate {
		if state.RuntimeTable == "" {
			table, unavailable = nil, codexUpdateRemedy(c)
		} else {
			table, err = registry.LoadCodexTable(state.RuntimeTable)
			if err != nil || table.Platform != state.Platform || table.Version != state.Version {
				table = nil
				unavailable = codexUpdateRemedy(c)
			}
		}
	}
	return c.republishCodexRequirements(state, image, table, unavailable)
}

// PublishCodexUpdate clears or replaces generated defaults for the run
// selected by maintenance. The caller verifies the exact run before writing.
func (c *Config) PublishCodexUpdate(state CodexProjection, id string, table *modelcatalog.Catalog) error {
	registry, image, err := codexProjectionImage(c, state)
	if err != nil {
		return err
	}
	state.ContainerID, state.RuntimeUpdate = id, true
	state.RuntimeTable, state.Version = "", ""
	unavailable := codexUpdateRemedy(c)
	if table != nil {
		state.RuntimeTable, err = registry.SaveCodexTable(table)
		if err != nil {
			return err
		}
		unavailable = ""
	}
	return c.republishCodexRequirements(state, image, table, unavailable)
}

func (c *Config) republishCodexRequirements(state CodexProjection, image *modelcatalog.ImageModels, table *modelcatalog.Catalog, unavailable string) error {
	err := writeCodexProjection(c, state, image, table, unavailable)
	if errors.Is(err, ErrCodexRequirementsOccupied) {
		return c.CodexRequirementsOccupiedError()
	}
	return err
}

func codexProjectionImage(c *Config, state CodexProjection) (modelcatalog.Registry, *modelcatalog.ImageModels, error) {
	registry, err := codexImageRegistry()
	if err != nil {
		return registry, nil, c.CodexRequirementsVerificationError()
	}
	image, err := registry.Load(state.Image, state.Platform)
	if err != nil {
		return registry, nil, c.CodexRequirementsVerificationError()
	}
	if image.CodexSystemRequirements == nil {
		return registry, nil, ErrCodexRequirementsUnsupported
	}
	return registry, image, nil
}

func codexUpdateRemedy(c *Config) string {
	return fmt.Sprintf("the installed Codex catalog is unavailable; run yoloctl agent update codex --agentbox %s --space %s", c.Name, c.Space)
}

func writeCodexProjection(c *Config, state CodexProjection, image *modelcatalog.ImageModels, table *modelcatalog.Catalog, unavailable string) error {
	team, err := readInstalledCodexTeamText(c)
	if err != nil {
		return err
	}
	if team == "" && state.TeamText {
		if err := requireCodexTeamInstallation(c); err != nil {
			return err
		}
	}
	state.TeamText = team != ""
	storage, requirementsPath, statePath, err := codexProjectionPaths(c)
	if err != nil {
		return err
	}
	if err := storage.Verify(c.Name, []string{agentnpm.CodexDataFolder}); err != nil {
		return dataStorageError(c, err)
	}
	state, requirements, err := renderCodexProjection(c, state, image, table, unavailable, team)
	if err != nil {
		return err
	}
	ownerPath := codexRequirementsOwnerPath(statePath)
	previous, owner, err := verifiedCodexRequirements(c, storage, requirementsPath, ownerPath, state.acceptUnassignedOwner)
	if err != nil {
		return err
	}
	// The receipt follows the file ownership even when first assigning an
	// ID leaves the installed instructions and model bytes unchanged.
	adoptOwner := owner.Declaration != nil && *owner.Declaration != c.ID
	state.Declaration = c.ID
	state.RequirementsSHA = codexRequirementsDigest(requirements)
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if adoptOwner || previous != state.RequirementsSHA {
		if err := publishCodexRequirements(c, storage, requirementsPath, ownerPath, previous, state.RequirementsSHA, requirements); err != nil {
			return err
		}
	}
	if err := safepath.WriteFile(storage.Disk, statePath, data, 0o600); err != nil {
		return teamTextWriteError(c, filepath.Join(storage.Disk, statePath), err)
	}
	return nil
}

func renderCodexProjection(c *Config, state CodexProjection, image *modelcatalog.ImageModels, table *modelcatalog.Catalog, unavailable, team string) (CodexProjection, []byte, error) {
	base := []byte(*image.CodexSystemRequirements)
	state.Model, state.Effort, state.Reason = "", "", unavailable
	state.RequestedModel, state.RequestedEffort = c.Model, c.Effort
	state.NativeOption = modelcatalog.CodexModelOption(c.AgentExtraArgs)
	if table != nil {
		state.Version = table.Version
	} else if !state.RuntimeUpdate {
		state.Version = image.CodexVersion
	}
	if state.NativeOption != "" && (c.Model != "" || c.Effort != "") {
		state.Reason = state.NativeOption + " in the native agent arguments overrides the requested model and effort"
	} else if unavailable == "" && (c.Model != "" || c.Effort != "") {
		model, err := table.ResolveCodexModel(c.Model, c.Effort)
		if err == nil {
			state.Model, state.Effort = model, c.Effort
		} else {
			state.Reason = err.Error()
		}
	}
	requirements, err := composeCodexRequirements(base, state.Model, state.Effort, team)
	if err != nil {
		if team != "" || len(base) > modelcatalog.ImageMetadataLimit {
			return state, nil, errCodexRequirementsIncompatible
		}
		// A legacy or opted-out launch can still use the image defaults
		// when its model contribution cannot be applied.
		state.Model, state.Effort, state.Reason = "", "", err.Error()
		requirements = base
	}
	return state, requirements, nil
}

func composeCodexRequirements(base []byte, model, effort, team string) ([]byte, error) {
	if len(base) > modelcatalog.ImageMetadataLimit {
		return nil, errCodexRequirementsIncompatible
	}
	if model == "" && effort == "" && team == "" {
		return base, nil
	}
	doc := make(map[string]any)
	if err := toml.Unmarshal(base, &doc); err != nil {
		return nil, fmt.Errorf("read Codex system requirements: %w", err)
	}
	if err := modelcatalog.ApplyCodexNewThread(doc, model, effort); err != nil {
		return nil, err
	}
	if team != "" {
		if value, ok := doc["additional_developer_instructions"]; ok {
			original, ok := value.(string)
			if !ok {
				return nil, errCodexRequirementsIncompatible
			}
			if original != "" {
				team = original + "\n\n" + team
			}
		}
		doc["additional_developer_instructions"] = team
	}
	requirements, err := toml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	if len(requirements) > modelcatalog.ImageMetadataLimit {
		return nil, errCodexRequirementsIncompatible
	}
	return requirements, nil
}

func publishCodexRequirements(c *Config, storage boxdata.Storage, requirementsPath, ownerPath, previous, next string, requirements []byte) error {
	// Either the previous or the next complete file can be present if the
	// controller stops between writes. Persist the proof before publication.
	owner := codexRequirementsOwner{Declaration: &c.ID, SHA: next, PreviousSHA: previous}
	if err := writeCodexRequirementsOwner(c, storage, ownerPath, owner); err != nil {
		return err
	}
	if previous == next {
		return nil
	}
	publish := safepath.WriteFileOwned
	if previous == "" {
		publish = safepath.CreateFileOwned
	}
	if err := publish(storage.Disk, requirementsPath, requirements, 0o400, storage.UID, storage.GID); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return ErrCodexRequirementsOccupied
		}
		return teamTextWriteError(c, filepath.Join(storage.Disk, requirementsPath), err)
	}
	return nil
}

func writeCodexRequirementsOwner(c *Config, storage boxdata.Storage, path string, owner codexRequirementsOwner) error {
	raw, err := json.Marshal(owner)
	if err != nil {
		return err
	}
	if err := safepath.WriteFile(storage.Disk, path, raw, 0o600); err != nil {
		return teamTextWriteError(c, filepath.Join(storage.Disk, path), err)
	}
	return nil
}
