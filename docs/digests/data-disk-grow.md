# Data disk size and offline grow

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; rotated-log search at `ad96d0605c1f5d3bac1b075af4c399021ee86ad9` and accompanying changes.
Refusal wording verified at `f03e70a9` and accompanying changes.
Space list verified at `8041c3aa` and accompanying changes.
Resumed grow refusal verified on tree `fbaf9f243b18` and accompanying changes.
Host command references checked at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.
Trial driver checked at `46756643c08eb659155d2325d70e7a7b4a9c5590` and accompanying changes.

[FACT] `space create --data-disk SIZE` sets the data disk (accounts and
declarations): whole GiB, at least 4 GiB, default 10 GiB; spaces saved before
the setting are 10 GiB. It is never autosized. The adapter allocates it at the
saved size (Firecracker a sparse `data.ext4`, Lima `limactl disk create
--size`). [1](#source-1) [2](#source-2)

[FACT] The Linux libkrun driver also creates a sparse `data.ext4`. Growth
checks the image capability and locks the disk. When the instance
directory exists, the driver also locks the instance and checks that
the VM is stopped. The accepted trial manifest requires
`data_disk_grow` equal to 1. [14](#source-14) [15](#source-15) [16](#source-16)

[FACT] `space list` shows the VM system disk and the saved data disk in
separate columns, using the host bootstrap for the data size even when a
space is stopped. JSON retains `disk_bytes` for the system disk and adds
`data_disk_bytes` when the saved size is available. The list prints a dash
when the data size is unavailable. A space without a VM shows the memory and
system disk saved for its next VM, and `space show` its saved memory.
Neither format starts a VM.
[11](#source-11) [12](#source-12)

[FACT] `space set --data-disk SIZE` (or `space edit`'s `data_disk:`) on a
verified stopped space only grows it. It refuses on Lima (Lima mounts the disk
before yoloctl runs, so there is no offline step), for an uninitialized disk,
while another grow is pending, and when the VM's image predates the grow
(`run yoloctl space recreate NAME --update-vm-image first`). Before any
change the host reads `data.ext4`'s superblock natively under the instance
lock of the stopped VM and requires the space's filesystem UUID at the saved
size. It then saves a `requested` checkpoint (and the new size), makes a
reflink copy `data.ext4.pre-grow` unless `--no-backup`, extends the file
sparsely and saves `extended`. If the host filesystem cannot make an instant
copy, grow restores the bootstrap, with the size the disk has even when it
resumed an interrupted `requested`, and tells the person to run
`yoloctl space export NAME ARCHIVE` before repeating the grow with
`--no-backup`. Only `space set --data-disk SIZE` with the same target resumes
a `requested` grow. Other settings and edits leave it pending. [2](#source-2)
[3](#source-3) [4](#source-4) [10](#source-10)

[FACT] At the next start the helper passes an `extended` grow in the boot
record. Guest init, before mounting `/dev/vdb`, requires the UUID, a
`To`-byte device and a `From` (or already `To`) filesystem, runs
`e2fsck -f -p` (exit 0 or 1), `resize2fs`, then a clean `e2fsck -f -n`,
re-reads the superblock and prints a verified line to the console. Any other
outcome leaves the disk unmounted and fails the boot with the reason, keeping
`extended`, so the next start retries from the check. [5](#source-5)
[6](#source-6)

[FACT] The host records completion only with the VM stopped: `space stop` and
`space set`/`edit` check that the superblock shows the new size and UUID and
that the VM log holds init's verified line within its last 4 MiB (across
current and previous generations), then drop the checkpoint and the
copy and print `data disk 10 GiB → 20 GiB, verified`. `space show` reports a
pending phase or that a grow needs an image update; `--json` adds
`data_disk_bytes` and `data_disk_grow`. Export refuses while a grow is
pending. `space destroy` removes the copy with the disk. [2](#source-2)
[7](#source-7) [13](#source-13)

[FACT] Never reformat: formatting keeps requiring the pending-initialization
authority (`Initializing` and no UUID) and also no grow, while a grow
checkpoint validates only for an initialized disk with a UUID. Images record
the init's grow (`data_disk_grow: 1` in `image.json`); assembly requires
`e2fsck` and `resize2fs` in the guest root, since recipe 3.
[1](#source-1) [6](#source-6) [8](#source-8)

[FACT] On a probe disk formatted like these (go-diskfs, no `resize_inode`),
offline `resize2fs` 1.47.0 grew 1 → 2 → 10 GiB e2fsck-clean, kept the UUID
and file contents, in 0.03 s. Regressions repeat that with real e2fsprogs
(skipped without them) and cover every refusal, the checkpoint order, reflink
fallback, stopped-only reads and extends, the boot record and the log check.
`make smoke-disk` (Firecracker, disposable space) runs the whole path live.
[9](#source-9)

## Sources

1. <a id="source-1"></a> [Sizes and checkpoint](../../internal/spaceconfig/disk.go#L50-L106) — `DataDiskBytes`, `DataDiskGrow`, `validate`; `Bootstrap.DataDiskGrow` and `VMSettings.DataDisk` in bootstrap.go.
2. <a id="source-2"></a> [CLI](../../cmd/yoloctl/space_disk.go#L123-L258) — `selectSpaceDataDisk`, `growSpaceDataDisk`, `settleDataDiskGrow`, `dataDiskShown`; the stop case in controller_lifecycle.go; the export guard in space_archive.go; `TestDataDiskGrowResumeWithoutReflinkKeepsTheOldSize` in space_disk_grow_resume_test.go. Retry selection in `changeSpaceResources` (`cmd/yoloctl/space_resources.go` L293-L303), verified at `c1aae07b5de9` and accompanying changes.
3. <a id="source-3"></a> [Host grow](../../internal/firecracker/datadisk_linux.go#L1-L235) — `stopped`, `DataDiskGrowSupported`, `DataDiskState`, `ExtendDataDisk`, `cloneDataDisk`, `DataDiskGrowLogged`, `RemoveDataDiskBackup`, `pendingDataDiskGrow`.
4. <a id="source-4"></a> [Superblock](../../internal/ext4sb/ext4sb.go#L1-L46) — `Read`; adapter interface `DataDiskGrower` and `ErrNoReflink` in internal/vmapi/storage.go; `CreateAccountDisk` sizes in internal/vm/vm.go.
5. <a id="source-5"></a> [Guest grow](../../internal/vmguest/datadisk_linux.go#L1-L87) — `growDataDisk`; called before the data disk mount in init_linux.go `boot`.
6. <a id="source-6"></a> [Boot record](../../internal/vmwire/boot.go#L18-L43) — `Boot.DataDiskGrow`, `GrownLine`; `bootImage` and the format guard in internal/firecracker/helper_linux.go.
7. <a id="source-7"></a> [Views](../../cmd/yoloctl/controller_views.go#L230-L292) — `controllerSpaceShow` data disk fields; `writeSpaceShow`/`writeSpaceShowJSON` in space.go.
8. <a id="source-8"></a> [Image](../../internal/firecracker/config.go#L28-L43) — `Image.DataDiskGrow`, `DataDiskGrowVersion`; `verifyRuntime` and the manifest in assemble_linux.go; `imageRecipeVersion` in recipe_linux.go.
9. <a id="source-9"></a> [Regressions](../../cmd/yoloctl/space_disk_test.go#L177-L433) — CLI grow, refusals, views and export; internal/vmguest/datadisk_linux_test.go, internal/firecracker/datadisk_linux_test.go and superblock_test.go, internal/spaceconfig/disk_test.go; scripts/smoke/disk.sh.
10. <a id="source-10"></a> [Grow refusal wording](../../cmd/yoloctl/space_disk.go#L106-L115) — `diskGrowBackupError`.
11. <a id="source-11"></a> [Host list inventory](../../cmd/yoloctl/controller_views.go#L294-L342) — `savedMemoryBytes`, inventory and bootstrap metadata, also for `controllerSpaceShow`; `TestAbsentSpaceShowsItsSavedSizes` in space_absent_sizes_test.go. Verified on tree `fbaf9f243b18` and accompanying changes.
12. <a id="source-12"></a> [List output](../../cmd/yoloctl/space.go#L1658-L1730) — text and JSON size fields.
    [Grow advice](../../internal/vm/storage.go#L81-L88) feeds [the space view](../../cmd/yoloctl/space_disk.go#L245-L258).
13. <a id="source-13"></a> [Disk deletion](../../internal/firecracker/disk_linux.go#L91-L144) — `CheckAccountDiskUnused`, `DeleteAccountDisk`.
14. <a id="source-14"></a> [Trial data file](../../internal/libkrun/disk.go#L50-L89) — `CreateAccountDisk` and `sparse`.
15. <a id="source-15"></a> [Trial grow](../../internal/libkrun/grow.go#L21-L169) — `DataDiskGrowSupported` and `ExtendDataDisk`.
16. <a id="source-16"></a> [Trial image capability](libkrun-image.md).
