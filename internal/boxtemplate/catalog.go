// Package boxtemplate loads host box templates.
package boxtemplate

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/assets"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/layout"
	"golang.org/x/sys/unix"
)

const (
	TemplateKind    = "box-template"
	ManifestFile    = "manifest.yaml"
	TemplateCatalog = "box-templates"
	builtinCatalog  = "team/" + boxskills.TeamName + "/templates"
	// Match the native controller's document allowance. Selectors never read
	// a file outside the catalog item.
	maxDocument = 1 << 20
)

type Key struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

func (k Key) Directory() (string, error) {
	if err := layout.ValidateName(k.Kind, k.Name); err != nil {
		return "", err
	}
	switch k.Kind {
	case TemplateKind:
		return filepath.Join(TemplateCatalog, k.Name), nil
	default:
		return "", fmt.Errorf("unknown template catalog kind %q", k.Kind)
	}
}

type File struct {
	Name string // relative to the item directory
	Data []byte
}

type Item struct {
	Key          Key
	Files        []File // the complete group, in canonical file order
	Digest       string
	Dependencies []Key
}

type Template struct {
	Reference string
	Digest    string
	Settings  Settings
	Variants  []Variant
}

func Load(root, reference string) (Template, error) {
	item, err := ReadTemplateItem(root, reference)
	if err != nil {
		return Template{}, err
	}
	settings, variants, err := parseManifest(item.Files[0].Data)
	if err != nil {
		return Template{}, fmt.Errorf("template %s: %w", reference, err)
	}
	return Template{Reference: reference, Digest: item.Digest, Settings: settings, Variants: variants}, nil
}

func ReadTemplateItem(root, reference string) (Item, error) {
	switch reference {
	case "builtin/chat-reviewer":
		return Item{}, errors.New("template builtin/chat-reviewer was retired. Use architect and preview it with --template architect. Add --workdir-mode ephemeral to keep the ephemeral workdir")
	case "builtin/project-developer":
		return Item{}, errors.New("template builtin/project-developer was retired. Use dev and preview it with --template dev")
	}
	namespace, name, qualified := strings.Cut(reference, "/")
	if qualified && namespace != "user" {
		return Item{}, fmt.Errorf("invalid template reference %q. Use a built-in name from yoloctl box template ls or user/NAME", reference)
	}
	if !qualified {
		name = reference
	}
	key := Key{Kind: TemplateKind, Name: name}
	if err := layout.ValidateName(key.Kind, key.Name); err != nil {
		return Item{}, err
	}
	if qualified {
		item, err := ReadItem(root, key)
		if err != nil {
			return Item{}, fmt.Errorf("%s %s: %w", key.Kind, reference, err)
		}
		return item, nil
	}
	files, err := readFiles(func(name string) ([]byte, error) {
		return assets.BoxTeamSkill.ReadFile(builtinCatalog + "/" + key.Name + "/" + name)
	})
	if errors.Is(err, fs.ErrNotExist) {
		return Item{}, fmt.Errorf("unknown built-in template %q. Use yoloctl box template ls: %w", reference, fs.ErrNotExist)
	}
	if err != nil {
		return Item{}, fmt.Errorf("%s %s: %w", key.Kind, reference, err)
	}
	return parseItem(key, files)
}

func TemplateReferences(root string) ([]string, error) {
	entries, err := assets.BoxTeamSkill.ReadDir(builtinCatalog)
	if err != nil {
		return nil, err
	}
	refs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			refs = append(refs, entry.Name())
		}
	}
	dir, err := OpenCatalog(root, TemplateKind)
	if errors.Is(err, fs.ErrNotExist) {
		return refs, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	for _, name := range names {
		if !strings.HasPrefix(name, ".") && layout.ValidateName(TemplateKind, name) == nil {
			refs = append(refs, "user/"+name)
		}
	}
	return refs, nil
}

// ReadItem reads one complete user item through a single directory descriptor.
// Re-reading catches in-place changes while a private snapshot is captured.
func ReadItem(root string, key Key) (Item, error) {
	_, err := key.Directory()
	if err != nil {
		return Item{}, err
	}
	parent, err := OpenCatalog(root, key.Kind)
	if err != nil {
		return Item{}, err
	}
	defer func() { _ = parent.Close() }()
	dir, err := openItemAt(parent, key.Name)
	if err != nil {
		return Item{}, err
	}
	defer func() { _ = dir.Close() }()
	return readDirectory(dir, key)
}

func catalogDirectory(kind string) (string, error) {
	switch kind {
	case TemplateKind:
		return TemplateCatalog, nil
	default:
		return "", fmt.Errorf("unknown template catalog kind %q", kind)
	}
}

func OpenCatalog(root, kind string) (*os.File, error) {
	directory, err := catalogDirectory(kind)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Open(root, catalogDirectoryFlags, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open catalog root", Path: root, Err: err}
	}
	base := os.NewFile(uintptr(fd), root)
	defer func() { _ = base.Close() }()
	return openItemAt(base, directory)
}

func readDirectory(dir *os.File, key Key) (Item, error) {
	read := func() ([]File, error) {
		return readFiles(func(name string) ([]byte, error) {
			return readCatalogFile(dir, name)
		})
	}
	files, err := read()
	if err != nil {
		return Item{}, err
	}
	check, err := read()
	if err != nil {
		return Item{}, err
	}
	if digestFiles(files) != digestFiles(check) {
		return Item{}, errors.New("catalog item changed while reading; retry")
	}
	return parseItem(key, files)
}

func readFiles(read func(string) ([]byte, error)) ([]File, error) {
	raw, err := read(ManifestFile)
	if err != nil {
		return nil, err
	}
	if _, err := read("role.md"); err == nil {
		return nil, errors.New("put role: NAME-OR-PATH in manifest.yaml and move role.md into the role folder as ROLE.md")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return []File{{Name: ManifestFile, Data: raw}}, nil
}

func parseItem(key Key, files []File) (Item, error) {
	settings, variants, err := parseManifest(files[0].Data)
	if err != nil {
		return Item{}, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	dependencies := settings.dependencies()
	for _, variant := range variants {
		dependencies = append(dependencies, variant.Settings.dependencies()...)
	}
	slices.SortFunc(dependencies, compareKeys)
	return Item{Key: key, Files: files, Digest: digestFiles(files), Dependencies: slices.Compact(dependencies)}, nil
}

func digestFiles(files []File) string {
	hash := sha256.New()
	for _, file := range files {
		hash.Write(binary.BigEndian.AppendUint64(nil, uint64(len(file.Name))))
		hash.Write([]byte(file.Name))
		hash.Write(binary.BigEndian.AppendUint64(nil, uint64(len(file.Data))))
		hash.Write(file.Data)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// Inventory enumerates the user definitions owned by this catalog. Private
// staging names and embedded definitions do not enter the host archive.
func Inventory(root string) ([]Item, error) {
	dir, err := OpenCatalog(root, TemplateKind)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	return readCatalog(root, TemplateKind, names)
}

func readCatalog(root, kind string, names []string) ([]Item, error) {
	slices.Sort(names)
	folded := map[string]string{}
	var items []Item
	for _, name := range names {
		if strings.HasPrefix(name, ".") {
			continue
		}
		fold := strings.ToLower(name)
		if previous, exists := folded[fold]; exists {
			return nil, fmt.Errorf("catalog names %q and %q differ only by case", previous, name)
		}
		folded[fold] = name
		item, err := ReadItem(root, Key{Kind: kind, Name: name})
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", kind, name, err)
		}
		items = append(items, item)
	}
	return items, nil
}
