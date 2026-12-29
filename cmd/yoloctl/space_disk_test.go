package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/ext4sb"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
)

const diskGiB = spaceconfig.GiB

// A new space's system disk: auto is half of the free space within 30–50
// GiB, the floor wins on a small host with a notice, and only a host that
// cannot format the disk above the start headroom is refused. An explicit
// size keeps its 20 GiB floor and has no cap.
func TestSpaceCreateSizesTheSystemDisk(t *testing.T) {
	for _, tc := range []struct {
		value   string
		backend string
		free    uint64 // MiB
		want    string
		refused string
		notice  string
		warning string
	}{
		{"auto", "firecracker", 80 << 10, "40GiB", "", "VM system disk: 40 GiB (auto: half of 80 GiB free; override with --disk)", ""},
		{"auto", "firecracker", (80 << 10) - 8, "39GiB", "", "VM system disk: 39 GiB (auto: half of 79.9 GiB free, rounded down to whole GiB; override with --disk)", ""},
		{"auto", "firecracker", 804 << 10, "50GiB", "", "VM system disk: 50 GiB (auto: half of 804 GiB free, capped at 50 GiB; override with --disk)", ""},
		{"auto", "firecracker", 50 << 10, "30GiB", "", "VM system disk: 30 GiB (auto: half of 50 GiB free, raised to the 30 GiB minimum; override with --disk)", ""},
		{"auto", "firecracker", 101 << 10, "50GiB", "", "VM system disk: 50 GiB (auto: half of 101 GiB free, rounded down to whole GiB; override with --disk)", ""},
		{"auto", "firecracker", 20 << 10, "30GiB", "", "VM system disk: 30 GiB (auto: half of 20 GiB free, raised to the 30 GiB minimum; override with --disk)", "the host filesystem has 20 GiB free; the VM's 30 GiB disk cannot be filled, and the host pauses the VM at 2 GiB free"},
		{"", "firecracker", 6 << 10, "30GiB", "", "VM system disk: 30 GiB (auto: half of 6 GiB free, raised to the 30 GiB minimum; override with --disk)", "the host filesystem has 6 GiB free; the VM's 30 GiB disk cannot be filled, and the host pauses the VM at 2 GiB free"},
		{"auto", "firecracker", 4300, "", "cannot create space: 4.1 GiB free on /host, at least 4.6 GiB is needed to format a 30 GiB system disk", "VM system disk: 30 GiB (auto: half of 4.1 GiB free, raised to the 30 GiB minimum; override with --disk)", ""},
		{"auto", "lima", 4300, "30GiB", "", "VM system disk: 30 GiB (auto: half of 4.1 GiB free, raised to the 30 GiB minimum; override with --disk)", "the host filesystem has 4.1 GiB free; the VM's 30 GiB disk cannot be filled"},
		{"60GiB", "firecracker", 200 << 10, "60GiB", "", "VM system disk: 60 GiB", ""},
		{"100GiB", "firecracker", 40 << 10, "100GiB", "", "VM system disk: 100 GiB", "the host filesystem has 40 GiB free; the VM's 100 GiB disk cannot be filled, and the host pauses the VM at 2 GiB free"},
		{"20GiB", "firecracker", 30 << 10, "20GiB", "", "VM system disk: 20 GiB", ""},
		{"10GiB", "firecracker", 200 << 10, "", "below the 20GiB minimum", "", ""},
		{"40G", "firecracker", 200 << 10, "", "must use KiB, MiB or GiB", "", ""},
	} {
		t.Run(fmt.Sprintf("%s/%s/%dMiB", tc.backend, tc.value, tc.free), func(t *testing.T) {
			wire, _ := captureCLIRecords(t)
			got, err := resolveSpaceDisk(tc.value, tc.backend, tc.free<<20, "/host", io.Discard)
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Errorf("want refusal %q, got %q, %v", tc.refused, got, err)
				}
			} else if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
			var want []string
			if tc.notice != "" {
				want = append(want, tc.notice)
			}
			if tc.warning != "" {
				want = append(want, tc.warning)
			}
			var messages []string
			for _, record := range readCLIRecords(t, wire) {
				messages = append(messages, record.Message)
			}
			if !reflect.DeepEqual(messages, want) {
				t.Errorf("got %q; want %q", messages, want)
			}
		})
	}
}

