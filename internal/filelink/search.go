package filelink

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// WorkdirReadError identifies an unreadable box declaration in the shared
// workdir inventory. The person can bypass that inventory with an exact path.
type WorkdirReadError struct {
	Box, Space string
}

func (e WorkdirReadError) Error() string {
	return fmt.Sprintf("Could not read the workdir for box %s in space %s. Use follow with the full file path.", e.Box, e.Space)
}

// Origin identifies why a base participates in a search. The root constrains
// the reader; the base is the directory to which the operand is relative.
type Origin struct{ Kind, Base, Root string }

const (
	DocumentOrigin = "document"
	DefaultOrigin  = "default"
	GrantOrigin    = "grant"
	WorkdirOrigin  = "workdir"
)

func ValidOrigin(kind string) bool {
	switch kind {
	case "", DocumentOrigin, DefaultOrigin, GrantOrigin, WorkdirOrigin:
		return true
	}
	return false
}

// Input distinguishes a literal command argument from a Markdown destination.
// A literal # or % is a filename character, not a URL fragment or escape.
type Input struct {
	Value   string
	Literal bool
}

// Search owns candidate enumeration, measurement and selection order. A
// bounded document-only caller can omit Grants and Workdirs.
type Search struct {
	Default  Context
	Document *Context
	Grants   func(context.Context) ([]string, error)
	Workdirs func(context.Context) ([]string, error)
	Probe    func(context.Context, []Target) (map[Target]error, error)
	Verify   func(context.Context, Target) error
}

type SearchResult struct {
	Roots    []string
	Matches  []Target
	Refusals map[Target]error
	Err      error
}

func Covered(path string, grants []string) bool {
	return slices.ContainsFunc(grants, func(grant string) bool { return Within(path, grant) })
}

// AcceptRoot is the legacy check for default/original exact grant origins.
func (s Search) AcceptRoot(root string, grants []string) bool {
	if root == s.Default.Root {
		return Covered(root, grants)
	}
	return slices.Contains(grants, root)
}

// AcceptOrigin checks the specific origin rather than treating a surviving
// workdir as a replacement for a removed grant (or vice versa).
func (s Search) AcceptOrigin(t Target, grants, workdirs []string) bool {
	if t.Mode != s.Default.Mode || t.Space != s.Default.Space || !CleanAbsolute(t.Path) || !Within(t.Path, t.Root) {
		return false
	}
	if s.Grants != nil && !Covered(t.Path, grants) {
		return false
	}
	switch t.Origin {
	case DocumentOrigin:
		return s.Document != nil && s.Document.Accept(t) && (s.Grants == nil || Covered(t.Root, grants))
	case DefaultOrigin:
		return t.Root == s.Default.Root && Covered(t.Root, grants)
	case GrantOrigin:
		return slices.Contains(grants, t.Root)
	case WorkdirOrigin:
		return Covered(t.Root, grants) && slices.Contains(workdirs, t.Root)
	case "":
		return s.Default.Accept(t) && (s.Grants == nil || s.AcceptRoot(t.Root, grants))
	}
	return false
}

func (s Search) origins(grants, workdirs []string, document bool) []Origin {
	var origins []Origin
	if document && s.Document != nil && s.Document.Validate() == nil && (s.Grants == nil || Covered(s.Document.Root, grants)) {
		origins = append(origins, Origin{DocumentOrigin, s.Document.Base, s.Document.Root})
	}
	if s.Grants == nil {
		return origins
	}
	if CleanAbsolute(s.Default.Root) && Covered(s.Default.Root, grants) {
		origins = append(origins, Origin{DefaultOrigin, s.Default.Root, s.Default.Root})
	}
	var bases []Origin
	for _, root := range grants {
		if CleanAbsolute(root) {
			bases = append(bases, Origin{GrantOrigin, root, root})
		}
	}
	for _, root := range workdirs {
		if CleanAbsolute(root) && Covered(root, grants) {
			bases = append(bases, Origin{WorkdirOrigin, root, root})
		}
	}
	slices.SortStableFunc(bases, func(a, b Origin) int {
		if len(a.Base) != len(b.Base) {
			return len(b.Base) - len(a.Base)
		}
		return strings.Compare(a.Base, b.Base)
	})
	for _, base := range bases {
		if !slices.ContainsFunc(origins, func(o Origin) bool { return o.Kind != DocumentOrigin && o.Base == base.Base }) {
			origins = append(origins, base)
		}
	}
	return origins
}

