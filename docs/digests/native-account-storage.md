# Native account-storage route

Verification: `b467b7db965825f46b0de9b3b48b992269595df8` and accompanying changes.

[FACT] In the native controller and its workers, `ExecuteForDisk` runs the
`verify` and `mkdir` actions in Go after its usual request validation and the
command route's own-space check (`spaceenv.RequireSpace`), before any disk I/O. Every
other action, and every caller outside the controller (host space recreate
included), still sends the request to the guest helper. Errors keep the
helper's prefixes: `native account verification` or `native account state`,
then `account storage operation failed`. [1](#source-1) [2](#source-2)

[FACT] The Go route follows guest.py's `run` and adds no check of its own.
It opens the disk mount as a no-follow directory. The descriptor's mount ID
must name a kernel mountinfo entry for exactly that mountpoint, with
filesystem type ext4. The entry's device number is resolved through
`/sys/dev/block/MAJ:MIN/uevent` `DEVNAME`, never through the mount source
or a udev alias. The device opened under `/dev` must be a block device with
that number, and `ext4sb` reads its UUID. A cleared (all-zero) UUID counts as
none, as for blkid and findmnt; any other UUID is compared with the declared
one. The route then reads the first 100 bytes of `.yoloctl-owner`, a regular
file opened no-follow and nonblocking, and opens `account-state` no-follow
from the disk. Device and inode must equal the no-follow stat of the public
root. It creates, mounts and repairs nothing. [2](#source-2) [3](#source-3)

[FACT] `mkdir` reuses that checked `account-state` descriptor:

- It creates the account directory as root:root and the agent leaf as the
  request's UID/GID, each with mode 0700, no-follow and relative to its
  parent.
- An existing directory keeps its mode, owner and contents.
- A directory that vanishes during the call reads as absent, as in the
  helper.
- Creation starts only while the caller is still waiting. [4](#source-4)

[FACT] A call runs on its own goroutine:

- **During the reads:** when the caller's context ends, the caller gets the
  context error even if a read is stalled in the kernel. The goroutine ends
  on its own and creates nothing.
- **Once creation starts:** the caller waits for it to finish, but no leaf is
  started after cancellation.
- **When the context ended:** the result is discarded, as the helper's
  verifier transport does.

The controller keeps its two-minute fail-safe around `VerifyRuntimeStorage`.
[2](#source-2) [5](#source-5)

[FACT] Tests:

- **Parity:** 21 disk cases, each run through `verify` and `mkdir`, compare
  the Go route with guest.py's `run`. findmnt and root ownership are
  substituted as in `test_guest.py`. Both must agree on success and UUID,
  the resulting tree (types, modes, bytes, link targets) and the ownership
  requested. The cases cover a matching disk, existing and missing leaves,
  a wrong UUID or filesystem, wrong, longer, missing, linked or FIFO
  markers, missing or linked `account-state`, an absent or wrong bind, and
  linked or non-directory accounts and leaves.
- **Mount check:** against kernel entries and sysfs fixtures. A cleared UUID
  is refused, both in a synthetic superblock and in mkfs images.
- **Routing:** by action inside a configured controller; another space is refused before any disk read.
- **Cancellation:** a canceled caller is released from a stalled read. A
  result ready after cancellation is discarded. An account creation under
  way finishes before the call returns.

No test here opens a real block device. The Firecracker and Lima guest
layouts need the live smoke. [6](#source-6)

[FACT] The pre-image drift refusal before `box start` and `box restart`
(`refuseRecreateBeforeImageWork`) clears the resolver's `Launcher`. It reads
only the `DiffPlan`, which drift computes before the launcher's display
advice. The refusal and clean results are the same with or without a
launcher, and it makes no launcher read. [7](#source-7)

## Sources

1. <a id="source-1"></a> [Dispatch](../../internal/accountstate/state.go#L117-L134) — `ExecuteForDisk` native branch.
2. <a id="source-2"></a> [Native route](../../internal/accountstate/native_linux.go#L25-L157) — `nativeAction`, `nativeCall`, `executeNative`, `runNative`, `openNativeAccountState`; `native_other.go` refuses off Linux.
3. <a id="source-3"></a> [Mount and marker](../../internal/accountstate/native_linux.go#L159-L194) — `checkNativeOwner`; `mountedExt4UUID`, `findNativeMount`, `blockDeviceUUID` and `ext4UUID` at L246–L383.
4. <a id="source-4"></a> [Leaf creation](../../internal/accountstate/native_linux.go#L196-L244) — `nativeMkdir`, `nativeDirectory`.
5. <a id="source-5"></a> [Controller check](../../internal/controller/runtime.go#L71-L99) — `runtimeStorageFailSafe`, `VerifyRuntimeStorage`.
6. <a id="source-6"></a> [Tests](../../internal/accountstate/native_linux_test.go#L174-L603) — parity, release, routing, mount, cancellation and UUID checks; leaf requests in cmd/yoloctl/openshell_runtime_preparation_test.go.
7. <a id="source-7"></a> [Pre-image refusal](../../cmd/yoloctl/session_remedy.go#L293-L309) — `refuseRecreateBeforeImageWork`; `TestEarlyRecreateRefusalReadsNoLauncher` in recreate_offer_test.go.
