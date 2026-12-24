package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// A box starts only while its workdir's saved path still leads to the folder it
// named.
func TestAWorkdirReplacedByALinkIsNotFollowed(t *testing.T) {
	link := func(t *testing.T, target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(t *testing.T, name string) {
		t.Helper()
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	mkdir := func(t *testing.T, name string) string {
		t.Helper()
		if err := os.MkdirAll(name, 0o755); err != nil {
			t.Fatal(err)
		}
		return name
	}
	for _, tc := range []struct {
		name string
		// change prepares the box's folder in project, which a grant covers, and
		// returns what the refusal names, or "" when the box may start.
		change func(t *testing.T, project, workdir, outside string) string
	}{
		{"the folder itself", func(t *testing.T, _, _, _ string) string { return "" }},
		{"not created yet", func(t *testing.T, _, workdir, _ string) string {
			remove(t, workdir)
			return ""
		}},
		{"a link out of the grant", func(t *testing.T, _, workdir, outside string) string {
			remove(t, workdir)
			link(t, outside, workdir)
			return outside
		}},
		{"a link to another folder of the grant", func(t *testing.T, project, workdir, _ string) string {
			other := mkdir(t, filepath.Join(project, "other"))
			remove(t, workdir)
			link(t, filepath.Join("..", "other"), workdir)
			return other
		}},
		{"a link in place of the folder above", func(t *testing.T, _, workdir, outside string) string {
			target := mkdir(t, filepath.Join(outside, filepath.Base(workdir)))
			remove(t, workdir)
			remove(t, filepath.Dir(workdir))
			link(t, outside, filepath.Dir(workdir))
			return target
		}},
		{"a link to nothing", func(t *testing.T, _, workdir, outside string) string {
			remove(t, workdir)
			link(t, filepath.Join(outside, "missing"), workdir)
			return "a folder this space does not have"
		}},
		{"a link to nothing in place of the folder above", func(t *testing.T, _, workdir, outside string) string {
			remove(t, workdir)
			remove(t, filepath.Dir(workdir))
			link(t, filepath.Join(outside, "missing"), filepath.Dir(workdir))
			return "a folder this space does not have"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			log := fakeVMCommands(t)
			project, outside := canonicalTempDir(t), canonicalTempDir(t)
			workdir := mkdir(t, filepath.Join(project, "above", "sub"))
			saveSpaceForTest(t, "work", project, spaceconfig.Mount{Source: project, Writable: true})
			cfg := &agentbox.Config{
				Name: "lower", Space: "work", Agent: account.None, Account: account.None,
				// The person's own link to the folder is resolved once, at creation.
				Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: "/a/link/at/creation", Canonical: workdir},
			}
			want := tc.change(t, project, workdir, outside)
			_, err := validateAgentboxRuntime(context.Background(), container.New("work"), cfg, true)
			if want == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("the box would get %s", want)
			}
			if !IsUserError(err) || !strings.Contains(err.Error(), workdir+" now leads to "+want+" through a link") ||
				!strings.Contains(err.Error(), "yoloctl box edit lower --space work") {
				t.Fatalf("refusal = %v", err)
			}
			if commands, err := os.ReadFile(log); err == nil && len(commands) != 0 {
				t.Fatalf("commands ran in the VM before the refusal:\n%s", commands)
			}
			if cfg.Workdir.Canonical != workdir {
				t.Fatalf("the declaration now names %s", cfg.Workdir.Canonical)
			}
		})
	}
}

// The source can already name the folder's new place, while the saved path leads
// there through a link. Setting the source again would change nothing: only an
// edit that removes the saved path lets the box start.
func TestAMovedWorkdirStartsOnceItsSavedPathIsRemoved(t *testing.T) {
	f := sessionStepFixture(t, "opencode")
	project := canonicalTempDir(t)
	current, old := filepath.Join(project, "current"), filepath.Join(project, "old")
	if err := os.Mkdir(current, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(current, old); err != nil {
		t.Fatal(err)
	}
	saveSpaceForTest(t, "work", project, spaceconfig.Mount{Source: project, Writable: true})
	f.cfg.Workdir = agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: current, Canonical: old}
	f.inSync()
	f.actual.WorkdirSource, f.actual.WorkdirDest = f.cfg.WorkdirSource(), f.cfg.Workdir.ContainerPath()
	err := requireWorkdirInPlace(f.cfg)
	if err == nil || !strings.Contains(err.Error(), "set workdir.source to its new place and remove workdir.canonical if present:") {
		t.Fatalf("refusal = %v", err)
	}
	saved, err := editBox(t, f.cfg, func(s string) string { return strings.Replace(s, "    canonical: "+old+"\n", "", 1) })
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	if want := (agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: current, Canonical: current}); saved.Workdir != want {
		t.Fatalf("saved %+v, want %+v", saved.Workdir, want)
	}
	if err := requireWorkdirInPlace(saved); err != nil {
		t.Fatalf("still refused: %v", err)
	}
}

// The image build lies between a rebuild's check and its new container, so the
// workdir is checked again after it. On a refusal the old container stays.
func TestRebuildChecksTheWorkdirAgainAfterTheBuild(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fakeVMCommands(t)
	outside := canonicalTempDir(t)
	workdir := filepath.Join(canonicalTempDir(t), "sub")
	if err := os.Mkdir(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	built := false
	ctx := agentboximage.WithPreparedImage(t.Context(), func(context.Context, agentboximage.PreparedContext) (agentboximage.RuntimeImage, bool, error) {
		built = true
		if err := os.Remove(workdir); err != nil {
			return agentboximage.RuntimeImage{}, true, err
		}
		return agentboximage.RuntimeImage{Reference: "img:1"}, true, os.Symlink(outside, workdir)
	})
	cfg := &agentbox.Config{
		Name: "lower", Space: "work", Image: "img:1", Agent: account.None, Account: account.None,
		Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: workdir, Canonical: workdir},
	}
	c, inner := container.New("work"), &fakeManagedInner{}
	_, err := runRebuild(ctx, nil, io.Discard, c, cfg, agentbox.LiveInspector{Client: c}, inner, nil)
	if !built {
		t.Fatalf("no image was built: %v", err)
	}
	if len(inner.calls) != 0 {
		t.Errorf("the rebuild reached the container: %v", inner.calls)
	}
	if err == nil || !IsUserError(err) || !strings.Contains(err.Error(), workdir+" now leads to "+outside+" through a link") {
		t.Errorf("rebuild = %v", err)
	}
}