// Origins is also the relative-base list used for completion. It does not
// admit a file. Read workdirs only for a relative search.
func (s Search) Origins(ctx context.Context, document, relative bool) ([]Origin, error) {
	var grants, workdirs []string
	var err error
	if s.Grants != nil {
		grants, err = s.Grants(ctx)
		if err != nil {
			return nil, err
		}
	}
	if relative && s.Workdirs != nil {
		workdirs, err = s.Workdirs(ctx)
		if err != nil {
			return nil, err
		}
	}
	return s.origins(grants, workdirs, document), ctx.Err()
}

type searchPath struct {
	path    string
	exact   bool
	upward  bool
	literal bool
}

func parseInput(input Input) (searchPath, bool) {
	if input.Literal {
		p := input.Value
		if p == "" {
			return searchPath{}, false
		}
		return searchPath{path: p, exact: filepath.IsAbs(p), upward: !filepath.IsAbs(p) && !filepath.IsLocal(p), literal: true}, true
	}
	p, err := destinationPath(input.Value)
	if err != nil {
		return searchPath{}, false
	}
	if strings.HasPrefix(input.Value, "/workdir/") && strings.HasPrefix(p, "/workdir/") {
		path := strings.TrimPrefix(p, "/workdir")
		return searchPath{path: path, exact: true}, path != "/" && CleanAbsolute(path)
	}
	return searchPath{path: p, upward: !filepath.IsLocal(p)}, !filepath.IsAbs(p) && !strings.HasPrefix(p, "~")
}

func (s Search) candidates(path searchPath, origins []Origin) []Target {
	var targets []Target
	for _, origin := range origins {
		if (path.literal || path.exact) && origin.Kind == DocumentOrigin && s.Grants != nil {
			continue // a VM command uses space bases, not the document directory
		}
		if path.upward && (path.literal && origin.Kind != DefaultOrigin || !path.literal && origin.Kind != DocumentOrigin) {
			continue
		}
		p := path.path
		if !path.exact {
			p = filepath.Clean(filepath.Join(origin.Base, p))
		}
		if !CleanAbsolute(p) || !Within(p, origin.Root) {
			continue
		}
		t := Target{Mode: s.Default.Mode, Space: s.Default.Space, Path: p, Root: origin.Root, Origin: origin.Kind}
		if !slices.ContainsFunc(targets, func(other Target) bool { return other.Path == t.Path }) {
			targets = append(targets, t)
		}
		if path.exact {
			break
		}
	}
	return targets
}

// Find is the ordinary Markdown adapter. The typed entry point is used by
// command cards and the direct Follow command.
func (s Search) Find(ctx context.Context, destinations []string) map[string]SearchResult {
	inputs := make([]Input, 0, len(destinations))
	for _, value := range destinations {
		inputs = append(inputs, Input{Value: value})
	}
	out := make(map[string]SearchResult, len(inputs))
	for input, result := range s.FindInputs(ctx, inputs) {
		out[input.Value] = result
	}
	return out
}

// FindInputs measures complete batches, grouping by navigation root. Exact
// inputs do not need an inventory of unrelated workdirs.
func (s Search) FindInputs(ctx context.Context, inputs []Input) map[Input]SearchResult {
	// An exact target never needs the unrelated workdir inventory. Keep
	// exact inputs independent even when a visible batch also has relative links.
	var exact, relative []Input
	for _, input := range inputs {
		path, _ := parseInput(input)
		if path.exact || path.upward {
			exact = append(exact, input)
		} else {
			relative = append(relative, input)
		}
	}
	out := s.findInputs(ctx, exact)
	for input, res := range s.findInputs(ctx, relative) {
		out[input] = res
	}
	return out
}

