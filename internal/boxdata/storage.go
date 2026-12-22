package boxdata

import (
	"errors"
	"fmt"
	"os"

	"github.com/leogr/yoloctl/internal/layout"
	"golang.org/x/sys/unix"
)

// Storage is anchored to the controller's verified native disk. Its caller
// serializes changes with the box lifecycle guard.
type Storage struct {
	Disk     string
	UID, GID int
}

// ErrLeafMode marks a verified leaf whose owner changed its private mode.
var ErrLeafMode = errors.New("box data directory mode differs from 0700")

// Ensure creates the selected private leaves and verifies any retained leaves.
// A folder that is not selected stays on disk until box destruction.
func (s Storage) Ensure(box string, folders []string) error {
	for _, folder := range folders {
		if _, err := layout.BoxDataLeafRelative(box, folder); err != nil {
			return err
		}
	}
	if len(folders) == 0 {
		return nil
	}
	root, err := s.openBox(box, true)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, folder := range folders {
		if err := ownedChild(root, folder, s.UID, s.GID, true, true); err != nil {
			return fmt.Errorf("data folder %s: %w", folder, err)
		}
	}
	return nil
}

// Verify checks the selected leaves without creating them. A retained
// container can only start from the storage that was bound at creation.
func (s Storage) Verify(box string, folders []string) error {
	for _, folder := range folders {
		if _, err := layout.BoxDataLeafRelative(box, folder); err != nil {
			return err
		}
	}
	if len(folders) == 0 {
		return nil
	}
	root, err := s.openBox(box, false)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, folder := range folders {
		if err := ownedChild(root, folder, s.UID, s.GID, false, false); err != nil {
			if errors.Is(err, errDirectoryMode) {
				err = ErrLeafMode
			}
			return fmt.Errorf("data folder %s: %w", folder, err)
		}
	}
	return nil
}

// CheckRemove finds, without changing anything, the damage to the folders that
// hold a box's data for which Remove refuses. A missing folder is fine, and so
// is any change that the workload made to its leaves.
func (s Storage) CheckRemove(box string) error {
	root, err := s.openBox(box, false)
	if err == nil {
		err = root.Close()
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	stage, err := s.openStagedReset(box)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return stage.Close()
}

// Remove is for destruction after the exact container has been removed. The
// controller owns the verified box root. The workload may change or replace
// its leaf contents, and removal never follows their links.
func (s Storage) Remove(box string) error {
	if err := s.removeBox(box); err != nil {
		return err
	}
	return s.removeStagedReset(box)
}

func (s Storage) removeBox(box string) error {
	if _, err := layout.BoxDataRelative(box); err != nil {
		return err
	}
	parent, err := s.openDataRoot(false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	root, err := openChildRoot(parent, box, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := parent.RemoveAll(box); err != nil {
		return err
	}
	return syncRoot(parent)
}

func (s Storage) openBox(box string, create bool) (*os.Root, error) {
	if _, err := layout.BoxDataRelative(box); err != nil {
		return nil, err
	}
	parent, err := s.openDataRoot(create)
	if err != nil {
		return nil, err
	}
	defer func() { _ = parent.Close() }()
	return openChildRoot(parent, box, create)
}

func (s Storage) openDataRoot(create bool) (*os.Root, error) {
	if s.UID < 1 || s.GID < 1 {
		return nil, errors.New("data mounts require the positive space UID/GID")
	}
	// Verify the trusted disk path has not become a link before opening it.
	info, err := os.Lstat(s.Disk)
	if err != nil {
		// An absent disk is damage, not an absent directory on a present disk.
		return nil, fmt.Errorf("cannot inspect the native data disk: %v", err)
	}
	if !info.IsDir() {
		return nil, errors.New("native data disk path is not a directory")
	}
	disk, err := os.OpenRoot(s.Disk)
	if err != nil {
		return nil, fmt.Errorf("cannot open the native data disk: %v", err)
	}
	defer func() { _ = disk.Close() }()
	opened, err := disk.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("native data disk changed while opening")
	}
	return openChildRoot(disk, layout.BoxDataRoot, create)
}

func openChildRoot(parent *os.Root, name string, create bool) (*os.Root, error) {
	if err := ownedChild(parent, name, os.Geteuid(), os.Getegid(), create, false); err != nil {
		return nil, err
	}
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = root.Close()
		return nil, errors.New("data mount parent changed while opening")
	}
	return root, nil
}

var errDirectoryMode = errors.New("expected a private directory with mode 0700")

func ownedChild(parent *os.Root, name string, uid, gid int, create, repairMode bool) error {
	created := false
	if create {
		if err := parent.Mkdir(name, 0o700); err == nil {
			created = true
		} else if !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	info, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("expected a private directory")
	}
	f, err := parent.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return errors.New("data mount directory changed while opening")
	}
	if created {
		if err := f.Chown(uid, gid); err != nil {
			return err
		}
	}
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	if st.Uid != uint32(uid) || st.Gid != uint32(gid) {
		return errors.New("data mount directory ownership differs from the expected owner")
	}
	repaired := st.Mode&0o7777 != 0o700
	if repaired {
		if !repairMode {
			return errDirectoryMode
		}
		if err := f.Chmod(0o700); err != nil {
			return err
		}
	}
	if created || repaired {
		if err := f.Sync(); err != nil {
			return err
		}
	}
	if created {
		return syncRoot(parent)
	}
	return nil
}

func syncRoot(r *os.Root) error {
	f, err := r.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return f.Sync()
}
