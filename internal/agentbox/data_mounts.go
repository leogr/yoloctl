package agentbox

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// DataMount describes one selected folder and its declaration's origin.
type DataMount struct {
	Folder string `json:"folder"`
	Mode   string `json:"mode"`
	Origin string `json:"origin"`
	Target string `json:"target"`
}

// ResolveDataMounts uses the same feature set as policy. Each folder has one
// owner even when two declarations ask for the same bind mode.
func ResolveDataMounts(c *Config) ([]DataMount, error) {
	return resolveDataMounts(c, spaceenv.Native())
}

func resolveDataMounts(c *Config, native bool) ([]DataMount, error) {
	byName := map[string]DataMount{}
	add := func(d boxdata.Declarations, origin string) error {
		if err := d.Validate(); err != nil {
			return fmt.Errorf("%s: %w", origin, err)
		}
		for _, folder := range slices.Sorted(maps.Keys(d)) {
			if other, exists := byName[folder]; exists {
				return fmt.Errorf("data_mounts.%s is declared by %s and %s; remove or rename that entry in one declaration", folder, other.Origin, origin)
			}
			byName[folder] = DataMount{Folder: folder, Mode: d[folder], Origin: origin, Target: path.Join(layout.BoxDataGuestRoot, folder)}
		}
		return nil
	}
	if err := add(c.DataMounts, fmt.Sprintf("box %q", c.Name)); err != nil {
		return nil, err
	}
	for _, name := range effectiveFeatures(c) {
		f, err := features.LookupForBox(name)
		if err != nil {
			return nil, err
		}
		if err := add(f.DataMounts, fmt.Sprintf("feature %q", name)); err != nil {
			return nil, err
		}
	}
	if _, declared := byName[agentnpm.CodexDataFolder]; native && !declared && canBindCodexProjection(c) {
		folder := agentnpm.CodexDataFolder
		byName[folder] = DataMount{Folder: folder, Mode: boxdata.ReadOnly, Origin: codexProjectionOrigin, Target: path.Join(layout.BoxDataGuestRoot, folder)}
	}
	var result []DataMount
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		result = append(result, byName[name])
	}
	return result, nil
}

func checkDataMountTarget(target string) error {
	if target != "" && chatTargetsOverlap(path.Clean(target), layout.BoxDataGuestRoot) {
		return fmt.Errorf("mount target %s overlaps the box data root %s; move or remove the overlapping mount before creating or recreating the box", target, layout.BoxDataGuestRoot)
	}
	return nil
}

// ValidateDataMountDeclaration has no filesystem effects. Reading an older
// declaration stays possible so its box can be stopped or destroyed.
func ValidateDataMountDeclaration(c *Config) error {
	_, err := validatedDataMounts(c)
	return err
}

func validatedDataMounts(c *Config) ([]DataMount, error) {
	if err := ValidateCodexRequirementsDeclaration(c); err != nil {
		return nil, err
	}
	return validatedDataMountsForFolders(c)
}

func validatedDataMountsForFolders(c *Config) ([]DataMount, error) {
	resolved, err := ResolveDataMounts(c)
	if err != nil || len(resolved) == 0 {
		return resolved, err
	}
	if err := checkDataMountTarget(c.Workdir.ContainerPath()); err != nil {
		return nil, err
	}
	for _, m := range c.Mounts {
		if err := checkDataMountTarget(m.Target); err != nil {
			return nil, err
		}
	}
	return resolved, nil
}

// ValidateCodexRequirementsDeclaration checks the proposed settings. Raw
// decoding and mount inspection also serve boxes with older declarations.
func ValidateCodexRequirementsDeclaration(c *Config) error {
	if !c.RequiresCodexRequirements() {
		return nil
	}
	if _, declared := c.DataMounts[agentnpm.CodexDataFolder]; declared {
		return errCodexRequirementsExplicitMount
	}
	for _, name := range effectiveFeatures(c) {
		feature, err := features.LookupForBox(name)
		if err != nil {
			// Feature resolution has its own existing validation path.
			continue
		}
		if _, declared := feature.DataMounts[agentnpm.CodexDataFolder]; declared {
			return errCodexRequirementsExplicitMount
		}
	}
	if codexRequirementsPathOverlap(c.Workdir.ContainerPath()) {
		return errCodexRequirementsMasked
	}
	for _, mount := range c.Mounts {
		if codexRequirementsPathOverlap(mount.Target) {
			return errCodexRequirementsMasked
		}
	}
	return nil
}

