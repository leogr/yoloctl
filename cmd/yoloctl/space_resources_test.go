package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spacelock"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/spf13/cobra"
)

func resourceSpaceFixture(t *testing.T) (*spaceconfig.Bootstrap, *[]vmapi.Resources) {
	t.Helper()
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	cfg, err := spaceconfig.New("dev", "/projects", "personal")
	if err != nil {
		t.Fatal(err)
	}
	cfg.AccountDiskUUID = "resource-test-disk"
	b, _, err := spaceconfig.Split(cfg, 1000, 1000, "resource-test-generation")
	if err != nil {
		t.Fatal(err)
	}
	b.Bundle = "selected-controller"
	b.VM.Memory, b.VM.CPUs = "4GiB", 4
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	oldLookup, oldApply, oldSelect := lookupResourceSpace, applyVMResources, selectResourceMemory
	t.Cleanup(func() { lookupResourceSpace, applyVMResources, selectResourceMemory = oldLookup, oldApply, oldSelect })
	lookupResourceSpace = func(context.Context, string) (vmapi.Instance, bool, error) {
		return vmapi.Instance{Name: "dev", Status: "Stopped"}, true, nil
	}
	var applied []vmapi.Resources
	applyVMResources = func(_ context.Context, name string, r vmapi.Resources) error {
		saved, err := spaceconfig.LoadBootstrap(name)
		if err != nil || saved.VM.CPUs != r.CPUs || saved.VM.Memory != r.Memory {
			t.Fatalf("backend called before desired settings were durable: %+v, %v", saved, err)
		}
		applied = append(applied, r)
		return nil
	}
	selectResourceMemory = func(ctx context.Context, value string, out io.Writer) (string, error) {
		if value == "auto" {
			return "12GiB", nil
		}
		return resolveSpaceMemory(ctx, value, out)
	}
	return b, &applied
}

func resourceCommand(t *testing.T, args ...string) error {
	t.Helper()
	cmd := newClientRootCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(args)
	return cmd.ExecuteContext(t.Context())
}

func TestSpaceSetTrialHelp(t *testing.T) {
	resourceSpaceFixture(t)
	linked := slices.ContainsFunc(vmhost.BackendNames(), vmapi.IsLibkrun)
	set := newSpaceSetCmd()
	visible := strings.Contains(set.Flags().FlagUsages(), "--shared-file-memory")
	for _, cmd := range []*cobra.Command{newSpaceCreateCmd(), newSpaceImportCmd()} {
		if trial := strings.Contains(cmd.Long, "Shared files can be damaged"); trial != linked || visible != trial {
			t.Errorf("trial linked=%t, %s help=%t, set help=%t", linked, cmd.Name(), trial, visible)
		}
	}
	disk := set.Flags().Lookup("data-disk").Usage
	if !strings.Contains(disk, "Firecracker") || strings.Contains(disk, "libkrun") != linked {
		t.Errorf("trial linked=%t, data disk help=%q", linked, disk)
	}
	const options = "specify --cpus, --memory, --disk, --data-disk, --image-layer-compression"
	want := options + " or --nested-virtualization"
	if linked {
		want = options + ", --nested-virtualization or --shared-file-memory"
	}
	if err := resourceCommand(t, "space", "set"); !IsUserError(err) || err.Error() != want {
		t.Errorf("bare set: got %v, want %q", err, want)
	}
	if err := resourceCommand(t, "space", "set", "dev", "--shared-file-memory", "allow"); !IsUserError(err) || !strings.Contains(err.Error(), "This space does not support") {
		t.Errorf("explicit choice on an ordinary space: %v", err)
	}
}

func TestSpaceSetResourcesPreservesIdentityAndRepairsBackend(t *testing.T) {
	before, applied := resourceSpaceFixture(t)
	if err := resourceCommand(t, "space", "set", "dev", "--memory", "auto", "--cpus", "8"); err != nil {
		t.Fatal(err)
	}
	after, err := spaceconfig.LoadBootstrap("dev")
	if err != nil {
		t.Fatal(err)
	}
	want := *before
	want.VM.CPUs, want.VM.Memory = 8, "12GiB"
	if !reflect.DeepEqual(&want, after) {
		t.Fatalf("changed more than resources: want %+v, got %+v", want, after)
	}
	if len(*applied) != 1 || (*applied)[0].Memory != "12GiB" {
		t.Fatal(*applied)
	}
	// The same desired values must still repair an interrupted adapter update.
	if err := resourceCommand(t, "space", "set", "dev", "--cpus", "8"); err != nil {
		t.Fatal(err)
	}
	if len(*applied) != 2 || (*applied)[1].Memory != "12GiB" {
		t.Fatalf("omitted memory changed, or backend repair skipped: %v", *applied)
	}
}

