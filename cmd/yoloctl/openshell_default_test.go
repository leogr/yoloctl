package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/openshellrelease"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func TestNativeDefaultUnavailablePrecedesCreateAndRecreateEffects(t *testing.T) {
	failure := errors.New("embedded native runtime unavailable")
	for _, method := range []string{"create", "recreate"} {
		t.Run(method, func(t *testing.T) {
			inner := &fakeManagedInner{}
			a := managedApplier{inner: inner, selectCreation: func(*agentbox.Config) (agentbox.Applier, error) { return nil, failure },
				cleanup: func(context.Context, *agentbox.Config) (bool, error) {
					t.Fatal("holder ended despite unavailable replacement")
					return false, nil
				}}
			cfg := &agentbox.Config{Name: "trial"}
			var err error
			if method == "create" {
				err = a.Create(t.Context(), cfg, nil)
			} else {
				err = a.Recreate(t.Context(), cfg, nil)
			}
			if !errors.Is(err, failure) || len(inner.calls) != 0 {
				t.Fatalf("err=%v inner calls=%v", err, inner.calls)
			}
		})
	}
}

func TestNativeDefaultUnavailableDoesNotChangeExistingRestart(t *testing.T) {
	inner := &fakeManagedInner{}
	a := managedApplier{inner: inner, selectCreation: func(*agentbox.Config) (agentbox.Applier, error) {
		t.Fatal("restart selected a new helper")
		return nil, nil
	}}
	if err := a.Restart(t.Context(), &agentbox.Config{Name: "existing"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(inner.calls) != 1 || inner.calls[0] != "restart" {
		t.Fatalf("calls=%v", inner.calls)
	}
}

// Exercise the controller's real preflight and diff. Only host storage and
// container operations are substituted. Each embedded catalog can be absent.
func TestReconcileUsesDeclaredHelperOnlyForAllocation(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_RECONCILE_FAMILY") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestReconcileUsesDeclaredHelperOnlyForAllocation$", "-test.v")
		cmd.Env = append(os.Environ(), "YOLOCTL_TEST_RECONCILE_FAMILY=1")
		output, err := cmd.CombinedOutput()
		t.Logf("%s", output)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	disk, work := t.TempDir(), canonicalTempDir(t)
	id := strings.Repeat("a", 32)
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: id, DiskUUID: "fixture", DiskMount: disk,
		ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"),
		UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture", Mounts: []spaceenv.Mount{{Source: work, Writable: true}},
	}); err != nil {
		t.Fatal(err)
	}
	cfgSpace := spaceconfig.Config{Name: "work", DefaultAccount: "main", AccountDiskID: id, AccountDiskUUID: "fixture",
		DefaultWorkdir: work, Mounts: []spaceconfig.Mount{{Source: work, Writable: true}}}
	if err := cfgSpace.Save(); err != nil {
		t.Fatal(err)
	}
	wd, _, err := agentbox.NewHostWorkdir(work)
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range []agentbox.HelperFamily{"", "go", "rust"} {
		cfg := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "existing", Space: "work", Agent: "none", Account: "none", Workdir: wd, Image: "local/runtime:fixture"}
		wantFamily := "rust"
		if family != "" {
			cfg.OpenShellHelper = &family
			wantFamily = string(family)
		}
		image, _, err := agentbox.ResolvedImage(cfg)
		if err != nil {
			t.Fatal(err)
		}
		policy, err := agentbox.ComposePolicy(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"in-sync", "restart", "add-port", "remove-port", "create", "recreate"} {
			t.Run(string(family)+"/"+action, func(t *testing.T) {
				decl := *cfg
				actual := agentbox.ActualState{Exists: true, Image: image, ReadOnlyWD: !decl.WorkdirWritable(), PolicyContent: policy, BrowserMountVerified: true}
				actual.InstalledHelper = "go"
				if family == "go" {
					actual.InstalledHelper = "rust"
				}
				forward := agentbox.Port{Published: 2111, Target: 2222}
				var calls []string
				var unavailable error
				switch action {
				case "restart":
					actual.PolicyContent = []byte("prior policy")
					calls = []string{"restart"}
				case "add-port":
					decl.Ports = []agentbox.Port{forward}
					calls = []string{"add-port"}
				case "remove-port":
					actual.PortForwards = []agentbox.Port{forward}
					calls = []string{"remove-port"}
				case "create", "recreate":
					_, _, unavailable = openshellrelease.LoadForFamily(wantFamily)
					if unavailable == nil {
						t.Skip("requested catalog is available; missing-catalog variant covers refusal")
					}
					if !errors.Is(unavailable, openshellrelease.ErrUnavailable) {
						t.Fatal(unavailable)
					}
					actual.Exists = action != "create"
					if !actual.Exists {
						actual.InstalledHelper = ""
					}
					actual.Image = "local/prior:fixture"
				}
				inner := &fakeManagedInner{}
				managedReconcileRuntime = func(*container.Client, io.Writer) (agentbox.StateInspector, agentbox.Applier) {
					return fixedInspector{state: &actual}, managedApplier{inner: inner}
				}
				checked := false
				preflightManagedReconcile = func(ctx context.Context, c *container.Client, decl *agentbox.Config) (func(bool) error, error) {
					return prepareReconcileRuntime(ctx, c, decl, func(context.Context) error { checked = true; return nil })
				}
				out, err := reconcileManaged(t.Context(), nil, container.New("work"), &decl, io.Discard)
				if unavailable != nil {
					if !errors.Is(err, openshellrelease.ErrUnavailable) || checked || len(inner.calls) != 0 {
						t.Fatalf("allocation with missing catalog: %v, storage=%t, calls=%v", err, checked, inner.calls)
					}
					return
				}
				if err != nil || !checked || !slices.Equal(inner.calls, calls) || out.HasChanges() != (action != "in-sync") {
					t.Fatalf("existing reconcile: %+v, %v, storage=%t, calls=%v", out, err, checked, inner.calls)
				}
			})
		}
	}
}
