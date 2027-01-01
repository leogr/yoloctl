//go:build libkrun && (linux || darwin)

package libkrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	backendfile "github.com/diskfs/go-diskfs/backend/file"
	"github.com/diskfs/go-diskfs/filesystem/ext4"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/vmapi"
	"golang.org/x/sys/unix"
)

func (d Driver) AccountDisk(_ context.Context, id string) (*vmapi.DiskInfo, error) {
	dir, e := d.AccountDiskDir(id)
	if e != nil {
		return nil, e
	}
	ok, e := safepath.RegularFileExists(dir, "data.ext4")
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if !ok {
		return nil, nil
	}
	return &vmapi.DiskInfo{Name: layout.AccountDiskName(id), Format: "raw"}, nil
}

func (d Driver) RequireAccountDisk(ctx context.Context, name, id string) error {
	v, e := d.AccountDisk(ctx, id)
	if e != nil {
		return e
	}
	if v == nil {
		return errors.New("owned data disk is missing; refusing an empty replacement")
	}
	return nil
}

func (d Driver) CreateAccountDisk(ctx context.Context, id string, size uint64) error {
	dir, e := d.AccountDiskDir(id)
	if e != nil {
		return e
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if e = os.MkdirAll(filepath.Dir(dir), 0700); e != nil {
		return e
	}
	if e = requireHostStorage(filepath.Dir(dir)); e != nil {
		return e
	}
	if size == 0 || size > 1<<50 {
		return fmt.Errorf("invalid data disk size %d", size)
	}
	if e = os.Mkdir(dir, 0700); e != nil {
		return e
	}
	if e = sparse(filepath.Join(dir, dataDiskFile), int64(size)); e != nil {
		return e
	}
	return syncDir(filepath.Dir(dir))
}

func sparse(path string, size int64) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer func() { _ = f.Close() }()
	if e = f.Truncate(size); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	return syncDir(filepath.Dir(path))
}

func syncDir(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer func() { _ = f.Close() }()
	return f.Sync()
}

// CheckAccountDiskUnused refuses while a VM other than owner names the disk, or
// while any VM can't be read. An empty owner allows no VM.
func (d Driver) CheckAccountDiskUnused(ctx context.Context, id, owner string) error {
	rows, e := d.List(ctx)
	if e != nil {
		return e
	}
	for _, row := range rows {
		if owner != "" && row.Name == owner {
			continue
		}
		c, e := readConfig(row.Dir)
		if e != nil {
			return e
		}
		if c.Spec.DiskID == id {
			return errors.New("remove VM metadata before deleting its data disk")
		}
	}
	return nil
}

func (d Driver) DeleteAccountDisk(ctx context.Context, id string) error {
	dir, e := d.AccountDiskDir(id)
	if e != nil {
		return e
	}
	if e = d.CheckAccountDiskUnused(ctx, id, ""); e != nil {
		return e
	}
	// A creation refused before allocation leaves no directory, and a deletion
	// cut short leaves one without its disk.
	if st, e := os.Lstat(dir); errors.Is(e, os.ErrNotExist) {
		return nil
	} else if e != nil {
		return e
	} else if !st.IsDir() {
		return errors.New("invalid libkrun disk directory")
	}
	lock, e := lockFile(filepath.Join(dir, "lock"))
	if e != nil {
		return e
	}
	defer func() { _ = lock.Close() }()
	disk, err := openLocked(filepath.Join(dir, dataDiskFile), unix.O_RDONLY)
	if err == nil {
		defer func() { _ = disk.Close() }()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Do not discover a foreign entry only after deleting the data.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		switch entry.Name() {
		case "lock", dataDiskStage, dataDiskBackup, dataDiskFile:
		default:
			return fmt.Errorf("move unexpected entry %q outside the data disk directory before retrying", filepath.Join(dir, entry.Name()))
		}
	}
	if err := clearScratch(dir, dataDiskStage); err != nil {
		return err
	}
	// A grow keeps a copy of the old disk until the VM has booted and stopped.
	for _, name := range []string{dataDiskBackup, dataDiskFile} {
		if e = safepath.RemoveFile(dir, name); e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
	}
	if e = os.Remove(filepath.Join(dir, "lock")); e != nil {
		return e
	}
	if e = os.Remove(dir); e != nil {
		return e
	}
	return syncDir(filepath.Dir(dir))
}

