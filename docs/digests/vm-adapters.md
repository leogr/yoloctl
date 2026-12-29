# VM adapters

Verification: `4bc09137374e91d374ba6454cd8cef3d3da44240` and accompanying changes (installer consent removal); other facts at `1d265df3cfae49026ec4202fe88e9cce83ad1ca9`; re-read cited sources when changing behavior.
Lifecycle anchors re-checked at `ae8cc5a2` and accompanying changes.
VM selection, boot, shutdown and removal verified at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.

The saved nested virtualization preference is in
[nested virtualization](nested-virtualization.md); the Firecracker helper,
transport, boot wait and disks are in [Firecracker host runtime](firecracker-runtime.md),
its guest, build service and units in [Firecracker guest](firecracker-guest.md).

[FACT] `internal/vmapi.Driver` separates VM lifecycle, owned disks, shell/copy
transport, process termination proof and the fixed controller service from
controller operations. `vmapi.KnownBackend` recognizes the explicit names
`lima` and `firecracker` independently of the host build. A bootstrap can
omit the name for legacy Lima. Chat import requires an explicit name.
Both reject unknown names. [1](#source-1) [15](#source-15) [16](#source-16)

[FACT] `internal/vm` lists linked drivers and selects the saved one.
A build without Firecracker can read a valid Firecracker record and
refuses driver selection. Only Linux amd64 registers Firecracker.
Reads never boot VMs. Host lookup uses only the selected adapter,
rejecting conflicting foreign metadata. A targeted Firecracker lookup reads
only the named instance. Unreadable metadata for that target still causes an
error, as it does in the whole-adapter inventory. Guest lookup reports only
its own space. [1](#source-1)
[2](#source-2) [3](#source-3) [14](#source-14)

[FACT] New Linux amd64 spaces default to Firecracker. Other builds default to
Lima. For any non-Lima destination, create and import check the name before
publishing the new space. Lookup checks for a matching Lima instance
in legacy, new-space and recorded Lima homes. A retained same-name directory
blocks admission even without `limactl`. If the host cannot inspect a peer
bundle to find its recorded home, admission returns that inspection error.
[2](#source-2) [17](#source-17)
Image preparation, verification and cache ownership are documented separately.
[2](#source-2) [4](#source-4)

[FACT] `vm.Boot` creates a missing VM or reconfigures a stopped one with the
approved mounts and data disk. It reapplies saved resources before the final
folder check, which cannot ask to recreate a missing directory. The retained
upgrade path keeps the mount locations the old controller needs and always
disables formatting. [11](#source-11)

[FACT] `vm.Shutdown` keeps the caller’s deadline and cancellation on a
forced stop. A storage pause returns without forcing. `vm.Removal` takes
process evidence before shutdown and checks it if the VM still reports a
state other than stopped. It confirms absence even after a successful
delete. Only the separate destroy path removes data. [18](#source-18)

[FACT] Lima boot preflight resolves the selected home (including existing-home
symlinks), adds `yolo-<space>/ssh.sock.1234567890123456` and requires its byte
length below 104 on Darwin or 108 on Linux, matching Lima's OpenSSH temporary
socket allowance. [6](#source-6) [7](#source-7) [8](#source-8)
Create/import reject before destination publication or VM/disk
effects; start checks before the compatibility offer and again under the
lifecycle lock. Recreate checks before teardown;
deployment and low-level Lima create/start also check. Errors identify the
path, byte count and limit. [9](#source-9) [10](#source-10)
[11](#source-11) [13](#source-13)
This optional adapter check leaves Firecracker,
reads and cleanup unchanged. New-space naming and per-space Lima storage
selection are recorded separately in [Lima storage](lima-storage.md). [12](#source-12)

## Lima stack upgrades

[FACT] Existing Lima spaces adopt the pinned full stack through an explicit
host controller update, space recreation and selected box starts. The stack
digest records the commands, override/drift limits and preserved/lost state;
the host runner separates isolated acceptance from read-only maintenance
observations. [5](#source-5)

## Sources

1. <a id="source-1"></a> [VM boundary](../../internal/vmapi/driver.go#L8-L51) — `KnownBackend` and `Driver`.
2. <a id="source-2"></a> [Linked choices](../../internal/vm/vm.go#L47-L82) — `BackendNames`, `DefaultBackend` and `Driver`.
   [Saved selection](../../internal/vm/vm.go#L126-L141) — `ForSpace`. [Host lookup](../../internal/vm/vm.go#L431-L514) — `Lookup`, `LookupBackend` and `lookup`.

3. <a id="source-3"></a> [registration](../../internal/vm/firecracker_linux_amd64.go#L1) .

4. <a id="source-4"></a> [Local VM image preparation](vm-images.md) — recipe, verification and host cache boundaries.

5. <a id="source-5"></a> [Lima stack](lima-stack.md) — explicit upgrade, preservation and QA boundary.

6. <a id="source-6"></a> [Lima preflight](../../internal/lima/socket_paths.go#L21) — `ValidateInstancePaths`, `validateInstanceSocketPath`.
7. <a id="source-7"></a> [Lima v2.2.1 filenames](https://github.com/lima-vm/lima/blob/v2.2.1/pkg/limatype/filenames/filenames.go#L97-L105) — `LongestSock` includes OpenSSH's temporary suffix.
8. <a id="source-8"></a> [Lima v2.2.1 creation](https://github.com/lima-vm/lima/blob/v2.2.1/pkg/instance/create.go#L33-L43) — strict `UnixPathMax` bound.
9. <a id="source-9"></a> [Host lifecycle](../../cmd/yoloctl/controller_lifecycle.go#L78) — `hostControllerLifecycle`, `createControllerSpace`.
10. <a id="source-10"></a> [Import](../../cmd/yoloctl/space_archive.go#L309) — `importSpace` preflight before staging/publication.
11. <a id="source-11"></a> [Deployment](../../cmd/yoloctl/controller_deploy.go#L244-L348) — `startControllerSpaceImpl` checks paths before compatibility and disk work.
    [Boot](../../internal/vm/boot.go#L36-L109) and [host callbacks](../../cmd/yoloctl/controller_deploy.go#L406-L418) serve deployment and [retained inspection](../../cmd/yoloctl/space_upgrade_retained.go#L102-L118).
12. <a id="source-12"></a> [Adapter dispatch](../../internal/vm/vm.go#L86) — optional `ValidateInstancePaths`.
13. <a id="source-13"></a> [Lima entry points](../../internal/lima/lima.go#L41) — `Client.Create`, `Client.Start` before subprocesses.
14. <a id="source-14"></a> [Firecracker instance lookup](../../internal/firecracker/driver_linux.go#L90) — `Lookup` and the shared inventory reader.
15. <a id="source-15"></a> [Saved name](../../internal/spaceconfig/bootstrap.go#L112-L128) — `Bootstrap.Validate`.
16. <a id="source-16"></a> [Destination name](../../internal/controller/chat.go#L89-L98) — `ImportedChatRoom`.
17. <a id="source-17"></a> [Lima home inventory](../../internal/spaceconfig/lima_home.go#L95-L144) — `LimaHomesStrict` and `limaHomes`.
18. <a id="source-18"></a> [Shutdown and removal](../../internal/vm/shutdown.go#L11-L86) — `Shutdown.Stop`, `Shutdown.StopLegacy` and `Removal.Remove`.
    [Destroy](../../cmd/yoloctl/controller_lifecycle.go#L339-L356) checks [other owners](../../internal/vm/vm.go#L353-L373) before removal.
