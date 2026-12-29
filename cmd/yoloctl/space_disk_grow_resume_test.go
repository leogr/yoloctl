package main

import (
	"errors"
	"testing"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestDataDiskGrowRetriesAfterAnUncertainExtension(t *testing.T) {
	before, grower := growFixture(t)
	from, to := uint64(10*diskGiB), uint64(20*diskGiB)
	interrupted := errors.New("extension interrupted after changing the file size")
	grower.extendErr = interrupted

	if _, err := runSpaceSet(t, "--data-disk", "20GiB"); !errors.Is(err, interrupted) {
		t.Fatalf("first grow lost its interruption: %v", err)
	}
	check := func(phase string, attempts int) {
		t.Helper()
		saved, err := spaceconfig.LoadBootstrap(before.Name)
		if err != nil {
			t.Fatal(err)
		}
		want := spaceconfig.DataDiskGrow{From: from, To: to, Phase: phase, Backup: true}
		if saved.DataDiskGrow == nil || *saved.DataDiskGrow != want || saved.VM.DataDisk != "20GiB" {
			t.Fatalf("saved grow state: %+v, size %q, want %+v and 20GiB", saved.DataDiskGrow, saved.VM.DataDisk, want)
		}
		if saved.DiskID != before.DiskID || saved.DiskUUID != before.DiskUUID ||
			grower.size != to || grower.sb.Size != from || grower.removed != 0 {
			t.Fatalf("lost disk identity, filesystem state or backup: %+v, %+v", saved, grower)
		}
		if len(grower.extended) != attempts || !grower.extended[attempts-1] {
			t.Fatalf("extension attempts with backup: %v", grower.extended)
		}
	}
	check(spaceconfig.GrowRequested, 1)

	grower.extendErr = nil
	if _, err := runSpaceSet(t, "--data-disk", "20GiB"); err != nil {
		t.Fatalf("explicit retry failed: %v", err)
	}
	check(spaceconfig.GrowExtended, 2)
}

// A data disk grow whose first attempt stopped after the "requested"
// checkpoint (for example the host was below the 4 GiB headroom: "data disk
// grow requested but the disk was not extended; inspect, then repeat space
// set --data-disk 20GiB") already saved the new size. Repeating the command
// on a host filesystem without reflink (ext4) takes the no-backup refusal,
// which "restores the bootstrap" from a value read after the first attempt:
// the checkpoint goes and the new size stays. The bootstrap then says 20GiB
// for a 10 GiB disk, `space set --data-disk 20GiB --no-backup` is a silent
// no-op, and any larger size is refused as "not as recorded".
func TestDataDiskGrowResumeWithoutReflinkKeepsTheOldSize(t *testing.T) {
	// Control: a first attempt without reflink restores the old size, and
	// --no-backup then extends the disk.
	_, control := growFixture(t)
	control.noReflink = true
	if _, err := runSpaceSet(t, "--data-disk", "20GiB"); !errors.Is(err, vmapi.ErrNoReflink) {
		t.Fatalf("control: %v", err)
	}
	if boot, _ := spaceconfig.LoadBootstrap("dev"); boot.DataDiskGrow != nil || dataDiskSetting(boot) != "10GiB" {
		t.Fatalf("control: bootstrap after the refusal: %+v %q", boot.DataDiskGrow, boot.VM.DataDisk)
	}
	if _, err := runSpaceSet(t, "--data-disk", "20GiB", "--no-backup"); err != nil || len(control.extended) != 1 {
		t.Fatalf("control: --no-backup after the refusal: %v %v", err, control.extended)
	}

	// Bug: the same refusal while an interrupted request is being resumed.
	boot, f := growFixture(t)
	boot.DataDiskGrow = &spaceconfig.DataDiskGrow{From: 10 * diskGiB, To: 20 * diskGiB, Phase: spaceconfig.GrowRequested, Backup: true}
	boot.VM.DataDisk = "20GiB"
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	f.noReflink = true
	if _, err := runSpaceSet(t, "--data-disk", "20GiB"); !errors.Is(err, vmapi.ErrNoReflink) {
		t.Fatalf("resume without reflink: %v", err)
	}
	after, err := spaceconfig.LoadBootstrap("dev")
	if err != nil {
		t.Fatal(err)
	}
	if after.DataDiskGrow != nil || dataDiskSetting(after) != "10GiB" {
		t.Errorf("the bootstrap records a %s data disk (grow pending: %v); the disk and its filesystem are still %d GiB", dataDiskSetting(after), after.DataDiskGrow != nil, f.sb.Size/diskGiB)
	}
	// The remedy the refusal names must then grow the disk.
	if _, err := runSpaceSet(t, "--data-disk", "20GiB", "--no-backup"); err != nil {
		t.Fatalf("--no-backup after the refusal: %v", err)
	}
	if len(f.extended) != 1 || f.size != 20*diskGiB {
		t.Fatalf("--no-backup reported success and extended nothing: calls %v, disk file %d GiB", f.extended, f.size/diskGiB)
	}
}
