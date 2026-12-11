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
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

const (
	codexProjectionStateSuffix = ".codex-model-resolution.json"
	codexProjectionOrigin      = "managed Codex"
)

func canBindCodexProjection(c *Config) bool {
	if agentprofile.ModelAdapterFor(c.Agent) != agentprofile.ModelCodex || codexProjectionMountOverlap(c.Workdir.ContainerPath()) {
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
	return checkDataMountTarget(target) != nil || target != "" && chatTargetsOverlap(path.Clean(target), agentnpm.CodexRequirementsPath)
}

func CodexProjectionMountSelected(c *Config) (bool, error) {
	mounts, err := resolveDataMounts(c, true)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(mounts, func(m DataMount) bool { return m.Origin == codexProjectionOrigin }), nil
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
	Declaration string `json:"declaration"`
	SHA         string `json:"sha256"`
	PreviousSHA string `json:"previous_sha256,omitempty"`
}

var ErrCodexRequirementsOccupied = errors.New("retained Codex requirements cannot be verified as controller-generated")

func (c *Config) CodexRequirementsOccupiedRemedy() string {
	requirements := path.Join(layout.BoxDataGuestRoot, agentnpm.CodexDataFolder, agentnpm.CodexRequirementsFile)
	return fmt.Sprintf("Recreate with data_mounts.%s set to rw so you can move %s aside. Then remove that declaration and run yoloctl box recreate %s --space %s again",
		agentnpm.CodexDataFolder, requirements, c.Name, c.Space)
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
	data, err := safepath.ReadFile(storage.Disk, path, modelcatalog.ImageMetadataLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", ErrCodexRequirementsOccupied
	}
	hash := codexRequirementsDigest(data)
	raw, err := safepath.ReadFile(storage.Disk, ownerPath, modelcatalog.ImageMetadataLimit)
	var owner codexRequirementsOwner
	if err != nil || json.Unmarshal(raw, &owner) != nil || owner.Declaration != c.ID ||
		hash != owner.SHA && hash != owner.PreviousSHA {
		return "", ErrCodexRequirementsOccupied
	}
	return hash, nil
}

var codexRegistryRoot = layout.CacheRoot

func codexImageRegistry() (modelcatalog.Registry, error) {
	root, err := codexRegistryRoot()
	return modelcatalog.Registry{Root: root}, err
}

func prepareCodexProjection(c *Config, opts *container.RunOptions, models *modelcatalog.PreparedModels) error {
	if !spaceenv.Native() || agentprofile.ModelAdapterFor(c.Agent) != agentprofile.ModelCodex && (models == nil || !models.CodexRequirements) {
		return nil
	}
	opts.Env = slices.DeleteFunc(opts.Env, func(entry string) bool {
		return strings.HasPrefix(entry, agentnpm.CodexRequirementsEnv+"=")
	})
	opts.Env = append(opts.Env, agentnpm.CodexRequirementsEnv+"=0")
	if agentprofile.ModelAdapterFor(c.Agent) != agentprofile.ModelCodex {
		return releaseCodexProjection(c)
	}
	for _, mount := range opts.Mounts {
		if mount.Destination != "" && chatTargetsOverlap(path.Clean(mount.Destination), agentnpm.CodexRequirementsPath) {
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
		return removeCodexProjection(c)
	}
	inputs := models.CodexInputs
	if inputs == nil {
		opts.Env[len(opts.Env)-1] = agentnpm.CodexRequirementsTooLarge
		return removeCodexProjection(c)
	}
	baseline := &modelcatalog.ImageModels{
		CodexVersion: models.CodexVersion, CodexSystemRequirements: &inputs.SystemRequirements,
	}
	state := CodexProjection{Image: opts.Image, Platform: models.Platform, Declaration: c.ID}
	if err := writeCodexProjection(c, state, baseline, inputs.Catalog, ""); err != nil {
		if errors.Is(err, ErrCodexRequirementsOccupied) {
			opts.Env[len(opts.Env)-1] = agentnpm.CodexRequirementsOccupied
			return releaseCodexProjection(c)
		}
		return err
	}
	opts.Env[len(opts.Env)-1] = agentnpm.CodexRequirementsEnv + "=1"
	return nil
}

func ReadCodexProjection(c *Config) (*CodexProjection, error) {
	if c == nil || agentprofile.ModelAdapterFor(c.Agent) != agentprofile.ModelCodex || !spaceenv.Native() {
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
	if state.Declaration != c.ID {
		return nil, nil
	}
	return &state, nil
}

// ReadMatchingCodexProjection only reports a publication still backed by
// the requirements bytes and the container that was selected for it.
func ReadMatchingCodexProjection(c *Config, image, id string) (*CodexProjection, error) {
	state, err := ReadCodexProjection(c)
	if err != nil || state == nil {
		return nil, err
	}
	if state.Image != image || state.ContainerID != "" && state.ContainerID != id {
		return nil, nil
	}
	storage, path, _, err := codexProjectionPaths(c)
	if err != nil {
		return nil, err
	}
	raw, err := safepath.ReadFile(storage.Disk, path, modelcatalog.ImageMetadataLimit)
	if err != nil {
		return nil, err
	}
	if codexRequirementsDigest(raw) != state.RequirementsSHA {
		return nil, ErrCodexRequirementsOccupied
	}
	return state, nil
}

func (c *Config) refreshSavedCodexProjection() error {
	if agentprofile.ModelAdapterFor(c.Agent) != agentprofile.ModelCodex || !spaceenv.Native() {
		return nil
	}
	selected, err := CodexProjectionMountSelected(c)
	if err != nil {
		return err
	}
	if !selected {
		return releaseCodexProjection(c)
	}
	state, err := ReadCodexProjection(c)
	if err != nil || state == nil {
		return err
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
	registry, image, err := codexProjectionImage(state)
	if err != nil {
		return err
	}
	table := image.Codex
	unavailable := ""
	if state.RuntimeUpdate {
		if state.RuntimeTable == "" {
			table, unavailable = nil, state.Reason
		} else {
			table, err = registry.LoadCodexTable(state.RuntimeTable)
			if err != nil || table.Platform != state.Platform || table.Version != state.Version {
				table = nil
				unavailable = codexUpdateRemedy(c)
			}
		}
	}
	return writeCodexProjection(c, state, image, table, unavailable)
}

// PublishCodexUpdate clears or replaces generated defaults for the run
// selected by maintenance. The caller verifies the exact run before writing.
func (c *Config) PublishCodexUpdate(state CodexProjection, id string, table *modelcatalog.Catalog) error {
	registry, image, err := codexProjectionImage(state)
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
	return writeCodexProjection(c, state, image, table, unavailable)
}

func codexProjectionImage(state CodexProjection) (modelcatalog.Registry, *modelcatalog.ImageModels, error) {
	registry, err := codexImageRegistry()
	if err != nil {
		return registry, nil, err
	}
	image, err := registry.Load(state.Image, state.Platform)
	if err != nil {
		return registry, nil, err
	}
	if image.CodexSystemRequirements == nil {
		return registry, nil, errors.New("the selected image has no managed Codex requirements")
	}
	return registry, image, nil
}

func codexUpdateRemedy(c *Config) string {
	return fmt.Sprintf("the installed Codex catalog is unavailable; run yoloctl agent update codex --agentbox %s --space %s", c.Name, c.Space)
}

func writeCodexProjection(c *Config, state CodexProjection, image *modelcatalog.ImageModels, table *modelcatalog.Catalog, unavailable string) error {
	storage, requirementsPath, statePath, err := codexProjectionPaths(c)
	if err != nil {
		return err
	}
	if err := storage.Verify(c.Name, []string{agentnpm.CodexDataFolder}); err != nil {
		return dataStorageError(c, err)
	}
	base := []byte(*image.CodexSystemRequirements)
	requirements := base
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
			rendered, renderErr := modelcatalog.CodexRequirements(base, model, c.Effort)
			if renderErr == nil {
				requirements = rendered
				state.Model, state.Effort = model, c.Effort
			}
			err = renderErr
		}
		if err != nil {
			state.Reason = err.Error()
		}
	}
	ownerPath := codexRequirementsOwnerPath(statePath)
	previous, err := ownedCodexRequirements(c, storage, requirementsPath, ownerPath)
	if err != nil {
		return fmt.Errorf("%w. %s", err, c.CodexRequirementsOccupiedRemedy())
	}
	state.RequirementsSHA = codexRequirementsDigest(requirements)
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	// Either the previous or the next complete file can be present if the
	// controller stops between writes. Persist the proof before publication.
	owner, err := json.Marshal(codexRequirementsOwner{Declaration: c.ID, SHA: state.RequirementsSHA, PreviousSHA: previous})
	if err != nil {
		return err
	}
	if err := safepath.WriteFile(storage.Disk, ownerPath, owner, 0o600); err != nil {
		return err
	}
	publish := safepath.WriteFileOwned
	if previous == "" {
		publish = safepath.CreateFileOwned
	}
	if err := publish(storage.Disk, requirementsPath, requirements, 0o400, storage.UID, storage.GID); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w. %s", ErrCodexRequirementsOccupied, c.CodexRequirementsOccupiedRemedy())
		}
		return fmt.Errorf("publish Codex requirements for %s: %w", c.Name, err)
	}
	return safepath.WriteFile(storage.Disk, statePath, data, 0o600)
}
