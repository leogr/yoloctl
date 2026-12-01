package boxtemplate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/hostcatalog"
	"github.com/leogr/yoloctl/internal/safepath"
)

// PublishItem publishes a complete, synced staging directory using the
// caller's shared catalog lock. An empty expected digest requires absence. A
// replacement leaves the displaced directory at staged for receipt recovery.
func PublishItem(lock *hostcatalog.Lock, key Key, expectedDigest, staged string) (Item, error) {
	if lock == nil || lock.Root() == "" {
		return Item{}, errors.New("publication requires the host catalog lock")
	}
	if len(staged) < 2 || !strings.HasPrefix(staged, ".") || staged == ".." || filepath.Base(staged) != staged {
		return Item{}, errors.New("catalog stage must be a private sibling directory name")
	}
	if _, err := key.Directory(); err != nil {
		return Item{}, err
	}
	parent, err := OpenCatalog(lock.Root(), key.Kind)
	if err != nil {
		return Item{}, err
	}
	defer func() { _ = parent.Close() }()
	siblings, err := parent.Readdirnames(-1)
	if err != nil {
		return Item{}, err
	}
	for _, name := range siblings {
		if name != key.Name && strings.EqualFold(name, key.Name) {
			return Item{}, fmt.Errorf("catalog item %s conflicts with existing name %s", key.Name, name)
		}
	}
	stage, err := openItemAt(parent, staged)
	if err != nil {
		return Item{}, err
	}
	defer func() { _ = stage.Close() }()
	item, err := readDirectory(stage, key)
	if err != nil {
		return Item{}, err
	}
	names, err := stage.Readdirnames(-1)
	if err != nil || len(names) != len(item.Files) {
		return Item{}, errors.New("catalog stage contains files outside the selected item")
	}
	existing, err := openItemAt(parent, key.Name)
	if err == nil {
		defer func() { _ = existing.Close() }()
		if expectedDigest == "" {
			return Item{}, errors.New("catalog item already exists; review it before replacing")
		}
		current, err := readDirectory(existing, key)
		if err != nil {
			return Item{}, err
		}
		if current.Digest != expectedDigest {
			return Item{}, errors.New("catalog item changed after review")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Item{}, err
	} else if expectedDigest != "" {
		return Item{}, errors.New("reviewed catalog item is no longer present")
	}
	parentFD := int(parent.Fd())
	if err := publishDirectory(parentFD, staged, key.Name, expectedDigest != ""); err != nil {
		return Item{}, fmt.Errorf("publish catalog item %s: %w", key.Name, err)
	}
	if err := parent.Sync(); err != nil {
		return item, &atomicfile.CommitError{Err: err}
	}
	return item, nil
}

// AddItem stages and publishes a new user item with the catalog lock held.
func AddItem(lock *hostcatalog.Lock, key Key, files []File) (Item, error) {
	if lock == nil || lock.Root() == "" {
		return Item{}, errors.New("publication requires the host catalog lock")
	}
	rel, err := key.Directory()
	if err != nil {
		return Item{}, err
	}
	parent := filepath.Dir(rel)
	if err := safepath.PrivateDirectory(lock.Root(), parent, os.Geteuid(), os.Getegid()); err != nil {
		return Item{}, err
	}
	stage, err := os.MkdirTemp(filepath.Join(lock.Root(), parent), ".stage-")
	if err != nil {
		return Item{}, err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	for _, file := range files {
		if file.Name != ManifestFile && file.Name != "role.md" {
			return Item{}, fmt.Errorf("unexpected catalog file %q", file.Name)
		}
		if err := safepath.WriteFile(stage, file.Name, file.Data, 0600); err != nil {
			return Item{}, err
		}
	}
	return PublishItem(lock, key, "", filepath.Base(stage))
}