func (d Driver) AccountDiskBlank(ctx context.Context, id string) (bool, error) {
	dir, e := d.AccountDiskDir(id)
	if e != nil {
		return false, e
	}
	lock, e := lockFile(filepath.Join(dir, "lock"))
	if e != nil {
		return false, e
	}
	defer func() { _ = lock.Close() }()
	f, e := openLocked(filepath.Join(dir, dataDiskFile), unix.O_RDONLY)
	if e != nil {
		return false, e
	}
	defer func() { _ = f.Close() }()
	return blankDisk(ctx, f)
}

// Writers share this open file description with the child. Closing a copy
// must never explicitly unlock the other copies inherited through exec.
func openLocked(path string, flags int) (*os.File, error) {
	return openWithLock(path, flags, unix.LOCK_EX)
}

func openWithLock(path string, flags, lock int) (*os.File, error) {
	fd, err := unix.Open(path, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	f := os.NewFile(uintptr(fd), path)
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err == nil && (st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || int(st.Uid) != os.Getuid()) {
		err = errors.New("expected a singly linked regular file owned by the current user")
	}
	if err == nil {
		err = unix.Flock(fd, lock|unix.LOCK_NB)
	}
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return f, nil
}

func lockFile(path string) (*os.File, error) { return openLocked(path, unix.O_CREAT|unix.O_RDWR) }

// Verify that neither writable disk was replaced during boot preparation.
func checkDiskHandle(f *os.File) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	linked, err := os.Lstat(f.Name())
	if err != nil {
		return err
	}
	if !os.SameFile(st, linked) || st.Size() == 0 {
		return fmt.Errorf("disk %q changed or is empty; check the selected space", f.Name())
	}
	_, err = f.Seek(0, io.SeekStart)
	return err
}

func unchangedDisk(f *os.File, before unix.Stat_t) error {
	var st, linked unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	if err := unix.Lstat(f.Name(), &linked); err != nil {
		return err
	}
	same := func(after unix.Stat_t) bool {
		return before.Dev == after.Dev && before.Ino == after.Ino && before.Size == after.Size && before.Mode == after.Mode && before.Mtim == after.Mtim && before.Ctim == after.Ctim
	}
	if !same(st) || !same(linked) {
		return errors.New("disk changed during zero verification")
	}
	return nil
}

// Sparse holes are zero. If the filesystem lacks extent seeks, read all bytes.
func blankDisk(ctx context.Context, f *os.File) (bool, error) {
	fd := int(f.Fd())
	var before unix.Stat_t
	if err := unix.Fstat(fd, &before); err != nil {
		return false, err
	}
	if before.Size <= 0 {
		return false, errors.New("empty disk file")
	}
	buf := make([]byte, 1<<20)
	for off := int64(0); off < before.Size; {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		end := before.Size
		data, err := unix.Seek(fd, off, unix.SEEK_DATA)
		switch {
		case errors.Is(err, unix.ENXIO):
			off = end
			continue
		case errors.Is(err, unix.EINVAL), errors.Is(err, unix.ENOTSUP):
		case err != nil:
			return false, err
		default:
			if data < off || data >= end {
				return false, errors.New("invalid data extent")
			}
			off = data
			end, err = unix.Seek(fd, off, unix.SEEK_HOLE)
			if err != nil {
				return false, err
			}
			if end <= off || end > before.Size {
				return false, errors.New("invalid disk extent")
			}
		}
		for off < end {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			chunk := buf[:min(int64(len(buf)), end-off)]
			n, err := f.ReadAt(chunk, off)
			progressFrom(ctx).add(n)
			if err != nil {
				return false, err
			}
			for _, b := range chunk {
				if b != 0 {
					return false, nil
				}
			}
			off += int64(len(chunk))
		}
	}
	if err := unchangedDisk(f, before); err != nil {
		return false, err
	}
	return true, ctx.Err()
}

