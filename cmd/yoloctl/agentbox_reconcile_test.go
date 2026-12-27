package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// These tests pin `box set` / `box edit` as save-only-what-resolves and
// `box set` as intent-driven: invalid names cannot be saved and a repeated
// value neither rewrites the declaration nor reconciles older drift.

// seedSetBox saves a generic-shell box declaring caps and returns its manifest
// path.
func seedSetBox(t *testing.T, caps ...string) string {
	t.Helper()
	cfg := &agentbox.Config{
		Name:         "coder",
		Space:        "default",
		Image:        "img:1",
		Workdir:      agentbox.NewEphemeralWorkdir(),
		Capabilities: caps,
	}
	if err := cfg.Save(); err != nil {
		t.Fatalf("seed Save: %v", err)
	}
	return cfg.Path()
}

// A test for declaration changes can observe a missing container without
// reaching a live VM. Tests that exercise drift supply their own runtime view.
func stubMissingChangeState(t *testing.T) {
	t.Helper()
	old := resolveBoxChangeState
	resolveBoxChangeState = func(context.Context, *agentbox.Config) (boxstate.Box, agentbox.ActualState, error) {
		return boxstate.Box{Runtime: boxstate.RuntimeMissing}, agentbox.ActualState{}, nil
	}
	t.Cleanup(func() { resolveBoxChangeState = old })
}

func stubObservedChangeState(t *testing.T, actual func() agentbox.ActualState) {
	t.Helper()
	old := resolveBoxChangeState
	resolveBoxChangeState = func(ctx context.Context, cfg *agentbox.Config) (boxstate.Box, agentbox.ActualState, error) {
		a := actual()
		if !a.Exists {
			return boxstate.Box{Runtime: boxstate.RuntimeMissing}, a, nil
		}
		image, _, err := agentbox.ResolvedImage(cfg)
		if err != nil {
			return boxstate.Box{}, a, err
		}
		policy, err := agentbox.ComposePolicyForContainer(cfg, a)
		if err != nil {
			return boxstate.Box{}, a, err
		}
		plan := agentbox.Diff(cfg, a, image, policy)
		return boxstate.Box{Runtime: boxstate.RuntimeRunning, DiffPlan: &plan}, a, nil
	}
	t.Cleanup(func() { resolveBoxChangeState = old })
}

// stubSetReconcile swaps `box set`'s reconcile tail, which needs a live VM, for
// a recorder of the capability list each call was asked to apply.
func stubSetReconcile(t *testing.T) *[][]string {
	t.Helper()
	stubMissingChangeState(t)
	var calls [][]string
	old := setReconcile
	setReconcile = func(_ context.Context, _ *agentsession.BoxLock, _ io.Writer, _ *container.Client, cfg *agentbox.Config, _ string) error {
		calls = append(calls, slices.Clone(cfg.Capabilities))
		return nil
	}
	t.Cleanup(func() { setReconcile = old })
	return &calls
}

func readManifest(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	return string(raw)
}

