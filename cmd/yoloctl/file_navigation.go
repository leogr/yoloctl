package main

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"

	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/followview"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui"
)

// A single native view may publish participant and file requests concurrently.
var viewTabMu sync.Mutex

type fileNavigationSource struct {
	Path    string
	Bounded bool
}

func fileNavigation(ctx context.Context, c filelink.Context, requests *os.File, source ...fileNavigationSource) (*filelink.Navigator, func(filelink.Target) error, error) {
	return registerFileNavigation(ctx, c, requests, c.Accept, source...)
}

func registerFileNavigation(ctx context.Context, c filelink.Context, requests *os.File, accept func(filelink.Target) bool, source ...fileNavigationSource) (*filelink.Navigator, func(filelink.Target) error, error) {
	if err := c.Validate(); err != nil {
		return nil, nil, err
	}
	n := &filelink.Navigator{Context: c}
	if c.Mode == "host" {
		n.Probe = followview.HostProbe
	} else {
		n.Probe = func(ctx context.Context, targets []filelink.Target) map[filelink.Target]error {
			valid := []filelink.Target{}
			out := map[filelink.Target]error{}
			for _, t := range targets {
				if !c.Accept(t) {
					out[t] = errors.New("file request changed its pinned context")
				} else {
					valid = append(valid, t)
				}
			}
			r := followVMReader(c.Space, c.Base)
			for t, e := range r.Probe(ctx, valid) {
				out[t] = e
			}
			return out
		}
	}
	var registrationErr error
	if requests != nil {
		viewTabMu.Lock()
		registration := termio.NavigationRegistration(c)
		if len(source) > 0 {
			registration.FollowPath = source[0].Path
			registration.FollowBounded = source[0].Bounded
		}
		registrationErr = termio.WriteTabRequest(requests, registration)
		viewTabMu.Unlock()
	}
	open := func(t filelink.Target) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if registrationErr != nil {
			return registrationErr
		}
		if requests == nil {
			return errors.New("open local files from the yoloctl TUI")
		}
		if !accept(t) {
			return errors.New("file request changed its pinned context")
		}
		viewTabMu.Lock()
		defer viewTabMu.Unlock()
		return termio.WriteTabRequest(requests, termio.FollowRequest(t))
	}
	return n, open, nil
}

// followWorkdirs is a declaration-only controller read. No runtime inventory
// or box start is needed to discover the directories covered by host grants.
var followWorkdirs = func(ctx context.Context, space string) ([]string, error) {
	boot, err := checkControllerSpace(ctx, space)
	if err != nil {
		return nil, err
	}
	var result spaceWorkdirsProjection
	if err := controllerJSON(ctx, boot, "space.workdirs", nil, nil, &result, io.Discard); err != nil {
		return nil, err
	}
	if result.UnreadableBox != "" {
		return nil, filelink.WorkdirReadError{Box: result.UnreadableBox, Space: space}
	}
	var roots []string
	for _, group := range result.Groups {
		if group.Mode == "host" {
			roots = append(roots, group.Workdir)
		}
	}
	return roots, nil
}

func chatFileSearch(navigation filelink.Context) *filelink.Search {
	return vmFileSearch(navigation, nil)
}

func vmFileSearch(navigation filelink.Context, document *filelink.Context) *filelink.Search {
	space := navigation.Space
	search := &filelink.Search{
		Default:  navigation,
		Document: document,
		Grants: func(ctx context.Context) ([]string, error) {
			access, err := followGrants(ctx, space)
			return access.Roots, err
		},
		Workdirs: func(ctx context.Context) ([]string, error) { return followWorkdirs(ctx, space) },
	}
	search.Verify = func(ctx context.Context, target filelink.Target) error {
		grants, err := search.Grants(ctx)
		if err != nil {
			return err
		}
		var workdirs []string
		if target.Origin == filelink.WorkdirOrigin {
			workdirs, err = search.Workdirs(ctx)
			if err != nil {
				return err
			}
		}
		if !search.AcceptOrigin(target, grants, workdirs) {
			return filelink.ErrSearchRootUnavailable
		}
		return nil
	}
	search.Probe = func(ctx context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
		if len(targets) == 0 {
			return nil, nil
		}
		origin := navigation
		origin.Base, origin.Root = targets[0].Root, targets[0].Root
		for _, t := range targets {
			if !origin.Accept(t) {
				return nil, errors.New("file request changed its navigation origin")
			}
		}
		r := followVMReader(space, targets[0].Path)
		authority := r.Authority
		r.Authority = func(ctx context.Context) (followview.VMAccess, error) {
			access, err := authority(ctx)
			if err != nil {
				return access, err
			}
			// The discovery already read declared workdirs once for this search.
			// Check current grant authority here, and the precise origin again
			// at selection/activation, without rescanning declarations per root.
			for _, t := range targets {
				workdirs := []string{t.Root}
				if !search.AcceptOrigin(t, access.Roots, workdirs) {
					return access, filelink.ErrSearchRootUnavailable
				}
			}
			return access, nil
		}
		return r.ProbeBatch(ctx, targets)
	}
	return search
}

func init() {
	tui.VerifyFileOrigin = verifyFileOrigin
	tui.ResolveRelativeFollow = func(ctx context.Context, space, path string) filelink.SearchResult {
		workdir, err := resolveFollowWorkdir(ctx, space)
		if err != nil {
			return filelink.SearchResult{Err: err}
		}
		search := vmFileSearch(filelink.Context{Mode: "vm", Space: space, Root: workdir, Base: workdir}, nil)
		input := filelink.Input{Value: path, Literal: true}
		res := search.FindInputs(ctx, []filelink.Input{input})[input]
		if len(res.Matches) == 1 {
			if _, err := search.Check(ctx, res.Matches[0]); err != nil {
				res.Err = err
				res.Matches = nil
			}
		}
		return res
	}
}

// Verify the same exact origin across private tab and picture requests.
// A different workdir cannot stand in for a removed grant.
func verifyFileOrigin(ctx context.Context, registered filelink.Context, target filelink.Target) (filelink.Context, error) {
	if registered.Mode != target.Mode || registered.Space != target.Space {
		return filelink.Context{}, filelink.ErrSearchRootUnavailable
	}
	if registered.Mode == "host" || target.Origin == "" {
		if !registered.Accept(target) {
			return filelink.Context{}, filelink.ErrSearchRootUnavailable
		}
		return registered, nil
	}
	base := registered
	if registered.SpaceDefault != "" {
		base.Base, base.Root = registered.SpaceDefault, registered.SpaceDefault
	} else if target.Origin == filelink.DefaultOrigin && target.Root != registered.Root {
		return filelink.Context{}, filelink.ErrSearchRootUnavailable
	}
	search := vmFileSearch(base, &registered)
	if err := search.Verify(ctx, target); err != nil {
		return filelink.Context{}, err
	}
	origin := registered
	origin.Base, origin.Root = target.Root, target.Root
	return origin, nil
}
