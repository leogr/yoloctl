package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

// A space can keep named layouts beside its unnamed one: each is a full
// set of tabs and splits, saved by the same rules (layout_restore). They
// live in one folder per space and data disk, a file per name. The file is
// named by the name in lower case on every host, so two spellings of one
// name are one file everywhere; the file keeps the spelling shown. Every
// write or removal in the folder holds the folder's lock, so a Rename and
// a save in another window happen one after the other.

// errLayoutExists refuses a new name that is already taken, in any case.
var errLayoutExists = errors.New("exists")

// layoutLockWait is the fail-safe for one wait on another window's hold of
// the folder lock; each hold is one or two local file operations.
var layoutLockWait = 2 * time.Minute

// renameStep runs inside Rename's hold, between creating the new name and
// removing the old one. Tests use it to overlap another window's save.
var renameStep = func() {}

// validLayoutName is the general entity name: it is a file name.
func validLayoutName(name string) error { return layout.ValidateName("layout", name) }

// layoutKey is a layout's identity within its space: its name in lower case.
func layoutKey(name string) string { return strings.ToLower(name) }

// namedLayoutDir is <config root>/tui/layouts/<space>-<disk>, beside the
// unnamed layout's file of the same space and disk.
func namedLayoutDir(space, diskID string) (string, error) {
	path, err := layoutFilePath(space, diskID)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(path, ".yaml"), nil
}

func namedLayoutPath(space, diskID, name string) (string, error) {
	if err := validLayoutName(name); err != nil {
		return "", err
	}
	dir, err := namedLayoutDir(space, diskID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, layoutKey(name)+".yaml"), nil
}

// lockNamedLayouts holds the folder's lock: an owner-only file taken with
// flock, opened as spacelock opens its own. It waits for another window's
// hold, with one fail-safe for that wait.
func lockNamedLayouts(space, diskID string) (func(), error) {
	dir, err := namedLayoutDir(space, diskID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	fd, err := syscall.Open(filepath.Join(dir, ".lock"), syscall.O_RDWR|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(layoutLockWait)
	for {
		err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				_ = syscall.Flock(fd, syscall.LOCK_UN)
				_ = syscall.Close(fd)
			}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			_ = syscall.Close(fd)
			return nil, err
		}
		if !time.Now().Before(deadline) {
			_ = syscall.Close(fd)
			return nil, fmt.Errorf("another yoloctl window holds the %ss of %s; try again", viewNoun(), space)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func encodeLayout(l savedLayout) ([]byte, error) { return strictyaml.Marshal(l) }

// writeNamedLayout replaces a named layout's file, as a save does: the last
// save wins.
func writeNamedLayout(l savedLayout) error {
	path, err := namedLayoutPath(l.Space, l.DiskID, l.Name)
	if err != nil {
		return err
	}
	unlock, err := lockNamedLayouts(l.Space, l.DiskID)
	if err != nil {
		return err
	}
	defer unlock()
	raw, err := encodeLayout(l)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, raw, 0o600)
}

// createNamedLayout publishes a new name and never replaces a file: a name
// taken meanwhile, in any spelling, is errLayoutExists.
func createNamedLayout(l savedLayout) error {
	path, err := namedLayoutPath(l.Space, l.DiskID, l.Name)
	if err != nil {
		return err
	}
	unlock, err := lockNamedLayouts(l.Space, l.DiskID)
	if err != nil {
		return err
	}
	defer unlock()
	return createLayoutAt(path, l)
}

func createLayoutAt(path string, l savedLayout) error {
	raw, err := encodeLayout(l)
	if err != nil {
		return err
	}
	if err := atomicfile.Create(path, raw, 0o600); errors.Is(err, os.ErrExist) {
		return errLayoutExists
	} else if err != nil {
		return err
	}
	return nil
}

// readNamedLayout loads a named layout. A missing file is none; a file that
// does not decode, or that names another layout, is an error.
func readNamedLayout(space, diskID, name string) (*savedLayout, error) {
	path, err := namedLayoutPath(space, diskID, name)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeNamedLayout(path, raw, space, diskID, layoutKey(name))
}

func decodeNamedLayout(path string, raw []byte, space, diskID, key string) (*savedLayout, error) {
	var l savedLayout
	if err := strictyaml.Decode(raw, &l); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if l.Version != layoutFileVersion || l.Space != space || l.DiskID != diskID || layoutKey(l.Name) != key || validLayoutName(l.Name) != nil {
		return nil, fmt.Errorf("%s: not a version %d %s %q of space %s on this disk", path, layoutFileVersion, viewNoun(), key, space)
	}
	return &l, nil
}

// renameNamedLayout moves a named layout to a new name inside one hold of
// the folder lock: the new name is published without replacing anything,
// then the old file goes. A change of spelling only rewrites the file.
func renameNamedLayout(space, diskID, from, to string) error {
	oldPath, err := namedLayoutPath(space, diskID, from)
	if err != nil {
		return err
	}
	newPath, err := namedLayoutPath(space, diskID, to)
	if err != nil {
		return err
	}
	unlock, err := lockNamedLayouts(space, diskID)
	if err != nil {
		return err
	}
	defer unlock()
	raw, err := os.ReadFile(oldPath)
	if err != nil {
		return err
	}
	l, err := decodeNamedLayout(oldPath, raw, space, diskID, layoutKey(from))
	if err != nil {
		return err
	}
	l.Name = to
	if oldPath == newPath {
		raw, err := encodeLayout(*l)
		if err != nil {
			return err
		}
		return atomicfile.Write(newPath, raw, 0o600)
	}
	if err := createLayoutAt(newPath, *l); err != nil {
		return err
	}
	renameStep()
	if err := os.Remove(oldPath); err != nil {
		return err
	}
	return atomicfile.SyncDir(filepath.Dir(oldPath))
}

// removeNamedLayout deletes a named layout's file; one already gone is done.
func removeNamedLayout(space, diskID, name string) error {
	path, err := namedLayoutPath(space, diskID, name)
	if err != nil {
		return err
	}
	unlock, err := lockNamedLayouts(space, diskID)
	if err != nil {
		return err
	}
	defer unlock()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return atomicfile.SyncDir(filepath.Dir(path))
}

// namedEntry is one named layout found in a space's folder: the spelling
// its file holds and its tab count, or, for a file that cannot be read, its
// file name and why.
type namedEntry struct {
	name       string
	tabs       int
	unreadable string
}

// listNamedLayouts lists every file whose name passes the grammar in lower
// case, sorted; other files, the lock among them, are not listed.
func listNamedLayouts(space, diskID string) ([]namedEntry, error) {
	dir, err := namedLayoutDir(space, diskID)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []namedEntry
	for _, e := range entries {
		key, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok || !e.Type().IsRegular() || key != layoutKey(key) || validLayoutName(key) != nil {
			continue
		}
		path := filepath.Join(dir, e.Name())
		entry := namedEntry{name: key}
		raw, err := os.ReadFile(path)
		var l *savedLayout
		if err == nil {
			l, err = decodeNamedLayout(path, raw, space, diskID, key)
		}
		if err != nil {
			entry.unreadable = err.Error()
		} else {
			entry.name, entry.tabs = l.Name, len(l.Tabs)
		}
		out = append(out, entry)
	}
	slices.SortFunc(out, func(a, b namedEntry) int { return strings.Compare(layoutKey(a.name), layoutKey(b.name)) })
	return out, nil
}
