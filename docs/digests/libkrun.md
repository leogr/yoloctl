# Linux libkrun trial

Verification: `46756643c08eb659155d2325d70e7a7b4a9c5590` and accompanying changes.
The contracts below describe source and test expectations. They do not
establish file correctness, crash recovery or performance on a host.

## Selection

[FACT] The `libkrun` tag enables the name for selection and Chat import.
Only Linux amd64 and arm64 and Macs with Apple silicon register the driver.
New spaces keep their usual defaults. Create and import require an explicit [image](libkrun-image.md).
The create and import help warns that shared files can be damaged.
Use disposable data only. On Linux, start requires read and write access to
`/dev/kvm`.
[1](#source-1) [2](#source-2) [3](#source-3) [4](#source-4) [25](#source-25)
[26](#source-26) [28](#source-28)

[FACT] A build without the tag can read the saved disk owner but refuses to
save the trial bootstrap. Missing driver selection gives that space an
`Unavailable` row in `space list`. An error obtaining a linked driver's
instance directory still fails the listing.
[5](#source-5) [6](#source-6) [24](#source-24)

[FACT] The launch record accepts 1–255 vCPUs and a positive whole number of MiB
that fits in 32 bits. Owner and group must both be nonzero. These are
encoding limits. The driver reports a ceiling of 12 folders on Linux amd64,
56 on Linux arm64 and 120 on a Mac. Five slots cover controller catalogs. Nested grants count
separately. Discovery can fail below the ceiling.
[7](#source-7) [8](#source-8) [9](#source-9) [10](#source-10)

## Shared folders

[FACT] At boot the helper resolves `vm.shared_file_memory` (default
`allow`). The launcher keeps the library policy for `allow`, choosing
`CachePolicy::Never` only for `refuse`. Both apply to every VirtioFS grant
with fixed ownership, zero cache timeouts and no DAX window. The helper
raises the launcher's limit for open files up to the hard limit. Init mounts
the ordered tags with empty options, `nodev`, `nosuid` and per-grant `ro`.
[8](#source-8) [11](#source-11) [12](#source-12) [15](#source-15) [23](#source-23)
[25](#source-25) [30](#source-30)

[FACT] The engine build applies `folder-server.patch` to the library. With
either choice files use direct I/O, so reads and writes go to the
computer's file. Only `allow` also permits shared mappings. In writable
grants the guest's locks on files are taken on the computer's files. Locks
on directories and in read-only grants stay in the guest.
[32](#source-32) [33](#source-33) [36](#source-36)

[FACT] The Mac build applies `folder-server-mac.patch` after it, for the
server that only a Mac compiles. Its files use direct I/O in the same way.
The driver refuses a Mac before macOS 15.3.
[37](#source-37) [38](#source-38) [39](#source-39)

[FACT] For each locked file in a writable grant the Mac's server keeps one
open file with the strongest lock that anybody in the guest has on each
byte. Its own table decides between the guest's programs, by Linux's rules.
On a volume that answers `ENOTSUP` only the table decides, for this guest
alone. [40](#source-40)

[FACT] The kernel recipe applies `fuse.patch`, for waiting locks and
asynchronous requests, and names the release `7.4.0-folder-locks`. Under
any other release the guest refuses to mount the grants and names the
rebuild.
[12](#source-12) [34](#source-34) [35](#source-35)

[FACT] The `space set --shared-file-memory` help warns about lost edits
and database damage with `allow`. With `refuse` it warns that even a
SQLite WAL read can fail and recommends the space's own disk.
[31](#source-31)

[FACT] SQLite normally maps a shared WAL index. Failure to map it can
surface as `SQLITE_IOERR_SHMMAP` (5386). With sole access, an application can set
`PRAGMA locking_mode=EXCLUSIVE` before its first WAL access to avoid
shared memory. This exception does not cover concurrent clients.
[13](#source-13) [14](#source-14)

## Boot and release

[FACT] The host supplies the UUIDs of the locked data and system disks.
Init checks disk order, access and both UUIDs before using the writable
filesystems. The command line selects `ttyS0` on amd64 or `hvc0` on arm64
and requests `transparent_hugepage=madvise` in the guest.
[8](#source-8) [15](#source-15) [16](#source-16)

[FACT] Before launching the helper for a stopped VM, the driver reads and
parses the local SSH identity files `id_ed25519` and `known_hosts`.
On a cancellable start the first unsuccessful probe at or after
30 seconds triggers one notice. Silence alone does not end this wait.
A caller without a cancellation channel retains the two-minute idle
limit. A successful SSH probe still needs a live VM.
[17](#source-17) [41](#source-41)

[FACT] The helper pauses the VM process if a sample fails or a backing
filesystem falls below 2 GiB free. Resumption requires 4 GiB. After a
failed storage status read, the driver continues only if its liveness
check reports the recorded child gone.
[18](#source-18) [19](#source-19) [29](#source-29)

[FACT] Instance deletion checks stopped state and locks on the system
and data disks that are present.
Data disk deletion is separate. Guest shutdown calls sync and powers off
without an explicit unmount. Process exit and released locks provide no
evidence of an ext4 unmount. [20](#source-20) [21](#source-21) [22](#source-22) [27](#source-27)

## Sources

1. <a id="source-1"></a> [Backend recognition](../../internal/vmapi/driver.go#L8-L22) — `KnownBackend`, `IsLibkrun`.
2. <a id="source-2"></a> [Registration](../../internal/vm/libkrun.go#L1-L12) — build constraint and `init`.
3. <a id="source-3"></a> [Host choices](../../internal/vm/vm.go#L45-L89) — `BackendNames`, `DefaultBackend`, `Driver`.
4. <a id="source-4"></a> [Host flags](../../cmd/yoloctl/space.go#L201-L211) — `trialImageHelp`, called for create at line 327.
5. <a id="source-5"></a> [Saved settings](../../internal/spaceconfig/bootstrap.go#L237-L324) — local store check and `Save`.
6. <a id="source-6"></a> [Listing](../../cmd/yoloctl/controller_views.go#L316-L348) — `controllerSpaceList`.
7. <a id="source-7"></a> [VM sizes](../../internal/vmapi/resources.go#L24-L69) — `ValidateLibkrunSize`.
8. <a id="source-8"></a> [Launch record](../../internal/libkrun/launch.go#L69-L112) — `launchLine`.
9. <a id="source-9"></a> [Device budget](../../internal/libkrun/preflight.go#L24-L40) — `FolderLimit` and `folderLimit`.
10. <a id="source-10"></a> [Admission](../../cmd/yoloctl/controller_deploy.go#L45-L75) — `checkFolderSlots`.
11. <a id="source-11"></a> [Launcher](../../assets/vm/libkrun/engine/launcher.rs#L223-L243) — `boot`, also `shares_keep_default_policy_unless_refused` at lines 327–336.
12. <a id="source-12"></a> [Grant mount](../../internal/vmguest/boot_libkrun_linux.go#L99-L162) — `mountVirtioFS`, `mountAtPlace`.
13. <a id="source-13"></a> [SQLite WAL](https://www.sqlite.org/wal.html) — sections 7–8, WAL index and exclusive access since 3.7.4.
14. <a id="source-14"></a> [SQLite result codes](https://www.sqlite.org/rescode.html#ioerr_shmmap) — `SQLITE_IOERR_SHMMAP`.
15. <a id="source-15"></a> [Host disk identity](../../internal/libkrun/helper.go#L160-L240) — `launchDiskUUIDs`.
16. <a id="source-16"></a> [Guest disk identity](../../internal/vmguest/boot_libkrun_linux.go#L21-L97) — `bootMedia`, `checkDiskOrder`, `checkDiskUUIDs`.
17. <a id="source-17"></a> [Boot wait](../../internal/libkrun/lifecycle.go#L22-L252) — `newBootActivity`, `observe`, `afterProbe`, `Start` and `startStopped`.
18. <a id="source-18"></a> [Storage guard](../../internal/libkrun/storage.go#L22-L166) — `require` and `step`, also `checkHostStoragePause` at lines 242–270.
19. <a id="source-19"></a> [Resume threshold](../../internal/vmapi/storage.go#L13-L16) — `HostStorageStartFree`.
20. <a id="source-20"></a> [Instance](../../internal/libkrun/driver.go#L377-L415) — `Delete`.
21. <a id="source-21"></a> [Data disk](../../internal/libkrun/disk.go#L102-L178) — `CheckAccountDiskUnused`, `DeleteAccountDisk`.
22. <a id="source-22"></a> [Power off](../../internal/vmguest/init_linux.go#L547-L558) — `shutdown`.
23. <a id="source-23"></a> [libkrun 2.0.0](https://github.com/libkrun/libkrun/blob/35010041be248e17d662730b1869d249151918e2/src/devices/src/virtio/fs/linux/passthrough.rs#L650-L655) — upstream `CachePolicy::Never` for file opens.
24. <a id="source-24"></a> [Mixed homes](../../cmd/yoloctl/space_mixed_trial_test.go#L43-L134) — `TestTrialRecordKeepsOrdinarySpaceVisible`.
25. <a id="source-25"></a> [Host access](../../internal/libkrun/process_linux.go#L35-L41) — `hostReady` called by `Start`, also `raiseOpenFiles` in `open_files.go`, called at line 27.
26. <a id="source-26"></a> [Import selection](../../internal/controller/chat.go#L92-L111) — `ImportedChatRoom`.
27. <a id="source-27"></a> [Instance lock](../../internal/libkrun/grow.go#L31-L62) — `stopped`.
28. <a id="source-28"></a> [Import help](../../cmd/yoloctl/space_archive.go#L92-L98) — call to `trialImageHelp`.
29. <a id="source-29"></a> [Recorded child](../../internal/libkrun/process.go#L61-L70) — `process.alive`.
30. <a id="source-30"></a> [Default and resolution](../../internal/spaceconfig/bootstrap.go#L22-L92) — `RefusesSharedFileMemory`.
31. <a id="source-31"></a> [Host setting](../../cmd/yoloctl/space_resources.go#L119-L123) — shared folder warning.
32. <a id="source-32"></a> [Engine build](../../assets/vm/libkrun/engine/build.sh#L32-L41) — `folder-server.patch`, the tests of the launcher and of `virtio::fs`, the build.
33. <a id="source-33"></a> [Folder server](../../assets/vm/libkrun/engine/folder-server.patch#L228-L289) — open flags, `POSIX_LOCKS`, `FLOCK_LOCKS`, `DIRECT_IO_ALLOW_MMAP`, also `flock` at line 124 and `F_OFD_SETLK` at line 662 and the read-only mask at line 1081.
34. <a id="source-34"></a> [Kernel recipe](../../assets/vm/libkrun/kernel/build.py#L56-L57) — `release`, also `fuse.patch` applied in `main` at line 115.
35. <a id="source-35"></a> [Lock wait](../../assets/vm/libkrun/kernel/fuse.patch#L59-L91) — `fuse_setlk_wait` and its call in `fuse_setlk`, also `fuse_direct_read_iter` and `fuse_direct_write_iter` at line 3.
36. <a id="source-36"></a> [Linux 7.4 directories](https://github.com/torvalds/linux/blob/v7.4/fs/fuse/dir.c#L2465-L2474) — `fuse_dir_operations`, no lock call.
37. <a id="source-37"></a> [Mac folder server](../../assets/vm/libkrun/engine/folder-server-mac.patch#L709-L715) — `do_open`, also `DIRECT_IO_ALLOW_MMAP` at line 914.
38. <a id="source-38"></a> [Mac build](../../assets/vm/libkrun/engine/build-mac.sh#L49-L50) — both patches, applied in this order.
39. <a id="source-39"></a> [Mac version](../../internal/libkrun/stop_darwin.go#L23-L44) — `hostReady`, `checkMacVersion`.
40. <a id="source-40"></a> [Mac locks](../../assets/vm/libkrun/engine/folder-server-mac.patch#L264-L309) — `settle`, also `host` with `ENOTSUP` at line 159, `wanted` at line 246 and `POSIX_LOCKS` at line 904.
41. <a id="source-41"></a> [SSH identity](../../internal/libkrun/ssh.go#L73-L91) — `guestClientConfig`.
