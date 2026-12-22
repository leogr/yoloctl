package agentbox

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/atomicfile"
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

const codexRequirementsOverwriteNotice = "yoloctl overwrote the unverified Codex file model-resolution/requirements.toml for box %s."

var (
	errCodexRequirementsExplicitMount = errors.New("Codex reserves data_mounts.model-resolution. Remove that entry or the feature that declares it.")                                                  //nolint:staticcheck // shown to the person as written
	errCodexRequirementsMasked        = errors.New("A mount covers /etc/codex/requirements.toml. Remove the mount or move its target.")                                                                //nolint:staticcheck // shown to the person as written
	errCodexRequirementsIncompatible  = errors.New("The image requirements cannot be combined with the Codex prompt. Choose a compatible image with yoloctl box set BOX --space SPACE --image IMAGE.") //nolint:staticcheck // shown to the person as written
	ErrCodexRequirementsUnsupported   = errors.New("The image does not support managed Codex requirements. Choose a compatible image with yoloctl box set BOX --space SPACE --image IMAGE.")           //nolint:staticcheck // shown to the person as written
	errCodexUnverified                = errors.New("unverified Codex requirements")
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

// RequiresCodexRequirements reports whether the declaration enables the managed prompt in Codex.
func (c *Config) RequiresCodexRequirements() bool {
	return agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) == agentprofile.ModelCodex
}

func CodexProjectionMountSelected(c *Config) (bool, error) {
	mounts, err := resolveDataMounts(c, true)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(mounts, func(m DataMount) bool { return m.Origin == codexProjectionOrigin }), nil
}

func codexRequirementsOwnershipChanged(c *Config, labels map[string]string, env []string) bool {
	if labels[LabelPromptText] == "" || env == nil ||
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
	Image           string                  `json:"image"`
	Platform        string                  `json:"platform"`
	Declaration     string                  `json:"declaration,omitempty"`
	ContainerID     string                  `json:"container_id,omitempty"`
	RuntimeTable    string                  `json:"runtime_table,omitempty"`
	RuntimeVersion  string                  `json:"runtime_version,omitempty"`
	RuntimeUpdate   bool                    `json:"runtime_update,omitempty"`
	Version         string                  `json:"version,omitempty"`
	Model           string                  `json:"model,omitempty"`
	Effort          string                  `json:"effort,omitempty"`
	Reason          string                  `json:"reason,omitempty"`
	RequestedModel  string                  `json:"requested_model,omitempty"`
	RequestedEffort string                  `json:"requested_effort,omitempty"`
	Request         modelcatalog.Resolution `json:"request,omitzero"`
	NativeOption    string                  `json:"native_option,omitempty"`
	RequirementsSHA string                  `json:"requirements_sha256"`
	TeamText        bool                    `json:"team_text,omitempty"`

	// Set only by a matching inspection of the retained private bind.
	acceptUnassignedOwner bool
	// A launch uses the existing receipt, even if its publication digest is missing.
	publicationSeen bool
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
	if err := ValidateCodexRequirementsDeclaration(c); err != nil {
		return err
	}
	return fmt.Errorf("Save files kept only in the container before running yoloctl box recreate %s --space %s to apply the saved mounts.", c.Name, c.Space) //nolint:staticcheck // shown to the person as written
}

func (c *Config) CodexRequirementsVerificationError() error {
	if damage := DamagedProgramSet(c.Space); damage != nil {
		return damage
	}
	if err := ValidateCodexRequirementsDeclaration(c); err != nil {
		return err
	}
	return fmt.Errorf("Could not verify the Codex requirements for %s. Save files kept only in the container before running yoloctl box reconcile %s --space %s --rebuild.", c.Name, c.Name, c.Space) //nolint:staticcheck // shown to the person as written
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
	data, err := safepath.ReadFile(storage.Disk, path, math.MaxInt64-1)
	if errors.Is(err, fs.ErrNotExist) {
		return "", owner, nil
	}
	if errors.Is(err, syscall.ELOOP) {
		return "", owner, errCodexUnverified
	}
	if err != nil {
		return "", owner, err
	}
	hash := codexRequirementsDigest(data)
	raw, err := safepath.ReadFile(storage.Disk, ownerPath, math.MaxInt64-1)
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ELOOP) {
		return "", owner, err
	}
	if err != nil || json.Unmarshal(raw, &owner) != nil || !owner.matchesDeclaration(c.ID, hash, acceptUnassigned) ||
		hash != owner.SHA && hash != owner.PreviousSHA {
		return "", owner, errCodexUnverified
	}
	return hash, owner, nil
}

