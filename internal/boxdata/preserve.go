package boxdata

import (
	"errors"
	"os"
	"strconv"

	"github.com/leogr/yoloctl/internal/layout"
)

// FolderMove records the two names and the source inode approved for an
// exclusive rename on the verified disk.
type FolderMove struct {
	Folder string
	Saved  string
	Inode  uint64
}

func (s Storage) PreviewFolderMove(box, folder string) (FolderMove, error) {
	inode, err := s.LeafIdentity(box, folder)
	if errors.Is(err, os.ErrNotExist) {
		return FolderMove{}, nil
	}
	if err != nil {
		return FolderMove{}, err
	}
	root, err := s.openBox(box, false)
	if err != nil {
		return FolderMove{}, err
	}
	defer func() { _ = root.Close() }()
	base := folder + "-before-chat"
	saved := base
	for index := 2; ; index++ {
		if _, err := root.Lstat(saved); errors.Is(err, os.ErrNotExist) {
			return FolderMove{Folder: folder, Saved: saved, Inode: inode}, nil
		} else if err != nil {
			return FolderMove{}, err
		}
		saved = base + "-" + strconv.Itoa(index)
	}
}

// CheckFolderMove accepts the same inode at its source or its approved
// sibling. A later source may exist after a completed, proven move.
func (s Storage) CheckFolderMove(box string, move FolderMove) (bool, error) {
	if move.Inode == 0 || move.Folder == move.Saved {
		return false, errors.New("invalid approved box data folder move")
	}
	if _, err := layout.BoxDataLeafRelative(box, move.Folder); err != nil {
		return false, err
	}
	saved, err := s.LeafIdentity(box, move.Saved)
	if err == nil {
		if saved != move.Inode {
			return false, errors.New("approved backup name is occupied by a different data folder")
		}
		return true, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	current, err := s.LeafIdentity(box, move.Folder)
	if err != nil {
		return false, err
	}
	if current != move.Inode {
		return false, errors.New("box data folder changed since upgrade consent")
	}
	return false, nil
}
