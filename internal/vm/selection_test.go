package vm

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestNewSpaceDefaultDoesNotChangeLegacyAdapter(t *testing.T) {
	want := "lima"
	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
		want = "firecracker"
	}
	if got := DefaultBackend(); got != want {
		t.Fatalf("new space backend %q, want %q", got, want)
	}
	d, err := Driver("")
	if err != nil || d.Kind() != "lima" {
		t.Fatalf("legacy backend changed: %v %v", d, err)
	}
}

func TestLegacyAdapterAndUnknownBackend(t *testing.T) {
	d, e := Driver("")
	if e != nil || d.Kind() != "lima" {
		t.Fatalf("legacy default: %v %v", d, e)
	}
	if _, e = Driver("unlinked"); e == nil {
		t.Fatal("unknown backend accepted")
	}
}

func useSelectionDrivers(t *testing.T, drivers map[string]func() vmapi.Driver) {
	t.Helper()
	registry.Lock()
	old := registry.factories
	registry.factories = drivers
	registry.Unlock()
	t.Cleanup(func() { registry.Lock(); registry.factories = old; registry.Unlock() })
}

func TestUnavailableTrialDriverAdvice(t *testing.T) {
	useSelectionDrivers(t, nil)
	_, err := Driver("libkrun")
	if err == nil || !strings.Contains(err.Error(), "trial build") {
		t.Fatalf("missing trial build advice: %v", err)
	}
	if runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64") {
		if !strings.Contains(err.Error(), "for this computer") {
			t.Fatalf("matching build: %v", err)
		}
	} else if !strings.Contains(err.Error(), "64-bit x86 or Arm Linux") || strings.Contains(err.Error(), "for this computer") {
		t.Fatalf("unsupported host: %v", err)
	}
	if runtime.GOOS == "darwin" && (!strings.Contains(err.Error(), "--backend lima") || !strings.Contains(err.Error(), "omit --vm-image")) {
		t.Fatalf("new space on Mac: %v", err)
	}
}

func TestRetainedTrialDoesNotSelectLima(t *testing.T) {
	root := t.TempDir()
	t.Setenv("YOLOCTL_HOME", root)
	t.Setenv("PATH", t.TempDir())
	if err := os.MkdirAll(filepath.Join(root, "libkrun", "instances", "lab"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := ForSpace("lab"); err == nil || !strings.Contains(err.Error(), "restore its bootstrap") {
		t.Errorf("missing bootstrap: %v", err)
	}
	missing := func(string) error { return os.ErrNotExist }
	if err := RequireRuntimeTarget("lab", missing, func(e error) error { return e }); err == nil || !strings.Contains(err.Error(), "libkrun") {
		t.Errorf("runtime target: %v", err)
	}
	if _, found, err := New().LookupBackend(t.Context(), "lab", "lima"); found || err == nil ||
		!strings.Contains(err.Error(), "libkrun") || !strings.Contains(err.Error(), "different name") {
		t.Errorf("new destination: found=%v err=%v", found, err)
	}
	if _, found, err := New().LookupBackend(t.Context(), "other", "lima"); found || err != nil {
		t.Errorf("unrelated name: found=%v err=%v", found, err)
	}
	dir, err := layout.SpaceBundleDir("lab")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "space.yaml"), []byte("schema_version: 2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ForSpace("lab"); err == nil || !strings.Contains(err.Error(), "restore its bootstrap") {
		t.Errorf("legacy bootstrap: %v", err)
	}
}

func TestSavedBackendWithOnlyLimaLinked(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	useSelectionDrivers(t, map[string]func() vmapi.Driver{
		"lima": func() vmapi.Driver {
			t.Fatal("reading a Firecracker record selected Lima")
			return nil
		},
	})
	c, err := spaceconfig.New("trial", t.TempDir(), "account")
	if err != nil {
		t.Fatal(err)
	}
	c.AccountDiskUUID = "uuid"
	b, _, err := spaceconfig.Split(c, 1000, 1000, "generation")
	if err != nil {
		t.Fatal(err)
	}
	b.VM.Backend, b.VM.Image = "firecracker", "/images/firecracker"
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	saved, err := spaceconfig.LoadBootstrap("trial")
	if err != nil {
		t.Fatal(err)
	}
	if saved.VM != b.VM {
		t.Fatalf("changed saved VM: %+v", saved.VM)
	}
	if _, err := ForSpace("trial"); err == nil || err.Error() != `VM backend "firecracker" is unavailable in this build` {
		t.Fatalf("selecting saved driver: %v", err)
	}
	if vmInit, err := ServicesUseVMInit("trial"); err != nil || !vmInit {
		t.Fatalf("saved services without linked driver: %t, %v", vmInit, err)
	}
	if _, err := WorkloadSystemd("trial"); err == nil || err.Error() != `VM backend "firecracker" is unavailable in this build` {
		t.Fatalf("workload layout without linked driver: %v", err)
	}
	saved.VM.Backend = "unknown"
	if err := saved.Validate(); err == nil || err.Error() != `unsupported VM backend "unknown"` {
		t.Fatalf("unknown backend: %v", err)
	}
}

func TestMissingLimaDoesNotHideExistingSpace(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("LIMA_HOME", filepath.Join(t.TempDir(), "lima"))
	c, e := spaceconfig.New("legacy", t.TempDir(), "trial")
	if e != nil {
		t.Fatal(e)
	}
	c.AccountDiskInitializing = true
	b, _, e := spaceconfig.Split(c, 1000, 1000, "generation")
	if e != nil {
		t.Fatal(e)
	}
	if e = b.Save(); e != nil {
		t.Fatal(e)
	}
	checkSystemdSelection(t, "legacy")
	const want = "space legacy needs Lima: install it and put limactl on PATH"
	if _, e = New().List(context.Background()); e == nil || !strings.HasSuffix(e.Error(), want) {
		t.Fatalf("hidden unavailable legacy runtime: %v", e)
	}
	dir, e := layout.SpaceBundleDir("legacy")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "space.yaml"), []byte("schema_version: 2\n"), 0o600); e != nil {
		t.Fatal(e)
	}
	if _, e = New().List(context.Background()); e == nil || !strings.HasSuffix(e.Error(), want) {
		t.Fatalf("hidden space of an earlier schema: %v", e)
	}
	checkSystemdSelection(t, "legacy")
}

