package main

import (
	"context"
	"testing"

	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestSpaceSetCPUsLeavesRequestedDataDiskGrowPending(t *testing.T) {
	boot, disk := growFixture(t)
	// The first --data-disk 20GiB stopped after saving the request, before
	// trying to copy the 10 GiB disk on a host without reflink support.
	boot.VM.DataDisk = "20GiB"
	boot.DataDiskGrow = &spaceconfig.DataDiskGrow{From: 10 * diskGiB, To: 20 * diskGiB, Phase: spaceconfig.GrowRequested, Backup: true}
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	disk.noReflink = true

	var applied int
	apply := applyVMResources
	applyVMResources = func(ctx context.Context, name string, r vmapi.Resources) error {
		if err := apply(ctx, name, r); err != nil {
			return err
		}
		applied = r.CPUs
		return nil
	}

	out, setErr := runSpaceSet(t, "--cpus", "6")
	after, err := spaceconfig.LoadBootstrap("dev")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("yoloctl space set dev --cpus 6 (exit %d)\n%s", classifyError(setErr), out)
	t.Logf("CPUs saved=%d applied=%d, data_disk=%s grow=%+v, file=%d GiB filesystem=%d GiB",
		after.VM.CPUs, applied, after.VM.DataDisk, after.DataDiskGrow, disk.size/diskGiB, disk.sb.Size/diskGiB)
	if setErr != nil {
		t.Errorf("CPU-only change failed: %v", setErr)
	}
	if after.VM.CPUs != 6 || applied != 6 {
		t.Error("expected six CPUs in both the bootstrap and the stopped VM")
	}
	if after.VM.DataDisk != boot.VM.DataDisk || after.DataDiskGrow == nil || *after.DataDiskGrow != *boot.DataDiskGrow {
		t.Error("CPU-only change should preserve the requested 10 to 20 GiB grow")
	}
	if disk.size != 10*diskGiB || disk.sb.Size != 10*diskGiB {
		t.Error("CPU-only change should leave the disk and filesystem at 10 GiB")
	}
}
