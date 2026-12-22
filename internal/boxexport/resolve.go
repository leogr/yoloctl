package boxexport

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Effect is what Copy will do with a host destination, decided as Copy
// decides it, before any byte is read.
type Effect struct {
	// Path is the host path the copy publishes: the destination itself, or
	// for a named source into an existing directory, its entry there.
	Path string
	// Kind: "create" (a new file or directory), "merge" (into an existing
	// directory: a PATH/. merge, or a named directory onto one of that
	// name), "replace" (an existing regular file, with Overwrite) or
	// "refuse" (Copy would refuse; Reason says why).
	Kind   string
	Reason string
}

// Resolve is the effect Copy(destination, o) would have now for a source
// whose archive entry is named child (its base name; unused for a PATH/.
// merge), without staging or writing anything. It opens the destination's
// parent as Copy does. A command card's ⚠ Confirm names it, and the copy
// compares it again right before publication.
func Resolve(destination string, o Options, child string) (Effect, error) {
	if destination == "" || destination == "-" {
		return Effect{}, errors.New("filesystem export needs a host destination")
	}
	abs, err := filepath.Abs(destination)
	if err != nil {
		return Effect{}, err
	}
	e := Effect{Path: abs}
	parentName, base := filepath.Dir(abs), filepath.Base(abs)
	if abs == string(filepath.Separator) {
		parentName, base = abs, "."
	}
	parent, err := openHostDirectory(parentName)
	if err != nil {
		e.Kind, e.Reason = "refuse", fmt.Sprintf("its folder %s cannot be opened: %v", parentName, err)
		return e, nil
	}
	defer func() { _ = parent.close() }()
	existing, statErr := parent.stat(base)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return Effect{}, statErr
	}
	exists := statErr == nil
	switch {
	case (!exists || existing.regular()) && strings.HasSuffix(destination, string(filepath.Separator)):
		e.Kind, e.Reason = "refuse", "destination directory must already exist"
	case !exists:
		e.Kind = "create"
	case !existing.directory() && !existing.regular():
		e.Kind, e.Reason = "refuse", "destination is a link or special file; not followed or replaced"
	case existing.regular() && !o.Overwrite:
		e.Kind, e.Reason = "refuse", "destination already exists (use --overwrite for a regular file)"
	case existing.regular() && o.Contents:
		e.Kind, e.Reason = "refuse", "directory contents cannot replace a file"
	case existing.regular():
		e.Kind = "replace"
	case o.Contents:
		e.Kind = "merge"
	default:
		// A named source goes inside the directory: its entry decides.
		return resolveEntry(parent, base, abs, child, o)
	}
	return e, nil
}

// resolveEntry is the effect of publishing the entry child inside the
// existing directory dir (parent/base).
func resolveEntry(parent *directory, base, dir, child string, o Options) (Effect, error) {
	e := Effect{Path: filepath.Join(dir, child)}
	if child == "" || child == "." || strings.ContainsRune(child, filepath.Separator) {
		return Effect{}, fmt.Errorf("invalid source name %q", child)
	}
	target, err := parent.open(base)
	if err != nil {
		e.Kind, e.Reason = "refuse", fmt.Sprintf("%s cannot be opened: %v", dir, err)
		return e, nil
	}
	defer func() { _ = target.close() }()
	existing, statErr := target.stat(child)
	switch {
	case errors.Is(statErr, os.ErrNotExist):
		e.Kind = "create"
	case statErr != nil:
		return Effect{}, statErr
	case existing.directory():
		e.Kind = "merge"
	case existing.regular() && o.Overwrite:
		e.Kind = "replace"
	case existing.regular():
		e.Kind, e.Reason = "refuse", e.Path+" already exists (use --overwrite for a regular file)"
	default:
		e.Kind, e.Reason = "refuse", e.Path+" is a link or special file; not followed or replaced"
	}
	return e, nil
}