func TestSpaceSetImageLayerCompressionChangesOnlyThatSetting(t *testing.T) {
	before, applied := resourceSpaceFixture(t)
	if err := resourceCommand(t, "space", "set", "dev", "--image-layer-compression", "gzip"); err != nil {
		t.Fatal(err)
	}
	after, err := spaceconfig.LoadBootstrap("dev")
	if err != nil {
		t.Fatal(err)
	}
	want := *before
	want.ImageLayerCompression = "gzip"
	if !reflect.DeepEqual(&want, after) {
		t.Fatalf("changed more than layer compression: want %+v, got %+v", want, after)
	}
	if got := after.Context("/host").ImageLayerCompression; got != "gzip" {
		t.Fatal("controller context does not carry the setting", got)
	}
	// Other settings keep it; none restores the default (an omitted field).
	if err := resourceCommand(t, "space", "set", "dev", "--cpus", "8"); err != nil {
		t.Fatal(err)
	}
	if after, _ = spaceconfig.LoadBootstrap("dev"); after.ImageLayerCompression != "gzip" {
		t.Fatal("omitted flag dropped the setting")
	}
	if err := resourceCommand(t, "space", "set", "dev", "--image-layer-compression", "none"); err != nil {
		t.Fatal(err)
	}
	raw, err := safepath.ReadFile(mustSpaceBundleDir(t, "dev"), "space.yaml", 1<<20)
	if err != nil || strings.Contains(string(raw), "image_layer_compression") {
		t.Fatalf("default is not stored as an omitted field: %v\n%s", err, raw)
	}
	if err := resourceCommand(t, "space", "set", "dev", "--image-layer-compression", "zstd"); err == nil {
		t.Fatal("accepted an unsupported compression")
	}
	if len(*applied) != 3 {
		t.Fatal(*applied)
	}
}

