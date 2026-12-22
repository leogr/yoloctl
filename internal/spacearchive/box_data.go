package spacearchive

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

func writeBoxData(ctx context.Context, tw *tar.Writer, disk string, boot *spaceconfig.Bootstrap, boxes map[string][]byte) error {
	err := safepath.VerifyPrivateDirectory(disk, layout.BoxDataRoot, os.Geteuid(), os.Getegid())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	storage := boxdata.Storage{Disk: disk, UID: boot.UID, GID: boot.GID}
	return writeTreeWithPolicy(ctx, tw, filepath.Join(disk, layout.BoxDataRoot), layout.BoxDataRoot, treeWritePolicy{
		preserveTimes:  true,
		allowHardlinks: true,
		skip: func(rel string, info os.FileInfo) bool {
			if strings.Count(rel, "/") >= 2 && info.Mode()&os.ModeSocket != 0 {
				return true
			}
			box, file, _ := strings.Cut(rel, "/")
			if !info.Mode().IsRegular() || file != path.Join(agentnpm.CodexDataFolder, agentnpm.CodexRequirementsFile) {
				return false
			}
			cfg, err := agentbox.ParseManifest(boxes[box])
			return err == nil && cfg.Name == box && cfg.Space == boot.Name &&
				agentbox.GeneratedCodexRequirements(disk, filepath.Join(disk, "config"), cfg)
		},
		rewriteLink: boxDataArchiveLink(disk),
		check: func(h *tar.Header) error {
			parts := strings.Split(h.Name, "/")
			if len(parts) == 3 && h.Typeflag == tar.TypeDir {
				// The archived leaf represents a private destination boundary.
				// Ownership is still checked below against the actual source.
				h.Mode = 0700
			}
			if err := validateBoxDataEntry(h, boxes); err != nil {
				return err
			}
			switch len(parts) {
			case 2:
				return safepath.VerifyPrivateDirectory(disk, filepath.FromSlash(h.Name), os.Geteuid(), os.Getegid())
			case 3:
				err := storage.Verify(parts[1], []string{parts[2]})
				if !errors.Is(err, boxdata.ErrLeafMode) {
					return err
				}
			}
			return nil
		},
	})
}

// boxDataArchiveLink makes an absolute link into its own folder relative. Any
// other target is kept as it is and never followed.
func boxDataArchiveLink(disk string) func(string, string) (string, error) {
	return func(rel, target string) (string, error) {
		if !path.IsAbs(target) {
			return target, nil
		}
		parts := strings.SplitN(rel, "/", 3)
		if len(parts) != 3 || target != path.Clean(target) {
			return "", errors.New("absolute box data link must stay inside its folder")
		}
		bases := []string{
			path.Join(layout.BoxDataGuestRoot, parts[1]),
			filepath.Join(disk, layout.BoxDataRoot, parts[0], parts[1]),
		}
		for _, base := range bases {
			if target == base || strings.HasPrefix(target, base+"/") {
				within := path.Clean(strings.TrimPrefix(strings.TrimPrefix(target, base), "/"))
				return filepath.Rel(filepath.Dir(parts[2]), within)
			}
		}
		return target, nil
	}
}

func validateBoxDataEntry(h *tar.Header, boxes map[string][]byte) error {
	if h.Name != path.Clean(h.Name) || strings.ContainsAny(h.Name, "\\\x00") || h.Size < 0 || h.Size > MaxState {
		return errors.New("unsafe native box data path or size")
	}
	parts := strings.Split(h.Name, "/")
	if len(parts) < 2 || parts[0] != layout.BoxDataRoot {
		return errors.New("native data entry is outside the box-data section")
	}
	if err := layout.ValidateName("box", parts[1]); err != nil {
		return err
	}
	if _, ok := boxes[parts[1]]; !ok {
		return errors.New("native box data references an undeclared box")
	}
	if len(parts) >= 3 {
		if _, err := layout.BoxDataLeafRelative(parts[1], parts[2]); err != nil {
			return err
		}
	}
	if len(parts) <= 3 {
		if h.Typeflag != tar.TypeDir || h.Mode&0777 != 0700 {
			return errors.New("native box data roots and leaves must be private directories")
		}
		return nil
	}
	switch h.Typeflag {
	case tar.TypeDir, tar.TypeReg:
		return nil
	case tar.TypeSymlink, tar.TypeLink:
		if h.Linkname == "" || strings.ContainsAny(h.Linkname, "\\\x00") {
			return errors.New("native box data link must stay inside its folder")
		}
		if path.IsAbs(h.Linkname) {
			if h.Typeflag == tar.TypeSymlink && h.Linkname == path.Clean(h.Linkname) {
				return nil // Retain the link itself; never follow its outside target.
			}
			return errors.New("native box data link must stay inside its folder")
		}
		target := h.Linkname
		if h.Typeflag == tar.TypeSymlink {
			// Leading parent steps are relative to the link's real parent.
			// A later parent step could instead follow an intermediate link.
			entered := false
			for _, step := range strings.Split(target, "/") {
				switch step {
				case "", ".":
				case "..":
					if entered {
						return fmt.Errorf("symbolic link %q has a parent step after a path component; rewrite it with leading parent steps that stay in its box data folder", h.Name)
					}
				default:
					entered = true
				}
			}
			target = path.Join(path.Dir(h.Name), target)
		}
		leaf := strings.Join(parts[:3], "/")
		target = path.Clean(target)
		if target == leaf || strings.HasPrefix(target, leaf+"/") {
			return nil
		}
		return errors.New("native box data link must stay inside its folder")
	default:
		return errors.New("unsupported native box data entry")
	}
}