func TestFormatAllocationMatchesTheMeasuredCost(t *testing.T) {
	for _, tc := range []struct{ size, measuredMiB uint64 }{{30, 610}, {60, 1092}, {100, 1735}} {
		got := vmapi.FormatAllocation("firecracker", tc.size*diskGiB) >> 20
		if got < tc.measuredMiB || got > tc.measuredMiB*103/100 {
			t.Errorf("%d GiB: %d MiB, measured %d MiB", tc.size, got, tc.measuredMiB)
		}
	}
	if vmapi.FormatAllocation("lima", 50*diskGiB) != 0 {
		t.Error("Lima formats in the guest")
	}
}

// space set --disk only grows: it saves a larger size for the next
// recreate, without calling the adapter for the disk, and refuses a smaller
// or malformed one without changing anything.
func TestSpaceSetDiskGrowsForTheNextRecreate(t *testing.T) {
	before, applied := resourceSpaceFixture(t)
	old := measureSpaceBacking
	t.Cleanup(func() { measureSpaceBacking = old })
	measureSpaceBacking = func(string, string) (uint64, string, error) { return 40 * diskGiB, "/host", nil }
	for _, bad := range []string{"20GiB", "10GiB", "abc", "45G"} {
		if err := resourceCommand(t, "space", "set", "dev", "--disk", bad); err == nil {
			t.Fatalf("--disk %s accepted", bad)
		}
	}
	if after, _ := spaceconfig.LoadBootstrap("dev"); after.VM.Disk != "30GiB" || len(*applied) != 0 {
		t.Fatalf("a refusal changed the space: %+v %v", after.VM, *applied)
	}
	cmd := newClientRootCmd()
	var out, errw bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &errw))
	cmd.SetOut(&out)
	cmd.SetErr(&errw)
	cmd.SetArgs([]string{"space", "set", "dev", "--disk", "50GiB"})
	if err := cmd.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	after, err := spaceconfig.LoadBootstrap("dev")
	if err != nil {
		t.Fatal(err)
	}
	want := *before
	want.VM.Disk = "50GiB"
	if !reflect.DeepEqual(&want, after) {
		t.Fatalf("changed more than the disk: %+v", after)
	}
	if out.Len() != 0 || !strings.Contains(errw.String(), "disk 50GiB saved; it applies at the next yoloctl space recreate dev") ||
		!strings.Contains(errw.String(), "40 GiB free; the VM's 50 GiB disk cannot be filled") {
		t.Fatalf("output %q, notice %q", out.String(), errw.String())
	}
	if len(*applied) != 1 || (*applied)[0] != (vmapi.Resources{CPUs: 4, Memory: "4GiB"}) {
		t.Fatalf("the adapter gets CPUs and memory only: %v", *applied)
	}
	if err := resourceCommand(t, "space", "set", "dev", "--cpus", "6"); err != nil {
		t.Fatal(err)
	}
	if after, _ := spaceconfig.LoadBootstrap("dev"); after.VM.Disk != "50GiB" || after.VM.CPUs != 6 {
		t.Fatalf("a CPU change keeps the disk: %+v", after.VM)
	}
}

func TestSpaceShowAndListNameASavedDiskNotYetApplied(t *testing.T) {
	if got := diskShown(30*diskGiB, "50GiB"); got != "30.0GiB (disk 50GiB saved, applies at the next space recreate)" {
		t.Fatalf("show: %q", got)
	}
	if got := diskShown(50*diskGiB, "50GiB"); got != "50.0GiB" {
		t.Fatalf("applied: %q", got)
	}
	if got := diskShown(0, "40GiB"); got != "40GiB (saved)" {
		t.Fatalf("no VM: %q", got)
	}
	var out bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &out))
	instances := []vmapi.Instance{{Name: "dev", Status: "Stopped", Disk: 30 * diskGiB}, {Name: "ok", Status: "Running", Disk: 40 * diskGiB}}
	disks := map[string]spaceListDisks{
		"dev": {savedSystem: "50GiB", dataBytes: 15 * diskGiB},
		"ok":  {savedSystem: "40GiB", dataBytes: 20 * diskGiB},
	}
	if err := printInstances(&out, instances, disks); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "applies at the next space recreate") != 1 || !strings.Contains(out.String(), "disk 50GiB saved") {
		t.Fatalf("list:\n%s", out.String())
	}
	var js bytes.Buffer
	if err := writeInstancesJSON(&js, instances, disks); err != nil ||
		!strings.Contains(js.String(), `"disk_bytes": 32212254720`) ||
		!strings.Contains(js.String(), `"data_disk_bytes": 16106127360`) {
		t.Fatalf("list JSON: %v %s", err, js.String())
	}
	js.Reset()
	if err := writeSpaceShowJSON(&js, &spaceShowData{Instance: vmapi.Instance{Name: "dev", Disk: 30 * diskGiB}, SavedDisk: "50GiB"}); err != nil || !strings.Contains(js.String(), `"saved_disk_bytes": 53687091200`) {
		t.Fatalf("show JSON: %v %s", err, js.String())
	}
}

