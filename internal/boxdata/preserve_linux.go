package boxdata

import (
	"errors"

	"golang.org/x/sys/unix"
)

func (s Storage) PreserveFolder(box string, move FolderMove) error {
	done, err := s.CheckFolderMove(box, move)
	if err != nil || done {
		return err
	}
	root, err := s.openBox(box, false)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	fd := int(dir.Fd())
	var st unix.Stat_t
	if err := unix.Fstatat(fd, move.Folder, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if st.Ino != move.Inode || st.Uid != uint32(s.UID) || st.Gid != uint32(s.GID) || st.Mode != unix.S_IFDIR|0o700 {
		return errors.New("box data folder changed before preservation")
	}
	if err := unix.Renameat2(fd, move.Folder, fd, move.Saved, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return dir.Sync()
}