func restoreBoxData(ctx context.Context, stage, disk, diskID string, b *controller.StoreBundle) ([]managedchat.Member, error) {
	src, dst := filepath.Join(stage, layout.BoxDataRoot), filepath.Join(disk, layout.BoxDataRoot)
	entries, err := os.ReadDir(src)
	if err != nil {
		return nil, err
	}
	original, err := archiveChatRoom(b.Chat)
	if err != nil {
		return nil, err
	}
	// The archive's own declarations prove which folder was the old server
	// box's. It goes to the restored room's private state, not box data.
	server := false
	if original != nil {
		if server, err = controller.ArchivedChatServer(original, b.Boxes); err != nil {
			return nil, err
		}
	}
	var migrated []managedchat.Member
	selected := map[string]bool{}
	retired := false
	for _, entry := range entries {
		box := entry.Name()
		if server && box == original.Server.Name {
			retired = true
			continue
		}
		selected[box] = true
		if original == nil {
			continue
		}
		cfg, err := agentbox.ParseManifest(b.Boxes[box])
		if errors.Is(err, agentbox.ErrSchemaOne) {
			return nil, ErrSchemaOne
		}
		if err != nil {
			return nil, err
		}
		root := filepath.Join(src, box)
		for _, member := range original.Members {
			if member.Revoked || member.Name != box || member.BoxID != cfg.ID {
				continue
			}
			projection, err := managedchat.StripImportedProjection(filepath.Join(root, managedchat.MemberDataFolder), original, member)
			if err != nil {
				return nil, err
			}
			if projection {
				// The archived room and private projection prove source ownership.
				// Destination catalogs do not decide whether archived data is reset.
				client := filepath.Join(root, managedchat.ClientDataFolder)
				if err := clearBoxDataImportLeaf(client); err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, err
				}
				migrated = append(migrated, member)
			}
		}
	}
	if retired {
		if err := restoreRetiredChatServerData(ctx, filepath.Join(src, original.Server.Name), disk, managedchat.ImportedID(diskID, original.ID)); err != nil {
			return nil, err
		}
	}
	if len(selected) == 0 {
		if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
			return migrated, nil
		} else if err != nil {
			return nil, err
		}
	}
	if err := safepath.PrivateDirectory(disk, layout.BoxDataRoot, os.Geteuid(), os.Getegid()); err != nil {
		return nil, err
	}
	existing, err := os.ReadDir(dst)
	if err != nil {
		return nil, err
	}
	for _, entry := range existing {
		if !selected[entry.Name()] || !entry.IsDir() {
			return nil, errors.New("destination contains unrelated native box data")
		}
	}
	for _, entry := range entries {
		name := entry.Name()
		if !selected[name] {
			continue
		}
		from, to := filepath.Join(src, name), filepath.Join(dst, name)
		if _, err := os.Lstat(to); errors.Is(err, os.ErrNotExist) {
			if err := os.Rename(from, to); err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		} else {
			skip := boxDataProjectionDigestExclusion(migrated, name)
			a, err := dataDigest(ctx, from, skip)
			if err != nil {
				return nil, err
			}
			b, err := dataDigest(ctx, to, skip)
			if err != nil {
				return nil, err
			}
			if a != b {
				return nil, errors.New("partial native box-data import differs; destination retained for inspection")
			}
		}
	}
	if err := atomicfile.SyncDir(dst); err != nil {
		return nil, err
	}
	return migrated, nil
}

// restoreRetiredChatServerData keeps an archived old server box's folders
// where a completed move keeps them: in the restored room's private state,
// outside live box data. A retry accepts only the same content.
func restoreRetiredChatServerData(ctx context.Context, from, disk, roomID string) error {
	base, err := layout.ChatRoomRelative(roomID)
	if err != nil {
		return err
	}
	for _, rel := range []string{layout.ChatState, base} {
		if err := safepath.PrivateDirectory(disk, rel, os.Geteuid(), os.Getegid()); err != nil {
			return err
		}
	}
	to := filepath.Join(disk, base, legacychat.RetiredServerData)
	if _, err := os.Lstat(to); errors.Is(err, os.ErrNotExist) {
		if err := os.Rename(from, to); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		a, err := treeDigest(ctx, from)
		if err != nil {
			return err
		}
		b, err := treeDigest(ctx, to)
		if err != nil {
			return err
		}
		if a != b {
			return errors.New("partial import of the old chat server's data differs; destination retained for inspection")
		}
	}
	return atomicfile.SyncDir(filepath.Join(disk, base))
}

func archiveChatRoom(raw []byte) (*managedchat.Room, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	return managedchat.Parse(raw)
}

func clearBoxDataImportLeaf(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return boxdata.ClearDirectory(root, "")
}

func boxDataProjectionDigestExclusion(members []managedchat.Member, box string) func(string, os.FileInfo) bool {
	for _, m := range members {
		if m.Name == box {
			return func(rel string, _ os.FileInfo) bool {
				parent, file := path.Split(rel)
				return parent == managedchat.MemberDataFolder+"/" && managedchat.GeneratedMemberFile(file)
			}
		}
	}
	return nil
}
