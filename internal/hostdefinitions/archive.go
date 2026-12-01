// Package hostdefinitions backs up registered user definitions separately
// from a space's native declarations and account state.
package hostdefinitions

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/layout"
)

const (
	Agent      = "agent-profile"
	Feature    = "feature"
	Capability = "capability"
	Recipe     = "recipe"
	Screen     = "screen-set"
	TUI        = "tui"
	Template   = "box-template"
	Role       = "box-role"

	// The importer keeps a private comparison of the definition bytes in
	// memory. Apply the same 64 MiB ceiling as native archive declarations.
	maxDefinitions = 64 << 20
	indexName      = "host-definitions/index.json"
)

type Key struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

func (k Key) String() string { return k.Kind + "/" + k.Name }

func (k Key) valid() bool {
	switch k.Kind {
	case Agent, Feature, Capability, Recipe, Screen, Template, Role:
		return layout.ValidateName(k.Kind, k.Name) == nil
	case TUI:
		return k.Name == "settings"
	default:
		return false
	}
}

// allowedFiles returns the required filename first and an optional sibling
// second. Names in the archive never determine arbitrary host paths.
func (k Key) allowedFiles() []string {
	switch k.Kind {
	case Template:
		return []string{"manifest.yaml", "role.md"}
	case Role:
		return []string{"role.md"}
	case TUI:
		return []string{"tui.yaml"}
	default:
		return []string{k.Name + ".yaml"}
	}
}

type File struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Data   []byte `json:"-"`
}

type Item struct {
	Key
	Files  []File `json:"files"`
	SHA256 string `json:"sha256"`
}

// Library is a frozen set of registered definitions. Builtins identifies the
// source catalog without carrying its embedded definitions as user files.
type Library struct {
	Items    []Item `json:"items"`
	Version  string `json:"builtin_version"`
	Builtins string `json:"builtin_sha256"`
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func isDigest(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == sha256.Size && strings.ToLower(value) == value
}

func (item Item) fileDigest() string {
	// File metadata binds size, ordered relative name and content hash.
	// Data is omitted from JSON.
	raw, _ := json.Marshal(item.Files)
	return digest(raw)
}

func newFile(name string, data []byte) File {
	return File{Name: name, Size: int64(len(data)), SHA256: digest(data), Data: data}
}

func (l Library) validate() error {
	if l.Version == "" || !isDigest(l.Builtins) {
		return errors.New("invalid host definitions builtin identity")
	}
	var total int64
	seen := map[string]bool{}
	for _, item := range l.Items {
		folded := strings.ToLower(item.String())
		if !item.valid() || seen[folded] {
			return fmt.Errorf("invalid or duplicate host definition %q", item.Key)
		}
		seen[folded] = true
		names := item.allowedFiles()
		if len(item.Files) < 1 || len(item.Files) > len(names) || item.SHA256 != item.fileDigest() {
			return fmt.Errorf("invalid file list for host definition %s", item.Key)
		}
		for i, file := range item.Files {
			if file.Name != names[i] || file.Size < 0 || !isDigest(file.SHA256) {
				return fmt.Errorf("invalid file for host definition %s", item.Key)
			}
			if file.Size > maxDefinitions-total {
				return errors.New("host definitions exceed the 64 MiB comparison budget")
			}
			total += file.Size
		}
	}
	return nil
}

func itemPath(key Key, name string) string {
	return path.Join("host-definitions", key.Kind, key.Name, name)
}

// Write writes the host-definition part to the caller's private stage file.
func Write(ctx context.Context, out io.Writer, library Library) (result error) {
	if err := library.validate(); err != nil {
		return err
	}
	tw := tar.NewWriter(out)
	defer func() { result = errors.Join(result, tw.Close()) }()
	index, err := json.Marshal(library)
	if err != nil {
		return err
	}
	if len(index) > maxDefinitions {
		return errors.New("host definitions index exceeds the 64 MiB comparison budget")
	}
	if err := writeFile(tw, indexName, index); err != nil {
		return err
	}
	for _, item := range library.Items {
		for _, file := range item.Files {
			if err := ctx.Err(); err != nil {
				return err
			}
			if file.Size != int64(len(file.Data)) || file.SHA256 != digest(file.Data) {
				return fmt.Errorf("host definition %s changed while writing", item.Key)
			}
			if err := writeFile(tw, itemPath(item.Key, file.Name), file.Data); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeFile(tw *tar.Writer, name string, data []byte) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

// Read checks the item index against the complete tar before returning any
// byte for use. It never extracts a path supplied by the archive.
func Read(ctx context.Context, in io.Reader) (Library, error) {
	tr := tar.NewReader(in)
	raw, err := readFile(tr, indexName, -1)
	if err != nil {
		return Library{}, err
	}
	var library Library
	if err := Decode(raw, &library); err != nil {
		return Library{}, fmt.Errorf("invalid host definitions index: %w", err)
	}
	if err := library.validate(); err != nil {
		return Library{}, err
	}
	for i := range library.Items {
		item := &library.Items[i]
		for j := range item.Files {
			if err := ctx.Err(); err != nil {
				return Library{}, err
			}
			file := &item.Files[j]
			raw, err := readFile(tr, itemPath(item.Key, file.Name), file.Size)
			if err != nil {
				return Library{}, err
			}
			if file.SHA256 != digest(raw) {
				return Library{}, fmt.Errorf("host definition %s checksum mismatch", item.Key)
			}
			file.Data = raw
		}
	}
	if _, err := tr.Next(); !errors.Is(err, io.EOF) {
		return Library{}, errors.New("unexpected host definitions archive member")
	}
	// The inner part is written without extra records after its tar trailer.
	if n, err := io.Copy(io.Discard, io.LimitReader(in, 1)); n > 0 || err != nil {
		return Library{}, errors.New("trailing data after host definitions archive")
	}
	return library, nil
}

func readFile(tr *tar.Reader, name string, size int64) ([]byte, error) {
	h, err := tr.Next()
	if err != nil {
		return nil, fmt.Errorf("read host definition %q: %w", name, err)
	}
	if h.Name != name || h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > maxDefinitions ||
		h.Mode != 0600 || size >= 0 && h.Size != size {
		return nil, fmt.Errorf("invalid host definitions archive member, expected %q", name)
	}
	return io.ReadAll(tr)
}

// Decode reads one strict JSON document for a plan, receipt or item index.
func Decode(raw []byte, target any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("trailing host definitions metadata")
	}
	return nil
}

func sortItems(items []Item) {
	slices.SortFunc(items, func(a, b Item) int { return strings.Compare(a.String(), b.String()) })
}
