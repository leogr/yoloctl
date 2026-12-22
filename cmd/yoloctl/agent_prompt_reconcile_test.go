package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func TestRemovedPromptFlags(t *testing.T) {
	for _, name := range []string{"no-default-prompt", "no-team-skill"} {
		if newAgentboxSetCmd().Flags().Lookup(name) != nil || newAgentboxCreateCmd().Flags().Lookup(name) != nil {
			t.Errorf("still exposes %s", name)
		}
	}
}

type promptPreviewApplier struct {
	*fakeManagedInner
	image agentboximage.RuntimeImage
}

func (a *promptPreviewApplier) PreflightRecreate(_ context.Context, cfg *agentbox.Config, _ []byte) error {
	return agentbox.PreviewCodexReplacement(cfg, a.image)
}

// Keep the real set parser, manifest save, reconcile and managed teardown
// boundary. The fixture supplies the pinned image and records engine calls.
func TestSetImageQualifiesReplacementBeforeTeardown(t *testing.T) {
	const isolated = "YOLOCTL_TEST_PROMPT_REPLACEMENT_NATIVE"
	if os.Getenv(isolated) != "1" {
		child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSetImageQualifiesReplacementBeforeTeardown$")
		child.Env = append(os.Environ(), isolated+"=1")
		if out, err := child.CombinedOutput(); err != nil {
			t.Fatalf("native set fixture: %v\n%s", err, out)
		}
		return
	}
	store, _ := roomRuntimeFixture(t)
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid = 1000
	}
	if gid == 0 {
		gid = 1000
	}
	work := t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: "work", DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot,
		HostConfigRoot: filepath.Join(store.Disk, "host"), UID: uid, GID: gid,
		Bundle: "fixture", Generation: "fixture", Mounts: []spaceenv.Mount{{Source: work, Writable: true}},
	}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(store.Disk, "catalogs"))
	if err := (&spaceconfig.Config{
		Name: "work", DefaultAccount: "personal", AccountDiskID: store.DiskID, AccountDiskUUID: "fixture",
		DefaultWorkdir: work, Mounts: []spaceconfig.Mount{{Source: work, Writable: true}},
	}).Save(); err != nil {
		t.Fatal(err)
	}
	if err := account.New("work", "personal").Save(); err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{
		Name: "coder", Space: "work", Agent: "codex", Account: "personal", ID: agentbox.NewIdentity(),
		Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(),
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	storage := boxdata.Storage{Disk: store.Disk, UID: uid, GID: gid}
	if err := storage.Ensure(cfg.Name, []string{agentnpm.CodexDataFolder}); err != nil {
		t.Fatal(err)
	}
	leaf, err := layout.BoxDataLeafRelative(cfg.Name, agentnpm.CodexDataFolder)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(store.Disk, leaf, agentnpm.CodexRequirementsFile)
	prior := []byte("allowed_approval_policies = [\"never\"]\n")
	if err := os.WriteFile(file, prior, 0400); err != nil {
		t.Fatal(err)
	}
	session, err := layout.BoxSessionPath(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	owner := filepath.Join(filepath.Dir(session), cfg.Name+".codex-model-resolution.json.owner")
	if err := os.MkdirAll(filepath.Dir(owner), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(owner, fmt.Appendf(nil, `{"declaration":%q,"sha256":"%x"}`, cfg.ID, sha256.Sum256(prior)), 0600); err != nil {
		t.Fatal(err)
	}
	table := &modelcatalog.PreparedModels{
		ImageSelection: modelcatalog.ImageSelection{Platform: "linux/amd64", CodexVersion: "0.176.0", CodexRequirements: true},
		CodexInputs:    &modelcatalog.CodexProjectionInputs{SystemRequirements: "additional_developer_instructions = 3"},
	}
	inner := &promptPreviewApplier{fakeManagedInner: &fakeManagedInner{}, image: agentboximage.RuntimeImage{
		Reference: "sha256:" + strings.Repeat("a", 64), Models: table,
	}}
	holder := true
	cleanups, sessions := 0, 0
	actual, err := agentbox.ExpectedActual(cfg)
	if err != nil {
		t.Fatal(err)
	}
	stubObservedChangeState(t, func() agentbox.ActualState { return actual })
	restoreRuntime, restorePreflight := managedReconcileRuntime, preflightManagedReconcile
	restoreBinary, restoreSession := ensureVMBinaryFn, startSessionWithoutAttachFn
	t.Cleanup(func() {
		managedReconcileRuntime, preflightManagedReconcile = restoreRuntime, restorePreflight
		ensureVMBinaryFn, startSessionWithoutAttachFn = restoreBinary, restoreSession
	})
	ensureVMBinaryFn = func(context.Context, *container.Client) error { return nil }
	startSessionWithoutAttachFn = func(context.Context, *container.Client, string, string, io.Writer, bool, bool, sessionStartOptions) error {
		sessions++
		return nil
	}
	preflightManagedReconcile = func(context.Context, *container.Client, *agentbox.Config) (func(bool) error, error) {
		return nil, nil
	}
	managedReconcileRuntime = func(*container.Client, io.Writer) (agentbox.StateInspector, agentbox.Applier) {
		return fixedInspector{state: &actual}, managedApplier{inner: inner, cleanup: func(context.Context, *agentbox.Config) (bool, error) {
			if !holder {
				t.Fatal("replacement ended the holder twice")
			}
			holder = false
			cleanups++
			return true, nil
		}}
	}
	set := func() error {
		cmd := newAgentboxSetCmd()
		cmd.SetArgs([]string{cfg.Name, "--space", cfg.Space, "--image", "img:new"})
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		return cmd.ExecuteContext(t.Context())
	}
	if err := set(); err == nil || !strings.Contains(err.Error(), "image requirements cannot be combined with the Codex prompt") {
		t.Fatalf("set did not report the renderer conflict: %v", err)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != string(prior) || !holder || cleanups != 0 || len(inner.calls) != 0 || sessions != 0 {
		t.Fatalf("conflicting inputs changed the current allocation: file=%q err=%v holder=%t cleanups=%d calls=%v sessions=%d", got, err, holder, cleanups, inner.calls, sessions)
	}
	table.CodexInputs.SystemRequirements = string(prior)
	if err := set(); err != nil {
		t.Fatal(err)
	}
	if !holder || cleanups != 0 || len(inner.calls) != 0 {
		t.Fatal("repeated value applied earlier drift")
	}
	cmd := newAgentboxReconcileCmd()
	cmd.SetArgs([]string{cfg.Name, "--space", cfg.Space})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if holder || cleanups != 1 || !slices.Equal(inner.calls, []string{"recreate"}) || sessions != 1 {
		t.Fatalf("valid inputs did not replace and request the session exactly once: holder=%t cleanups=%d calls=%v sessions=%d", holder, cleanups, inner.calls, sessions)
	}
}
