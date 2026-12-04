// Package gosource provides the shipping Go helper inputs to the controller.
package gosource

import (
	"embed"
	"io/fs"
)

// The build stages this same directory as a standalone module. Keeping the
// module declaration under go.mod.in lets the parent embed the entire tree.
//
//go:embed all:_src
var files embed.FS

// Source exposes the original module-relative names to the v1 source walker.
func Source() fs.FS {
	tree, err := fs.Sub(files, "_src")
	if err != nil {
		panic(err)
	}
	return moduleFS{tree}
}

type moduleFS struct{ fs.FS }

func (m moduleFS) Open(name string) (fs.File, error) {
	if name == "go.mod" {
		name = "go.mod.in"
	}
	return m.FS.Open(name)
}