func checkSystemdSelection(t *testing.T, name string) {
	t.Helper()
	if vmInit, err := ServicesUseVMInit(name); err != nil || vmInit {
		t.Fatalf("%s services: init=%t, err=%v", name, vmInit, err)
	}
	if systemd, err := WorkloadSystemd(name); err != nil || !systemd {
		t.Fatalf("%s workload: systemd=%t, err=%v", name, systemd, err)
	}
}

func TestReadDoesNotCreateHostState(t *testing.T) {
	root := filepath.Join(t.TempDir(), "config")
	t.Setenv("XDG_CONFIG_HOME", root)
	checkSystemdSelection(t, "absent")
	d, e := ForSpace("absent")
	if e != nil || d.Kind() != "lima" {
		t.Fatalf("selection: %v", e)
	}
	if _, e = os.Stat(root); !os.IsNotExist(e) {
		t.Fatalf("read initialized state: %v", e)
	}
}

type lookupDriver struct {
	vmapi.Driver
	kind, dir string
	calls     *int
}

func (d lookupDriver) Kind() string { return d.kind }
func (d lookupDriver) InstanceDir(name string) (string, error) {
	return filepath.Join(d.dir, name), nil
}
func (d lookupDriver) List(context.Context) ([]vmapi.Instance, error) {
	*d.calls++
	return []vmapi.Instance{{Name: "trial", Status: "Running"}}, nil
}

func TestLookupIgnoresUnrelatedBackendButRejectsOrphanMetadata(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	makeLimaOrphanInRecordedHome(t, "dest")
	selected, foreign := 0, 0
	root := t.TempDir()
	useSelectionDrivers(t, map[string]func() vmapi.Driver{
		"lima": func() vmapi.Driver {
			return lookupDriver{kind: "lima", dir: filepath.Join(root, "lima"), calls: &selected}
		},
		"other": func() vmapi.Driver {
			return lookupDriver{kind: "other", dir: filepath.Join(root, "other"), calls: &foreign}
		},
	})
	if _, found, err := New().Lookup(t.Context(), "trial"); err != nil || !found {
		t.Fatalf("lookup: %v %v", found, err)
	}
	if selected != 1 || foreign != 0 {
		t.Fatalf("backend calls %d %d", selected, foreign)
	}
	if _, found, err := New().LookupBackend(t.Context(), "trial", "other"); err != nil || !found {
		t.Fatalf("explicit backend lookup: %v %v", found, err)
	}
	if _, found, err := New().LookupBackend(t.Context(), "available", "other"); err != nil || found {
		t.Fatalf("unrelated name: found=%v err=%v", found, err)
	}
	if selected != 1 || foreign != 2 {
		t.Fatalf("explicit backend calls: %d %d", selected, foreign)
	}
	if _, found, err := New().LookupBackend(t.Context(), "dest", "other"); found || err == nil || err.Error() != `space "dest" has conflicting lima VM metadata` {
		t.Fatalf("retained Lima instance in a recorded home: found=%v err=%v", found, err)
	}
	if err := os.MkdirAll(filepath.Join(root, "other", "trial"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := New().Lookup(t.Context(), "trial"); err == nil {
		t.Fatal("foreign orphan ignored")
	}
	if foreign != 2 {
		t.Fatal("lookup ran foreign hypervisor")
	}
}

func TestNativeLookupUsesGuestInventory(t *testing.T) {
	// Configure is deliberately process-global and immutable. Run the
	// controller-side lookup in a child process.
	if os.Getenv("YOLOCTL_TEST_NATIVE_LOOKUP") != "1" {
		t.Setenv("YOLOCTL_TEST_NATIVE_LOOKUP", "1")
		cmd := exec.Command(os.Args[0], "-test.run=^TestNativeLookupUsesGuestInventory$")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native lookup: %v\n%s", err, out)
		}
		return
	}
	// Like a Firecracker guest: no limactl, and config/space.yaml holds the
	// native settings rather than a host bootstrap.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c, err := spaceconfig.New("work", "/projects", "personal")
	if err != nil {
		t.Fatal(err)
	}
	c.AccountDiskUUID = "uuid"
	b, _, err := spaceconfig.Split(c, 1000, 1000, "generation")
	if err != nil {
		t.Fatal(err)
	}
	b.Bundle, b.VM.Backend = "bundle", "firecracker"
	native := b.Context("/home/developer/.config/yoloctl")
	native.DiskMount = t.TempDir()
	native.ConfigDir = filepath.Join(native.DiskMount, "config")
	if err := os.Mkdir(native.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := spaceenv.Configure(native); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	inst, found, err := New().Lookup(t.Context(), "work")
	if err != nil || !found || inst.Name != "work" || inst.Status != "Running" {
		t.Fatalf("guest lookup: %+v %v %v", inst, found, err)
	}
	if _, _, err := New().Lookup(t.Context(), "other"); err == nil {
		t.Fatal("guest looked up another space")
	}
}
