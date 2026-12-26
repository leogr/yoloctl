package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

// Needs a volume that opens both spellings, as a Mac's does.
func TestTypedPathTakesTheSpellingOfTheDiskOrTheGrant(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"code/repo", "Bu\u0308cher"} { // u and a combining diaeresis, as the Finder may write it
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "Code")); err != nil {
		t.Skip("this volume tells upper and lower case apart")
	}
	folds := volumeFoldsNames
	t.Cleanup(func() { volumeFoldsNames = folds })
	volumeFoldsNames = true
	for _, c := range []struct {
		name, typed string
		grants      []string
		want        string
		missing     bool
	}{
		{"the disk's spelling", "Code/repo", nil, "code/repo", false},
		{"as typed", "code/repo", nil, "code/repo", false},
		{"below a grant", "Code/Repo", []string{"code"}, "code/repo", false},
		{"a grant saved with the other spelling", "code/repo", []string{"Code"}, "Code/repo", false},
		{"typed as that grant", "Code/repo", []string{"Code"}, "Code/repo", false},
		{"one folder granted twice, first", "code/repo", []string{"Code", "code"}, "code/repo", false},
		{"one folder granted twice, second", "Code/repo", []string{"Code", "code"}, "Code/repo", false},
		{"the deepest grant", "code/repo", []string{"code/Repo", "Code"}, "code/Repo", false},
		{"a folder not made yet", "Code/New", []string{"code"}, "code/New", true},
		{"an accented letter", "B\u00fccher", nil, "Bu\u0308cher", false},
	} {
		var grants []spaceconfig.Mount
		for _, grant := range c.grants {
			grants = append(grants, spaceconfig.Mount{Source: filepath.Join(root, grant)})
		}
		got, exists, err := canonicalizeTypedPath(filepath.Join(root, c.typed), grants...)
		if err != nil || exists == c.missing || got != filepath.Join(root, c.want) {
			t.Errorf("%s: %q %v %v, want %q", c.name, got, exists, err, c.want)
		}
	}

	// What the box commands send to the space.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	typed, want := filepath.Join(root, "Code", "repo"), filepath.Join(root, "code", "repo")
	req := controller.Request{Flags: map[string][]string{"workdir": {typed}, "mount": {typed + ":/project:ro"}}}
	if err := expandControllerPaths(&req, controllerPathTestDiskID, spaceconfig.Mount{Source: filepath.Join(root, "code")}); err != nil {
		t.Fatal(err)
	}
	if req.Flags["workdir"][0] != want || req.Flags["mount"][0] != want+":/project:ro" {
		t.Errorf("forwarded %v, want %s", req.Flags, want)
	}
}

// yoloctl's own folders stay refused in every spelling, also when YOLOCTL_HOME
// itself is not spelled as the disk has it.
func TestTypedPathCannotReachManagedStorage(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "work", "config", "mine"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "Work")); err != nil {
		t.Skip("this volume tells upper and lower case apart")
	}
	folds := volumeFoldsNames
	t.Cleanup(func() { volumeFoldsNames = folds })
	volumeFoldsNames = true
	existing := []string{
		"work/config", "work/Config", "Work/CONFIG", // the folder itself
		"work/config/mine", "work/Config/mine", "work/Config/lima", "WORK/config/new", // below it
		"work", "Work", // above it
	}
	for home, paths := range map[string][]string{
		"work/config": existing, "work/Config": existing, "Work/config": existing,
		"Work/later": {"Work/later", "work/later", "work/later/new", "work", "Work"}, // not made yet
	} {
		t.Setenv("YOLOCTL_HOME", filepath.Join(root, home))
		for _, typed := range paths {
			source := filepath.Join(root, typed)
			req := controller.Request{Flags: map[string][]string{"workdir": {source}}}
			if err := expandControllerPaths(&req, controllerPathTestDiskID); err == nil || !strings.Contains(err.Error(), "intersects") {
				t.Errorf("home %s: workdir %s: %v", home, typed, err)
			}
			path, _, err := canonicalizeTypedPath(source) // as space create, mount add and import do
			if err != nil {
				t.Fatal(err)
			}
			if err := rejectSpaceHostPath(path, nil); err == nil || !strings.Contains(err.Error(), "intersects") {
				t.Errorf("home %s: grant %s: %v", home, typed, err)
			}
		}
		if err := rejectSpaceHostPath(filepath.Join(root, "other"), nil); err != nil {
			t.Errorf("home %s: a folder beside it: %v", home, err)
		}
	}
	// A space whose saved grant has another spelling still starts.
	t.Setenv("YOLOCTL_HOME", filepath.Join(root, "work", "config"))
	if err := rejectExistingSpaceHostPath(filepath.Join(root, "Work"), nil); err != nil {
		t.Errorf("a saved grant: %v", err)
	}

	// That grant can be removed, typed in either spelling, but not added again.
	// Without limactl, an accepted change stops where it first asks the VM to
	// check the new list, after every check on the host.
	seedRefSpaces(t, refSpace{name: "before"})
	stubOperatorClient(t, nil)
	t.Setenv("PATH", t.TempDir())
	elsewhere, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := spaceconfig.Mount{Source: filepath.Join(root, "Work"), Writable: true}
	for _, c := range []struct {
		action, typed string
		saved         []spaceconfig.Mount
	}{
		{"remove", "Work", []spaceconfig.Mount{old}},
		{"remove", "work", []spaceconfig.Mount{old}},
		{"add", "Work", nil},
		{"add", "work", nil},
	} {
		boot, err := spaceconfig.LoadBootstrap("before")
		if err != nil {
			t.Fatal(err)
		}
		boot.VM.Backend, boot.VM.Image = "lima", ""
		boot.Mounts = append([]spaceconfig.Mount{{Source: elsewhere, Writable: true}}, c.saved...)
		if err := boot.Save(); err != nil {
			t.Fatal(err)
		}
		callControllerView = func(ctx context.Context, boot *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
			if req.Method == "space.validate-grants" {
				return callHostController(ctx, boot, req, streams)
			}
			return json.NewEncoder(streams.Out).Encode(spaceconfig.Config{Name: "before", DefaultWorkdir: elsewhere, DefaultAccount: "personal", AccountDiskID: boot.DiskID})
		}
		cmd := &cobra.Command{}
		cmd.SetContext(t.Context())
		err = controllerMountChange(c.action)(cmd, []string{"before", filepath.Join(root, c.typed)})
		var unsent *controller.BeforeRequestError
		var missing *exec.Error
		accepted := errors.As(err, &unsent) && errors.As(err, &missing) && missing.Name == "limactl"
		refused := err != nil && strings.Contains(err.Error(), "intersects")
		if accepted != (c.action == "remove") || refused != (c.action == "add") {
			t.Errorf("%s %s: %v", c.action, c.typed, err)
		}
	}
}

