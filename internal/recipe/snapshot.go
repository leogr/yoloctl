package recipe

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/leogr/yoloctl/internal/safepath"
)

// Snapshot contains the named recipe and exactly the screen sets it declares.
// It carries bytes so the runner can resolve screens without reopening a
// catalog that may have changed.
type Snapshot struct {
	Recipe  Item
	Screens map[string]Item
}

// ErrCatalogUnavailable distinguishes a missing catalog mount from a missing
// recipe or screen in an otherwise reachable catalog.
var ErrCatalogUnavailable = errors.New("recipe catalog directory is absent")

// NamedSnapshot reads from a trusted catalog root without following links.
func NamedSnapshot(root, name string, maxDocument int64) (Snapshot, error) {
	return snapshot(name, func(name string) (string, []byte, error) {
		if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
			return "", nil, fmt.Errorf("%w: %w", ErrCatalogUnavailable, &MissingItem{Name: name})
		} else if err != nil {
			return "", nil, err
		}
		rel := filepath.FromSlash(name) + ".yaml"
		raw, err := safepath.ReadFile(root, rel, maxDocument)
		return filepath.Join(root, rel), raw, err
	})
}

func snapshot(name string, read func(string) (string, []byte, error)) (Snapshot, error) {
	if strings.HasPrefix(name, ScreensPrefix) {
		return Snapshot{}, errors.New("choose a named recipe rather than a screen set")
	}
	capture := func() (Snapshot, error) {
		it, err := lookup(name, read)
		if err != nil {
			return Snapshot{}, err
		}
		r, err := ParseRecipe(it.Raw)
		if err != nil {
			return Snapshot{}, fmt.Errorf("recipe %s: %w", name, err)
		}
		s := Snapshot{Recipe: it, Screens: map[string]Item{}}
		for _, set := range r.Screens {
			full := ScreensPrefix + set
			if _, seen := s.Screens[full]; seen {
				continue
			}
			item, err := lookup(full, read)
			if err != nil {
				return Snapshot{}, fmt.Errorf("recipe %s: %w", name, err)
			}
			s.Screens[full] = item
		}
		return s, nil
	}
	same := func(a, b Item) bool {
		return a.Name == b.Name && a.Source == b.Source && bytes.Equal(a.Raw, b.Raw)
	}
	for range 3 {
		first, err := capture()
		if err != nil {
			return Snapshot{}, err
		}
		check, err := capture()
		if err != nil {
			return Snapshot{}, err
		}
		if same(first.Recipe, check.Recipe) && maps.EqualFunc(first.Screens, check.Screens, same) {
			return first, nil
		}
	}
	return Snapshot{}, fmt.Errorf("recipe %q or its screen sets changed while reading them; retry", name)
}

func (s Snapshot) Parse() (*Recipe, error) {
	r, err := ParseRecipe(s.Recipe.Raw)
	if err != nil {
		return nil, err
	}
	r.lookupScreen = func(name string) (Item, error) {
		if item, ok := s.Screens[name]; ok {
			return item, nil
		}
		return Item{}, fmt.Errorf("screen set %q is missing from recipe %q: %w", name, s.Recipe.Name, fs.ErrNotExist)
	}
	return r, nil
}
