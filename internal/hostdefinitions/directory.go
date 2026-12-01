package hostdefinitions

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const directoryFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW

func openDirectory(root, relative string) (*os.File, error) {
	fd, err := unix.Open(root, directoryFlags, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: root, Err: err}
	}
	if relative != "." {
		for _, name := range strings.Split(relative, string(filepath.Separator)) {
			next, err := unix.Openat(fd, name, directoryFlags, 0)
			_ = unix.Close(fd)
			if err != nil {
				return nil, &os.PathError{Op: "open directory", Path: filepath.Join(root, relative), Err: err}
			}
			fd = next
		}
	}
	return os.NewFile(uintptr(fd), filepath.Join(root, relative)), nil
}

func readDirectoryFile(dir *os.File, name string, limit int64) ([]byte, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("host definitions exceed the comparison budget")
	}
	return data, err
}
