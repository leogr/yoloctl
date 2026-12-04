// Package rusthelperinputs gives controller-side release tools the Rust command's
// compiled source and dependency identity independently of any release manifest.
package rusthelperinputs

import (
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"io/fs"
	"slices"
	"sync"
)

//go:embed all:src launcher/launcher.sh Cargo.toml Cargo.lock build.rs build-release.py rustc-remap.py
var crate embed.FS

type Identity struct {
	Schema             uint32 `json:"schema"`
	SourceSHA256       string `json:"source_sha256"`
	DependenciesSHA256 string `json:"dependencies_sha256"`
}

var current = sync.OnceValues(func() (Identity, error) { return identify(crate) })

// Current never reads a checkout or invokes Cargo on the controller.
func Current() (Identity, error) { return current() }

const launcherPath = "launcher/launcher.sh"

func identify(tree fs.FS) (Identity, error) {
	names := []string{"Cargo.toml", "build.rs", "build-release.py", "rustc-remap.py", launcherPath}
	err := fs.WalkDir(tree, "src", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, name)
		}
		return err
	})
	if err != nil {
		return Identity{}, err
	}
	slices.Sort(names)
	hash := sha256.New()
	var length [8]byte
	for _, name := range names {
		data, err := fs.ReadFile(tree, name)
		if err != nil {
			return Identity{}, err
		}
		for _, field := range [][]byte{[]byte(name), data} {
			binary.BigEndian.PutUint64(length[:], uint64(len(field)))
			hash.Write(length[:])
			hash.Write(field)
		}
	}
	lock, err := fs.ReadFile(tree, "Cargo.lock")
	if err != nil {
		return Identity{}, err
	}
	dependencies := sha256.Sum256(lock)
	return Identity{1, hex.EncodeToString(hash.Sum(nil)), hex.EncodeToString(dependencies[:])}, nil
}
