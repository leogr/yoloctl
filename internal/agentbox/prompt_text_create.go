package agentbox

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// preparePromptTextCreation runs only in an admitted container creation, after
// retirement and option assembly and before the Codex requirements writer.
func (a LiveApplier) preparePromptTextCreation(ctx context.Context, c *Config, opts *container.RunOptions) (bool, error) {
	if !spaceenv.Native() {
		return false, nil
	}
	root := boxskills.Root
	if err := a.removeUnboundPromptText(ctx, c); err != nil {
		return false, err
	}
	if Mode(c) == "" {
		return false, nil
	}
	return installPromptText(root, c, opts, readEmbeddedPrompt)
}

func installPromptText(root string, c *Config, opts *container.RunOptions, readAsset func(string) ([]byte, error)) (installed bool, result error) {
	if err := layout.ValidateName("agentbox", c.Name); err != nil {
		return false, err
	}
	rel := filepath.Join(boxskills.PromptTextSet, c.Name)
	dir := filepath.Join(root, rel)
	inputs, inputErr := readPromptInputs(Mode(c), readAsset)
	if inputErr != nil {
		return false, promptTextWriteError(c, dir, inputErr)
	}
	mount := slices.IndexFunc(opts.Mounts, func(m container.Mount) bool {
		return m.Destination == boxskills.Prompt && m.Source == boxskills.PromptSource(root, c.Name) && m.ReadOnly
	})
	if mount < 0 {
		return false, promptTextDamaged(c)
	}
	uid, gid := os.Geteuid(), os.Getegid()
	if err := safepath.PrivateDirectory(root, boxskills.PromptTextSet, uid, gid); err != nil {
		return false, promptTextWriteError(c, dir, err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return false, promptTextWriteError(c, dir, err)
	}
	defer func() {
		if !installed {
			if err := removeBoxPromptText(root, c.Name); err != nil {
				result = errors.Join(result, promptTextWriteError(c, dir, err))
			}
		}
	}()

	p := promptTextInstallation{root: root, rel: rel, record: promptTextRecordFor(c, inputs), inputs: inputs}
	body, err := renderPrompt(inputs, c)
	if err != nil {
		return false, err
	}
	p.record.selectRole(c, body)
	if err := p.installDirectoriesAndInputs(readAsset); err != nil {
		return false, promptTextWriteError(c, dir, err)
	}
	if err := p.writeFile(p.guestRel(boxskills.PromptLeaf), body, 0o644); err != nil {
		return false, promptTextWriteError(c, dir, err)
	}
	if _, err := p.prepareLaunch(c, c.Workdir.ContainerPath()); err != nil {
		return false, promptTextWriteError(c, dir, err)
	}
	opts.Labels[LabelPromptText] = p.record.Mode + ":" + p.record.Version
	return true, nil
}

func (p *promptTextInstallation) installDirectoriesAndInputs(readAsset func(string) ([]byte, error)) error {
	sourceHook, guestHook := promptTextHook(agentprofile.BuiltinTeamAdapter(p.record.Adapter))
	dirs := []string{filepath.Join(p.rel, boxskills.PromptSet), p.guestRel("")}
	if parent := filepath.Dir(guestHook); parent != "." {
		dirs = append(dirs, p.guestRel(parent))
	}
	for _, rel := range dirs {
		dir := filepath.Join(p.root, rel)
		if err := makePromptDirectory(dir); err != nil {
			return err
		}
	}
	for index, name := range promptSources(p.record.Mode) {
		if err := p.writeFile(filepath.Join(p.rel, name), p.inputs.files[index], 0o600); err != nil {
			return err
		}
	}
	if sourceHook != "" {
		body, err := readAsset("hooks/" + sourceHook)
		if err != nil {
			return err
		}
		if len(body) == 0 {
			return errors.New("empty embedded team hook")
		}
		if err := p.writeFile(filepath.Join(p.rel, promptTextHookFile), body, 0o600); err != nil {
			return err
		}
		p.hook = body
	}
	if err := p.writeRecord(); err != nil {
		return err
	}
	return syncPromptTextDirectory(filepath.Join(p.root, boxskills.PromptTextSet))
}

func makePromptDirectory(dir string) error {
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	f, err := openPromptDirectory(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	// The controller's umask would otherwise hide the mount from the agent.
	if err := f.Chmod(0o755); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return syncPromptTextDirectory(filepath.Dir(dir))
}

// RemoveBoxPromptText retires the controller-owned namespace for a box after
// the lifecycle caller has retired its container, including --keep-manifest.
func RemoveBoxPromptText(box string) error { return removeBoxPromptText(boxskills.Root, box) }

func removeBoxPromptText(root, box string) error {
	if err := layout.ValidateName("agentbox", box); err != nil {
		return err
	}
	if err := safepath.VerifyPrivateDirectory(root, boxskills.PromptTextSet, os.Geteuid(), os.Getegid()); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	parent := filepath.Join(root, boxskills.PromptTextSet)
	// The parent is owned by the controller. RemoveAll does not follow a
	// replaced symlink, including in an already damaged publication.
	if err := os.RemoveAll(filepath.Join(parent, box)); err != nil {
		return err
	}
	return syncPromptTextDirectory(parent)
}

func syncPromptTextDirectory(dir string) error {
	f, err := openPromptDirectory(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return f.Sync()
}

// A retained source is retired only after a successful native inventory shows
// it is unbound. This also handles a prior failed/lost create and the case
// where the new declaration no longer asks for a team installation.
func (a LiveApplier) removeUnboundPromptText(ctx context.Context, c *Config) error {
	dir := filepath.Join(boxskills.Root, boxskills.PromptTextSet, c.Name)
	if err := layout.ValidateName("agentbox", c.Name); err != nil {
		return err
	}
	if _, err := os.Lstat(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return promptTextWriteError(c, dir, err)
	}
	entries, err := a.Client.NativeMountInventory(ctx)
	if err != nil {
		return promptTextWriteError(c, dir, err)
	}
	for _, entry := range entries {
		for _, mount := range entry.Mounts {
			if filepath.IsAbs(mount.Source) && (pathWithin(mount.Source, dir) || pathWithin(dir, mount.Source)) {
				return &SkillMountChange{Box: c.Name, Space: c.Space}
			}
		}
	}
	if err := RemoveBoxPromptText(c.Name); err != nil {
		return promptTextWriteError(c, dir, err)
	}
	return nil
}

func discardUnsubmittedPromptText(c *Config) {
	if err := RemoveBoxPromptText(c.Name); err != nil {
		nativeCreateCleanupNotice(fmt.Errorf("remove startup instructions for box %s: %w", c.Name, err))
	}
}

// A failed engine call may have left a live or retained bind. Leave its
// publication intact unless a successful inventory proves it is unbound.
func (a LiveApplier) retireFailedPromptTextCreation(ctx context.Context, c *Config) {
	var retained *SkillMountChange
	if err := a.removeUnboundPromptText(ctx, c); err != nil && !errors.As(err, &retained) {
		nativeCreateCleanupNotice(err)
	}
}