// First initialization and growth are mutually exclusive under the writable
// disk lock. Both use the same recoverable scratch name. Never write into
// the authorized blank original, even for the first filesystem block.
func formatData(ctx context.Context, original *os.File, formatAndSync func(context.Context, *os.File) error) (*os.File, error) {
	var before unix.Stat_t
	if err := unix.Fstat(int(original.Fd()), &before); err != nil {
		return nil, err
	}
	empty, err := blankDisk(ctx, original)
	if err != nil {
		return nil, err
	}
	if !empty {
		return nil, errors.New("refusing to format a nonblank disk")
	}
	dir := filepath.Dir(original.Name())
	next, err := openLocked(filepath.Join(dir, dataDiskStage), unix.O_RDWR|unix.O_CREAT|unix.O_EXCL)
	if err != nil {
		return nil, err
	}
	// The next writable open or destroy clears any unfinished stage.
	defer func() { _ = next.Close() }()
	if err = next.Truncate(before.Size); err != nil {
		return nil, err
	}
	if err = formatAndSync(ctx, next); err != nil {
		return nil, err
	}
	if err = checkDiskHandle(next); err != nil {
		return nil, err
	}
	if err = unchangedDisk(original, before); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = os.Rename(next.Name(), original.Name()); err != nil {
		return nil, err
	}
	if err = syncDir(dir); err != nil {
		return nil, err
	}
	// Preserve the locked open file description, with the published name
	// for the final identity check and the host storage messages.
	fd, err := unix.FcntlInt(next.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), original.Name()), nil
}

func formatDisk(ctx context.Context, f *os.File) error {
	clean, err := blankDisk(ctx, f)
	if err != nil {
		return err
	}
	if !clean {
		return errors.New("refusing to format a nonblank disk")
	}
	if err = checkDiskHandle(f); err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		return err
	}
	_, err = ext4.Create(backendfile.New(&contextDisk{File: f, ctx: ctx}, false), st.Size(), 0, 512, systemDiskParams())
	if err != nil {
		return err
	}
	return f.Sync()
}

// systemDiskParams formats native disks: journalled ext4. The library's
// reserved-GDT option does not create a valid resize inode on these sizes;
// capacity is explicit.
func systemDiskParams() *ext4.Params {
	return &ext4.Params{
		SectorsPerBlock: 8, InodeRatio: vmapi.FormatInodeRatio,
		Features: []ext4.FeatureOpt{ext4.WithFeatureReservedGDTBlocksForExpansion(false)},
	}
}

// Formatting stays cancellable without an external process. This wrapper also
// ensures the backend cannot bypass cancellation with WriterAt operations.
type contextDisk struct {
	*os.File
	ctx context.Context
	// Both callers provide a freshly created or fully zero-verified file. Track
	// pages touched by this formatter so zero initialization can leave untouched
	// sparse holes intact, without dropping later zero overwrites of metadata.
	written []uint64
	size    int64
}

func (f *contextDisk) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.File.ReadAt(p, off)
	progressFrom(f.ctx).add(n)
	return n, err
}

func (f *contextDisk) WriteAt(p []byte, off int64) (int, error) {
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if f.written == nil {
		st, err := f.Stat()
		if err != nil {
			return 0, err
		}
		f.written = make([]uint64, (st.Size()+4096*64-1)/(4096*64))
		f.size = st.Size()
	}
	if off < 0 || off > f.size-int64(len(p)) {
		return 0, errors.New("filesystem write outside disk")
	}
	first, last := off/4096, (off+int64(len(p))-1)/4096
	zero := true
	for _, b := range p {
		if b != 0 {
			zero = false
			break
		}
	}
	untouched := true
	for page := first; page <= last; page++ {
		if f.written[page/64]&(1<<uint(page%64)) != 0 {
			untouched = false
			break
		}
	}
	if zero && untouched {
		return len(p), nil
	}
	n, err := f.File.WriteAt(p, off)
	progressFrom(f.ctx).add(n)
	if n > 0 {
		for page := first; page <= (off+int64(n)-1)/4096; page++ {
			f.written[page/64] |= 1 << uint(page%64)
		}
	}
	return n, err
}

func (f *contextDisk) Write(p []byte) (int, error) {
	off, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	n, err := f.WriteAt(p, off)
	if err != nil {
		return n, err
	}
	_, err = f.Seek(off+int64(n), io.SeekStart)
	return n, err
}
