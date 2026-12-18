package recipe

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/leogr/yoloctl/internal/layout"
)

// Recipes are found like features: built-ins embedded in yoloctl, the
// person's own files under Dir() (screen sets under its screens/ directory),
// or a file passed by path. A custom item may not reuse a
// built-in name; it is copied to a new name instead.

//go:embed builtin
var builtinFS embed.FS

// ScreensPrefix names screen sets in the catalog: screens/claude.
const ScreensPrefix = "screens/"

// Catalog is the directory for named recipes and screen sets.
const Catalog = "recipes"

// Source says where an item came from.
type Source string

const (
	SourceBuiltin Source = "built-in"
	SourceCustom  Source = "custom"
	SourceFile    Source = "file"
)

// Item is one catalog entry with its raw bytes.
type Item struct {
	Name   string
	Source Source
	Path   string // the custom or given file; empty for a built-in
	Raw    []byte
}

// Dir is the custom recipe catalog: recipes/ under the yoloctl config root,
// beside features/ and capabilities/. It is built here, not in layout, so the
// packages the box helper and the VM guest link stay unchanged.
func Dir() (string, error) {
	root, err := layout.ConfigRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, Catalog), nil
}

// BuiltinNames lists built-in recipes and screen sets (screens/NAME).
func BuiltinNames() []string {
	var out []string
	_ = fs.WalkDir(builtinFS, "builtin", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".yaml") {
			return err
		}
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(p, "builtin/"), ".yaml"))
		return nil
	})
	sort.Strings(out)
	return out
}

// IsBuiltin reports whether name is a built-in recipe or screen set.
func IsBuiltin(name string) bool {
	_, err := builtinFS.ReadFile("builtin/" + name + ".yaml")
	return err == nil
}

// ValidateName checks a catalog name: NAME or screens/NAME.
func ValidateName(name string) error {
	base := strings.TrimPrefix(name, ScreensPrefix)
	kind := "recipe"
	if base != name {
		kind = "recipe screen set"
	}
	return layout.ValidateName(kind, base)
}

// CustomPath is the file of a custom item.
func CustomPath(name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.FromSlash(name)+".yaml"), nil
}

// CustomNames lists the person's own recipes and screen sets. A file reusing
// a built-in name is an error, as for features.
func CustomNames() ([]string, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, sub := range []string{"", "screens"} {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".yaml")
			if sub != "" {
				name = ScreensPrefix + name
			}
			if IsBuiltin(name) {
				return nil, fmt.Errorf("%s: %q is a built-in; custom items may not reuse a built-in name (copy it to a new name instead)", filepath.Join(dir, sub, e.Name()), name)
			}
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// MissingItem identifies a requested recipe or screen set that is unavailable.
type MissingItem struct{ Name string }

func (e *MissingItem) Error() string {
	return fmt.Sprintf("no recipe or screen set %q (see yoloctl recipe ls)", e.Name)
}

// Lookup finds a built-in or custom item by name.
func Lookup(name string) (Item, error) {
	return lookup(name, func(name string) (string, []byte, error) {
		p, err := CustomPath(name)
		if err != nil {
			return "", nil, err
		}
		raw, err := os.ReadFile(p)
		return p, raw, err
	})
}

func lookup(name string, custom func(string) (string, []byte, error)) (Item, error) {
	if err := ValidateName(name); err != nil {
		return Item{}, err
	}
	if raw, err := builtinFS.ReadFile(path.Join("builtin", name+".yaml")); err == nil {
		return Item{Name: name, Source: SourceBuiltin, Raw: raw}, nil
	}
	p, raw, err := custom(name)
	if errors.Is(err, fs.ErrNotExist) {
		return Item{}, &MissingItem{Name: name}
	}
	if err != nil {
		return Item{}, err
	}
	return Item{Name: name, Source: SourceCustom, Path: p, Raw: raw}, nil
}

// FromFile reads a recipe given by path (an operator box may write one).
func FromFile(p string) (Item, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return Item{}, err
	}
	name := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	return Item{Name: name, Source: SourceFile, Path: p, Raw: raw}, nil
}

// Exists reports whether name is a built-in or custom item.
func Exists(name string) (bool, error) {
	if IsBuiltin(name) {
		return true, nil
	}
	p, err := CustomPath(name)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// screenSet loads a screen set by catalog name (without the prefix).
func screenSet(name string, lookup func(string) (Item, error)) (*ScreenSet, error) {
	it, err := lookup(ScreensPrefix + name)
	if err != nil {
		return nil, err
	}
	s, err := ParseScreenSet(it.Raw)
	if err != nil {
		return nil, fmt.Errorf("screen set %s: %w", name, err)
	}
	if err := s.Validate(); err != nil {
		return nil, fmt.Errorf("screen set %s: %w", name, err)
	}
	return s, nil
}

// ScreensFor resolves the screens a recipe uses for a box's adapter: its extra
// screens first, then the named set's, each in file order. ok is false when the
// recipe names no screens for that adapter.
func (r *Recipe) ScreensFor(agent string) (*Screens, bool, error) {
	setName, hasSet := r.Screens[agent]
	extra, hasExtra := r.ExtraScreens[agent]
	if !hasSet && !hasExtra {
		return nil, false, nil
	}
	out := newScreens(agent, setName)
	for _, name := range r.extraOrder[agent] {
		out.add(name, extra[name])
	}
	if hasSet {
		find := r.lookupScreen
		if find == nil {
			find = Lookup
		}
		set, err := screenSet(setName, find)
		if err != nil {
			return nil, true, err
		}
		out.cursorHint = set.CursorHint
		for _, name := range set.order {
			out.add(name, set.Screens[name])
		}
	}
	return out, true, nil
}
