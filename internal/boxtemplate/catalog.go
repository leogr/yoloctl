// Package boxtemplate loads host box settings and role instructions.
package boxtemplate

import (
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/layout"
	"golang.org/x/sys/unix"
)

const (
	TemplateKind    = "box-template"
	RoleKind        = "box-role"
	ManifestFile    = "manifest.yaml"
	TemplateCatalog = "box-templates"
	RoleCatalog     = "box-roles"
	// Match the native controller's document allowance. Selectors never read
	// a file outside the catalog item.
	maxDocument = 1 << 20
)

//go:embed builtin
var builtin embed.FS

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
	case RoleKind:
		return filepath.Join(RoleCatalog, k.Name), nil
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
	Role      *boxrole.Snapshot
}

func Load(root, reference string) (Template, error) {
	item, err := ReadTemplateItem(root, reference)
	if err != nil {
		return Template{}, err
	}
	settings, err := parseSettings(item.Files[0].Data)
	if err != nil {
		return Template{}, fmt.Errorf("template %s: %w", reference, err)
	}
	result := Template{Reference: reference, Digest: item.Digest, Settings: settings}
	if len(item.Files) == 2 {
		result.Role, err = boxrole.New(reference+"/"+boxrole.FileName, item.Files[1].Data)
	}
	return result, err
}

func ReadTemplateItem(root, reference string) (Item, error) {
	return selectedItem(root, TemplateKind, reference)
}

func TemplateReferences(root string) ([]string, error) {
	entries, err := builtin.ReadDir("builtin")
	if err != nil {
		return nil, err
	}
	refs := make([]string, 0, len(entries))
	for _, entry := range entries {
		refs = append(refs, "builtin/"+entry.Name())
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

func LoadRole(root, reference string) (*boxrole.Snapshot, error) {
	item, err := selectedItem(root, RoleKind, reference)
	if err != nil {
		return nil, err
	}
	return boxrole.New(reference, item.Files[0].Data)
}

func selectedItem(root, kind, reference string) (Item, error) {
	namespace, name, ok := strings.Cut(reference, "/")
	if !ok || (namespace != "builtin" && namespace != "user") {
		return Item{}, fmt.Errorf("%q must be a qualified builtin/NAME or user/NAME reference", reference)
	}
	key := Key{Kind: kind, Name: name}
	if _, err := key.Directory(); err != nil {
		return Item{}, err
	}
	if namespace == "user" {
		item, err := ReadItem(root, key)
		if err != nil {
			return Item{}, fmt.Errorf("%s %s: %w", kind, reference, err)
		}
		return item, nil
	}
	files, err := readFiles(kind, func(name string) ([]byte, error) {
		return builtin.ReadFile("builtin/" + key.Name + "/" + name)
	})
	if err != nil {
		return Item{}, fmt.Errorf("%s %s: %w", kind, reference, err)
	}
	return parseItem(key, files)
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
	case RoleKind:
		return RoleCatalog, nil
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
		return readFiles(key.Kind, func(name string) ([]byte, error) {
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

func readFiles(kind string, read func(string) ([]byte, error)) ([]File, error) {
	primary := ManifestFile
	if kind == RoleKind {
		primary = boxrole.FileName
	}
	raw, err := read(primary)
	if err != nil {
		return nil, err
	}
	files := []File{{Name: primary, Data: raw}}
	if kind == TemplateKind {
		role, err := read(boxrole.FileName)
		if err == nil {
			files = append(files, File{Name: boxrole.FileName, Data: role})
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return files, nil
}

func parseItem(key Key, files []File) (Item, error) {
	item := Item{Key: key, Files: files, Digest: digestFiles(files)}
	if key.Kind == TemplateKind {
		settings, err := parseSettings(files[0].Data)
		if err != nil {
			return Item{}, fmt.Errorf("%s: %w", ManifestFile, err)
		}
		item.Dependencies = settings.dependencies()
	}
	if files[len(files)-1].Name == boxrole.FileName {
		if _, err := boxrole.New(key.Name+"/"+boxrole.FileName, files[len(files)-1].Data); err != nil {
			return Item{}, err
		}
	}
	return item, nil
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
	var items []Item
	for _, kind := range []string{TemplateKind, RoleKind} {
		dir, err := OpenCatalog(root, kind)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		names, err := dir.Readdirnames(-1)
		_ = dir.Close()
		if err != nil {
			return nil, err
		}
		group, err := readCatalog(root, kind, names)
		if err != nil {
			return nil, err
		}
		items = append(items, group...)
	}
	return items, nil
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