func isBoxDataBind(m container.DetailMount) bool {
	native := spaceenv.Current()
	return native != nil && pathWithin(path.Clean(m.Destination), layout.BoxDataGuestRoot) &&
		pathWithin(filepath.Clean(m.Source), filepath.Join(native.DiskMount, layout.BoxDataRoot))
}

func dataMountsForDisk(box, disk string, resolved []DataMount) ([]Mount, error) {
	var mounts []Mount
	for _, m := range resolved {
		rel, err := layout.BoxDataLeafRelative(box, m.Folder)
		if err != nil {
			return nil, err
		}
		mounts = append(mounts, Mount{Source: filepath.Join(disk, rel), Target: m.Target, ReadOnly: m.Mode == boxdata.ReadOnly})
	}
	return mounts, nil
}

func dataMountFolders(resolved []DataMount) []string {
	folders := make([]string, 0, len(resolved))
	for _, mount := range resolved {
		folders = append(folders, mount.Folder)
	}
	return folders
}

func dataStorage(c *Config) (boxdata.Storage, error) {
	native := spaceenv.Current()
	if native == nil {
		return boxdata.Storage{}, errors.New("box data mounts require the native space controller")
	}
	if err := spaceenv.RequireSpace(c.Space); err != nil {
		return boxdata.Storage{}, err
	}
	return boxdata.Storage{Disk: native.DiskMount, UID: native.UID, GID: native.GID}, nil
}

func dataStorageError(c *Config, err error) error {
	if errors.Is(err, boxdata.ErrLeafMode) {
		return fmt.Errorf("box %s data storage: %w; run yoloctl box recreate %s --space %s to restore the private mode", c.Name, err, c.Name, c.Space)
	}
	return fmt.Errorf("box %s data storage: %w; restore the space's verified native data disk and its box data directories before retrying", c.Name, err)
}

func (a LiveApplier) addDataMountRunOptions(ctx context.Context, c *Config, opts *container.RunOptions) error {
	resolved, err := ResolveDataMounts(c)
	if err != nil || len(resolved) == 0 {
		return err
	}
	for _, mount := range opts.Mounts {
		if err := checkDataMountTarget(mount.Destination); err != nil {
			return err
		}
	}
	if a.VerifyStorage == nil {
		return dataStorageError(c, errors.New("native data disk verification unavailable"))
	}
	if err := a.VerifyStorage(ctx); err != nil {
		return dataStorageError(c, err)
	}
	storage, err := dataStorage(c)
	if err != nil {
		return err
	}
	mounts, err := dataMountsForDisk(c.Name, storage.Disk, resolved)
	if err != nil {
		return err
	}
	if err := storage.Ensure(c.Name, dataMountFolders(resolved)); err != nil {
		return dataStorageError(c, err)
	}
	for _, m := range mounts {
		opts.Mounts = append(opts.Mounts, container.Mount{Source: m.Source, Destination: m.Target, ReadOnly: m.ReadOnly, NonRecursive: true})
	}
	return nil
}

func dataMountRecreateReason(c *Config, actual []Mount) string {
	resolved, err := ResolveDataMounts(c)
	if err != nil {
		return err.Error()
	}
	if len(actual) == 0 && len(resolved) == 0 {
		return ""
	}
	storage, err := dataStorage(c)
	if err != nil {
		return err.Error()
	}
	want, err := dataMountsForDisk(c.Name, storage.Disk, resolved)
	if err != nil {
		return err.Error()
	}
	return strings.Replace(extraMountsRecreateReason(want, actual), "extra mount", "box data mount", 1)
}