// Work and work can be two folders, also on a Mac with such a volume. Neither a
// typed path nor a grant may then lead to the other one.
func TestTypedPathKeepsTwoFoldersApart(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"Work/repo", "work/repo"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if names, err := os.ReadDir(root); err != nil || len(names) != 2 {
		t.Skip("this volume opens both spellings as one folder")
	}
	folds := volumeFoldsNames
	t.Cleanup(func() { volumeFoldsNames = folds })
	volumeFoldsNames = true
	for _, grants := range [][]string{nil, {"Work"}, {"work"}, {"Work", "work"}, {"work", "Work"}} {
		var mounts []spaceconfig.Mount
		for _, grant := range grants {
			mounts = append(mounts, spaceconfig.Mount{Source: filepath.Join(root, grant)})
		}
		for _, typed := range []string{"Work/repo", "work/repo", "Work/new", "work/new"} {
			want := filepath.Join(root, typed)
			if got, _, err := canonicalizeTypedPath(want, mounts...); err != nil || got != want {
				t.Errorf("grants %v: %q %v, want %q", grants, got, err, want)
			}
		}
	}
	// A spelling that no folder has stays as typed too, and is a missing path.
	want := filepath.Join(root, "WORK", "repo")
	if got, exists, err := canonicalizeTypedPath(want, spaceconfig.Mount{Source: filepath.Join(root, "work")}); err != nil || exists || got != want {
		t.Errorf("%q %v %v, want %q missing", got, exists, err, want)
	}
}

// A space made before keeps its spelling, and so do its boxes.
func TestBoxListAllSpacesFindsBoxesOfEitherSpelling(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "code", "repo"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "Code")); err != nil {
		t.Skip("this volume tells upper and lower case apart")
	}
	folds := volumeFoldsNames
	t.Cleanup(func() { volumeFoldsNames = folds })
	volumeFoldsNames = true
	seedRefSpaces(t, refSpace{name: "before"}, refSpace{name: "new"})
	stubOperatorClient(t, nil)
	saved := map[string]string{"before": filepath.Join(root, "Code"), "new": filepath.Join(root, "code")}
	for name, source := range saved {
		boot, err := spaceconfig.LoadBootstrap(name)
		if err != nil {
			t.Fatal(err)
		}
		boot.Mounts = []spaceconfig.Mount{{Source: source, Writable: true}}
		if err := boot.Save(); err != nil {
			t.Fatal(err)
		}
	}
	callControllerView = func(_ context.Context, boot *spaceconfig.Bootstrap, _ controller.Request, streams controller.ClientIO) error {
		var view []controllerBoxView
		for _, dir := range []string{"repo", "other"} {
			path := filepath.Join(saved[boot.Name], dir)
			view = append(view, controllerBoxView{
				State:  boxstate.Box{Space: boot.Name, Name: dir, Declaration: boxstate.DeclarationDeclared},
				Config: &agentbox.Config{Name: dir, Space: boot.Name, Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: path, Canonical: path}},
			})
		}
		return json.NewEncoder(streams.Out).Encode(view)
	}
	for _, typed := range []string{"code/repo", "Code/repo"} {
		cmd := &cobra.Command{RunE: func(cmd *cobra.Command, _ []string) error { return controllerAllSpaces(cmd, "box.list") }}
		cmd.Flags().Bool("json", true, "")
		cmd.Flags().String("workdir", filepath.Join(root, typed), "")
		out, _, err := execCmd(t, cmd, "")
		if err != nil || strings.Count(out, `"name": "repo"`) != 2 || strings.Contains(out, `"name": "other"`) {
			t.Errorf("%s: %v\n%s", typed, err, out)
		}
	}
}

// Elsewhere a typed path stays as it is.
func TestTypedPathIsUntouchedOnAVolumeWithoutFolding(t *testing.T) {
	folds := volumeFoldsNames
	t.Cleanup(func() { volumeFoldsNames = folds })
	volumeFoldsNames = false
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "Code")
	if got, _, err := canonicalizeTypedPath(want, spaceconfig.Mount{Source: filepath.Join(root, "code")}); err != nil || got != want {
		t.Errorf("%q %v, want %q", got, err, want)
	}
}