func TestSpaceSetAndEditLeaveRequestedDataDiskGrowPending(t *testing.T) {
	boot, _ := growFixture(t)
	boot.VM.DataDisk = "20GiB"
	boot.DataDiskGrow = &spaceconfig.DataDiskGrow{From: 10 * diskGiB, To: 20 * diskGiB, Phase: spaceconfig.GrowRequested, Backup: true}
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	dataDiskGrower = func(kind string) (vmapi.DataDiskGrower, bool) {
		t.Fatalf("unrelated resource change reached the %s data disk", kind)
		return nil, false
	}
	if err := resourceCommand(t, "space", "set", "dev", "--memory", "8GiB"); err != nil {
		t.Fatal(err)
	}
	if err := resourceCommand(t, "space", "set", "dev", "--image-layer-compression", "gzip"); err != nil {
		t.Fatal(err)
	}
	// First change only CPUs, then express the same target in MiB.
	cmd := newSpaceEditCmd()
	cmd.SetContext(t.Context())
	for _, size := range []string{"20GiB", "20480MiB"} {
		err := editSpaceResources(cmd, "dev", func(_ context.Context, path string) error {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			edited := strings.Replace(string(raw), "cpus: 4", "cpus: 6", 1)
			edited = strings.Replace(edited, "data_disk: 20GiB", "data_disk: "+size, 1)
			if edited == string(raw) {
				t.Fatalf("no edit made for %s", size)
			}
			return os.WriteFile(path, []byte(edited), 0o600)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	after, err := spaceconfig.LoadBootstrap("dev")
	if err != nil {
		t.Fatal(err)
	}
	if after.VM.CPUs != 6 || after.VM.Memory != "8GiB" || after.ImageLayerCompression != "gzip" {
		t.Fatalf("resource changes lost: %+v compression=%q", after.VM, after.ImageLayerCompression)
	}
	if after.VM.DataDisk != boot.VM.DataDisk || after.DataDiskGrow == nil || *after.DataDiskGrow != *boot.DataDiskGrow {
		t.Fatalf("pending grow changed: %q %+v", after.VM.DataDisk, after.DataDiskGrow)
	}
}

func TestSpaceEditKeepsImageLayerCompression(t *testing.T) {
	resourceSpaceFixture(t)
	if err := resourceCommand(t, "space", "set", "dev", "--image-layer-compression", "gzip", "--nested-virtualization", "off"); err != nil {
		t.Fatal(err)
	}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	err := editSpaceResources(cmd, "dev", func(_ context.Context, path string) error {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(raw), "compression") || strings.Contains(string(raw), "nested_virtualization") {
			t.Fatalf("editor document exposes layer compression:\n%s", raw)
		}
		return os.WriteFile(path, []byte(strings.Replace(string(raw), "cpus: 4", "cpus: 6", 1)), 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := spaceconfig.LoadBootstrap("dev")
	if err != nil || b.VM.CPUs != 6 || b.ImageLayerCompression != "gzip" || b.VM.NestedVirtualization != "off" {
		t.Fatalf("space edit lost the layer compression or the CPU edit: %+v, %v", b, err)
	}
}

func mustSpaceBundleDir(t *testing.T, name string) string {
	t.Helper()
	dir, err := layout.SpaceBundleDir(name)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSpaceSetResourcesRefusesInvalidOrLiveState(t *testing.T) {
	for _, scenario := range []string{"Running", "Paused", "Starting", "unknown", "missing", "lookup-error", "invalid-cpu", "auto-cpu", "invalid-memory", "empty", "pending-import-disk", "pending-import-image", "pending-init"} {
		t.Run(scenario, func(t *testing.T) {
			boot, applied := resourceSpaceFixture(t)
			args := []string{"space", "set", "dev", "--memory", "8GiB"}
			switch scenario {
			case "invalid-cpu":
				args = append(args, "--cpus", "0")
			case "auto-cpu":
				// Automatic CPU selection is creation-only.
				args = append(args, "--cpus", "auto")
			case "invalid-memory":
				args = []string{"space", "set", "dev", "--memory", "wrong"}
			case "empty":
				args = []string{"space", "set", "dev"}
			case "pending-import-disk", "pending-import-image":
				boot.Import = &spaceconfig.ImportState{SHA256: strings.Repeat("a", 64), Size: 1}
				if scenario == "pending-import-disk" {
					args = append(args, "--disk", "50GiB")
				} else {
					args = append(args, "--image-layer-compression", "gzip")
				}
				if err := boot.Save(); err != nil {
					t.Fatal(err)
				}
			case "pending-init":
				boot.Initializing = true
				if err := boot.Save(); err != nil {
					t.Fatal(err)
				}
			default:
				lookupResourceSpace = func(context.Context, string) (vmapi.Instance, bool, error) {
					if scenario == "lookup-error" {
						return vmapi.Instance{}, false, errors.New("inventory unavailable")
					}
					return vmapi.Instance{Status: scenario}, scenario != "missing", nil
				}
			}
			before, err := readSpaceResourceSnapshot("dev")
			if err != nil {
				t.Fatal(err)
			}
			if err := resourceCommand(t, args...); err == nil {
				t.Fatal("accepted invalid or uncertain resource change")
			}
			after, err := readSpaceResourceSnapshot("dev")
			if err != nil || !reflect.DeepEqual(before.data, after.data) || len(*applied) != 0 {
				t.Fatalf("refusal mutated state: %v, %v", err, *applied)
			}
		})
	}
}

// An archive from a bigger computer keeps its size, and its VM never boots
// here. A smaller size is the only change an unfinished import takes.
func TestSpaceSetMakesAnUnfinishedImportSmaller(t *testing.T) {
	boot, applied := resourceSpaceFixture(t)
	boot.Initializing, boot.DiskUUID = true, ""
	boot.Import = &spaceconfig.ImportState{SHA256: strings.Repeat("a", 64), Size: 1}
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	if err := resourceCommand(t, "space", "set", "dev", "--cpus", "2", "--memory", "3GiB"); err != nil {
		t.Fatal(err)
	}
	want := *boot
	want.VM.CPUs, want.VM.Memory = 2, "3GiB"
	after, err := spaceconfig.LoadBootstrap("dev")
	if err != nil || !reflect.DeepEqual(&want, after) || len(*applied) != 1 {
		t.Fatalf("%v, applied %v\nwant %+v\ngot  %+v", err, *applied, want, after)
	}
	lookupResourceSpace = func(context.Context, string) (vmapi.Instance, bool, error) {
		return vmapi.Instance{Name: "dev", Status: "Running"}, true, nil
	}
	if err := resourceCommand(t, "space", "set", "dev", "--cpus", "1"); err == nil || len(*applied) != 1 {
		t.Fatalf("changed the size of a running VM: %v", err)
	}
}

// Firecracker refuses more than 32 CPUs before it creates a VM. The advice
// after that failed import must be one that space set accepts, without a VM.
func TestSpaceSetMakesAnImportThatHasNoVMSmaller(t *testing.T) {
	boot, applied := resourceSpaceFixture(t)
	boot.Import = &spaceconfig.ImportState{SHA256: strings.Repeat("a", 64), Size: 1}
	boot.VM.Backend, boot.VM.CPUs, boot.VM.Image = "firecracker", 40, "/images/prepared"
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	found := false
	var lookupErr error
	lookupResourceSpace = func(context.Context, string) (vmapi.Instance, bool, error) {
		return vmapi.Instance{Name: "dev", Status: "Running"}, found, lookupErr
	}
	refused := vmapi.ValidateResources("firecracker", vmapi.Resources{CPUs: 40, Memory: boot.VM.Memory})
	if refused == nil {
		t.Fatal("Firecracker takes 40 CPUs")
	}
	if err := importStartError(t.Context(), boot, refused); !errors.Is(err, refused) || !strings.Contains(err.Error(), "run yoloctl space set dev --cpus N --memory SIZE first") {
		t.Errorf("advice: %v", err)
	}
	// Nothing is changed while a VM may exist, nor to a size that is refused too.
	lookupErr = errors.New("lookup failed")
	if err := resourceCommand(t, "space", "set", "dev", "--cpus", "8"); !errors.Is(err, lookupErr) {
		t.Errorf("unknown VM: %v", err)
	}
	found, lookupErr = true, nil
	if err := resourceCommand(t, "space", "set", "dev", "--cpus", "8"); err == nil {
		t.Error("changed the size of a running VM")
	}
	found = false
	if err := resourceCommand(t, "space", "set", "dev", "--cpus", "33"); err == nil {
		t.Error("saved a size that Firecracker refuses")
	}
	want := *boot
	if after, err := spaceconfig.LoadBootstrap("dev"); err != nil || !reflect.DeepEqual(&want, after) {
		t.Fatalf("%v\nwant %+v\ngot  %+v", err, want, after)
	}
	if err := resourceCommand(t, "space", "set", "dev", "--cpus", "8"); err != nil {
		t.Fatal(err)
	}
	want.VM.CPUs = 8
	if after, err := spaceconfig.LoadBootstrap("dev"); err != nil || !reflect.DeepEqual(&want, after) || len(*applied) != 0 {
		t.Fatalf("%v, applied %v\nwant %+v\ngot  %+v", err, *applied, want, after)
	}
}

// The advice after a failed import start is one that space set accepts.
func TestImportStartErrorAdvisesASmallerSpaceOnlyWithAStoppedVM(t *testing.T) {
	boot, _ := resourceSpaceFixture(t)
	for _, c := range []struct {
		name, status string
		err          error
		smaller      bool
	}{
		{"no VM", "", nil, false},
		{"stopped", "Stopped", nil, true},
		{"running", "Running", nil, false},
		{"unknown", "Stopped", errors.New("lookup failed"), false},
	} {
		lookupResourceSpace = func(context.Context, string) (vmapi.Instance, bool, error) {
			return vmapi.Instance{Name: "dev", Status: c.status}, c.status != "", c.err
		}
		cause := errors.New("start failed")
		err := importStartError(t.Context(), boot, cause)
		if !errors.Is(err, cause) || strings.Contains(err.Error(), "space set dev --cpus") != c.smaller || !strings.Contains(err.Error(), "space start dev") {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestSpaceSetResourcesRetainsDesiredAfterApplyFailure(t *testing.T) {
	_, applied := resourceSpaceFixture(t)
	apply := applyVMResources
	applyVMResources = func(context.Context, string, vmapi.Resources) error { return errors.New("write failed") }
	err := resourceCommand(t, "space", "set", "dev", "--memory", "8GiB")
	if err == nil || !strings.Contains(err.Error(), "saved but not applied") {
		t.Fatal(err)
	}
	b, err := spaceconfig.LoadBootstrap("dev")
	if err != nil || b.VM.Memory != "8GiB" {
		t.Fatalf("lost recoverable desired state: %v, %v", b, err)
	}
	applyVMResources = apply
	if err := resourceCommand(t, "space", "set", "dev", "--memory", "8GiB"); err != nil || len(*applied) != 1 {
		t.Fatalf("explicit retry failed: %v", err)
	}
}

func TestSpaceSetResourcesSaveFailureDoesNotChangeBackend(t *testing.T) {
	resourceSpaceFixture(t)
	called := false
	applyVMResources = func(context.Context, string, vmapi.Resources) error {
		called = true
		return nil
	}
	selectResourceMemory = func(context.Context, string, io.Writer) (string, error) {
		// A host-side filesystem failure after validation must not leave the
		// backend changed without durable desired settings.
		dir, err := layout.SpaceBundleDir("dev")
		if err != nil {
			return "", err
		}
		if err := os.Rename(dir, dir+".saved"); err != nil {
			return "", err
		}
		if err := os.WriteFile(dir, []byte("not a directory"), 0600); err != nil {
			return "", err
		}
		return "8GiB", nil
	}
	if err := resourceCommand(t, "space", "set", "dev", "--memory", "8GiB"); err == nil || called {
		t.Fatalf("backend changed after bootstrap save failed: %v, called=%v", err, called)
	}
}

func TestSpaceEditResourcesRechecksAfterUnlockedEditor(t *testing.T) {
	for _, scenario := range []string{"valid-auto", "unknown-field", "missing-cpu", "trailing-document", "replaced-bootstrap", "modified-bootstrap", "concurrent-start"} {
		t.Run(scenario, func(t *testing.T) {
			_, applied := resourceSpaceFixture(t)
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			err := editSpaceResources(cmd, "dev", func(ctx context.Context, path string) error {
				t.Cleanup(func() { _ = os.Remove(path) })
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0600 {
					t.Fatalf("unsafe editor temporary file: %v", err)
				}
				ctx, cancel := context.WithTimeout(ctx, time.Second)
				defer cancel()
				release, err := spacelock.AcquireWithWait(ctx, "dev", true, nil)
				if err != nil {
					t.Fatalf("editor held lifecycle lock: %v", err)
				}
				release()
				raw := "cpus: 6\nmemory: auto\n"
				switch scenario {
				case "unknown-field":
					raw += "disk_id: other\n"
				case "missing-cpu":
					raw = "memory: auto\n"
				case "trailing-document":
					raw += "---\ncpus: 8\nmemory: 16GiB\n"
				case "replaced-bootstrap", "modified-bootstrap":
					before, err := readSpaceResourceSnapshot("dev")
					if err != nil {
						t.Fatal(err)
					}
					dir, _ := layout.SpaceBundleDir("dev")
					if scenario == "modified-bootstrap" {
						if err := os.WriteFile(filepath.Join(dir, "space.yaml"), append(before.data, '\n'), 0600); err != nil {
							t.Fatal(err)
						}
					} else if err := safepath.WriteFile(dir, "space.yaml", before.data, 0600); err != nil {
						t.Fatal(err)
					}
				case "concurrent-start":
					lookupResourceSpace = func(context.Context, string) (vmapi.Instance, bool, error) {
						return vmapi.Instance{Status: "Running"}, true, nil
					}
				}
				return os.WriteFile(path, []byte(raw), 0600)
			})
			if scenario == "valid-auto" {
				if err != nil || len(*applied) != 1 || (*applied)[0] != (vmapi.Resources{CPUs: 6, Memory: "12GiB"}) {
					t.Fatalf("valid edit: %v, %v", err, *applied)
				}
			} else if err == nil || !strings.Contains(err.Error(), "edits kept at") || len(*applied) != 0 {
				t.Fatalf("invalid edit: %v, %v", err, *applied)
			}
			if (scenario == "replaced-bootstrap" || scenario == "modified-bootstrap") && !strings.Contains(err.Error(), "space changed while editing") {
				t.Fatalf("locked reread accepted a concurrent bootstrap change: %v", err)
			}
		})
	}
}

func TestSpaceResourceCommandsAreHostOnlyAndComplete(t *testing.T) {
	resourceSpaceFixture(t)
	for _, verb := range []string{"set", "edit"} {
		root := newClientRootCmd()
		cmd, _, err := root.Find([]string{"space", verb})
		if err != nil || cmd.Name() != verb || cmd.ValidArgsFunction == nil {
			t.Fatalf("missing command/completion for %s: %v", verb, err)
		}
		if verb == "set" {
			fn, ok := cmd.GetFlagCompletionFunc("memory")
			if !ok {
				t.Fatal("missing memory autocomplete")
			}
			choices, _ := fn(cmd, nil, "")
			if !strings.Contains(strings.Join(choices, " "), "auto") {
				t.Fatal(choices)
			}
			if _, ok := cmd.GetFlagCompletionFunc("cpus"); !ok {
				t.Fatal("missing CPU autocomplete")
			}
			if fn, ok := cmd.GetFlagCompletionFunc("image-layer-compression"); !ok {
				t.Fatal("missing layer compression autocomplete")
			} else if choices, _ := fn(cmd, nil, ""); strings.Join(choices, " ") != "none gzip" {
				t.Fatal(choices)
			}
		}
	}
	stubOperatorClient(t, &controller.OperatorClient{Space: "dev"})
	for _, verb := range []string{"set", "edit"} {
		if err := resourceCommand(t, "space", verb, "dev"); err == nil || !strings.Contains(err.Error(), "operator") {
			t.Fatalf("operator could run space %s: %v", verb, err)
		}
	}
}

func TestInspectSpaceResourcesLeavesTheStoppedSpaceUntouched(t *testing.T) {
	boot, applied := resourceSpaceFixture(t)
	before, err := readSpaceResourceSnapshot(boot.Name)
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	lookupResourceSpace = func(context.Context, string) (vmapi.Instance, bool, error) {
		calls = append(calls, "lookup")
		return vmapi.Instance{Name: boot.Name, Status: "Stopped"}, true, nil
	}
	old := measureSpaceBacking
	t.Cleanup(func() { measureSpaceBacking = old })
	measureSpaceBacking = func(string, string) (uint64, string, error) {
		calls = append(calls, "disk")
		return 100 * spaceconfig.GiB, "/host", nil
	}
	selectResourceMemory = func(context.Context, string, io.Writer) (string, error) {
		calls = append(calls, "memory")
		return "8GiB", nil
	}
	for _, cpus := range []int{8, 0} {
		calls = nil
		if err := requireResourceSpaceStopped(t.Context(), boot); err != nil {
			t.Fatal(err)
		}
		doc := spaceResourceDocument{CPUs: cpus, Memory: "auto", Disk: "80GiB", NestedVirtualization: "off"}
		next, err := inspectSpaceResources(t.Context(), boot, doc, io.Discard)
		if cpus == 0 {
			if !IsUserError(err) || err.Error() != "lima requires at least one CPU" {
				t.Fatalf("refusal: %v", err)
			}
		} else if err != nil || next.CPUs != cpus || next.Memory != "8GiB" || next.Disk != "80GiB" || next.NestedVirtualization != "off" {
			t.Fatalf("proposal: %+v, %v", next, err)
		}
		after, err := readSpaceResourceSnapshot(boot.Name)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(calls, []string{"lookup", "disk", "memory"}) || len(*applied) != 0 {
			t.Fatalf("observations %v, applied %v", calls, *applied)
		}
		if boot.VM != before.boot.VM || !os.SameFile(before.info, after.info) || !bytes.Equal(before.data, after.data) {
			t.Fatal("inspection changed the bootstrap")
		}
	}
}