// Chat commands verify only their own mounted paths. The lifecycle may be
// replacing a container precisely because its other data binds changed.
func verifyChatDataMountRuntime(c *Config, details *container.Details) error {
	storage, err := dataStorage(c)
	if err != nil {
		return err
	}
	selected := []DataMount{
		{Folder: managedchat.MemberDataFolder, Target: managedchat.MemberDataMount, Mode: boxdata.ReadOnly},
		{Folder: managedchat.ClientDataFolder, Target: managedchat.ClientDataMount, Mode: boxdata.ReadWrite},
	}
	want, err := dataMountsForDisk(c.Name, storage.Disk, selected)
	if err != nil {
		return err
	}
	var actual []Mount
	for _, m := range details.Mounts {
		target := path.Clean(m.Destination)
		if target == managedchat.MemberDataMount || target == managedchat.ClientDataMount {
			actual = append(actual, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
		} else if chatTargetsOverlap(target, managedchat.MemberDataMount) || chatTargetsOverlap(target, managedchat.ClientDataMount) {
			return errors.New("runtime mount overlaps managed chat data")
		}
	}
	if reason := extraMountsRecreateReason(want, actual); reason != "" {
		if c.FixedChatInstalled() {
			return errors.New(chatMountChange(c))
		}
		return errors.New("managed chat data bindings changed; explicit box recreate required")
	}
	if err := storage.Verify(c.Name, dataMountFolders(selected)); err != nil {
		return dataStorageError(c, err)
	}
	return nil
}

// VerifyDataMountRuntime checks retained binds against the current declaration
// and verifies the native leaves before a stopped container can reuse them.
func VerifyDataMountRuntime(c *Config, details *container.Details) error {
	if details == nil {
		return errors.New("box data mounts require a verified container inspection")
	}
	c.ObserveChatLayout(details)
	selected, err := ResolveDataMounts(c)
	if err != nil {
		return err
	}
	var actual []Mount
	for _, m := range details.Mounts {
		if isBoxDataBind(m) || len(selected) != 0 && pathWithin(path.Clean(m.Destination), layout.BoxDataGuestRoot) {
			actual = append(actual, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
		}
	}
	codexOwnershipChanged := codexRequirementsOwnershipChanged(c, details.Labels, details.Env)
	if reason := dataMountRecreateReason(c, actual); reason != "" {
		if agentprofile.ModelAdapterFor(agentprofile.AdapterOf(c.Agent)) == agentprofile.ModelCodex &&
			(slices.Contains(details.Env, codexProjectionEnabled) || codexOwnershipChanged) {
			return c.CodexRequirementsMountsError()
		}
		return fmt.Errorf("%s; run yoloctl box recreate %s --space %s", reason, c.Name, c.Space)
	}
	if codexOwnershipChanged {
		return c.CodexRequirementsMountsError()
	}
	if len(actual) == 0 {
		return nil
	}
	storage, err := dataStorage(c)
	if err != nil {
		return err
	}
	folders := make([]string, 0, len(actual))
	for _, m := range actual {
		folders = append(folders, path.Base(m.Target))
	}
	if err := storage.Verify(c.Name, folders); err != nil {
		return dataStorageError(c, err)
	}
	return nil
}

// CheckBoxDataRemoval refuses, before destroy changes anything, for the damaged
// data folders that RemoveBoxData refuses after the container is gone.
func (a LiveApplier) CheckBoxDataRemoval(space, name string) error {
	if !spaceenv.Native() {
		return nil
	}
	c := &Config{Space: space, Name: name}
	storage, err := dataStorage(c)
	if err != nil {
		return err
	}
	if err := storage.CheckRemove(name); err != nil {
		return dataStorageError(c, err)
	}
	return nil
}

// RemoveBoxData runs after authoritative container removal, including when
// destroy retains the declaration. Recreate and cache clear never call it.
func (a LiveApplier) RemoveBoxData(ctx context.Context, space, name string) error {
	if !spaceenv.Native() {
		return nil
	}
	c := &Config{Space: space, Name: name}
	storage, err := dataStorage(c)
	if err != nil {
		return err
	}
	if a.VerifyStorage == nil {
		return dataStorageError(c, errors.New("native data disk verification unavailable"))
	}
	if err := a.VerifyStorage(ctx); err != nil {
		return dataStorageError(c, err)
	}
	if err := storage.Remove(name); err != nil {
		return dataStorageError(c, err)
	}
	if err := nativeChatProjectionStore(c).RemoveParticipantFoldersClaim(name); err != nil {
		return dataStorageError(c, err)
	}
	return releaseCodexProjection(c)
}

// UpgradeCodexMaskingTarget identifies the retained mount for the corrective
// upgrade edit. Other declaration errors have their own repair.
func UpgradeCodexMaskingTarget(c *Config, cause error) string {
	if c == nil || !errors.Is(cause, errCodexRequirementsMasked) {
		return ""
	}
	if target := c.Workdir.ContainerPath(); codexRequirementsPathOverlap(target) {
		return target
	}
	for _, mount := range c.Mounts {
		if codexRequirementsPathOverlap(mount.Target) {
			return mount.Target
		}
	}
	return ""
}
