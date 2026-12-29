# Native data disk and integrity

Verification: `702c6ac7087f9c18a86edb0427fd4349cd82e788` and accompanying changes; re-read cited sources when changing behavior. Native bind startup re-read at `2c911fb23783c65f13488438858f36f873aaee09` and accompanying changes. Native route linked at `b467b7db965825f46b0de9b3b48b992269595df8`. The Go account-state action re-read at `6833ceb7d1d75e0cf136d598f0cbbb32eb8e3679` and accompanying changes.
Lifecycle anchors re-checked at `ae8cc5a2` and accompanying changes.
Boot and format permission verified at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.

[FACT] Native account state and controller configuration share a dedicated
space-owned native ext4 data disk. Layout
helpers derive the disk mount and `/var/lib/yoloctl/account-state/<account>/<agent>`
leaf. Every account-storage operation verifies filesystem type, recorded UUID,
ownership marker, and the live root bind's device/inode identity. Account access does not fall
back to an empty directory when those checks fail. Controller workers and
recovery use read-only verification. Fixed root controller service startup,
explicit initialization/deployment and archive restoration prepare a missing
native bind only from the verified disk; service startup then verifies it again. [14](#source-14) [1](#source-1) [2](#source-2)

[FACT] `ExecuteForDisk` validates requests and sends JSON on stdin to
`controller-internal account-state`, a private VM-root action of the yoloctl
companion that needs no controller context; file contents are not passed in
argv. A host runs the installed `/opt/yoloctl/bin/yoloctl` through the VM
adapter and sudo. A native process starts its own running build
(`/proc/self/exe`) directly, except that it runs verify and the leaf mkdir
in-process ([native route](native-account-storage.md)). Deployment installs
the companion before a fresh disk's first `initialize`; a space that selects
another build is refused before either, naming `space start
--update-controller`. Initialize alone writes a missing ownership marker
(no declared UUID yet) and the disk's `account-state`; initialize and prepare
bind it over the public root (mount(2) `MS_BIND`), keep an exact bind and refuse
another mount there. Operations use directory
file descriptors and no-follow opens. A failure names the operation and its
filesystem reason, never a path component, request data or file contents. Writes create an exclusive temporary
0600 file, set its owner, fsync, rename and fsync the directory. Native removal
uses symlink-resistant directory-relative traversal. [2](#source-2) [3](#source-3)

[FACT] Managed Claude sessions relocate their Anthropic profile tree into the
ordinary anthropic subtree of the existing selected native leaf. There is no
second bind or host share. Native import creates subdirectories for the account
UID/GID using the same verified action; archives preserve the subtree. Bare
manual invocations require explicit config-path environment prefixes.
[15](#source-15)

[FACT] New space creation durably publishes its boot identity and initialization
seed before allocating the disk. Interrupted allocation can create only that
pending, absent disk; initialized disks never get empty replacements. An
allocation cut short can leave the disk's folder without its file, which Lima
ignores. The next start, and destroy on Lima, remove that folder only when it
is empty. [17](#source-17) After Ctrl+C from that point on, `space create` says that
the space is saved and names the `space start` that finishes it. [4](#source-4) Preparation records the
observed filesystem UUID only after revoking adapter formatting permission. Controller
reuse verifies the live native root and creates individual leaves lazily for
stateful agents; it does not rewrite Lima YAML or mkdir every account on each
running-space check. [4](#source-4) [5](#source-5)

[FACT] An interrupted first boot has a narrowly guarded formatting retry:
initialization must still be pending, the recorded UUID empty, the VM stopped
or absent, the disk detached, and every guest-visible byte zero. Missing UUID
or missing filesystem signature alone is insufficient. The Lima adapter inspects raw and standalone
QCOW2 images read-only; QCOW2 backing files, snapshots, encryption,
dirty/incompatible metadata and invalid table bounds are rejected. The scan
checks cancellation and file size/mtime stability. Firecracker uses raw sparse
files and checks all allocated extents under its disk lock before formatting.
[5](#source-5) [6](#source-6) [13](#source-13)

[FACT] Lima disk YAML updates preserve other additional disks and comments,
reject duplicate owned entries, and leave already-correct files byte-identical.
Recovery tests cover blank/nonblank and unsafe images. The synthetic QCOW2
fixture exercises decoding without external QEMU; optional tests use real
QEMU tools when installed. [7](#source-7) [8](#source-8)

[FACT] Storage regressions distinguish live attachment from persisted recovery.
The smoke suite runs append/lock/shared-mapping/SQLite checks through the native
bind, then preserves large synthetic JSONL records across fresh processes, box
replacement and VM replacement. Expected bytes are generated from record count,
not read from a second file on the storage being tested. The local oracle tests
reject zero-filled ranges, truncation, missing turns and duplicates before
resume can write. [9](#source-9) [10](#source-10) [12](#source-12)

[FACT] These are synthetic tests. They do not log in to a provider, test actual
provider conversation indexes, simulate power loss, or establish host-workdir
share correctness. The workdir path is still a distinct host-share path; the
account disk's preservation contract does not cover it. [9](#source-9)
[10](#source-10) [11](#source-11)

[FACT] Skill pages and the default startup prompt are mounted outside native
agent state. The operator skill’s existing agy account link remains supported
through the operator helper mount. [16](#source-16)

## Sources

1. <a id="source-1"></a> [internal/layout/layout.go](../../internal/layout/layout.go#L417-L466) — `AccountStateRoot` through `AccountDiskDir`.
2. <a id="source-2"></a> [Account-state action](../../internal/accountstate/guest_linux.go#L1-L250) — `ServeGuest`, `runGuest`, `openGuestAccountState`, `bindAccountState`, `isMountpoint`, `removeTree`; `openRegular`, `guestWrite` and `storageErr` at L397–L479; `openDirectory`, `openAccountDisk` and `checkLiveBind` in native_linux.go; the action in cmd/yoloctl/controller_internal.go `runControllerInternal`.
3. <a id="source-3"></a> [internal/accountstate/state.go](../../internal/accountstate/state.go#L122) — `ExecuteForDisk`, `accountStateCommand`, `nativeGuestCommand`; `vmbinary.Path`.
4. <a id="source-4"></a> [cmd/yoloctl/controller_lifecycle.go](../../cmd/yoloctl/controller_lifecycle.go#L491-L507) — pending identity publication before allocation; `TestCanceledSpaceCreateNamesTheCommandThatFinishesIt`.
5. <a id="source-5"></a> [cmd/yoloctl/controller_deploy.go](../../cmd/yoloctl/controller_deploy.go#L219-L242) — `installAndInitializeDisk` revokes permission before publishing the UUID.
   See [revocation failure](../../cmd/yoloctl/controller_disk_bootstrap_test.go#L52-L108), [boot checks](../../internal/vm/boot.go#L36-L77) and [format recorder](../../internal/vm/boot_test.go#L54-L114).
6. <a id="source-6"></a> [internal/lima/disk_blank.go](../../internal/lima/disk_blank.go#L23-L139) — `AccountDiskBlank` through `openAccountQCOW2`.
7. <a id="source-7"></a> [internal/lima/disk_yaml.go](../../internal/lima/disk_yaml.go#L16-L86) — `setInstanceAccountDisk`.
8. <a id="source-8"></a> [internal/lima/disk_qcow2_test.go](../../internal/lima/disk_qcow2_test.go#L1-L155) — `TestAccountDiskBlankQCOW2`, `TestAccountDiskBlankWithQEMUTools`.
9. <a id="source-9"></a> [scripts/smoke/agent-state.sh](../../scripts/smoke/agent-state.sh#L1-L154) — `history_probe`, native storage and replacement phases.
10. <a id="source-10"></a> [scripts/smoke/native-large-append.py](../../scripts/smoke/native-large-append.py#L1-L86) — `record`, `verify`, `append_batch`, `main`.
11. <a id="source-11"></a> [internal/agentbox/workdir.go](../../internal/agentbox/workdir.go#L1-L179) — `Workdir`, `CanonicalizeWorkdir`, `ContainerPath`.
12. <a id="source-12"></a> [internal/accountstate/history_test.go](../../internal/accountstate/history_test.go#L20-L73) — `TestSyntheticHistoryResumesAcrossProcesses` through `TestSyntheticHistoryRejectsCorruptionBeforeResume`.

13. <a id="source-13"></a> [Firecracker disks](../../internal/firecracker/disk_linux.go#L1) — `AccountDiskBlank`, `blank`, `formatDisk`.

14. <a id="source-14"></a> [internal/controller/runtime.go](../../internal/controller/runtime.go#L19) — `LoadRuntime`, `VerifyRuntimeStorage`, `PrepareRuntimeForLifecycle`; cmd/yoloctl controller_internal.go `runControllerInternal` selects preparation only for `serve` at its shared loader; deployController and restoreNativeSpace retain their explicit preparation paths. Runtime and guest action tests cover sequencing, absent/present binds and refused identities.

15. <a id="source-15"></a> [Claude profile relocation](claude-auth.md) — launch paths, native helper, import and manual-exec boundary.
16. <a id="source-16"></a> [Box skills](box-skills.md) — discovery links and separate mount sources.

17. <a id="source-17"></a> [internal/lima/disk.go](../../internal/lima/disk.go#L76-L101) — `DeleteAccountDisk`; the pending allocation in cmd/yoloctl/controller_deploy.go `startControllerSpaceImpl`; cmd/yoloctl/lima_interrupted_test.go.
