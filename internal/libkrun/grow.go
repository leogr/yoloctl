//go:build libkrun && (linux || darwin)

package libkrun

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/ext4sb"
	"github.com/leogr/yoloctl/internal/rotatelog"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/sys/unix"
)

var _ vmapi.DataDiskGrower = Driver{}

const (
	dataDiskFile   = "data.ext4"
	dataDiskBackup = "data.ext4.pre-grow"
	dataDiskStage  = dataDiskBackup + ".tmp"
	// logTail bounds how much of vm.log is searched for init's grow line.
	logTail = 4 << 20
)

// stopped holds the instance lock of space while fn runs, so no helper can
// start the VM in between, and refuses a VM that is running or of
// uncertain state. A space without an instance directory is stopped.
func (d Driver) stopped(space string, fn func() error) error {
	dir, e := d.InstanceDir(space)
	if e != nil {
		return e
	}
	if st, e := os.Lstat(dir); errors.Is(e, os.ErrNotExist) {
		return fn()
	} else if e != nil {
		return e
	} else if !st.IsDir() {
		return errors.New("invalid libkrun instance directory")
	}
	lock, e := lockFile(filepath.Join(dir, "lock"))
	if errors.Is(e, unix.EWOULDBLOCK) {
		return fmt.Errorf("%w: %v", vmapi.ErrNotStopped, e)
	}
	if e != nil {
		return e
	}
	defer func() { _ = lock.Close() }()
	live, e := recordedRunning(dir)
	if e != nil {
		return fmt.Errorf("%w: %v", vmapi.ErrNotStopped, e)
	}
	if live {
		return vmapi.ErrNotStopped
	}
	return fn()
}

func (d Driver) DataDiskGrowSupported(space, image string) (bool, error) {
	dir, err := d.InstanceDir(space)
	if err != nil {
		return false, err
	}
	if c, err := readConfig(dir); err == nil {
		return c.Image.DataDiskGrow >= DataDiskGrowVersion, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	files, err := OpenImage(image)
	if err != nil {
		return false, err
	}
	defer func() { _ = files.Close() }()
	return files.Image.DataDiskGrow >= DataDiskGrowVersion, nil
}

func (d Driver) openDataDisk(id string, flag int) (*os.File, string, error) {
	dir, err := d.AccountDiskDir(id)
	if err != nil {
		return nil, "", err
	}
	f, err := openLocked(filepath.Join(dir, dataDiskFile), flag)
	if err == nil && flag == unix.O_RDWR {
		// Both boot and grow take the writable disk lock before recovery.
		if err = clearScratch(dir, dataDiskStage); err != nil {
			_ = f.Close()
			return nil, "", err
		}
	}
	return f, dir, err
}

// Clear only an owned scratch file under the caller's lock.
func clearScratch(dir, leaf string) error {
	f, err := openLocked(filepath.Join(dir, leaf), unix.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return safepath.RemoveFile(dir, leaf)
}

func (d Driver) DataDiskState(space, id string) (sb ext4sb.Superblock, size uint64, err error) {
	err = d.stopped(space, func() error {
		f, _, e := d.openDataDisk(id, unix.O_RDONLY)
		if e != nil {
			return e
		}
		defer func() { _ = f.Close() }()
		st, e := f.Stat()
		if e != nil {
			return e
		}
		size = uint64(st.Size())
		sb, e = ext4sb.Read(f)
		return e
	})
	return sb, size, err
}

func (d Driver) ExtendDataDisk(space, id string, from, to uint64, backup bool) error {
	if from == 0 || to <= from || to > 1<<50 {
		return fmt.Errorf("invalid data disk grow %d → %d", from, to)
	}
	return d.stopped(space, func() error {
		f, dir, e := d.openDataDisk(id, unix.O_RDWR)
		if e != nil {
			return e
		}
		defer func() { _ = f.Close() }()
		st, e := f.Stat()
		if e != nil {
			return e
		}
		switch uint64(st.Size()) {
		case to:
			return nil // extended by an interrupted earlier attempt
		case from:
		default:
			return fmt.Errorf("data disk file is %d bytes, expected %d", st.Size(), from)
		}
		// Extending allocates nothing; the start headroom still applies.
		if e = requireHostStorage(dir); e != nil {
			return e
		}
		if backup {
			if e = cloneDataDisk(f, dir, from); e != nil {
				return e
			}
		}
		if e = f.Truncate(int64(to)); e != nil {
			return e
		}
		if e = f.Sync(); e != nil {
			return e
		}
		return syncDir(dir)
	})
}

// Publish the clone only after a successful sync. Keep any published copy
// across an interrupted grow. The caller holds the instance and disk locks.
func cloneDataDisk(src *os.File, dir string, size uint64) error {
	path := filepath.Join(dir, dataDiskBackup)
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() || uint64(st.Size()) != size {
			return fmt.Errorf("inspect unexpected data disk backup %s", path)
		}
		// A previous attempt could have stopped between rename and sync.
		return syncDir(dir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	copyPath := filepath.Join(dir, dataDiskStage)
	if err := cloneFile(src, copyPath); err != nil {
		if errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.EXDEV) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTTY) {
			return fmt.Errorf("%w: %v", vmapi.ErrNoReflink, err)
		}
		return err
	}
	f, err := openLocked(copyPath, unix.O_RDWR)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err = f.Sync(); err != nil {
		return err
	}
	if err = os.Rename(copyPath, path); err != nil {
		return err
	}
	return syncDir(dir)
}

func (d Driver) DataDiskGrowLogged(space, line string) (bool, error) {
	log, e := d.LogPath(space)
	if e != nil {
		return false, e
	}
	tail, e := rotatelog.ReadTail(log, logTail)
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	return bytes.Contains(tail, []byte(line)), nil
}

func (d Driver) RemoveDataDiskBackup(id string) error {
	dir, e := d.AccountDiskDir(id)
	if e != nil {
		return e
	}
	if e = os.Remove(filepath.Join(dir, dataDiskBackup)); e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return syncDir(dir)
}

func pendingGrow(boot *spaceconfig.Bootstrap, id string) (*vmwire.DataDiskGrow, error) {
	g := boot.DataDiskGrow
	if g == nil || g.Phase != spaceconfig.GrowExtended {
		return nil, nil
	}
	if boot.DiskID != id || boot.DiskUUID == "" || boot.Initializing {
		return nil, errors.New("data disk grow names another or an uninitialized data disk")
	}
	return &vmwire.DataDiskGrow{UUID: boot.DiskUUID, From: g.From, To: g.To}, nil
}
