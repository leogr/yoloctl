# VM system disk size

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; first-start seeding at `c2dc6726` and accompanying changes. Size notices checked at `6bf4c485693b6493d689da3cebc74d52c246be42` and accompanying changes.
System disk inspection checked at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.

[FACT] A new space's system disk is `--disk SIZE` or, by default, `auto`:
half of the bytes available on the host filesystem that will hold the VM
(the directory above its instance directory, Firecracker's instances
directory or Lima's home, or its nearest existing ancestor), rounded down to
whole GiB and clamped to 30–50 GiB. The notice shows fractional free space
in GiB rounded down to one decimal, any cap, floor or rounding that changed
the result, and the override. For 804 GiB free it
prints `VM system disk: 50 GiB (auto: half of 804 GiB free, capped at 50 GiB;
override with --disk)`. An explicit size is whole GiB of at least 20 GiB with
no cap and prints only the chosen size, for example `VM system disk: 60 GiB`.
Create saves the resolved size in the bootstrap. A saved size
below 20 GiB or not whole GiB fails bootstrap validation; existing spaces keep
their saved 30 GiB. Import keeps the archive's size. [1](#source-1)
[2](#source-2) [3](#source-3)

[FACT] The floor applies on a small host: when the size exceeds the free
space, create prints that the VM cannot fill its disk (and, on Firecracker,
that the host pauses it at 2 GiB free). Firecracker refuses before anything is
written when the free space is below the 4 GiB start headroom plus the format
allocation, naming both amounts. The notice, sparse disk warning and refusal display
free space with the same rounding. [2](#source-2) [4](#source-4)

[FACT] Firecracker formats system disks with one inode per 16 KiB at every
size, so formatting allocates the zeroed inode tables at once: measured with
the same go-diskfs parameters on an overlay filesystem, 30 GiB took 1.4 s and
610 MiB, 60 GiB 5.1 s and 1.09 GiB, 100 GiB 15.5 s and 1.7 GiB (real ext4 or
xfs hosts differ in time). `FormatAllocation` estimates it as 256 B per inode,
2% for descriptors and bitmaps and a 128 MiB journal, within 2% of those
measurements; VM creation requires 4 GiB plus that amount, so a format cannot
by itself bring the host to the 2 GiB pause. Create and recreate print
`formatting the N GiB system disk…`. Lima allocates nothing for it on the
host. [4](#source-4) [5](#source-5)

[FACT] `space set --disk SIZE` and `space edit` (`disk:`) on a verified
stopped space only grow the saved size; a smaller or malformed value is
refused and nothing changes. Firecracker also refuses a size the host could
not format, with the create check above. Without a VM the command names
`space start` and then `space stop`. The size is saved and applies at the next
`space recreate`, which replaces the system disk anyway; no adapter call
resizes a disk, and start never does. `space show` and `space list` name a
saved size the VM does not have yet (`disk 50GiB saved, applies at the next
space recreate`), `space show --json` adds `saved_disk_bytes`, and recreate
prints `system disk 30 → 50 GiB (the saved setting)`. [2](#source-2)
[3](#source-3) [6](#source-6)

[FACT] Create records `system.pristine.json` (state `formatted` and the system
disk's device, inode, size, mode and mtime) right after formatting. Under its
instance lock and before it opens the backing storage, the Firecracker helper
may then replace that never-opened disk with a seed: the same size and format
parameters, plus `upper/opt/yoloctl/bin/yoloctl` (0755 root) from the start's
guest artifact, verified by size, owner, mode and SHA-256 and renamed over
`system.ext4`. The guest then skips its in-VM copy of that binary. A missing,
unparsable or mismatched record, or an unexplained `system.seed-*` file,
skips seeding and deletes nothing. A seeded disk is re-seeded only for a
different build. The helper removes the record durably as its last action
before starting the VMM and starts no VMM if that fails. Seeding costs a second
format allocation and the binary on the host for a moment; its stages report
completed work to vm.log (see [Firecracker host runtime](firecracker-runtime.md)). After boot,
`EnsureVMBinary` still installs the starting build. [8](#source-8)

[FACT] Regressions cover the sizing table and notices (80→40, 804→50, 50→30, 20→30 with
the notice, 4300 MiB refused on Firecracker, explicit sizes and floors), the format
estimate against the measurements, the metadata-aware create headroom,
grow-only set with its refusals and notice, and the show/list wording.
[7](#source-7)

## Sources

1. <a id="source-1"></a> [Sizes](../../internal/spaceconfig/disk.go#L1-L48) — `VMDiskBytes`, `AutoVMDisk`, `DiskSize`; `Validate` and `Split` in bootstrap.go; import copies `m.Bootstrap.VM` in cmd/yoloctl/space_archive.go.
2. <a id="source-2"></a> [CLI](../../cmd/yoloctl/space_disk.go#L26-L104) — `selectSpaceDisk`, `resolveSpaceDisk`, `pendingDiskNote` and `diskShown`.
   [Capacity checks](../../internal/vm/resources.go#L103-L154) in `systemDisk` and `InspectDiskCapacity` cover growth and creation.
3. <a id="source-3"></a> [Set and edit](../../cmd/yoloctl/space_resources.go#L32-L360) — `spaceResourceDocument.Disk`, `changeSpaceResources`, `editSpaceResources`.
4. <a id="source-4"></a> [Format estimate](../../internal/vmapi/storage.go#L9-L31) — `HostStorageStartFree`, `FormatInodeRatio`, `FormatAllocation`; `requireHostStorageFor` in internal/firecracker/host_storage_linux.go, used by `Driver.Create`.
5. <a id="source-5"></a> [Measured cost](../../cmd/yoloctl/space_disk_test.go#L81-L91) — `TestFormatAllocationMatchesTheMeasuredCost` holds the 2026-10-28 measurement (go-diskfs `ext4.Create`, `SectorsPerBlock: 8, InodeRatio: 16384`, sparse file); the format notice precedes `CreateWithSpec` in cmd/yoloctl/controller_deploy.go.
6. <a id="source-6"></a> [Views and recreate](../../cmd/yoloctl/space.go#L1204-L1730) — `spaceShowData.SavedDisk`, `writeSpaceShow`, `writeSpaceShowJSON`, `printInstances`; `controllerSpaceShow`/`controllerSpaceList` in controller_views.go; the recreate line in controller_lifecycle.go.
7. <a id="source-7"></a> [Regressions](../../cmd/yoloctl/space_disk_test.go#L28-L175) — CLI sizing, set and views; internal/spaceconfig/disk_test.go; `TestCreateHeadroomCountsTheFormatAllocation` in internal/firecracker/host_storage_linux_test.go.
8. <a id="source-8"></a> [First-start seeding](../../internal/firecracker/seed_linux.go#L1) — `recordPristine`, `seedSystemDisk`, `buildSeed`, `verifySeed`, `invalidatePristine`; called from `Driver.Create` (driver_linux.go) and `Helper` (helper_linux.go, before `openBackingStorage` and before the VMM start); `session.EnsureVMBinary` in cmd/yoloctl/controller_deploy.go; tests in internal/firecracker/seed_linux_test.go.
