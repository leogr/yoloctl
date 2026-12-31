# VM adapters

Verification: `4bc09137374e91d374ba6454cd8cef3d3da44240` and accompanying changes (installer consent removal); other facts at `1d265df3cfae49026ec4202fe88e9cce83ad1ca9`; re-read cited sources when changing behavior.
Lifecycle anchors re-checked at `ae8cc5a2` and accompanying changes.
VM and workload selection, legacy settings, boot, connection, guest DNS, probe budgets, shutdown and removal verified at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.
Trial name recovery verified at `46756643c08eb659155d2325d70e7a7b4a9c5590` and accompanying changes.

The saved nested virtualization preference is in
[nested virtualization](nested-virtualization.md); the Firecracker helper,
transport, boot wait and disks are in [Firecracker host runtime](firecracker-runtime.md),
its guest, build service and units in [Firecracker guest](firecracker-guest.md).
Trial selection checked at `46756643c08eb659155d2325d70e7a7b4a9c5590` and accompanying changes.

[FACT] `internal/vmapi.Driver` separates VM lifecycle, owned disks, shell/copy
transport, process termination proof and the fixed controller service from
controller operations. `vmapi.KnownBackend` recognizes the explicit names
`lima` and `firecracker` in every build and `libkrun` with the trial tag.
The bootstrap also recognizes saved libkrun owners without the tag.
An omitted name means legacy Lima. Chat import requires an explicit
known name. [1](#source-1) [15](#source-15) [16](#source-16) [23](#source-23)

[FACT] The host reads service selection from the saved bootstrap even when
this build lacks the driver. Workload cgroup selection requires the runnable
driver. Missing and legacy records select systemd. In the guest both callers
use the verified native context. [22](#source-22)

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

[FACT] `vm.Connect` selects the saved driver for each command. A guest tool
can run before controller deployment or after drain. A controller request
opens a separate bridge and still needs a matching handshake. Service
control and interactive shells keep their distinct driver methods. The short probe budget is ten seconds. An installation
probe for hashes or loader checks has two minutes. [19](#source-19)

[FACT] The controller installs the resolver source with its verified guest
context. Schema 1 encodes only two combinations. `microvm` supplies
`192.168.127.1`. An empty service manager or `systemd` selects verified
guest files. OpenShell reads the selected source at planning and again before
namespace activation. A changed resolver list fails the recheck. The fixed
address needs no resolver file. [21](#source-21)

[FACT] The adapter renders the older declaration before checking the
selected driver for creation. It builds the shell command with the saved
home and returns the two display paths from the observed directory.
Runtime recovery checks for conflicting metadata before using an old
home without a bootstrap. A retained libkrun instance blocks Lima fallback
and reuse of that name by another driver even in builds without the trial.
[2](#source-2) [20](#source-20)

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

1. <a id="source-1"></a> [VM boundary](../../internal/vmapi/driver.go#L8-L61) — `KnownBackend` and `Driver`.
2. <a id="source-2"></a> [Linked choices](../../internal/vm/vm.go#L45-L89) — `BackendNames`, `DefaultBackend` and `Driver`.
   [Saved selection](../../internal/vm/vm.go#L134-L152) — `ForSpace`. [Host lookup](../../internal/vm/vm.go#L431-L518) — `Lookup`, `LookupBackend` and `lookup`.

3. <a id="source-3"></a> [registration](../../internal/vm/firecracker_linux_amd64.go#L1) .

4. <a id="source-4"></a> [Local VM image preparation](vm-images.md) — recipe, verification and host cache boundaries.

5. <a id="source-5"></a> [Lima stack](lima-stack.md) — explicit upgrade, preservation and QA boundary.

6. <a id="source-6"></a> [Lima preflight](../../internal/lima/socket_paths.go#L21) — `ValidateInstancePaths`, `validateInstanceSocketPath`.
7. <a id="source-7"></a> [Lima v2.2.1 filenames](https://github.com/lima-vm/lima/blob/v2.2.1/pkg/limatype/filenames/filenames.go#L97-L105) — `LongestSock` includes OpenSSH's temporary suffix.
8. <a id="source-8"></a> [Lima v2.2.1 creation](https://github.com/lima-vm/lima/blob/v2.2.1/pkg/instance/create.go#L33-L43) — strict `UnixPathMax` bound.
9. <a id="source-9"></a> [Host lifecycle](../../cmd/yoloctl/controller_lifecycle.go#L77) — `hostControllerLifecycle`, `createControllerSpace`.
10. <a id="source-10"></a> [Import](../../cmd/yoloctl/space_archive.go#L308) — `importSpace` preflight before staging/publication.
11. <a id="source-11"></a> [Deployment](../../cmd/yoloctl/controller_deploy.go#L253-L356) — `startControllerSpaceImpl` checks paths before compatibility and disk work.
    [Boot](../../internal/vm/boot.go#L36-L109) and [host callbacks](../../cmd/yoloctl/controller_deploy.go#L403-L415) serve deployment and [retained inspection](../../cmd/yoloctl/space_upgrade_retained.go#L103-L119).
12. <a id="source-12"></a> [Adapter dispatch](../../internal/vm/vm.go#L94) — optional `ValidateInstancePaths`.
13. <a id="source-13"></a> [Lima entry points](../../internal/lima/lima.go#L41) — `Client.Create`, `Client.Start` before subprocesses.
14. <a id="source-14"></a> [Firecracker instance lookup](../../internal/firecracker/driver_linux.go#L90) — `Lookup` and the shared inventory reader.
15. <a id="source-15"></a> [Saved name](../../internal/spaceconfig/bootstrap.go#L133-L149) — `Bootstrap.Validate`.
16. <a id="source-16"></a> [Destination name](../../internal/controller/chat.go#L89-L98) — `ImportedChatRoom`.
17. <a id="source-17"></a> [Lima home inventory](../../internal/spaceconfig/lima_home.go#L95-L144) — `LimaHomesStrict` and `limaHomes`.
18. <a id="source-18"></a> [Shutdown and removal](../../internal/vm/shutdown.go#L11-L86) — `Shutdown.Stop`, `Shutdown.StopLegacy` and `Removal.Remove`.
    [Destroy](../../cmd/yoloctl/controller_lifecycle.go#L337-L353) checks [other owners](../../internal/vm/vm.go#L353-L366) before removal.
19. <a id="source-19"></a> [Guest connection](../../internal/vm/connect.go#L10-L55) — `Connect`, `GuestTool`, `Controller`, `ControllerService` and `InteractiveShell`.
    [The host](../../cmd/yoloctl/controller_deploy.go#L74-L116) supplies the handshake and mirror. [Older drain](../../cmd/yoloctl/controller_deploy.go#L615-L629) opens its own bridge. [Probe budgets](../../internal/vmapi/probe.go#L5-L13) — `GuestProbeTimeout` and `BinaryInstallProbeTimeout`.
20. <a id="source-20"></a> [Legacy settings and shell](../../internal/vm/compat.go#L59-L113) — `PrepareLegacy`, `LegacyMachine.Create`, `LegacyInstanceFiles`, `LegacyOrphanCommand` and `LegacyShell`.
    [Runtime recovery](../../internal/vm/runtime_target.go#L14-L96) — `RequireRuntimeTarget` and `checkRetainedTrial`. [Shell arguments](../../cmd/yoloctl/space_test.go#L197-L237).
21. <a id="source-21"></a> [Native selection](../../internal/spaceenv/context.go#L106-L124) — `Configure` after validation.
    [Resolver source](../../internal/spaceenv/context.go#L50-L86) and [cases](../../internal/spaceenv/context_test.go#L87-L156).
    [Verified inputs](../../internal/openshell/resolvers_linux.go#L23-L83) supply [planning](../../internal/openshell/network_plan_linux.go#L137-L147) and the [recheck](../../internal/openshell/namespace_pin_linux.go#L203-L218).
    [Changed input test](../../internal/openshell/namespace_pin_linux_test.go#L179-L205).
22. <a id="source-22"></a> [Host choices](../../internal/vm/guest_settings.go#L10-L31) — `WorkloadSystemd` and `ServicesUseVMInit`.
    [Workload caller](../../internal/container/container.go#L519-L527), [service caller](../../internal/vmservice/service.go#L74-L79) and [selection tests](../../internal/vm/selection_test.go#L105-L203).
23. <a id="source-23"></a> [Linux trial selection and saved spaces](libkrun.md).
