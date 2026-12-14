package filelink

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

// Search is Chat's ordered search of a space's host grants. The default may
// be a directory inside a grant. Probe reports measured refusals in its map
// and explains missing measurements separately.
type Search struct {
	Default Context
	Grants  func(context.Context) ([]string, error)
	Probe   func(context.Context, []Target) (map[Target]error, error)
}

type SearchResult struct {
	Roots   []string
	Matches []Target
	Err     error
}

// AcceptRoot checks the origin independently of the file inside it.
func (s Search) AcceptRoot(root string, grants []string) bool {
	if root == s.Default.Root {
		return slices.ContainsFunc(grants, func(grant string) bool { return Within(root, grant) })
	}
	return slices.Contains(grants, root)
}

func (s Search) roots(grants []string) []string {
	roots := make([]string, 0, len(grants)+1)
	if s.AcceptRoot(s.Default.Root, grants) {
		roots = append(roots, s.Default.Root)
	}
	grants = slices.Clone(grants)
	slices.SortFunc(grants, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	for _, root := range grants {
		if !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	return roots
}

func (s Search) candidates(path string, mirror bool, roots []string) []Target {
	if mirror {
		for _, root := range roots {
			if Within(path, root) {
				return []Target{{Mode: s.Default.Mode, Space: s.Default.Space, Path: path, Root: root}}
			}
		}
		return nil
	}
	var targets []Target
	for _, root := range roots {
		c := s.Default
		c.Base, c.Root = root, root
		t, err := c.resolveRelativePath(path)
		if err == nil && !slices.ContainsFunc(targets, func(other Target) bool { return other.Path == t.Path }) {
			targets = append(targets, t)
		}
	}
	return targets
}

type searchPath struct {
	path   string
	mirror bool
}

func parseSearchPath(dest string) (searchPath, bool) {
	p, err := destinationPath(dest)
	if err != nil {
		return searchPath{}, false
	}
	if strings.HasPrefix(dest, "/workdir/") && strings.HasPrefix(p, "/workdir/") {
		path := strings.TrimPrefix(p, "/workdir")
		return searchPath{path, true}, path != "/" && CleanAbsolute(path)
	}
	return searchPath{p, false}, filepath.IsLocal(p) && !strings.HasPrefix(p, "~")
}

// Find coalesces destinations by root. The input batch has at most MaxTargets
// destinations, so each reader call fits even when the whole search expands
// to more paths. The returned matches are in root order.
func (s Search) Find(ctx context.Context, destinations []string) map[string]SearchResult {
	ctx, cancel := context.WithTimeout(ctx, viewProbeFailSafe)
	defer cancel()
	out := make(map[string]SearchResult, len(destinations))
	paths := make(map[string]searchPath, len(destinations))
	for _, dest := range destinations {
		out[dest] = SearchResult{}
		if path, ok := parseSearchPath(dest); ok {
			paths[dest] = path
		}
	}
	if len(paths) == 0 {
		return out
	}
	grants, err := s.Grants(ctx)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		for dest := range paths {
			out[dest] = SearchResult{Err: err}
		}
		return out
	}
	roots := s.roots(grants)
	byDest := make(map[string][]Target, len(paths))
	groups := make(map[string][]Target, len(roots))
	seen := map[Target]bool{}
	for _, dest := range destinations {
		path, ok := paths[dest]
		if !ok {
			continue
		}
		targets := s.candidates(path.path, path.mirror, roots)
		if len(targets) == 0 {
			if !path.mirror {
				out[dest] = SearchResult{Roots: roots, Err: ctx.Err()}
			}
			continue
		}
		byDest[dest] = targets
		for _, target := range targets {
			if !seen[target] {
				seen[target] = true
				groups[target.Root] = append(groups[target.Root], target)
			}
		}
	}
	measured := map[Target]error{}
	failed := map[string]error{}
	for _, root := range roots {
		targets := groups[root]
		if len(targets) == 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			failed[root] = err
			continue
		}
		results, err := s.Probe(ctx, targets)
		failed[root] = err
		for target, refusal := range results {
			measured[target] = refusal
		}
	}
	for dest, targets := range byDest {
		result := SearchResult{Roots: roots}
		if paths[dest].mirror {
			result.Roots = []string{targets[0].Root}
		}
		for _, target := range targets {
			refusal, ok := measured[target]
			if !ok {
				result.Err = missingMeasurement(failed[target.Root])
				break
			}
			if refusal == nil {
				result.Matches = append(result.Matches, target)
			}
		}
		if result.Err == nil {
			result.Err = ctx.Err()
		}
		if result.Err != nil {
			result.Matches = nil
		}
		out[dest] = result
	}
	return out
}

func missingMeasurement(err error) error {
	if err != nil {
		return err
	}
	return errors.New("file readability was not measured")
}

// ErrSearchRootUnavailable indicates that the reader checked the grants
// and the chosen origin is gone.
var ErrSearchRootUnavailable = errors.New("file location is outside the current space grants")

// Check measures only the selected target. A removed origin or a measured
// refusal marks the choice unavailable. A failed measurement keeps its diagnostic.
func (s Search) Check(ctx context.Context, target Target) (unavailable bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, viewProbeFailSafe)
	defer cancel()
	results, err := s.Probe(ctx, []Target{target})
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if refusal, ok := results[target]; ok {
		return refusal != nil, refusal
	}
	return errors.Is(err, ErrSearchRootUnavailable), missingMeasurement(err)
}