func TestSpaceListShowsSavedDataDisksWithoutStartingVMs(t *testing.T) {
	home := fakeLima(t)
	want := map[string]struct {
		Status   string
		DataDisk uint64
	}{
		"first":  {"Stopped", 12 * diskGiB},
		"peer":   {"Running", 20 * diskGiB},
		"orphan": {"Stopped", 0},
	}
	for name, row := range want {
		if row.DataDisk != 0 {
			cfg, err := spaceconfig.New(name, t.TempDir(), "personal")
			if err != nil {
				t.Fatal(err)
			}
			cfg.AccountDiskUUID = "fixture-" + name
			boot, _, err := spaceconfig.Split(cfg, 1000, 1000, "list-fixture")
			if err != nil {
				t.Fatal(err)
			}
			boot.Bundle = "list-fixture"
			boot.VM.Backend, boot.VM.CPUs, boot.VM.Memory = "lima", 4, "4GiB"
			boot.VM.DataDisk = fmt.Sprintf("%dGiB", row.DataDisk/diskGiB)
			if err := boot.Save(); err != nil {
				t.Fatal(err)
			}
		}
		dir, err := layout.LimaInstanceDir(home, name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "status"), []byte(row.Status), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := newSpaceListCmd()
		var out bytes.Buffer
		cmd.SetArgs(args)
		cmd.SetOut(&out)
		if err := cmd.ExecuteContext(t.Context()); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	table := run()
	for _, needle := range []string{"SYSTEM DISK", "DATA DISK", "12.0GiB", "20.0GiB"} {
		if !strings.Contains(table, needle) {
			t.Fatalf("missing %q in list:\n%s", needle, table)
		}
	}
	var rows []struct {
		Name     string  `json:"name"`
		Status   string  `json:"status"`
		DataDisk *uint64 `json:"data_disk_bytes"`
	}
	if err := json.Unmarshal([]byte(run("--json")), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(want) {
		t.Fatalf("expected all three spaces, got %+v", rows)
	}
	for _, row := range rows {
		expected, ok := want[row.Name]
		if !ok || row.Status != expected.Status {
			t.Fatalf("unexpected space row: %+v", row)
		}
		if expected.DataDisk == 0 {
			if row.DataDisk != nil {
				t.Fatalf("unknown data capacity should be omitted: %+v", row)
			}
		} else if row.DataDisk == nil || *row.DataDisk != expected.DataDisk {
			t.Fatalf("incorrect saved data size for %s: %v", row.Name, row.DataDisk)
		}
	}
	calls, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(string(calls)), "\n"); !reflect.DeepEqual(lines, []string{"list --format json", "list --format json"}) {
		t.Fatalf("list reached beyond VM inventory: %q", calls)
	}
}

// fakeGrower records a data disk grow and checks that each step follows
// the durable checkpoint before it.
type fakeGrower struct {
	t         *testing.T
	supported bool
	sb        ext4sb.Superblock
	size      uint64
	noReflink bool
	logged    bool
	extendErr error
	extended  []bool // backup per call
	removed   int
}

func (f *fakeGrower) DataDiskGrowSupported(string, string) (bool, error) { return f.supported, nil }
func (f *fakeGrower) DataDiskState(string, string) (ext4sb.Superblock, uint64, error) {
	return f.sb, f.size, nil
}
func (f *fakeGrower) ExtendDataDisk(space, _ string, from, to uint64, backup bool) error {
	saved, err := spaceconfig.LoadBootstrap(space)
	if err != nil || saved.DataDiskGrow == nil || saved.DataDiskGrow.Phase != spaceconfig.GrowRequested || saved.DataDiskGrow.To != to {
		f.t.Fatalf("extended before the requested checkpoint was durable: %+v %v", saved, err)
	}
	if backup && f.noReflink {
		return fmt.Errorf("%w: operation not supported", vmapi.ErrNoReflink)
	}
	f.extended = append(f.extended, backup)
	f.size = to
	return f.extendErr
}
func (f *fakeGrower) DataDiskGrowLogged(string, string) (bool, error) { return f.logged, nil }
func (f *fakeGrower) RemoveDataDiskBackup(string) error               { f.removed++; return nil }

func growFixture(t *testing.T) (*spaceconfig.Bootstrap, *fakeGrower) {
	t.Helper()
	boot, _ := resourceSpaceFixture(t)
	boot.VM.Backend, boot.VM.Image = "firecracker", "/images/fixture"
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	f := &fakeGrower{t: t, supported: true, sb: ext4sb.Superblock{UUID: boot.DiskUUID, Size: 10 * diskGiB}, size: 10 * diskGiB}
	old := dataDiskGrower
	t.Cleanup(func() { dataDiskGrower = old })
	dataDiskGrower = func(kind string) (vmapi.DataDiskGrower, bool) { return f, kind == "firecracker" }
	return boot, f
}

func runSpaceSet(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newClientRootCmd()
	var out bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &out))
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(append([]string{"space", "set", "dev"}, args...))
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