func (s Search) findInputs(ctx context.Context, inputs []Input) map[Input]SearchResult {
	ctx, cancel := context.WithTimeout(ctx, viewProbeFailSafe)
	defer cancel()
	out := make(map[Input]SearchResult, len(inputs))
	paths := make(map[Input]searchPath, len(inputs))
	needWorkdirs := false
	for _, input := range inputs {
		out[input] = SearchResult{}
		if path, ok := parseInput(input); ok && (!path.upward || s.Document != nil || path.literal) && (!path.exact || path.literal || s.Grants != nil) {
			if path.literal && path.upward && s.Grants != nil && CleanAbsolute(s.Default.Base) {
				path.path = filepath.Join(s.Default.Base, path.path)
				path.exact, path.upward = true, false
			}
			paths[input] = path
			needWorkdirs = needWorkdirs || !path.exact && !path.upward
		}
	}
	if len(paths) == 0 {
		return out
	}
	origins, err := s.Origins(ctx, true, needWorkdirs)
	if err != nil {
		for input := range paths {
			out[input] = SearchResult{Err: err}
		}
		return out
	}
	byInput := make(map[Input][]Target, len(paths))
	groups := map[string][]Target{}
	roots := []string{}
	seen := map[Target]bool{}
	for _, origin := range origins {
		if !slices.Contains(roots, origin.Base) {
			roots = append(roots, origin.Base)
		}
	}
	var groupOrder []string
	for _, input := range inputs {
		path, ok := paths[input]
		if !ok {
			continue
		}
		targets := s.candidates(path, origins)
		if len(targets) == 0 {
			switch {
			case path.exact && path.literal && s.Grants != nil:
				out[input] = SearchResult{Err: ErrSearchRootRefused}
			case !path.exact:
				out[input] = SearchResult{Roots: roots, Err: ctx.Err()}
			}
			continue
		}
		byInput[input] = targets
		for _, target := range targets {
			if !seen[target] {
				seen[target] = true
				if _, ok := groups[target.Root]; !ok {
					groupOrder = append(groupOrder, target.Root)
				}
				groups[target.Root] = append(groups[target.Root], target)
			}
		}
	}
	measured := map[Target]error{}
	failed := map[Target]error{}
	for _, root := range groupOrder {
		for batch := range slices.Chunk(groups[root], MaxTargets) {
			if err := ctx.Err(); err != nil {
				for _, t := range batch {
					failed[t] = err
				}
				continue
			}
			results, err := s.Probe(ctx, batch)
			for _, t := range batch {
				if refusal, ok := results[t]; ok {
					measured[t] = refusal
				} else {
					failed[t] = err
				}
			}
		}
	}
	for input, targets := range byInput {
		result := SearchResult{Roots: roots, Refusals: map[Target]error{}}
		if paths[input].exact {
			result.Roots = []string{targets[0].Root}
		}
		for _, target := range targets {
			refusal, ok := measured[target]
			if !ok {
				result.Err = missingMeasurement(failed[target])
				break
			}
			if refusal == nil {
				result.Matches = append(result.Matches, target)
			} else {
				result.Refusals[target] = refusal
			}
		}
		if result.Err == nil {
			result.Err = ctx.Err()
		}
		if result.Err != nil {
			result.Matches = nil
		}
		out[input] = result
	}
	return out
}

func missingMeasurement(err error) error {
	if err != nil {
		return err
	}
	return errors.New("file readability was not measured")
}

var ErrSearchRootUnavailable = errors.New("the file is outside the space's shared folders")

// ErrSearchRootRefused includes the remedy shared by direct Follow and Chat.
var ErrSearchRootRefused = fmt.Errorf("%w. Use follow with a file inside a shared folder.", ErrSearchRootUnavailable) //nolint:staticcheck // complete user-facing remedy

// IsSearchRootLost reports an interrupted lookup whose previously available
// origin disappeared. The exact refusal is a completed search result.
func IsSearchRootLost(err error) bool {
	return errors.Is(err, ErrSearchRootUnavailable) && !errors.Is(err, ErrSearchRootRefused)
}

// Check measures only the selected target, retaining its original origin.
func (s Search) Check(ctx context.Context, target Target) (unavailable bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, viewProbeFailSafe)
	defer cancel()
	if s.Verify != nil {
		if err := s.Verify(ctx, target); err != nil {
			return errors.Is(err, ErrSearchRootUnavailable), err
		}
	}
	results, err := s.Probe(ctx, []Target{target})
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if refusal, ok := results[target]; ok {
		return refusal != nil, refusal
	}
	return errors.Is(err, ErrSearchRootUnavailable), missingMeasurement(err)
}

// ExactTarget establishes the boundary of an explicitly named VM file. The
// reader still performs the regular-file check, including later creation.
func (s Search) ExactTarget(ctx context.Context, path string) (Target, error) {
	if !CleanAbsolute(path) {
		return Target{}, ErrSearchRootUnavailable
	}
	origins, err := s.Origins(ctx, false, false)
	if err != nil {
		return Target{}, err
	}
	targets := s.candidates(searchPath{path: path, exact: true, literal: true}, origins)
	if len(targets) == 0 {
		return Target{}, ErrSearchRootUnavailable
	}
	return targets[0], nil
}
