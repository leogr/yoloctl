package main

import (
	"errors"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
)

// isContainerGone treats "no such container" / "not found" as benign so
// `box destroy` still cleans up the declaration + VM dirs when the
// runtime container is already gone.
func TestIsContainerGone(t *testing.T) {
	gone := []error{
		nil,
		errors.New("Error: no such container: coder"),
		errors.New(`container "coder" not found`),
	}
	for _, e := range gone {
		if !isContainerGone(e) {
			t.Errorf("isContainerGone(%v) = false, want true", e)
		}
	}
	if isContainerGone(errors.New("permission denied")) {
		t.Error("a genuine error must not be treated as container-gone")
	}
}

func TestResolveCreateWorkdir_Validation(t *testing.T) {
	// --workdir and --workdir-mode ephemeral are mutually exclusive.
	if _, err := resolveCreateWorkdir(t.Context(), "work", "/tmp/x", agentbox.WorkdirModeEphemeral, true); err == nil {
		t.Error("expected error for --workdir + --workdir-mode ephemeral")
	}
}

func TestResolveCreateWorkdir_Ephemeral(t *testing.T) {
	wd, err := resolveCreateWorkdir(t.Context(), "work", "", agentbox.WorkdirModeEphemeral, true)
	if err != nil {
		t.Fatalf("resolveCreateWorkdir ephemeral: %v", err)
	}
	if wd.Mode != agentbox.WorkdirModeEphemeral {
		t.Errorf("mode = %q, want ephemeral", wd.Mode)
	}
	if wd.Source != "" || wd.Canonical != "" {
		t.Errorf("ephemeral workdir holds a path: %+v", wd)
	}
}

func TestResolveHostWorkdir_CreatesMissingDir(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	parent := canonicalTempDir(t)
	workdir := parent + "/newrepo" // does not exist yet
	saveSpaceForTest(t, "work", parent)
	wd, err := resolveHostWorkdir(t.Context(), "work", workdir, true)
	if err != nil {
		t.Fatalf("resolveHostWorkdir: %v", err)
	}
	if !wd.IsHost() {
		t.Errorf("mode = %q, want host", wd.Mode)
	}
	if wd.Canonical == "" {
		t.Error("host workdir missing canonical path")
	}
	// resolveHostWorkdir creates the host dir so Lima can mount it.
	if _, exists, err := agentbox.CanonicalizeWorkdir(workdir); err != nil {
		t.Fatalf("canonicalize: %v", err)
	} else if !exists {
		t.Error("resolveHostWorkdir did not create the host workdir")
	}
}
