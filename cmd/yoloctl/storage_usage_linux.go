package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// diskUsageEntries bounds inode bookkeeping in one directory measurement.
const diskUsageEntries = 1 << 20

// diskUsage is the allocated size of a directory tree, each inode counted
// once, without following symlinks or leaving its mount. A missing
// directory holds nothing.
func diskUsage(ctx context.Context, root string) (uint64, error) {
	return diskUsageWithStat(ctx, root, statDiskUsage)
}

func statDiskUsage(path string) (unix.Statx_t, error) {
	const fields = unix.STATX_TYPE | unix.STATX_INO | unix.STATX_BLOCKS | unix.STATX_MNT_ID
	var st unix.Statx_t
	err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW|unix.AT_NO_AUTOMOUNT, fields, &st)
	if err == nil && st.Mask&fields != fields {
		err = fmt.Errorf("%s: disk usage metadata unavailable", path)
	}
	return st, err
}

func diskUsageWithStat(ctx context.Context, root string, stat func(string) (unix.Statx_t, error)) (uint64, error) {
	top, err := stat(root)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return 0, nil
		}
		return 0, err
	}
	if top.Mode&unix.S_IFMT != unix.S_IFDIR {
		return 0, fmt.Errorf("%s is not a directory", root)
	}
	type inode struct {
		major, minor uint32
		number       uint64
	}
	seen := map[inode]bool{}
	var total uint64
	entries := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // removed while walking
			}
			return err
		}
		if entries++; entries > diskUsageEntries {
			return fmt.Errorf("%s has more than %d entries", root, diskUsageEntries)
		}
		if entries%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		st, err := stat(path)
		if err != nil {
			if errors.Is(err, unix.ENOENT) {
				return nil
			}
			return err
		}
		// OverlayFS files can have a different device ID from their parent
		// directories. The mount ID tells us whether we crossed a mount.
		if st.Mnt_id != top.Mnt_id {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		key := inode{st.Dev_major, st.Dev_minor, st.Ino}
		if !seen[key] {
			seen[key] = true
			total += uint64(st.Blocks) * 512
		}
		return nil
	})
	return total, err
}