// A name no catalog defines is refused BEFORE the manifest is saved.
// Config.Validate checks names only syntactically, so without the guard the
// typo is persisted and only the reconcile that follows fails — leaving a
// manifest nothing can apply. A build older than fs.pty.allocate wedged a box
// exactly this way.
func TestBoxSetRejectsUnresolvableNamesBeforeSave(t *testing.T) {
	bogusFeatures := []string{"bogus-feature"}
	for _, tc := range []struct {
		name string
		opts setOptions
		want string
	}{
		{"capability", setOptions{Capabilities: []string{"bogus.capability"}}, `unknown capability "bogus.capability"`},
		{"feature", setOptions{Features: &bogusFeatures}, `unknown feature "bogus-feature"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			path := seedSetBox(t, capabilities.WorkdirWriteCapability)
			before := readManifest(t, path)
			calls := stubSetReconcile(t)

			err := runSet(t.Context(), io.Discard, "default", "coder", tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("runSet error = %v, want it to contain %q", err, tc.want)
			}
			if !IsUserError(err) {
				t.Errorf("error %q must be a user error (exit 1): the caller fixes the name", err)
			}
			if after := readManifest(t, path); after != before {
				t.Errorf("rejected set changed the manifest:\nbefore=%s\nafter=%s", before, after)
			}
			if len(*calls) != 0 {
				t.Errorf("rejected set reached the reconcile tail %d time(s)", len(*calls))
			}
		})
	}
}

// --privileged and --privileged=false save the explicit setting, while
// the change planner keeps the explicit recreation remedy. Repeating the
// stored value rewrites nothing. The retired capability
// is refused before anything is saved.
func TestBoxSetPrivilegedSetting(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := seedSetBox(t, capabilities.WorkdirWriteCapability)
	stubMissingChangeState(t)
	var reconciled []bool
	old := setReconcile
	setReconcile = func(_ context.Context, _ *agentsession.BoxLock, _ io.Writer, _ *container.Client, cfg *agentbox.Config, _ string) error {
		reconciled = append(reconciled, cfg.Privileged)
		return nil
	}
	t.Cleanup(func() { setReconcile = old })
	on, off := true, false
	if err := runSet(t.Context(), io.Discard, "default", "coder", setOptions{Privileged: &on}); err == nil || !strings.Contains(err.Error(), "declaration is saved and its container is unchanged") {
		t.Fatal(err)
	}
	enabled := readManifest(t, path)
	if !strings.Contains(enabled, "privileged: true") {
		t.Fatalf("manifest after --privileged:\n%s", enabled)
	}
	if err := runSet(t.Context(), io.Discard, "default", "coder", setOptions{Privileged: &on}); err != nil {
		t.Fatal(err)
	}
	if again := readManifest(t, path); again != enabled {
		t.Fatalf("repeated --privileged rewrote the manifest:\n%s", again)
	}
	err := runSet(t.Context(), io.Discard, "default", "coder", setOptions{Capabilities: []string{capabilities.RetiredPrivilegedCapability}})
	if err == nil || !IsUserError(err) || !strings.Contains(err.Error(), "--privileged") {
		t.Fatalf("retired capability = %v", err)
	}
	if after := readManifest(t, path); after != enabled {
		t.Fatalf("refused set changed the manifest:\n%s", after)
	}
	if err := runSet(t.Context(), io.Discard, "default", "coder", setOptions{Privileged: &off}); err == nil || !strings.Contains(err.Error(), "declaration is saved and its container is unchanged") {
		t.Fatal(err)
	}
	if disabled := readManifest(t, path); strings.Contains(disabled, "privileged") {
		t.Fatalf("manifest after --privileged=false:\n%s", disabled)
	}
	if len(reconciled) != 0 {
		t.Fatalf("reconciled declarations = %v", reconciled)
	}
}

// A stored declaration that still grants the retired capability is not
// converted: box set refuses it, --privileged included, before anything is
// saved or reconciled. Removing the grant takes an explicit box edit.
func TestBoxSetRefusesStoredRetiredPrivilege(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := seedSetBox(t, capabilities.WorkdirWriteCapability)
	stored, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	stored.Capabilities = append(stored.Capabilities, capabilities.RetiredPrivilegedCapability)
	raw, err := yaml.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	calls := stubSetReconcile(t)
	on := true
	for name, opts := range map[string]setOptions{
		"--privileged": {Privileged: &on},
		"--capability": {Capabilities: []string{capabilities.PTYAllocateCapability}},
	} {
		err := runSet(t.Context(), io.Discard, "default", "coder", opts)
		if !errors.Is(err, capabilities.ErrRetiredPrivileged) || !IsUserError(err) || !strings.Contains(err.Error(), "--privileged") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if readManifest(t, path) != string(raw) || len(*calls) != 0 {
		t.Fatalf("refused set saved or reconciled: %q", *calls)
	}
}

func TestBoxSetRejectsInvalidImageBeforeSave(t *testing.T) {
	for _, image := range []string{"", "ghcr.io/MyOrg/x", "bad image"} {
		t.Run(image, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			path := seedSetBox(t)
			before := readManifest(t, path)
			calls := stubSetReconcile(t)
			err := runSet(t.Context(), io.Discard, "default", "coder", setOptions{Image: &image})
			if err == nil || !strings.Contains(err.Error(), "coder") || !strings.Contains(err.Error(), "image") {
				t.Fatalf("expected box-attributed image error, got %v", err)
			}
			if readManifest(t, path) != before || len(*calls) != 0 {
				t.Fatal("invalid image was persisted or reconciled")
			}
		})
	}
}

func TestInvalidExistingImageCanBeLoadedButBlocksGCWithBoxName(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := seedSetBox(t)
	raw := strings.ReplaceAll(readManifest(t, path), "image: img:1\n", "")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatalf("must remain loadable for repair: %v", err)
	}
	if cfg.Image != "" {
		t.Fatal("fixture image was not removed")
	}
	if _, err := declaredImageReferences("default"); err == nil || !strings.Contains(err.Error(), "coder") || !strings.Contains(err.Error(), "image") {
		t.Fatalf("missing actionable GC error: %v", err)
	}
	// This is also the persistence gate used after an editor removes image.
	if err := cfg.Save(); err == nil || readManifest(t, path) != raw {
		t.Fatal("saved invalid edited image")
	}
	cfg.Image = "alpine:latest"
	if err := cfg.Save(); err != nil {
		t.Fatalf("could not repair image: %v", err)
	}
	if _, err := declaredImageReferences("default"); err != nil {
		t.Fatalf("cleanup still blocked after repair: %v", err)
	}
}

// Repeating a declared grant changes nothing, so it must not apply drift.
func TestBoxSetAlreadyGrantedDoesNotReconcile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := seedSetBox(t, capabilities.WorkdirWriteCapability, "fs.pty.allocate")
	before := readManifest(t, path)
	calls := stubSetReconcile(t)

	var out bytes.Buffer

	t.Cleanup(bindCLITestLogger(t, &out))
	err := runSet(t.Context(), &out, "default", "coder", setOptions{Capabilities: []string{"fs.pty.allocate"}})
	if err != nil {
		t.Fatalf("runSet: %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("reconcile tail ran %d time(s), want 0", len(*calls))
	}
	if strings.Contains(out.String(), "no fields specified") {
		t.Errorf("output %q claims no field was specified although --capability was", out.String())
	}
	if !strings.Contains(out.String(), "already") {
		t.Errorf("output %q should say the manifest already holds the value", out.String())
	}
	if after := readManifest(t, path); after != before {
		t.Errorf("no-change set rewrote the manifest:\nbefore=%s\nafter=%s", before, after)
	}
}

// Every field is compared, not only the list-shaped ones: a scalar flag equal
// to the manifest's value is "already set", never a rewrite.
func TestBoxSetUnchangedScalarsAreNotRewritten(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := seedSetBox(t, capabilities.WorkdirWriteCapability)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	calls := stubSetReconcile(t)

	image, readOnly := "img:1", false
	var out bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &out))
	if err := runSet(t.Context(), &out, "default", "coder", setOptions{Image: &image, ReadOnly: &readOnly}); err != nil {
		t.Fatalf("runSet: %v", err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Save replaces the file atomically (tmp + rename), so a rewrite shows as
	// a new inode even when the bytes are identical.
	if !os.SameFile(info, after) {
		t.Error("set with unchanged values replaced the manifest file")
	}
	if len(*calls) != 0 || !strings.Contains(out.String(), "already") {
		t.Errorf("want no reconcile and an already-set notice; calls=%d out=%q", len(*calls), out.String())
	}
}

// No field flag at all stays a pure no-op with the usage hint: nothing to
// converge on.
func TestBoxSetWithoutFieldsIsANoOp(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	seedSetBox(t, capabilities.WorkdirWriteCapability)
	calls := stubSetReconcile(t)

	var out bytes.Buffer

	t.Cleanup(bindCLITestLogger(t, &out))
	if err := runSet(t.Context(), &out, "default", "coder", setOptions{}); err != nil {
		t.Fatalf("runSet: %v", err)
	}
	if !strings.Contains(out.String(), "no fields specified") {
		t.Errorf("output %q, want the no-fields usage hint", out.String())
	}
	if len(*calls) != 0 {
		t.Errorf("a set without fields reached the reconcile tail %d time(s)", len(*calls))
	}
}

// The ordinary path: a new, known grant is saved and handed to the reconcile
// tail.
func TestBoxSetSavesThenReconciles(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	seedSetBox(t, capabilities.WorkdirWriteCapability)
	calls := stubSetReconcile(t)

	err := runSet(t.Context(), io.Discard, "default", "coder", setOptions{Capabilities: []string{"fs.pty.allocate"}})
	if err != nil {
		t.Fatalf("runSet: %v", err)
	}
	want := []string{capabilities.WorkdirWriteCapability, "fs.pty.allocate"}
	saved, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatalf("reload manifest: %v", err)
	}
	if !slices.Equal(saved.Capabilities, want) {
		t.Errorf("saved capabilities = %v, want %v", saved.Capabilities, want)
	}
	if len(*calls) != 1 || !slices.Equal((*calls)[0], want) {
		t.Errorf("reconcile tail calls = %v, want one call with %v", *calls, want)
	}
}

func TestRunEditorCommand(t *testing.T) {
	dir := t.TempDir()
	editor := filepath.Join(dir, "editor with spaces")
	input := filepath.Join(dir, "edit 'with spaces' $(literal).yaml")
	if err := os.WriteFile(editor, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$TEST_EDITOR_ARGS\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(editor, filepath.Join(dir, "code")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_EDITOR_BINARY", editor)
	longLabel := strings.Repeat("x", 256)
	for _, test := range []struct {
		name, editor, want string
	}{
		{name: "executable path", editor: editor, want: input + "\n"},
		{name: "shell command", editor: "code --wait --label 'two words'", want: "--wait\n--label\ntwo words\n" + input + "\n"},
		{
			name:   "absolute command with long arguments",
			editor: `/bin/sh -c 'exec "$TEST_EDITOR_BINARY" "$@"' sh --wait --label ` + longLabel,
			want:   "--wait\n--label\n" + longLabel + "\n" + input + "\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			argsFile := filepath.Join(dir, test.name+".args")
			t.Setenv("EDITOR", test.editor)
			t.Setenv("TEST_EDITOR_ARGS", argsFile)
			if err := runEditor(t.Context(), input); err != nil {
				t.Fatal(err)
			}
			args, err := os.ReadFile(argsFile)
			if err != nil {
				t.Fatal(err)
			}
			if string(args) != test.want {
				t.Fatalf("editor arguments = %q, want %q", args, test.want)
			}
		})
	}
}

// `box edit` shares the rule: an edit naming an unknown capability fails
// before the save, the previous manifest stands, and no VM work starts.
func TestBoxEditRejectsUnknownCapability(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := seedSetBox(t, capabilities.WorkdirWriteCapability)
	before := readManifest(t, path)

	script := filepath.Join(t.TempDir(), "editor.sh")
	if err := os.WriteFile(script,
		[]byte("#!/bin/sh\nsed 's/fs\\.workdir\\.write/bogus.capability/' \"$1\" > \"$1.tmp\" && mv \"$1.tmp\" \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", script)

	err := runEdit(t.Context(), io.Discard, "default", "coder")
	if err == nil || !strings.Contains(err.Error(), `unknown capability "bogus.capability"`) {
		t.Fatalf("runEdit error = %v, want the unknown-capability error", err)
	}
	if !IsUserError(err) {
		t.Errorf("error %q must be a user error (exit 1)", err)
	}
	if after := readManifest(t, path); after != before {
		t.Errorf("rejected edit changed the manifest:\nbefore=%s\nafter=%s", before, after)
	}
}

// The port commands share the save guard. On a manifest that no longer
// resolves (here a granted custom capability that was destroyed since), a port
// change used to be persisted and only then fail in the reconcile that follows,
// leaving the declaration ahead of a runtime nothing could converge.
func TestPortCommandsRefuseAnUnresolvableManifestBeforeSave(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"forward", []string{"forward", "coder", "3000:3000"}},
		{"unforward", []string{"unforward", "coder", "8080:80"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			cfg := &agentbox.Config{
				Name:         "coder",
				Space:        "default",
				Image:        "img:1",
				Workdir:      agentbox.NewEphemeralWorkdir(),
				Capabilities: []string{capabilities.WorkdirWriteCapability, "gone.capability"},
				Ports:        []agentbox.Port{{Published: 8080, Target: 80}},
			}
			if err := cfg.Save(); err != nil {
				t.Fatalf("seed Save: %v", err)
			}
			before := readManifest(t, cfg.Path())

			_, _, err := execCmd(t, newPortCmd(), "", tc.args...)
			if err == nil || !strings.Contains(err.Error(), `unknown capability "gone.capability"`) {
				t.Fatalf("port %s error = %v, want the unknown-capability error", tc.name, err)
			}
			if !IsUserError(err) {
				t.Errorf("error %q must be a user error (exit 1): the caller fixes the manifest", err)
			}
			if after := readManifest(t, cfg.Path()); after != before {
				t.Errorf("refused port %s changed the manifest:\nbefore=%s\nafter=%s", tc.name, before, after)
			}
		})
	}
}

func TestBoxSetPrivilegedClearsStoredHelper(t *testing.T) {
	for _, choice := range []agentbox.HelperFamily{"", "go", "rust"} {
		t.Run("source-"+string(choice), func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			path := seedSetBox(t, capabilities.WorkdirWriteCapability)
			if choice != "" {
				source, err := agentbox.Load("default", "coder")
				if err != nil {
					t.Fatal(err)
				}
				source.OpenShellHelper = &choice
				if err := source.Save(); err != nil {
					t.Fatal(err)
				}
			}
			calls := stubSetReconcile(t)
			set := func(privileged, changes bool) *agentbox.Config {
				t.Helper()
				flag := "--privileged=false"
				if privileged {
					flag = "--privileged"
				}
				if _, _, err := execCmd(t, newAgentboxSetCmd(), "", "coder", flag); (err != nil) != changes || changes && !strings.Contains(err.Error(), "declaration is saved and its container is unchanged") {
					t.Fatal(err)
				}
				saved, err := agentbox.Load("default", "coder")
				if err != nil {
					t.Fatal(err)
				}
				if saved.Privileged != privileged {
					t.Fatalf("saved privileged = %t, want %t", saved.Privileged, privileged)
				}
				return saved
			}
			before := readManifest(t, path)
			set(false, false)
			if readManifest(t, path) != before {
				t.Fatal("repeating ordinary mode changed the declaration")
			}
			if set(true, true).OpenShellHelper != nil {
				t.Fatal("privileged declaration retained its helper")
			}
			ordinary := set(false, true)
			family, err := ordinary.DeclaredHelperFamily()
			if err != nil || ordinary.OpenShellHelper != nil || family != "rust" {
				t.Fatalf("restored ordinary declaration: %+v, %v", ordinary.OpenShellHelper, err)
			}
			if len(*calls) != 0 {
				t.Fatalf("reconcile calls = %d, want 0", len(*calls))
			}
		})
	}
}

type recordingRolePublication struct {
	steps   *[]string
	failure error
}

func (r recordingRolePublication) Publish() error {
	*r.steps = append(*r.steps, "publish")
	return r.failure
}
func (r recordingRolePublication) Discard() { *r.steps = append(*r.steps, "discard") }

func TestRoleChangeApplyOrder(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state boxstate.RuntimeState
		fail  string
		want  []string
		retry string
	}{
		{"running role and policy", boxstate.RuntimeRunning, "", []string{"stage", "save", "stop", "publish", "start", "launch", "discard"}, ""},
		{"stopped role and policy", boxstate.RuntimeStopped, "", []string{"stage", "save", "publish", "discard"}, ""},
		{"missing role and policy", boxstate.RuntimeMissing, "", []string{"save"}, ""},
		{"bad role source", boxstate.RuntimeRunning, "stage", []string{"stage"}, "stage failed"},
		{"stop won", boxstate.RuntimeRunning, "stop", []string{"stage", "save", "stop", "discard"}, "role dev is saved but not installed; install it with: yoloctl box set coder --role dev --space work"},
		{"publish failed", boxstate.RuntimeRunning, "publish", []string{"stage", "save", "stop", "publish", "discard"}, "role dev is saved but not installed"},
		{"start failed", boxstate.RuntimeRunning, "start", []string{"stage", "save", "stop", "publish", "start", "discard"}, "start it with: yoloctl box start coder --space work"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var steps []string
			oldStage, oldRestart, oldReconcile := stageRoleChange, restartForRoleChange, setReconcile
			t.Cleanup(func() { stageRoleChange, restartForRoleChange, setReconcile = oldStage, oldRestart, oldReconcile })
			stageRoleChange = func(*agentbox.Config) (rolePublication, error) {
				steps = append(steps, "stage")
				if tc.fail == "stage" {
					return nil, errors.New("stage failed")
				}
				var failure error
				if tc.fail == "publish" {
					failure = errors.New("publication failed")
				}
				return recordingRolePublication{&steps, failure}, nil
			}
			restartForRoleChange = func(cmd *cobra.Command, space, name string, options restartOptions) (restartOutcome, error) {
				if !options.noAttach || !options.noAutoupdate || launchOptions(cmd).Override != "" || space != "work" || name != "coder" {
					t.Fatalf("role restart: %+v", options)
				}
				steps = append(steps, "stop")
				if tc.fail == "stop" {
					return restartOutcome{}, errors.New("run ended before stop")
				}
				if err := options.between(cmd.Context()); err != nil {
					return restartOutcome{stopped: true}, err
				}
				steps = append(steps, "start")
				if tc.fail == "start" {
					return restartOutcome{stopped: true, published: true}, errors.New("start failed")
				}
				steps = append(steps, "launch")
				return restartOutcome{stopped: true, published: true, started: true}, nil
			}
			setReconcile = func(context.Context, *agentsession.BoxLock, io.Writer, *container.Client, *agentbox.Config, string) error {
				t.Fatal("role change entered extra reconcile")
				return nil
			}
			cfg := &agentbox.Config{Name: "coder", Space: "work", Role: "dev", Mounts: []agentbox.Mount{{Type: agentbox.MountTypeTmpfs, Target: "/build", Size: "8g"}}}
			var out bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &out))
			plan := boxChangePlan{requested: agentbox.RequestedChange{Role: true, Restart: true}, runtime: tc.state}
			err := applyBoxChange(t.Context(), nil, &out, nil, cfg, plan, true, func() error { steps = append(steps, "save"); return nil })
			if !slices.Equal(steps, tc.want) {
				t.Fatalf("steps %v want %v", steps, tc.want)
			}
			if tc.retry == "" && err != nil || tc.retry != "" && (err == nil || !strings.Contains(err.Error(), tc.retry)) {
				t.Fatalf("result %v want %q", err, tc.retry)
			}
			if tc.state == boxstate.RuntimeRunning && tc.fail != "stage" && !strings.Contains(out.String(), "its tmpfs mounts (/build) are emptied") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestExplicitRoleSetAppliesOnlyPendingSelection(t *testing.T) {
	for _, tc := range []struct {
		name, declared, installed string
		want                      []string
	}{
		{"already installed", "dev", "dev", nil},
		{"pending role", "dev", "architect", []string{"stage", "publish", "discard"}},
		{"pending clear", "", "dev", []string{"stage", "publish", "discard"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReplacementFixture(t)
			f.cfg.Role = tc.declared
			if err := f.cfg.Save(); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(f.cfg.Path())
			if err != nil {
				t.Fatal(err)
			}
			oldRead, oldStage, oldRestart, oldState := readRoleChangeRecord, stageRoleChange, restartForRoleChange, resolveBoxChangeState
			t.Cleanup(func() {
				readRoleChangeRecord, stageRoleChange, restartForRoleChange, resolveBoxChangeState = oldRead, oldStage, oldRestart, oldState
			})
			readRoleChangeRecord = func(*agentbox.Config) (agentbox.PromptRecord, error) {
				return agentbox.PromptRecord{Mode: agentbox.ModeSolo, Version: "0123456789ab", Role: tc.installed}, nil
			}
			resolveBoxChangeState = func(context.Context, *agentbox.Config) (boxstate.Box, agentbox.ActualState, error) {
				if tc.want == nil {
					t.Fatal("identical installed role inspected the runtime")
				}
				return boxstate.Box{Runtime: boxstate.RuntimeStopped, DiffPlan: &agentbox.DiffPlan{}}, agentbox.ActualState{Exists: true, Labels: map[string]string{agentbox.LabelPromptText: "solo:0123456789ab"}}, nil
			}
			var steps []string
			stageRoleChange = func(cfg *agentbox.Config) (rolePublication, error) {
				if cfg.Role != tc.declared {
					t.Fatalf("role %q", cfg.Role)
				}
				steps = append(steps, "stage")
				return recordingRolePublication{steps: &steps}, nil
			}
			restartForRoleChange = func(*cobra.Command, string, string, restartOptions) (restartOutcome, error) {
				t.Fatal("stopped box started")
				return restartOutcome{}, nil
			}
			if err := runSet(t.Context(), io.Discard, "work", "coder", setOptions{Role: &tc.declared, Features: &f.cfg.Features}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(steps, tc.want) || len(f.inner.calls) != 0 {
				t.Fatalf("steps %v, runtime %v, want %v", steps, f.inner.calls, tc.want)
			}
			if after, err := os.Stat(f.cfg.Path()); err != nil || !os.SameFile(before, after) {
				t.Fatalf("repeat rewrote the declaration: %v", err)
			}
		})
	}
}

func TestBoxSetIdenticalFeaturesAndOptionsDoNotWrite(t *testing.T) {
	const ref = "ghcr.io/devcontainers/features/go:1"
	for _, tc := range []struct {
		name     string
		features []string
		options  map[string]map[string]string
		request  setOptions
	}{
		{name: "identical features", features: []string{"go"}, request: setOptions{Features: &[]string{"go"}}},
		{name: "identical OCI option", features: []string{ref}, options: map[string]map[string]string{ref: {"version": "1.26"}}, request: setOptions{FeatureOptions: []string{ref + ".version=1.26"}}},
		{name: "identical OCI features and option", features: []string{ref}, options: map[string]map[string]string{ref: {"version": "1.26"}}, request: setOptions{Features: &[]string{ref}, FeatureOptions: []string{ref + ".version=1.26"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			cfg := &agentbox.Config{Name: "coder", Space: "default", Agent: "none", Account: "none", Image: "img:1", Workdir: agentbox.NewEphemeralWorkdir(), Features: tc.features, FeatureOptions: tc.options}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(cfg.Path())
			if err != nil {
				t.Fatal(err)
			}
			raw := readManifest(t, cfg.Path())
			oldState, oldApply := resolveBoxChangeState, setReconcile
			t.Cleanup(func() { resolveBoxChangeState, setReconcile = oldState, oldApply })
			resolveBoxChangeState = func(context.Context, *agentbox.Config) (boxstate.Box, agentbox.ActualState, error) {
				t.Fatal("identical settings inspected runtime")
				return boxstate.Box{}, agentbox.ActualState{}, nil
			}
			setReconcile = func(context.Context, *agentsession.BoxLock, io.Writer, *container.Client, *agentbox.Config, string) error {
				t.Fatal("identical settings reconciled")
				return nil
			}
			var out bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &out))
			if err := runSet(t.Context(), &out, cfg.Space, cfg.Name, tc.request); err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(cfg.Path())
			if err != nil || !os.SameFile(before, after) || readManifest(t, cfg.Path()) != raw {
				t.Fatalf("identical settings wrote declaration: %v", err)
			}
			if !strings.Contains(out.String(), "manifest already holds the requested values") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestRoleAndTmpfsChangesApplyOnce(t *testing.T) {
	for _, tc := range []struct {
		name, size             string
		replacements, restarts int
	}{
		{"equivalent size", "8192MiB", 0, 1}, {"real resize", "4g", 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReplacementFixture(t)
			f.cfg.Role = "dev"
			f.cfg.Mounts = []agentbox.Mount{{Type: agentbox.MountTypeTmpfs, Target: "/build", Size: "8g"}}
			if err := f.cfg.Save(); err != nil {
				t.Fatal(err)
			}
			actual, err := agentbox.ExpectedActual(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			actual.Labels[agentbox.LabelPromptText] = "solo:0123456789ab"
			f.actual = actual
			oldRead, oldStage, oldRestart := readRoleChangeRecord, stageRoleChange, restartForRoleChange
			t.Cleanup(func() { readRoleChangeRecord, stageRoleChange, restartForRoleChange = oldRead, oldStage, oldRestart })
			readRoleChangeRecord = func(*agentbox.Config) (agentbox.PromptRecord, error) {
				return agentbox.PromptRecord{Mode: agentbox.ModeSolo, Version: "0123456789ab", Role: "dev"}, nil
			}
			var steps []string
			stageRoleChange = func(cfg *agentbox.Config) (rolePublication, error) {
				steps = append(steps, "stage")
				return recordingRolePublication{steps: &steps}, nil
			}
			restarts := 0
			restartForRoleChange = func(cmd *cobra.Command, space, name string, opts restartOptions) (restartOutcome, error) {
				restarts++
				if err := opts.between(cmd.Context()); err != nil {
					return restartOutcome{stopped: true}, err
				}
				return restartOutcome{stopped: true, published: true, started: true}, nil
			}
			role := "architect"
			spec := "tmpfs:/build:size=" + tc.size
			mounts, err := parseMountFlags([]string{spec})
			if err != nil {
				t.Fatal(err)
			}
			ctx := container.WithExpectedRuns(held(t.Context()))
			if err := runSet(ctx, io.Discard, "work", "coder", setOptions{Role: &role, Mounts: mounts, MountSpecs: []string{spec}}); err != nil {
				t.Fatal(err)
			}
			if restarts != tc.restarts || len(f.inner.calls) != tc.replacements || f.sessions != tc.replacements {
				t.Fatalf("restarts=%d replacements=%v sessions=%d", restarts, f.inner.calls, f.sessions)
			}
			if tc.replacements == 1 && (!slices.Equal(f.inner.calls, []string{"recreate"}) || len(steps) != 0) {
				t.Fatalf("resize effects %v, role steps %v", f.inner.calls, steps)
			}
			if tc.restarts == 1 && !slices.Equal(steps, []string{"stage", "publish", "discard"}) {
				t.Fatalf("role steps %v", steps)
			}
			saved, err := agentbox.Load(f.cfg.Space, f.cfg.Name)
			if err != nil || saved.Role != role || saved.Mounts[0].Size != map[bool]string{true: "4g", false: "8g"}[tc.replacements == 1] {
				t.Fatalf("saved settings %+v %v", saved, err)
			}
		})
	}
}

// The controller fixture owns the disk. Use its real allocation writer with
// pinned inputs, without running a VM or touching the native image cache.
func nativeCodexFiles(t *testing.T, cfg *agentbox.Config, image string) ([]string, *modelcatalog.PreparedModels) {
	t.Helper()
	native := spaceenv.Current()
	storage := boxdata.Storage{Disk: native.DiskMount, UID: native.UID, GID: native.GID}
	if err := storage.Ensure(cfg.Name, []string{agentnpm.CodexDataFolder}); err != nil {
		t.Fatal(err)
	}
	leaf, err := layout.BoxDataLeafRelative(cfg.Name, agentnpm.CodexDataFolder)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := layout.SpaceBundleDir(cfg.Space)
	if err != nil {
		t.Fatal(err)
	}
	path, err := layout.BoxSessionPathAt(bundle, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(filepath.Dir(path), cfg.Name+".codex-model-resolution.json")
	table, err := modelcatalog.NormalizeCodex([]byte(`{"models":[{"slug":"gpt-6.2-sol","visibility":"list","supported_reasoning_levels":[{"effort":"high"},{"effort":"low"}]},{"slug":"gpt-6.1-terra","visibility":"list"}]}`), "0.175.0", "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	base := "allowed_approval_policies = [\"never\"]\n"
	models := (&modelcatalog.ImageModels{CodexVersion: table.Version, Codex: table, CodexSystemRequirements: &base}).Prepared(table.Platform)
	if err := (agentbox.LiveApplier{}).PrepareCodexAllocation(cfg, &container.RunOptions{Image: image}, models); err != nil {
		t.Fatal(err)
	}
	return []string{filepath.Join(native.DiskMount, leaf, agentnpm.CodexRequirementsFile), receipt, receipt + ".owner"}, models
}

func TestCodexPairOnlySetAndEdit(t *testing.T) {
	const child = "YOLOCTL_TEST_CODEX_PAIR_SAVE"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCodexPairOnlySetAndEdit$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	store, _ := nativeTeamAdmissionFixture(t)
	lockControllerDocument = func(_ context.Context, _ string, entity func() (func(), error)) (func(), error) { return entity() }
	lockSessionBoxFn = func(string, string) (*agentsession.BoxLock, error) { return &agentsession.BoxLock{}, nil }
	revalidateOperatorFn = func(context.Context) error { return nil }
	syncNativeChatRolesFn = func(context.Context, string) error { return nil }
	setReconcile = func(context.Context, *agentsession.BoxLock, io.Writer, *container.Client, *agentbox.Config, string) error {
		t.Fatal("pair-only save reconciled runtime")
		return nil
	}
	for i, tc := range []struct {
		name, model, effort, fault string
		runtime                    boxstate.RuntimeState
		edit, legacy               bool
	}{
		{"model", "terra", "high", "malformed receipt", boxstate.RuntimeRunning, false, false},
		{"effort", "sol", "low", "bad owner", boxstate.RuntimeStopped, false, false},
		{"both", "terra", "low", "foreign bytes", boxstate.RuntimeMissing, false, false},
		{"clear", "", "", "missing registry", boxstate.RuntimeStopped, false, true},
		{"edit", "terra", "medium", "malformed receipt", boxstate.RuntimeRunning, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &agentbox.Config{Name: fmt.Sprintf("pair-%d", i), Space: store.Space, Agent: "codex", Account: "fixture", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(), Model: "sol", Effort: "high"}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			if tc.legacy {
				cfg.ID = ""
				raw, err := strictyaml.Marshal(cfg)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(cfg.Path(), raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			paths, _ := nativeCodexFiles(t, cfg, "sha256:"+strings.Repeat("a", 64))
			switch tc.fault {
			case "malformed receipt", "bad owner", "foreign bytes":
				index := map[string]int{"malformed receipt": 1, "bad owner": 2, "foreign bytes": 0}[tc.fault]
				if err := os.Chmod(paths[index], 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(paths[index], []byte("foreign"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			raw := make([]string, len(paths))
			infos := make([]os.FileInfo, len(paths))
			for j, p := range paths {
				raw[j] = readManifest(t, p)
				var err error
				infos[j], err = os.Stat(p)
				if err != nil {
					t.Fatal(err)
				}
			}
			resolveBoxChangeState = func(context.Context, *agentbox.Config) (boxstate.Box, agentbox.ActualState, error) {
				t.Fatalf("pair-only save inspected %s", tc.runtime)
				return boxstate.Box{}, agentbox.ActualState{}, nil
			}
			var notice bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &notice))
			ctx := controller.WithEffectGate(held(t.Context()), func(context.Context, controller.EffectIntent) error { return nil })
			next := *cfg
			next.Model, next.Effort = tc.model, tc.effort
			var err error
			if tc.edit {
				before, readErr := os.ReadFile(cfg.Path())
				if readErr != nil {
					t.Fatal(readErr)
				}
				controllerDocumentFn = func(string, string, string) (editDocument, error) {
					return editDocument{Revision: "current", Data: before}, nil
				}
				body, marshalErr := strictyaml.Marshal(&next)
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				payload, marshalErr := json.Marshal(editDocument{Revision: "current", Data: body})
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				_, err = runControllerDocument(ctx, controller.Request{Method: "box.edit.apply", Space: cfg.Space, Args: []string{cfg.Name}, Payload: payload}, "")
			} else {
				opts := setOptions{}
				if next.Model != cfg.Model {
					opts.Model = &next.Model
				}
				if next.Effort != cfg.Effort {
					opts.Effort = &next.Effort
				}
				err = runSet(ctx, &notice, cfg.Space, cfg.Name, opts)
			}
			saved, readErr := agentbox.Load(cfg.Space, cfg.Name)
			if strings.Count(notice.String(), savedModelNotice(&next)) != 1 {
				t.Errorf("wrong saved settings notice: %s", &notice)
			}
			if err != nil || readErr != nil || saved.Model != next.Model || saved.Effort != next.Effort || saved.ID != cfg.ID || strings.Contains(notice.String(), "overwrote the unverified Codex file") {
				t.Fatalf("saved %+v, %v %v, output %s", saved, err, readErr, &notice)
			}
			for j, p := range paths {
				info, err := os.Stat(p)
				if err != nil || !os.SameFile(info, infos[j]) || readManifest(t, p) != raw[j] {
					t.Fatalf("save touched %s: %v", p, err)
				}
			}
		})
	}
}
