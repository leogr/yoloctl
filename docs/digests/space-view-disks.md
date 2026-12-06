# VM disks in space view and `space storage`

Verification: `c96dca31f1075b7912859faab06c9a53b3c14b78` and accompanying changes; re-read cited sources when changing behavior. nerdctl list source re-read at `fcd4a112` and accompanying changes. Storage deadlines re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. Data disk selection re-read at `e6d57fc8a32e3af8e4393963960c35be223994d8` and accompanying changes.

[FACT] Each telemetry sample reads `statfs` of the data disk mount (`disk`) and
of the VM root `/` (`system_disk`): total and `Bavail` bytes. Failed reads leave the field absent. On Firecracker `/` is an overlay
whose upper directory, `/var/lib/containerd` and `/var/lib/buildkit` all live
on the system ext4 disk; on Lima `/` is that disk. [1](#source-1) [2](#source-2)
[3](#source-3)

[FACT] One shared rule classifies both disks: warn below min(4 GiB, 15% of
total) free or from 85% used, critical below min(2 GiB, 10%) free or from 95%
used. Used is total minus `Bavail`, so it includes the filesystem
reserve. [4](#source-4)

[FACT] Space view's `disks` band shows the system disk ("boxes, images, build
caches") and the data disk ("accounts & box settings (kept across VM
rebuilds)") with gauge, used/total and free GiB; columns below 90 stack the disks. Warning/critical disks turn amber/red. Unknown usage reads
`usage unavailable`. Each disk is a hover/click target: hover describes it with
its numbers, click opens its popup. [5](#source-5) [6](#source-6)

[FACT] The title warning slot names disks needing attention; a tight row keeps the worst percentage. A disk toasts once per worsening level since recovery; recovery is quiet. Events of one frame are toasted in turn, the worst first, each as the one before it expires; a newer frame's events replace those still waiting [25](#source-25). The compact layout below 48 columns has no band and relies
on the title. [7](#source-7) [8](#source-8)

[FACT] `space.storage` is a registered non-mutating, host-only read (box
operators are refused). Host `space storage [SPACE] [--json]` runs the usual
bundle/running-VM check and asks the controller under the caller context.
The lock-free collector has a one-minute measurement budget. It returns
completed measurements when that budget expires. Caller cancellation still
ends the request. It reports both disks, every container's writable layer
(stopped and non-box containers included), images, BuildKit and the
remainder. [9](#source-9) [10](#source-10) [11](#source-11) [24](#source-24)

[FACT] Containers are listed and keyed before any size walk. Each unique box
key is measured with `ctr snapshots usage -b -- KEY` in namespace `default`,
with a share of the remaining budget; one share is reserved for global totals.
A slow key stays unknown while other boxes can complete. Shared keys are
measured and counted once; subsequent rows identify the owner in `shared_with`
with null bytes. An unmeasured box also has null bytes, never zero. [11](#source-11)
[12](#source-12)

[FACT] The later global snapshot scan partitions image/cache layers: a container's snapshot key
(full ID from native inspect, matched to the 12-character ID `nerdctl ps`
prints by unique prefix [22](#source-22)) is its box; `sha256:` ChainID names are image layers;
any other snapshot is BuildKit cache, since its containerd worker uses the
same namespace. Image blobs (`io.containerd.content.v1.content`) and
`/var/lib/buildkit` are walked without following symlinks or crossing mounts,
each inode once. The same walk measures each separate box cache. Mount IDs
keep files counted on the guest root overlay when their device IDs differ
from the cache directory's. The remainder is "guest OS and other". A box's
home, `/tmp` and `/var/tmp` are in its writable layer; an ephemeral workdir is
a VM-local bind, so it falls in the remainder; host workdirs are not on this
disk. [21](#source-21) A part
that cannot be measured is null with its reason; the remainder is then null,
and an unkeyed container also withholds BuildKit. [11](#source-11)
[12](#source-12) [13](#source-13)

[FACT] containerd v2.3.3's overlay snapshotter walks an active snapshot's
upper directory for `Usage` and returns a committed snapshot's stored size;
`ctr snapshots usage` without keys walks every snapshot, and `-b` prints
bytes. One snapshot removed mid-walk fails that call. [14](#source-14)
[15](#source-15)

[FACT] The system disk popup shows live usage, what the disk holds and how to
free it, then runs `space storage SPACE --json` on demand: rows largest first,
unavailable parts and per-item reasons. [5](#source-5) [16](#source-16)
`--disk data` and the data disk popup rank that disk's owners instead; see
[data disk usage](data-disk-usage.md).

[FACT] Tests cover the classifier, sample fields, parsers, partition sum,
unknown/shared boxes, a blocked global scan, a slow keyed walk and delivery
under the enclosing deadline, operator refusal, widths, thresholds, toasts,
hover and popups with fixtures. No live VM measurement is established by them.
[17](#source-17) [18](#source-18) [19](#source-19) [20](#source-20)
[23](#source-23)

## Sources

1. <a id="source-1"></a> [collect.go](../../internal/spacetelemetry/collect.go#L89-L98) — `Sample` disk reads; `SystemDisk` in `telemetry.go` at L165-L168.
2. <a id="source-2"></a> [space_telemetry.go](../../cmd/yoloctl/space_telemetry.go#L97-L104) — native collector with `SystemMount: "/"`.
3. <a id="source-3"></a> [init_linux.go](../../internal/vmguest/init_linux.go#L279-L303) — runtime directories bound from `/run/system`; root overlay at L563-L569.
4. <a id="source-4"></a> [disk.go](../../internal/spacetelemetry/disk.go#L1-L56) — `DiskLevel`, thresholds, `Used`, `WarnFree`, `CriticalFree`, `Pressure`.
5. <a id="source-5"></a> [disks.go](../../internal/tui/spaceview/disks.go#L15-L167) — `disks`, `levelGauge`, `diskBlock`, `diskBand`; popups at L235-L279.
6. <a id="source-6"></a> [layout.go](../../internal/tui/spaceview/layout.go#L440-L450) — Disk hover hints; `tSystemDisk` at L32; click in `popup.go` at L182.
7. <a id="source-7"></a> [disks.go](../../internal/tui/spaceview/disks.go#L169-L231) — `diskAlerts`, `diskEvents`; title slot in `layout.go` at L257-L272.
8. <a id="source-8"></a> [data.go](../../internal/tui/spaceview/data.go#L169) — disk events per sample.
9. <a id="source-9"></a> [controller_internal.go](../../cmd/yoloctl/controller_internal.go#L140) — `space.storage` entry; view in `controller_views.go` at L289–L297.
10. <a id="source-10"></a> [space_storage.go](../../cmd/yoloctl/space_storage.go#L401) — `newSpaceStorageCmd`; registered in `controller_lifecycle.go` at L49.
11. <a id="source-11"></a> [collectSpaceStorage](../../cmd/yoloctl/space_storage.go#L150) — measurement budget and partial results.
12. <a id="source-12"></a> [storage.go](../../internal/container/storage.go#L129-L245) — keyed/global snapshot measurements and strict parsers.
13. <a id="source-13"></a> [storage_usage_linux.go](../../cmd/yoloctl/storage_usage_linux.go#L16-L89) — `diskUsage` allocated-byte walk using mount IDs.
14. <a id="source-14"></a> [containerd v2.3.3 ctr snapshots](https://github.com/containerd/containerd/blob/v2.3.3/cmd/ctr/commands/snapshots/snapshots.go) — `usageCommand`.
15. <a id="source-15"></a> [containerd v2.3.3 overlay snapshotter](https://github.com/containerd/containerd/blob/v2.3.3/plugins/snapshots/overlay/overlay.go) — `Usage`.
16. <a id="source-16"></a> [disks.go](../../internal/tui/spaceview/disks.go#L281-L388) — `storageReport`, `storageLines`.
17. <a id="source-17"></a> [telemetry_test.go](../../internal/spacetelemetry/telemetry_test.go#L505) — `TestDiskPressure`, `TestSystemDiskUnavailable`.
18. <a id="source-18"></a> [storage_test.go](../../internal/container/storage_test.go#L95-L155) — snapshot parser tests.
19. <a id="source-19"></a> [space_storage_test.go](../../cmd/yoloctl/space_storage_test.go#L1) — partition, unavailable parts, operator refusal, `diskUsage`.
20. <a id="source-20"></a> [disks_test.go](../../internal/tui/spaceview/disks_test.go#L1) — band, thresholds, toasts, hover and popups.
21. <a id="source-21"></a> [workdir.go](../../internal/agentbox/workdir.go#L131-L135) — `NewEphemeralWorkdir`; `AgentboxDirHost` in `internal/sandbox/sandbox.go` at L84-L86.
22. <a id="source-22"></a> [nerdctl v2.4.2 container list](https://github.com/containerd/nerdctl/blob/v2.4.2/pkg/cmd/container/list.go) — `ListItem.ID` truncated to 12 characters unless `--no-trunc`.
23. <a id="source-23"></a> [space_storage_budget_test.go](../../cmd/yoloctl/space_storage_budget_test.go#L1) — starvation, slow key, shared key and actual view-delivery controls.
24. <a id="source-24"></a> [runSpaceStorageView](../../cmd/yoloctl/space_storage.go#L393) — partial reply and cancellation.
25. <a id="source-25"></a> [Toasts in turn](../../internal/tui/spaceview/model.go#L368-L405) — `sayEvents`, `sayEvent`, `later` popped on expiry in `Update`; `TestOneFrameEventsToastInTurn`, `TestToastsInTurnFollowSeverityAndTheNewestFrame` and the rendered `TestOneFrameDiskWarningsReachTheFooter` (80, 120, 200 columns) in sample_error_test.go.
