package hostdefinitions

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/safepath"
)

// A location is relative to the explicit host or prospective config root.
// Grouped items use the whole directory as the publication unit.
type location struct {
	path    string
	grouped bool
}

type registry struct {
	kind    string
	path    func() (string, error)
	builtin func(string) bool
}

var registries = []registry{
	{kind: Agent, path: layout.AgentsDir, builtin: agentprofile.IsBuiltin},
	{kind: Feature, path: layout.FeaturesDir, builtin: features.IsBuiltin},
	{kind: Capability, path: layout.CapabilitiesDir, builtin: capabilities.IsBuiltin},
	{kind: Recipe, path: recipe.Dir, builtin: recipe.IsBuiltin},
	{kind: Screen, path: recipeScreensDir, builtin: func(name string) bool { return recipe.IsBuiltin(recipe.ScreensPrefix + name) }},
}

func recipeScreensDir() (string, error) {
	root, err := recipe.Dir()
	return filepath.Join(root, "screens"), err
}

func relativePath(owner func() (string, error)) (string, error) {
	root, err := layout.ConfigRoot()
	if err != nil {
		return "", err
	}
	owned, err := owner()
	if err != nil {
		return "", err
	}
	return filepath.Rel(root, owned)
}

func liveLocation(key Key) (location, error) {
	if !key.valid() {
		return location{}, fmt.Errorf("invalid host definition %s", key)
	}
	if key.Kind == Role {
		return location{}, fmt.Errorf("extract the old Markdown for %s into a box-visible role folder as ROLE.md and select it with box set --role", key.Name)
	}
	if key.Kind == Template {
		dir, err := (boxtemplate.Key{Kind: key.Kind, Name: key.Name}).Directory()
		return location{path: dir, grouped: true}, err
	}
	for _, reg := range registries {
		if reg.kind != key.Kind {
			continue
		}
		if reg.builtin != nil && reg.builtin(key.Name) {
			return location{}, fmt.Errorf("%s is a built-in definition", key)
		}
		dir, err := relativePath(reg.path)
		return location{path: filepath.Join(dir, key.Name+".yaml")}, err
	}
	rel, err := relativePath(layout.TUIPath)
	return location{path: rel}, err
}

// Inventory captures only registered files, including definitions that no
// space currently uses. It never follows a linked catalog file or directory.
func Inventory(ctx context.Context, root, version, builtin string) (Library, error) {
	library := Library{Version: version, Builtins: builtin}
	remaining := int64(maxDefinitions)
	add := func(key Key, loc location) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		item, err := readItem(root, key, loc, remaining)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", key, err)
		}
		library.Items = append(library.Items, item)
		for _, file := range item.Files {
			remaining -= file.Size
		}
		return nil
	}
	for _, reg := range registries {
		dir, err := relativePath(reg.path)
		if err != nil {
			return Library{}, err
		}
		f, err := openDirectory(root, dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return Library{}, fmt.Errorf("open %s catalog: %w", reg.kind, err)
		}
		entries, err := f.ReadDir(-1)
		if err := errors.Join(err, f.Close()); err != nil {
			return Library{}, fmt.Errorf("read %s catalog: %w", reg.kind, err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".yaml") {
				continue
			}
			name = strings.TrimSuffix(name, ".yaml")
			key := Key{Kind: reg.kind, Name: name}
			if !key.valid() || reg.kind == Agent && reg.builtin(name) {
				continue // the normal agent catalog ignores these
			}
			loc, err := liveLocation(key)
			if err != nil {
				return Library{}, err
			}
			if err := add(key, loc); err != nil {
				return Library{}, err
			}
		}
	}
	groups, err := boxtemplate.Inventory(root)
	if err != nil {
		return Library{}, fmt.Errorf("read template inventory: %w", err)
	}
	for _, group := range groups {
		item := fromGroupedItem(group)
		for _, file := range item.Files {
			remaining -= file.Size
		}
		if remaining < 0 {
			return Library{}, errors.New("host definitions exceed the 64 MiB comparison budget")
		}
		library.Items = append(library.Items, item)
	}
	tui := Key{Kind: TUI, Name: "settings"}
	loc, err := liveLocation(tui)
	if err != nil {
		return Library{}, err
	}
	if err := add(tui, loc); err != nil {
		return Library{}, err
	}
	sortItems(library.Items)
	if err := library.validate(); err != nil {
		return Library{}, err
	}
	return library, nil
}

func fromGroupedItem(group boxtemplate.Item) Item {
	item := Item{Key: Key{Kind: group.Key.Kind, Name: group.Key.Name}}
	for _, file := range group.Files {
		item.Files = append(item.Files, newFile(file.Name, file.Data))
	}
	item.SHA256 = item.fileDigest()
	return item
}

func readItem(root string, key Key, loc location, remaining int64) (Item, error) {
	item := Item{Key: key}
	names := key.allowedFiles()
	if !loc.grouped {
		raw, err := safepath.ReadFile(root, loc.path, remaining)
		if err != nil {
			return Item{}, err
		}
		item.Files = []File{newFile(names[0], raw)}
		item.SHA256 = item.fileDigest()
		return item, nil
	}

	dir, err := openDirectory(root, loc.path)
	if err != nil {
		return Item{}, err
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return Item{}, err
	}
	// The Finder leaves this file with its view settings in every folder it
	// shows. Anything else, also a folder of that name, still refuses: a
	// replaced folder is deleted with its contents.
	entries = slices.DeleteFunc(entries, func(entry fs.DirEntry) bool {
		return entry.Name() == ".DS_Store" && entry.Type().IsRegular()
	})
	if len(entries) == 0 || len(entries) > len(names) {
		return Item{}, errors.New("definition directory has unexpected files")
	}
	for i, name := range names {
		raw, err := readDirectoryFile(dir, name, remaining)
		if i > 0 && errors.Is(err, fs.ErrNotExist) {
			break // only a template's sibling role is optional
		}
		if err != nil {
			return Item{}, fmt.Errorf("read grouped file %s: %v", name, err)
		}
		item.Files = append(item.Files, newFile(name, raw))
		remaining -= int64(len(raw))
	}
	if len(item.Files) != len(entries) {
		return Item{}, errors.New("definition directory has unexpected files")
	}
	item.SHA256 = item.fileDigest()
	return item, nil
}

// Materialize writes a private catalog snapshot consumed by normal catalog
// loaders. All destinations come from the registry.
func Materialize(ctx context.Context, root string, items []Item) error {
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Retired standalone roles stay in the archive for review and recovery.
		if item.Kind == Role {
			continue
		}
		loc, err := liveLocation(item.Key)
		if err != nil {
			return err
		}
		if err := materializeItem(root, loc, item); err != nil {
			return fmt.Errorf("stage %s: %w", item.Key, err)
		}
	}
	return nil
}

func materializeItem(root string, loc location, item Item) error {
	for _, file := range item.Files {
		relative := loc.path
		if loc.grouped {
			relative = filepath.Join(relative, file.Name)
		}
		if err := safepath.CreateFile(root, relative, file.Data, 0600); err != nil {
			return err
		}
	}
	return nil
}

// CanonicalRoot allows a user-selected alias for the config root while the
// registered paths below it are read without following links.
func CanonicalRoot() (string, error) {
	root, err := layout.ConfigRoot()
	if err != nil {
		return "", err
	}
	canonical, err := filepath.EvalSymlinks(root)
	if errors.Is(err, os.ErrNotExist) {
		return root, nil
	}
	return canonical, err
}
