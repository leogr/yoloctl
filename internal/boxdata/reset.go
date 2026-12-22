package boxdata

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/layout"
)

const resetStageName = ".box-data-reset"

// Reset installs private empty leaves with new directory identities. A live
// container that still holds old binds can never reach the replacement leaves.
// The caller serializes native lifecycle operations and commits enrollment only
// once every requested folder was replaced.
func (s Storage) Reset(box string, folders []string) error {
	if err := s.Ensure(box, folders); err != nil {
		return err
	}
	root, err := s.openBox(box, false)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	// Keep the staging area outside the archived box-data tree. The existing
	// parents prevent a sandbox user from opening a staged old directory by name.
	disk, err := os.OpenRoot(s.Disk)
	if err != nil {
		return err
	}
	defer func() { _ = disk.Close() }()
	if err := ownedChild(disk, resetStageName, os.Geteuid(), os.Getegid(), true, false); err != nil {
		return err
	}
	stage, err := openChildRoot(disk, resetStageName, false)
	if err != nil {
		return err
	}
	defer func() { _ = stage.Close() }()
	staging, err := openChildRoot(stage, box, true)
	if err != nil {
		return err
	}
	defer func() { _ = staging.Close() }()
	for _, name := range folders {
		if err := s.replaceFolder(disk, root, staging, box, name); err != nil {
			return fmt.Errorf("replace data folder %s: %w", name, err)
		}
	}
	if err := stage.Remove(box); err != nil {
		return err
	}
	return syncRoot(stage)
}

func (s Storage) replaceFolder(disk, root, scratch *os.Root, box, name string) error {
	base, err := layout.BoxDataLeafRelative(box, name)
	if err != nil {
		return err
	}
	old, next := name+".old", name+".new"
	for _, temporary := range []string{old, next} {
		if err := scratch.RemoveAll(temporary); err != nil {
			return err
		}
	}
	if err := ownedChild(scratch, next, s.UID, s.GID, true, false); err != nil {
		return err
	}
	staging := func(name string) string { return filepath.Join(resetStageName, box, name) }
	if err := disk.Rename(base, staging(old)); err != nil {
		return err
	}
	if err := disk.Rename(staging(next), base); err != nil {
		return errors.Join(err, disk.Rename(staging(old), base))
	}
	if err := syncRoot(root); err != nil {
		return err
	}
	if err := scratch.RemoveAll(old); err != nil {
		return err
	}
	return syncRoot(scratch)
}

// Clear removes the old entries while preserving the inode of the retained bind.
// Keep the ownership marker until all other entries are removed so retry still
// has proof that it is clearing the intended directory.
func (s Storage) Clear(box, name, marker string) error {
	if err := s.Verify(box, []string{name}); err != nil {
		return err
	}
	root, err := s.openBox(box, false)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	leaf, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer func() { _ = leaf.Close() }()
	return ClearDirectory(leaf, marker)
}

func ClearDirectory(leaf *os.Root, marker string) error {
	dir, err := leaf.Open(".")
	if err != nil {
		return err
	}
	entries, err := dir.ReadDir(-1)
	_ = dir.Close()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != marker {
			if err := leaf.RemoveAll(entry.Name()); err != nil {
				return err
			}
		}
	}
	if marker != "" {
		if err := leaf.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return syncRoot(leaf)
}

// removeStagedReset removes an interrupted reset's old private directories
// after retirement, even if the published box data root is already gone.
func (s Storage) removeStagedReset(box string) error {
	stage, err := s.openStagedReset(box)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = stage.Close() }()
	if err := stage.RemoveAll(box); err != nil {
		return err
	}
	return syncRoot(stage)
}

// openStagedReset opens the folder of interrupted resets after verifying it and
// the box's own folder in it. os.ErrNotExist means that this box has none.
func (s Storage) openStagedReset(box string) (*os.Root, error) {
	disk, err := os.OpenRoot(s.Disk)
	if err != nil {
		return nil, fmt.Errorf("cannot open the native data disk: %v", err)
	}
	defer func() { _ = disk.Close() }()
	stage, err := openChildRoot(disk, resetStageName, false)
	if err != nil {
		return nil, err
	}
	old, err := openChildRoot(stage, box, false)
	if err == nil {
		err = old.Close()
	}
	if err != nil {
		_ = stage.Close()
		return nil, err
	}
	return stage, nil
}