// A data disk grow checks the disk, records a requested checkpoint, copies
// and extends the disk, and records it extended for init; the next stop
// records the end only when init's verified grow is in the log.
func TestSpaceSetDataDiskGrowsOfflineWithACheckpoint(t *testing.T) {
	_, f := growFixture(t)
	out, err := runSpaceSet(t, "--data-disk", "20GiB")
	if err != nil {
		t.Fatal(err)
	}
	boot, _ := spaceconfig.LoadBootstrap("dev")
	if g := boot.DataDiskGrow; g == nil || g.Phase != spaceconfig.GrowExtended || g.From != 10*diskGiB || g.To != 20*diskGiB || !g.Backup || boot.VM.DataDisk != "20GiB" {
		t.Fatalf("checkpoint: %+v %q", g, boot.VM.DataDisk)
	}
	if len(f.extended) != 1 || !f.extended[0] || !strings.Contains(out, "data disk 10 GiB → 20 GiB extended; its filesystem is grown and checked before mounting at the next yoloctl space start dev") {
		t.Fatalf("%v %q", f.extended, out)
	}
	if _, err := runSpaceSet(t, "--data-disk", "30GiB"); err == nil || !strings.Contains(err.Error(), "is pending; start the space to finish it first") {
		t.Fatalf("a second grow while one is pending: %v", err)
	}
	if _, err := runSpaceSet(t, "--cpus", "6"); err != nil {
		t.Fatalf("an unrelated change while a grow is pending: %v", err)
	}
	// The start grew it, but the log does not show init's check: not recorded.
	f.sb.Size = 20 * diskGiB
	if out, err := runSpaceSet(t, "--cpus", "6"); err != nil || strings.Contains(out, "verified") {
		t.Fatalf("recorded without init's line: %q %v", out, err)
	}
	f.logged = true
	out, err = runSpaceSet(t, "--cpus", "6")
	if err != nil || !strings.Contains(out, "space dev: data disk 10 GiB → 20 GiB, verified") || f.removed != 1 {
		t.Fatalf("%q %v removed=%d", out, err, f.removed)
	}
	if boot, _ := spaceconfig.LoadBootstrap("dev"); boot.DataDiskGrow != nil || boot.VM.DataDisk != "20GiB" {
		t.Fatalf("after: %+v", boot)
	}
}

// Every refusal leaves the bootstrap and the disk untouched.
func TestSpaceSetDataDiskRefusals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		args  []string
		setup func(*spaceconfig.Bootstrap, *fakeGrower)
		want  string
	}{
		{"smaller", []string{"--data-disk", "8GiB"}, nil, "only grows"},
		{"below the floor", []string{"--data-disk", "2GiB"}, nil, "below the 4GiB minimum"},
		{"lima", []string{"--data-disk", "20GiB"}, func(b *spaceconfig.Bootstrap, _ *fakeGrower) { b.VM.Backend, b.VM.Image = "lima", "" }, "not supported on Lima"},
		{"old image", []string{"--data-disk", "20GiB"}, func(_ *spaceconfig.Bootstrap, f *fakeGrower) { f.supported = false }, "predates the data disk grow; run yoloctl space recreate dev --update-vm-image first"},
		{"another filesystem", []string{"--data-disk", "20GiB"}, func(_ *spaceconfig.Bootstrap, f *fakeGrower) { f.sb.UUID = "other" }, "not as recorded"},
		{"filesystem of another size", []string{"--data-disk", "20GiB"}, func(_ *spaceconfig.Bootstrap, f *fakeGrower) { f.sb.Size = 12 * diskGiB }, "not as recorded"},
		{"no instant copy", []string{"--data-disk", "20GiB"}, func(_ *spaceconfig.Bootstrap, f *fakeGrower) { f.noReflink = true }, "Growing the data disk needs a backup. This host filesystem cannot make an instant copy of the disk. Run yoloctl space export dev ARCHIVE first, then repeat the grow with --no-backup."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boot, f := growFixture(t)
			if tc.setup != nil {
				tc.setup(boot, f)
				if err := boot.Save(); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := readSpaceResourceSnapshot("dev")
			_, err := runSpaceSet(t, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			if f.noReflink && !errors.Is(err, vmapi.ErrNoReflink) {
				t.Fatalf("lost no-reflink classification: %v", err)
			}
			after, _ := readSpaceResourceSnapshot("dev")
			if !bytes.Equal(before.data, after.data) || len(f.extended) != 0 {
				t.Fatalf("a refusal changed something: %v\n%s", f.extended, after.data)
			}
		})
	}
	// Without a cheap copy, --no-backup grows without one.
	_, f := growFixture(t)
	f.noReflink = true
	if _, err := runSpaceSet(t, "--data-disk", "20GiB", "--no-backup"); err != nil || len(f.extended) != 1 || f.extended[0] {
		t.Fatalf("--no-backup: %v %v", err, f.extended)
	}
	if boot, _ := spaceconfig.LoadBootstrap("dev"); boot.DataDiskGrow == nil || boot.DataDiskGrow.Backup {
		t.Fatalf("checkpoint: %+v", boot.DataDiskGrow)
	}
}

