package boxexport

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Effect is what Copy will do with a host destination, decided as Copy
// decides it, before any byte is read.
type Effect struct {
	Path string // the absolute destination
	// Kind: "create" (a new file or directory), "into" (an entry inside an
	// existing directory), "merge" (a PATH/. merge into an existing
	// directory), "replace" (an existing regular file, with Overwrite) or
	// "refuse" (Copy would refuse; Reason says why).
	Kind   string
	Reason string
}

// Resolve is the effect Copy(destination, o) would have now, without
// opening, staging or writing anything. A command card's ⚠ Confirm names
// it, and the copy compares it again before it starts.
func Resolve(destination string, o Options) (Effect, error) {
	if destination == "" || destination == "-" {
		return Effect{}, errors.New("filesystem export needs a host destination")
	}
	abs, err := filepath.Abs(destination)
	if err != nil {
		return Effect{}, err
	}
	e := Effect{Path: abs}
	info, err := os.Lstat(abs)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if strings.HasSuffix(destination, string(filepath.Separator)) {
			e.Kind, e.Reason = "refuse", "destination directory must already exist"
		} else {
			e.Kind = "create"
		}
	case err != nil:
		return Effect{}, err
	case info.IsDir() && o.Contents:
		e.Kind = "merge"
	case info.IsDir():
		e.Kind = "into"
	case !info.Mode().IsRegular():
		e.Kind, e.Reason = "refuse", "destination is a link or special file; not followed or replaced"
	case o.Contents:
		e.Kind, e.Reason = "refuse", "directory contents cannot replace a file"
	case !o.Overwrite:
		e.Kind, e.Reason = "refuse", "destination already exists (use --overwrite for a regular file)"
	default:
		e.Kind = "replace"
	}
	return e, nil
}
