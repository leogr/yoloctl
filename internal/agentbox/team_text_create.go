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
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// prepareTeamTextCreation runs only in an admitted container creation, after
// retirement and option assembly and before the Codex requirements writer.
func (a LiveApplier) prepareTeamTextCreation(ctx context.Context, c *Config, opts *container.RunOptions) (bool, error) {
	if !spaceenv.Native() {
		return false, nil
	}
	root := boxskills.Root
	if err := a.removeUnboundTeamText(ctx, c); err != nil {
		return false, err
	}
	if !teamTextEligible(c) {
		return false, nil
	}
	chat := teamTextForChat(c, opts.Labels[managedchat.RoleLabel] == "member")
	return installTeamText(root, c, opts, chat, embeddedTeamText, embeddedTeamTextErr, readEmbeddedTeamText)
}

// teamTextForChat is shared by allocation and replacement preview.
func teamTextForChat(c *Config, enrolled bool) bool {
	return enrolled && slices.Contains(effectiveFeatures(c), "yolo.chat.skill")
}

// installTeamText expects the old container and publication to have been
// retired. It leaves no new files on a failed publication.
func installTeamText(root string, c *Config, opts *container.RunOptions, chat bool, inputs teamTextInputs, inputErr error, readAsset func(string) ([]byte, error)) (installed bool, result error) {
	if err := layout.ValidateName("agentbox", c.Name); err != nil {
		return false, err
	}
	rel := filepath.Join(boxskills.TeamTextSet, c.Name)
	dir := filepath.Join(root, rel)
	if inputErr != nil {
		return false, teamTextWriteError(c, dir, inputErr)
	}
	mount := slices.IndexFunc(opts.Mounts, func(m container.Mount) bool {
		return m.Destination == boxskills.Prompt && m.Source == filepath.Join(root, boxskills.PromptSet) && m.ReadOnly
	})
	if mount < 0 {
		return false, teamTextDamaged(c)
	}
	uid, gid := os.Geteuid(), os.Getegid()
	if err := safepath.PrivateDirectory(root, boxskills.TeamTextSet, uid, gid); err != nil {
		return false, teamTextWriteError(c, dir, err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return false, teamTextWriteError(c, dir, err)
	}
	defer func() {
		if !installed {
			if err := removeBoxTeamText(root, c.Name); err != nil {
				result = errors.Join(result, teamTextWriteError(c, dir, err))
			}
		}
	}()

	p := teamTextInstallation{root: root, rel: rel, record: teamTextRecordFor(c, inputs.version()), inputs: inputs}
	p.record.Chat = chat
	if err := p.installDirectoriesAndInputs(readAsset); err != nil {
		return false, teamTextWriteError(c, dir, err)
	}
	if _, err := p.publish(c, c.Workdir.ContainerPath()); err != nil {
		return false, teamTextWriteError(c, dir, err)
	}
	opts.Mounts[mount].Source = boxskills.TeamPromptSource(root, c.Name)
	opts.Labels[LabelTeamText] = p.record.Version
	return true, nil
}

func (p *teamTextInstallation) installDirectoriesAndInputs(readAsset func(string) ([]byte, error)) error {
	sourceHook, guestHook := teamTextHook(agentprofile.BuiltinTeamAdapter(p.record.Agent))
	dirs := []string{filepath.Join(p.rel, boxskills.PromptSet), p.guestRel("")}
	if parent := filepath.Dir(guestHook); parent != "." {
		dirs = append(dirs, p.guestRel(parent))
	}
	for _, rel := range dirs {
		dir := filepath.Join(p.root, rel)
		if err := makeTeamPromptDirectory(dir); err != nil {
			return err
		}
	}
	for index, name := range teamTextSources {
		if err := p.writeFile(filepath.Join(p.rel, name), p.inputs[index], 0o600); err != nil {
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
		if err := p.writeFile(filepath.Join(p.rel, teamTextHookFile), body, 0o600); err != nil {
			return err
		}
		p.hook = body
	}
	// The metadata and first selection already precede container creation.
	// An opted-out installation still needs its version and owner record.
	if err := p.writeRecord(); err != nil {
		return err
	}
	return syncTeamTextDirectory(filepath.Join(p.root, boxskills.TeamTextSet))
}

func makeTeamPromptDirectory(dir string) error {
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	f, err := openTeamPromptDirectory(dir)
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
	return syncTeamTextDirectory(filepath.Dir(dir))
}

// RemoveBoxTeamText retires the controller-owned namespace for a box after
// the lifecycle caller has retired its container, including --keep-manifest.
func RemoveBoxTeamText(box string) error { return removeBoxTeamText(boxskills.Root, box) }

func removeBoxTeamText(root, box string) error {
	if err := layout.ValidateName("agentbox", box); err != nil {
		return err
	}
	if err := safepath.VerifyPrivateDirectory(root, boxskills.TeamTextSet, os.Geteuid(), os.Getegid()); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	parent := filepath.Join(root, boxskills.TeamTextSet)
	// The parent is owned by the controller. RemoveAll does not follow a
	// replaced symlink, including in an already damaged publication.
	if err := os.RemoveAll(filepath.Join(parent, box)); err != nil {
		return err
	}
	return syncTeamTextDirectory(parent)
}

func syncTeamTextDirectory(dir string) error {
	f, err := openTeamPromptDirectory(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return f.Sync()
}

// A retained source is retired only after a successful native inventory shows
// it is unbound. This also handles a prior failed/lost create and the case
// where the new declaration no longer asks for a team installation.
func (a LiveApplier) removeUnboundTeamText(ctx context.Context, c *Config) error {
	dir := filepath.Join(boxskills.Root, boxskills.TeamTextSet, c.Name)
	if err := layout.ValidateName("agentbox", c.Name); err != nil {
		return err
	}
	if _, err := os.Lstat(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return teamTextWriteError(c, dir, err)
	}
	entries, err := a.Client.NativeMountInventory(ctx)
	if err != nil {
		return teamTextWriteError(c, dir, err)
	}
	for _, entry := range entries {
		for _, mount := range entry.Mounts {
			if filepath.IsAbs(mount.Source) && (pathWithin(mount.Source, dir) || pathWithin(dir, mount.Source)) {
				return &SkillMountChange{Box: c.Name, Space: c.Space}
			}
		}
	}
	if err := RemoveBoxTeamText(c.Name); err != nil {
		return teamTextWriteError(c, dir, err)
	}
	return nil
}

func discardUnsubmittedTeamText(c *Config) {
	if err := RemoveBoxTeamText(c.Name); err != nil {
		nativeCreateCleanupNotice(fmt.Errorf("remove startup instructions for box %s: %w", c.Name, err))
	}
}

// A failed engine call may have left a live or retained bind. Leave its
// publication intact unless a successful inventory proves it is unbound.
func (a LiveApplier) retireFailedTeamTextCreation(ctx context.Context, c *Config) {
	var retained *SkillMountChange
	if err := a.removeUnboundTeamText(ctx, c); err != nil && !errors.As(err, &retained) {
		nativeCreateCleanupNotice(err)
	}
}