func TestDataDiskShownAndExportRefusedWhilePending(t *testing.T) {
	boot, _ := growFixture(t)
	if got := dataDiskShown(boot, false); got != "10 GiB (a data disk grow needs a VM image update)" {
		t.Fatalf("%q", got)
	}
	if got := dataDiskShown(boot, true); got != "10 GiB" {
		t.Fatalf("%q", got)
	}
	if _, err := runSpaceSet(t, "--data-disk", "20GiB"); err != nil {
		t.Fatal(err)
	}
	boot, _ = spaceconfig.LoadBootstrap("dev")
	if got := dataDiskShown(boot, true); got != "20 GiB (grow from 10 GiB pending: done at the next start, recorded at the next stop)" {
		t.Fatalf("%q", got)
	}
	cmd := newClientRootCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"space", "export", "dev", filepath.Join(t.TempDir(), "a.tar.gz")})
	if err := cmd.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "data disk grow 10 GiB → 20 GiB is pending") {
		t.Fatalf("export: %v", err)
	}
}

// A size the host couldn't format is refused as on space create: it can't be
// lowered again, and space recreate would delete the VM before it fails.
func TestSpaceSetDiskRefusesASizeTheHostCannotFormat(t *testing.T) {
	before, applied := resourceSpaceFixture(t)
	old := measureSpaceBacking
	t.Cleanup(func() { measureSpaceBacking = old })
	measureSpaceBacking = func(string, string) (uint64, string, error) { return 12 * diskGiB, "/host", nil }
	boot := *before
	boot.VM.Backend = "firecracker"
	inspect := func(size string) (string, error) {
		doc := spaceResourceDocument{CPUs: boot.VM.CPUs, Memory: boot.VM.Memory, Disk: size}
		next, err := inspectSpaceResources(t.Context(), &boot, doc, io.Discard)
		return next.Disk, err
	}
	const want = "cannot grow the system disk: 12 GiB free on /host, at least 20.1 GiB is needed to format a 1000 GiB system disk; free space first"
	if _, err := inspect("1000GiB"); err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}
	if got, err := inspect("100GiB"); err != nil || got != "100GiB" {
		t.Fatalf("a sparse disk that can be formatted: %q, %v", got, err)
	}
	boot.VM.Backend = "lima" // formats in the guest
	if got, err := inspect("1000GiB"); err != nil || got != "1000GiB" {
		t.Fatalf("Lima: %q, %v", got, err)
	}
	if len(*applied) != 0 {
		t.Fatalf("applied %v", *applied)
	}
}

// Without a VM, a stop changes nothing: only a start and then a stop make the
// stopped VM that space set needs.
func TestSpaceSetWithoutAVMNamesStartAndStop(t *testing.T) {
	resourceSpaceFixture(t)
	lookupResourceSpace = func(context.Context, string) (vmapi.Instance, bool, error) { return vmapi.Instance{}, false, nil }
	const missing = "space dev has no VM; run yoloctl space start dev, then yoloctl space stop dev, and repeat this command"
	if err := resourceCommand(t, "space", "set", "dev", "--cpus", "6"); err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("missing VM: %v", err)
	}
	lookupResourceSpace = func(context.Context, string) (vmapi.Instance, bool, error) {
		return vmapi.Instance{Status: "Running"}, true, nil
	}
	if err := resourceCommand(t, "space", "set", "dev", "--cpus", "6"); err == nil || !strings.Contains(err.Error(), "space dev must have a stopped VM; run yoloctl space stop dev first") {
		t.Fatalf("running VM: %v", err)
	}
}
