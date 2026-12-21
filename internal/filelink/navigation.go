// Package filelink owns pinned local Markdown navigation, separate from browsers.
package filelink

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/leogr/yoloctl/internal/layout"
)

const MaxTargets = 64

const viewProbeFailSafe = 2 * time.Minute

type Context struct{ Mode, Space, Base, Root, SpaceDefault string }
type Target struct{ Mode, Space, Path, Root, Origin string }

func Within(path, root string) bool {
	if !filepath.IsAbs(path) || !filepath.IsAbs(root) {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
func CleanAbsolute(s string) bool {
	return filepath.IsAbs(s) && filepath.Clean(s) == s && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || r == '\\' })
}
func (c Context) Validate() error {
	if c.Mode != "host" && c.Mode != "vm" || c.Mode == "host" && c.Space != "" || c.Mode == "vm" && layout.ValidateExistingSpaceName(c.Space) != nil || (c.SpaceDefault != "" && (c.Mode != "vm" || !CleanAbsolute(c.SpaceDefault))) || !CleanAbsolute(c.Root) || !CleanAbsolute(c.Base) || !Within(c.Base, c.Root) {
		return errors.New("local file navigation has no pinned workdir")
	}
	return nil
}
func ForFile(mode, space, path, workdir, root string) (Context, error) {
	if root == "" {
		root = filepath.Dir(path)
		if Within(path, workdir) {
			root = workdir
		}
	}
	c := Context{Mode: mode, Space: space, Base: filepath.Dir(path), Root: root}
	if err := c.Validate(); err != nil {
		return c, err
	}
	if !Within(path, root) {
		return c, errors.New("file is outside its navigation root")
	}
	return c, nil
}
func (c Context) Resolve(destination string) (Target, error) {
	if err := c.Validate(); err != nil {
		return Target{}, err
	}
	p, err := destinationPath(destination)
	if err != nil || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") {
		return Target{}, errors.New("not a relative file destination")
	}
	return c.resolveRelativePath(p)
}

func (c Context) resolveRelativePath(p string) (Target, error) {
	path := filepath.Clean(filepath.Join(c.Base, p))
	if !Within(path, c.Root) {
		return Target{}, errors.New("file link leaves its navigation root")
	}
	return Target{Mode: c.Mode, Space: c.Space, Path: path, Root: c.Root}, nil
}

// url.Parse decodes Path once. Apply the character policy to both forms.
func destinationPath(destination string) (string, error) {
	u, err := url.Parse(destination)
	if err != nil || strings.HasPrefix(destination, "//") || u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery ||
		u.Path == "" || strings.ContainsAny(u.Path, "\\:") || strings.ContainsFunc(destination, unicode.IsControl) || strings.ContainsFunc(u.Path, unicode.IsControl) {
		return "", errors.New("invalid file destination")
	}
	return u.Path, nil
}

func (c Context) Accept(t Target) bool {
	return c.Validate() == nil && t.Mode == c.Mode && t.Space == c.Space && t.Root == c.Root && CleanAbsolute(t.Path) && Within(t.Path, c.Root)
}
func HTTP(s string) bool {
	u, e := url.Parse(s)
	return e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && !strings.ContainsFunc(s, unicode.IsControl)
}

// Probe opens regular leaves without following symlinks. It runs only in owned
// background work, coalesced into a finite batch and rechecked on activation.
type Probe func(context.Context, []Target) map[Target]error
type Navigator struct {
	Context Context
	Probe   Probe
}

func (n *Navigator) Check(ctx context.Context, t Target) error {
	if n == nil || !n.Context.Accept(t) || n.Probe == nil {
		return errors.New("local file navigation unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, viewProbeFailSafe)
	defer cancel()
	results := n.Probe(ctx, []Target{t})
	err, ok := results[t]
	if !ok {
		return errors.New("file readability was not measured")
	}
	return err
}

type Admissions map[string]Target

// AdmitDestinations probes only explicit destinations visible in a native view.
// Unknown/inert action metadata is collection data, never opener authority.
func (n *Navigator) Search() *Search {
	if n == nil || n.Probe == nil || n.Context.Validate() != nil {
		return nil
	}
	return &Search{Default: n.Context, Document: &n.Context, Probe: func(ctx context.Context, targets []Target) (map[Target]error, error) {
		return n.Probe(ctx, targets), nil
	}}
}

func (n *Navigator) AdmitDestinations(ctx context.Context, destinations []string) Admissions {
	admitted := Admissions{}
	search := n.Search()
	if search == nil {
		return admitted
	}
	// The view schedules the following visible batch separately.
	var eligible []string
	for _, destination := range destinations {
		if _, err := n.Context.Resolve(destination); err == nil {
			eligible = append(eligible, destination)
			if len(eligible) == MaxTargets {
				break
			}
		}
	}
	for destination, result := range search.Find(ctx, eligible) {
		if len(result.Matches) == 1 {
			admitted[destination] = result.Matches[0]
		}
	}
	return admitted
}
