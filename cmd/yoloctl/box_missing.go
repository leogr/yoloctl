package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

type missingBoxError struct{ space, name string }

func (e *missingBoxError) Error() string {
	return fmt.Sprintf("box %q does not exist in space %q", e.name, e.space)
}

func missingBox(space, name string) error {
	return asUserError(&missingBoxError{space: space, name: name})
}

// orphanedBox answers for a container that yoloctl has seen without settings.
func orphanedBox(space, name string) error {
	return asUserError(fmt.Errorf(
		"box %q has no settings in space %q, but its container still exists. Files stored only in it are lost when you remove it: yoloctl box destroy %s --space %s. Then create the box again: yoloctl box create %s --space %s --agent AGENT",
		name, space, name, space, name, space))
}

func resolvedBoxMissing(box boxstate.Box) bool {
	return box.Declaration == boxstate.DeclarationMissing && box.Runtime == boxstate.RuntimeMissing
}

// A native path error distinguishes the YAML leaf from its parent and root.
// Legacy filesystem reads use the same open error for all components, so
// check the parent there before treating it as a missing leaf.
func missingBoxLeaf(space, name string, err error) bool {
	var pathErr *fs.PathError
	if !errors.Is(err, fs.ErrNotExist) || !errors.As(err, &pathErr) || pathErr.Op != "open" {
		return false
	}
	path, err := layout.BoxPath(space, name)
	if err != nil || pathErr.Path != path {
		return false
	}
	if spaceenv.Native() {
		return true
	}
	info, err := os.Lstat(filepath.Dir(path))
	return err == nil && info.IsDir()
}

func missingBoxAfterLookup(ctx context.Context, space, name string, loadErr error) bool {
	if !missingBoxLeaf(space, name, loadErr) {
		return false
	}
	box, err := newBoxStateResolver().ResolveOne(ctx, space, name, boxstate.RuntimeInventory)
	return err == nil && resolvedBoxMissing(box)
}

func loadBoxCommandManifest(ctx context.Context, space, name string) (*agentbox.Config, error) {
	cfg, err := agentbox.Load(space, name)
	if missingBoxAfterLookup(ctx, space, name, err) {
		return nil, missingBox(space, name)
	}
	cfg, err = managedBoxLoadResult(space, name, cfg, err)
	if err == nil {
		noticeIgnoredWorkdirSource(ctx, cfg)
	}
	return cfg, err
}

// A single-object nerdctl inspect reports this result only after its
// container and image lookups both complete without finding the target. A
// lookup that found only other containers' ID prefixes proves the same.
func containerAbsenceProven(ctx context.Context, name string, err error) bool {
	var other *container.NoExactMatch
	if errors.As(err, &other) && other.Name == name {
		return ctx.Err() == nil
	}
	code, exited := subprocessExitCode(err)
	return exited && code == 1 && ctx.Err() == nil &&
		strings.Contains(err.Error(), "1 errors: [no such object "+name+"]")
}

func boxLeafAbsent(space, name string) bool {
	_, err := agentbox.Load(space, name)
	return missingBoxLeaf(space, name, err)
}

type boxLogReader interface {
	ListQuiet(context.Context, string) ([]container.Container, error)
	Logs(context.Context, string, bool) error
}

func runBoxLogs(ctx context.Context, space, name string, follow bool, client boxLogReader) error {
	if boxLeafAbsent(space, name) {
		box, err := newBoxStateResolver().ResolveOne(ctx, space, name, boxstate.RuntimeInventory)
		if err == nil && resolvedBoxMissing(box) {
			rows, err := client.ListQuiet(ctx, "")
			if err == nil && noBoxLogTarget(rows, name) {
				return missingBox(space, name)
			}
		}
	}
	return client.Logs(ctx, name, follow)
}

func noBoxLogTarget(rows []container.Container, selector string) bool {
	for _, row := range rows {
		if row.Name == "" || (len(row.ID) != 12 && len(row.ID) != 64) ||
			strings.Trim(row.ID, "0123456789abcdef") != "" {
			return false
		}
		// The engine can match a longer selector against an ID shortened by ps.
		if row.Name == selector || strings.HasPrefix(row.ID, selector) || strings.HasPrefix(selector, row.ID) {
			return false
		}
	}
	return true
}

func knownMissingBoxExit(err error) *controller.ExitError {
	var exit *controller.ExitError
	if errors.As(err, &exit) && exit.Status == exitUser && exit.State == "" && exit.Remedy == controller.MissingBoxRemedy {
		return exit
	}
	return nil
}

// settleMissingBoxStream preserves the controller's known exit when the
// only other failure was the expected empty stream. If the worker's
// diagnostic was already rendered, surface any independent local error.
func settleMissingBoxStream(err error, exit *controller.ExitError, emptyStream error) error {
	remaining := otherBoxStreamErrors(err, exit, emptyStream)
	if remaining == nil {
		return exit
	}
	if exit.Rendered {
		return remaining
	}
	return err
}

func otherBoxStreamErrors(err error, exit *controller.ExitError, emptyStream error) error {
	if err == exit || err == emptyStream {
		return nil
	}
	if !errors.Is(err, exit) && (emptyStream == nil || !errors.Is(err, emptyStream)) {
		return err
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var remaining error
		for _, cause := range joined.Unwrap() {
			remaining = errors.Join(remaining, otherBoxStreamErrors(cause, exit, emptyStream))
		}
		return remaining
	}
	return otherBoxStreamErrors(errors.Unwrap(err), exit, emptyStream)
}
