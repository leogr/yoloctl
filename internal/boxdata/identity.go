package boxdata

import (
	"errors"
	"os"
	"syscall"

	"github.com/leogr/yoloctl/internal/layout"
	"golang.org/x/sys/unix"
)

// LeafIdentity returns the inode from the verified native disk. The caller
// pairs it with the disk's durable identity, not its device number at boot.
func (s Storage) LeafIdentity(box, folder string) (uint64, error) {
	return s.leafIdentity(box, folder, 0)
}

// RepairLeafMode repairs only the claimed directory, after verifying the
// owner, disk and inode on the same descriptor used for chmod.
func (s Storage) RepairLeafMode(box, folder string, inode uint64) error {
	if inode == 0 {
		return errors.New("mode repair requires a verified data directory inode")
	}
	_, err := s.leafIdentity(box, folder, inode)
	return err
}

func (s Storage) leafIdentity(box, folder string, repairInode uint64) (uint64, error) {
	if _, err := layout.BoxDataLeafRelative(box, folder); err != nil {
		return 0, err
	}
	root, err := s.openBox(box, false)
	if err != nil {
		return 0, err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(folder)
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return 0, errors.New("expected a private data directory")
	}
	dir, err := root.Open(folder)
	if err != nil {
		return 0, err
	}
	defer func() { _ = dir.Close() }()
	opened, err := dir.Stat()
	if err != nil {
		return 0, err
	}
	if !os.SameFile(info, opened) {
		return 0, errors.New("data mount directory changed while opening")
	}
	var leaf unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &leaf); err != nil {
		return 0, err
	}
	if leaf.Uid != uint32(s.UID) || leaf.Gid != uint32(s.GID) {
		return 0, errors.New("data mount directory ownership differs from the expected owner")
	}
	disk, err := os.Lstat(s.Disk)
	if err != nil {
		return 0, err
	}
	diskStat, ok := disk.Sys().(*syscall.Stat_t)
	if !ok || !disk.IsDir() || uint64(leaf.Dev) != uint64(diskStat.Dev) || leaf.Ino == 0 {
		return 0, errors.New("data mount directory is outside the verified native disk")
	}
	inode := uint64(leaf.Ino)
	if repairInode != 0 && inode != repairInode {
		return 0, errors.New("managed chat folder identity changed on the native disk")
	}
	if leaf.Mode&0o7777 != 0o700 {
		if repairInode == 0 {
			return inode, ErrLeafMode
		}
		if err := dir.Chmod(0o700); err != nil {
			return 0, err
		}
		if err := dir.Sync(); err != nil {
			return 0, err
		}
	}
	return inode, nil
}
