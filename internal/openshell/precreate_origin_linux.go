package openshell

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func openPrecreateControl(root string, uid, gid int) (*os.File, pinFileIdentity, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return nil, pinFileIdentity{}, errors.New("precreate observer requires canonical independently selected root")
	}
	fd, err := unix.Openat2(unix.AT_FDCWD, root, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, pinFileIdentity{}, err
	}
	file := os.NewFile(uintptr(fd), "precreate-control")
	id, err := pinIdentity(fd, uid, gid, true)
	if err != nil {
		_ = file.Close()
		return nil, pinFileIdentity{}, err
	}
	return file, id, nil
}
