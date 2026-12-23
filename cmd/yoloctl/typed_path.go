package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// A Mac's volume opens ~/Code and ~/code as the same folder, and the shell
// keeps the typed spelling. Grants, boxes and the VM's folders compare paths as
// text, so a typed path takes the disk's spelling. Tests replace the switch.
var volumeFoldsNames = runtime.GOOS == "darwin"

// canonicalizeTypedPath is canonicalizeMountArg for a path that a person types
// on the host. An existing folder gets the spelling it has on the disk; under a
// saved grant that spells the same folder differently, it follows the grant.
func canonicalizeTypedPath(arg string, grants ...spaceconfig.Mount) (string, bool, error) {
	path, exists, err := canonicalizeMountArg(arg)
	if err != nil || !volumeFoldsNames {
		return path, exists, err
	}
	typed := path
	path = diskSpelling(typed)
	spelled, best := path, 0
	for _, grant := range grants {
		source := filepath.Clean(grant.Source)
		folder := diskSpelling(source)
		// The deepest grant covers the path. Of two grants for one folder, the
		// one that was typed counts.
		if !pathWithinRoot(path, folder) || len(folder) < best || len(folder) == best && !pathWithinRoot(typed, source) {
			continue
		}
		spelled, best = filepath.Join(source, strings.TrimPrefix(path, folder)), len(folder)
	}
	return spelled, exists, nil
}

// diskSpelling gives each existing folder of an absolute path the name that its
// parent lists. What is missing or cannot be read keeps the given name.
func diskSpelling(path string) string {
	spelled := string(filepath.Separator)
	for _, name := range strings.Split(strings.TrimPrefix(path, spelled), string(filepath.Separator)) {
		spelled = filepath.Join(spelled, listedName(spelled, name))
	}
	return spelled
}

func listedName(parent, name string) string {
	dir, err := os.Open(parent)
	if err != nil {
		return name
	}
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(-1)
	if err != nil || slices.Contains(names, name) {
		return name
	}
	info, err := os.Lstat(filepath.Join(parent, name))
	if err != nil {
		return name
	}
	for _, listed := range names {
		// The volume also takes both ways to write an accented letter.
		if !strings.EqualFold(listed, name) && !strings.ContainsFunc(listed, func(r rune) bool { return r > unicode.MaxASCII }) {
			continue
		}
		if other, err := os.Lstat(filepath.Join(parent, listed)); err == nil && os.SameFile(info, other) {
			return listed
		}
	}
	return name
}