// Record both identities while Save still holds the old declaration. If the
// manifest write fails, the empty owner remains valid and a later assignment
// can replace the prospective ID. The next publication finalizes ownership.
func (c *Config) recordCodexIdentityAssignment(previous *Config) error {
	if !spaceenv.Native() || c.ID == "" || c.Agent != previous.Agent || !c.RequiresCodexRequirements() {
		return nil
	}
	state, err := readCodexProjection(c)
	if err != nil || state == nil || state.Declaration != "" {
		// Allocation or launch handles unavailable receipts.
		return nil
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
		// Allocation or launch can replace an unknown file later.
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
var readInstalledCodexTeamText = installedCodexPromptText
var observeCodexTeamText = ObservePromptText
var requireCodexTeamInstallation = func(c *Config) error {
	return requireCodexTeamInstallationAt(boxskills.Root, c)
}

func requireCodexTeamInstallationAt(root string, c *Config) error {
	installed, err := loadPromptText(root, c)
	if err != nil {
		return err
	}
	if installed == nil {
		return promptTextDamaged(c)
	}
	return nil
}

// CodexImageRegistry opens the controller-owned image and runtime catalog registry.
func CodexImageRegistry() (modelcatalog.Registry, error) {
	root, err := codexRegistryRoot()
	return modelcatalog.Registry{Root: root}, err
}

func prepareCodexProjection(c *Config, opts *container.RunOptions, models *modelcatalog.PreparedModels, notice io.Writer) error {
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
	if err := ValidateCodexRequirementsDeclaration(c); err != nil {
		return err
	}
	for _, mount := range opts.Mounts {
		if codexRequirementsPathOverlap(mount.Destination) {
			return errCodexRequirementsMasked
		}
	}
	if models == nil || !models.CodexRequirements {
		return ErrCodexRequirementsUnsupported
	}
	state := CodexProjection{Image: opts.Image, Platform: models.Platform, Declaration: c.ID}
	image, _, err := codexPreparedInputs(c, state, models)
	if err != nil {
		return err
	}
	base := *c
	base.Model, base.Effort = "", ""
	if err := writeCodexProjection(&base, state, image, nil, "", notice); err != nil {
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
	return matchingCodexProjection(c, image, id, false)
}

// Select the retained run independently of the generated file. Only a
// matching declaration and image/container receipt can select its catalog.
func selectCodexProjection(c *Config, image, id string, retainedRun bool) (*CodexProjection, error) {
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
	return state, nil
}

func matchingCodexProjection(c *Config, image, id string, retainedRun bool) (*CodexProjection, error) {
	state, err := selectCodexProjection(c, image, id, retainedRun)
	if err != nil || state == nil {
		return nil, err
	}
	return verifyCodexPublication(c, state)
}

func verifyCodexPublication(c *Config, state *CodexProjection) (*CodexProjection, error) {
	storage, path, receipt, err := codexProjectionPaths(c)
	if err != nil {
		return nil, err
	}
	hash, _, err := verifiedCodexRequirements(c, storage, path, codexRequirementsOwnerPath(receipt), state.acceptUnassignedOwner)
	if err != nil {
		return nil, err
	}
	if hash == "" || hash != state.RequirementsSHA {
		return nil, nil
	}
	return state, nil
}

func retainedCodexTeamRun(c *Config, details *container.Details) bool {
	return details.ID != "" && details.ImageID != "" && details.Name == c.Name &&
		details.MountsObserved && details.Labels[LabelPromptText] != "" &&
		details.Labels[LabelSpace] == c.Space && details.Labels[LabelAgentbox] == c.Name &&
		details.Labels[LabelAgent] == c.Agent
}

// RefreshCodexTeam republishes after the managed launch selects the private
// prompt. A retained legacy run never selects a new prompt.
func RefreshCodexTeam(c *Config, details *container.Details, notice io.Writer) error {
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
	state, err := selectCodexProjection(c, details.ImageID, details.ID, retainedCodexTeamRun(c, details))
	if err != nil || state == nil || state.Declaration != c.ID && !state.acceptUnassignedOwner {
		return c.CodexRequirementsVerificationError()
	}
	registry, err := CodexImageRegistry()
	if err != nil {
		return c.CodexRequirementsVerificationError()
	}
	return c.RepublishCodexProjection(*state, registry, notice)
}

// ObserveCodexTeam checks a known v1 container against the
// publication and the installed selection without writing either of them.
func ObserveCodexTeam(c *Config, details *container.Details) error {
	_, err := ReadCodexTeamProjection(c, details)
	return err
}

// ReadCodexTeamProjection also returns the verified model selection for
// the full inspection report.
func ReadCodexTeamProjection(c *Config, details *container.Details) (*CodexProjection, error) {
	state, err := selectCodexTeamProjection(c, details)
	if err != nil || state == nil {
		return nil, err
	}
	state, err = verifyCodexPublication(c, state)
	if err != nil || state == nil {
		return nil, c.CodexRequirementsVerificationError()
	}
	if err := verifyCodexTeamRequirements(c, *state); err != nil {
		return nil, err
	}
	return state, nil
}

func selectCodexTeamProjection(c *Config, details *container.Details) (*CodexProjection, error) {
	if details == nil || !details.MountsObserved || details.Env == nil || details.Labels[LabelPromptText] == "" ||
		agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) != agentprofile.ModelCodex {
		return nil, nil
	}
	c.ObserveChatLayout(details)
	if err := observeCodexTeamText(c, details); err != nil {
		return nil, err
	}
	if err := ValidateCodexRequirementsDeclaration(c); err != nil {
		return nil, err
	}
	if slices.Contains(details.Env, agentnpm.CodexRequirementsOccupied) || slices.Contains(details.Env, agentnpm.CodexRequirementsTooLarge) {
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
	state, err := selectCodexProjection(c, details.ImageID, details.ID, retainedCodexTeamRun(c, details))
	if err != nil || state == nil {
		return nil, c.CodexRequirementsVerificationError()
	}
	return state, nil
}

// ReadCodexUpdateProjection selects the installation for package maintenance.
// Generated bytes can be repaired at launch; the run, bind, prompt and image
// metadata still have to identify the installed catalog.
func ReadCodexUpdateProjection(c *Config, details *container.Details) (*CodexProjection, error) {
	if details == nil || details.ID == "" || details.ImageID == "" {
		return nil, c.CodexRequirementsVerificationError()
	}
	var state *CodexProjection
	var err error
	if details.Labels[LabelPromptText] != "" {
		state, err = selectCodexTeamProjection(c, details)
	} else {
		selected, selectErr := CodexProjectionMountSelected(c)
		if selectErr != nil {
			return nil, c.CodexRequirementsVerificationError()
		}
		if !selected {
			return nil, c.CodexRequirementsMountsError()
		}
		state, err = selectCodexProjection(c, details.ImageID, details.ID, false)
		if err != nil {
			return nil, c.CodexRequirementsVerificationError()
		}
		// Without a retained prompt witness, keep the old assignment proof
		// for a legacy declaration whose identity was first assigned.
		if state != nil && state.Declaration != c.ID {
			state, err = verifyCodexPublication(c, state)
			if err != nil {
				return nil, c.CodexRequirementsVerificationError()
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if state == nil {
		return nil, c.CodexRequirementsVerificationError()
	}
	if _, _, err := codexProjectionImage(c, *state); err != nil {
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

// RepublishCodexProjection renders the current declaration at managed launch
// against the selected image or the container's later verified installation.
func (c *Config) RepublishCodexProjection(state CodexProjection, registry modelcatalog.Registry, notice io.Writer) error {
	image, err := loadCodexProjectionImage(c, state, registry)
	if err != nil {
		return err
	}
	table := image.Codex
	unavailable := ""
	if state.RuntimeUpdate {
		if state.RuntimeVersion == "" && state.RuntimeTable != "" {
			state.RuntimeVersion = state.Version
		}
		table, err = state.readRuntimeCatalog(registry)
		if err != nil {
			return fmt.Errorf("%s: %w", codexUpdateRemedy(c), err)
		}
		if table == nil {
			unavailable = codexUpdateRemedy(c)
		}
	}
	state.publicationSeen = true
	return writeCodexProjection(c, state, image, table, unavailable, notice)
}

func (state CodexProjection) runtimeCatalog(registry modelcatalog.Registry) *modelcatalog.Catalog {
	table, _ := state.readRuntimeCatalog(registry)
	return table
}

func (state CodexProjection) readRuntimeCatalog(registry modelcatalog.Registry) (*modelcatalog.Catalog, error) {
	if state.RuntimeTable == "" {
		return nil, nil
	}
	version := state.RuntimeVersion
	if version == "" {
		version = state.Version
	}
	table, err := registry.LoadCodexTable(state.RuntimeTable)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if table.Platform != state.Platform || table.Version != version {
		return nil, nil
	}
	return table, nil
}

// CodexUpdateReason reports whether the selected installation catalog is
// currently unavailable, independent of the last published defaults.
func (c *Config) CodexUpdateReason(state CodexProjection, registry modelcatalog.Registry) string {
	if !state.RuntimeUpdate {
		return ""
	}
	if registry.Root == "" || state.runtimeCatalog(registry) == nil {
		return codexUpdateRemedy(c)
	}
	return ""
}

// CodexProjectionReason combines current capture availability with advice
// from the published request. Older receipts stored capture advice as the
// generated remedy string, including receipts with a nonempty version.
func (c *Config) CodexProjectionReason(state CodexProjection, registry modelcatalog.Registry) string {
	if update := c.CodexUpdateReason(state, registry); update != "" {
		return update
	}
	if state.RuntimeUpdate && state.Reason == codexUpdateRemedy(c) {
		return ""
	}
	if state.RequestedModel != c.Model || state.RequestedEffort != c.Effort || state.NativeOption != "" || agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) != agentprofile.ModelCodex {
		return ""
	}
	return state.Reason
}

// PublishCodexUpdate changes only the selected installation catalog. The
// published requirements and their ownership are applied at the next launch.
func (c *Config) PublishCodexUpdate(state CodexProjection, id string, table *modelcatalog.Catalog, registry modelcatalog.Registry) error {
	if _, err := loadCodexProjectionImage(c, state, registry); err != nil {
		return err
	}
	state.ContainerID, state.RuntimeUpdate = id, true
	state.RuntimeTable, state.RuntimeVersion = "", ""
	if table != nil {
		hash, err := registry.SaveCodexTable(table)
		if err != nil {
			return err
		}
		state.RuntimeTable, state.RuntimeVersion = hash, table.Version
	}
	return c.writeCodexSelection(state)
}

// RestoreCodexUpdate restores the receipt after a proven unchanged install.
func (c *Config) RestoreCodexUpdate(state CodexProjection) error {
	return c.writeCodexSelection(state)
}

func (c *Config) writeCodexSelection(state CodexProjection) error {
	storage, _, statePath, err := codexProjectionPaths(c)
	if err != nil {
		return err
	}
	if err := storage.Verify(c.Name, []string{agentnpm.CodexDataFolder}); err != nil {
		return dataStorageError(c, err)
	}
	return writeCodexProjectionReceipt(c, storage, statePath, state)
}

func writeCodexProjectionReceipt(c *Config, storage boxdata.Storage, statePath string, state CodexProjection) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := safepath.WriteFile(storage.Disk, statePath, data, 0o600); err != nil {
		return promptTextWriteError(c, filepath.Join(storage.Disk, statePath), err)
	}
	return nil
}

func codexProjectionImage(c *Config, state CodexProjection) (modelcatalog.Registry, *modelcatalog.ImageModels, error) {
	registry, err := CodexImageRegistry()
	if err != nil {
		return registry, nil, c.CodexRequirementsVerificationError()
	}
	image, err := loadCodexProjectionImage(c, state, registry)
	return registry, image, err
}

func loadCodexProjectionImage(c *Config, state CodexProjection, registry modelcatalog.Registry) (*modelcatalog.ImageModels, error) {
	if registry.Root == "" {
		return nil, c.CodexRequirementsVerificationError()
	}
	image, err := registry.CodexPublication(state.Image, state.Platform, state.RuntimeUpdate)
	if err != nil {
		return nil, c.CodexRequirementsVerificationError()
	}
	if image.CodexSystemRequirements == nil {
		return nil, ErrCodexRequirementsUnsupported
	}
	return image, nil
}

func codexUpdateRemedy(c *Config) string {
	return fmt.Sprintf("the installed Codex catalog is unavailable; on the host, run yoloctl agent update codex --agentbox %s --space %s", c.Name, c.Space)
}

// The shared allocation and managed-launch writer replaces an unverified
// occupant atomically, announcing it once even if later publication fails.
func writeCodexProjection(c *Config, state CodexProjection, image *modelcatalog.ImageModels, table *modelcatalog.Catalog, unavailable string, notice io.Writer) error {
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
	overwrite := errors.Is(err, errCodexUnverified)
	if err != nil && !overwrite {
		return err
	}
	if state.publicationSeen && previous != "" && previous != state.RequirementsSHA {
		// A failed final receipt write may leave the complete successor
		// linked to the preceding publication by the owner record.
		overwrite = state.RequirementsSHA == "" || owner.SHA != previous || owner.PreviousSHA != state.RequirementsSHA
	}
	adoptOwner := owner.Declaration != nil && *owner.Declaration != c.ID
	state.Declaration = c.ID
	state.RequirementsSHA = codexRequirementsDigest(requirements)
	if !overwrite && (adoptOwner || previous != state.RequirementsSHA) {
		err := publishCodexRequirements(c, storage, requirementsPath, ownerPath, previous, state.RequirementsSHA, requirements)
		if errors.Is(err, errCodexUnverified) {
			overwrite = true // A file appeared during exclusive creation.
		} else if err != nil {
			return err
		}
	}
	if overwrite {
		// Do not grant the old file an owner, even for byte-identical input.
		err := safepath.WriteFileOwned(storage.Disk, requirementsPath, requirements, 0o400, storage.UID, storage.GID)
		var committed *atomicfile.CommitError
		if notice != nil && (err == nil || errors.As(err, &committed)) {
			_, _ = fmt.Fprintf(notice, codexRequirementsOverwriteNotice+"\n", c.Name)
		}
		if err != nil {
			return promptTextWriteError(c, filepath.Join(storage.Disk, requirementsPath), err)
		}
		if err := writeCodexRequirementsOwner(c, storage, ownerPath, codexRequirementsOwner{Declaration: &c.ID, SHA: state.RequirementsSHA}); err != nil {
			return err
		}
	}
	return writeCodexProjectionReceipt(c, storage, statePath, state)
}

func renderCodexProjection(c *Config, state CodexProjection, image *modelcatalog.ImageModels, table *modelcatalog.Catalog, unavailable, team string) (CodexProjection, []byte, error) {
	base := []byte(*image.CodexSystemRequirements)
	state.Model, state.Effort, state.Reason = "", "", unavailable
	state.Version = ""
	state.RequestedModel, state.RequestedEffort = c.Model, c.Effort
	state.NativeOption = ""
	state.Request = modelcatalog.Resolution{}
	if table != nil {
		state.Version = table.Version
	} else if !state.RuntimeUpdate {
		state.Version = image.CodexVersion
	}
	if c.Model != "" || c.Effort != "" {
		state.Request = table.Resolve("Codex", c.Model, c.Effort)
		state.Model, state.Effort = state.Request.Model, state.Request.Effort
	}
	requirements, err := composeCodexRequirements(base, state.Model, state.Effort, team)
	if err != nil {
		return state, nil, errCodexRequirementsIncompatible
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

var createCodexRequirementsFile = safepath.CreateFileOwned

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
		publish = createCodexRequirementsFile
	}
	if err := publish(storage.Disk, requirementsPath, requirements, 0o400, storage.UID, storage.GID); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return errCodexUnverified
		}
		return promptTextWriteError(c, filepath.Join(storage.Disk, requirementsPath), err)
	}
	return nil
}

func writeCodexRequirementsOwner(c *Config, storage boxdata.Storage, path string, owner codexRequirementsOwner) error {
	raw, err := json.Marshal(owner)
	if err != nil {
		return err
	}
	if err := safepath.WriteFile(storage.Disk, path, raw, 0o600); err != nil {
		return promptTextWriteError(c, filepath.Join(storage.Disk, path), err)
	}
	return nil
}

// PrepareCodexAllocation publishes the selected image's requirements on the
// creation path only, reporting overwrites to the allocating command.
func (a LiveApplier) PrepareCodexAllocation(c *Config, opts *container.RunOptions, models *modelcatalog.PreparedModels) error {
	return prepareCodexProjection(c, opts, models, a.Notice)
}

// InstalledCodexCatalog reads the same verified installation selection used
// for publication and update, without rewriting the requirements or receipt.
func (c *Config) InstalledCodexCatalog(details *container.Details) (*modelcatalog.Catalog, error) {
	state, err := ReadCodexUpdateProjection(c, details)
	if err != nil {
		return nil, err
	}
	registry, image, err := codexProjectionImage(c, *state)
	if err != nil {
		return nil, err
	}
	if state.RuntimeUpdate {
		return state.runtimeCatalog(registry), nil
	}
	return image.Codex, nil
}
