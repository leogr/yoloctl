# VM image preparation and replacement

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; OpenShell retirement `1d265df3` and accompanying changes; grow capability `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; audit kernel `580ea0471331b097af890ea5d69502b9d1468f03` and accompanying changes; init build ID `6fa0a8ced0566ecd2f18066a0fe3a442946b632b` and accompanying changes; re-read cited sources when changing behavior. OpenShell probe drainage re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes; downloads following the caller verified on `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes; inspect record layout verified on `a95644f7856d929890704d80f6652933cad1ff4e` and accompanying changes
Boot compatibility probes checked at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.
Lifecycle anchors re-checked at `ae8cc5a2` and accompanying changes. Make anchors for the coordinated build and init link re-checked at `9817080f121bde8e0154e9e8ca6f0e1c5a0f2de8` and accompanying changes.

Guest kernel and container stack verified on `fcd4a112bc26c8316d9ecf9c0e216a5fee9c0f22`
and accompanying changes. Init dependency boundary verified on `9932541254f4cde3b3e82b0d5537f28cba179ce7`
and accompanying changes.
Image inspection, replacement and compatibility checked at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.
Trial image selection checked at `46756643c08eb659155d2325d70e7a7b4a9c5590` and accompanying changes.

[FACT] The [libkrun image contract](libkrun-image.md) requires an
explicit local directory to begin an image replacement. Only a pending
update supplies a target for `--update-vm-image`. The automatic recipe,
cache and artifact stamps below describe Firecracker. [40](#source-40)

## Firecracker media

[FACT] Firecracker create/import and explicit image updates resolve immutable
media under config-root `vm-images/firecracker`. Automatic selection hashes the
recipe version, guest protocol, linked init SHA256, kernel metadata/config,
package/runtime pins, the AIRC archive URL and checksum, and optional release URL/checksum. A valid matching cache
entry needs no build tools or network. Otherwise native Go assembly prepares it
locally. Explicit `--vm-image DIR` verifies/installs that image without replacing
the recipe default. Existing spaces retain their recorded image path.
Images from recipe 3 record `data_disk_grow: 1`, the pre-mount data disk grow
of their init, and assembly requires `e2fsck` and `resize2fs`; older images
must be updated before a [data disk grow](data-disk-grow.md).
[1](#source-1) [2](#source-2) [25](#source-25)

[FACT] The CLI bundle includes Linux controller companions and a static Linux
amd64 init. Preparation verifies the init ELF and linked SHA256 and unpacks the
embedded checksum-pinned kernel. Normal host builds disable cgo. Image assembly,
sparse disk creation and SSH transport require no host Python, compiler,
filesystem utilities or SSH executable; Lima has separate prerequisites.
Changing image assembly logic without changing its inputs/init requires bumping
`imageRecipeVersion`. [2](#source-2) [3](#source-3) [4](#source-4) [15](#source-15)
The init is linked without a Go build ID, which hashes every input of its
packages, including box-only assets it never uses; its SHA256 therefore follows
the linked program. [29](#source-29)
A package the init loads but never calls can still change those bytes: the
line table records which package supplied a shared generated function, such as
the equality function of a struct layout. `internal/container` therefore keeps
the bind part of an inspected mount as its own `inspectBind` type, so tmpfs
observation left the init byte-identical. [39](#source-39)

[FACT] Ubuntu squashfs, Debian archives and runtime archives are decoded in Go.
Links remain in a virtual tree; guest ELF dependencies are checked before ext4
creation. The image contains init, containerd/nerdctl/BuildKit, OpenShell and
transport tools, with root ownership and sudo's setuid mode, plus a CA store
regenerated from a pinned package. It contains no account/project data,
per-space SSH identity or deployed controller.
[4](#source-4) [5](#source-5) [24](#source-24)

[FACT] The local Go assembler selects the pinned amd64 AIRC daemon, client
and license from the same release manifest the box feature uses. The manifest
lives in a shared package, separate from the feature registry. The dependency
test fails if the registry re-enters the Linux amd64 init build.
[36](#source-36) [37](#source-37)

[FACT] Image metadata records schema, architecture, guest protocol and hashes of
kernel, rootfs and Firecracker. Four regular no-follow files are verified and
atomically installed under their manifest identity, preserving sparse regions,
before publishing an automatic default. Reused verification requires matching
manifest and file identities/size/timestamps. Stable cancellable locks serialize
installation and cached downloads; failed preparation cannot select partial
media. Pinned input and VM image release downloads follow their caller: dial
and TLS setup have no limit of their own, so the command's deadline or Ctrl+C
ends a slow handshake. The inputs of one preparation share their connections
to a host, so a slow handshake is paid once; each download keeps its
15-minute bound. A failed input download names its link and the next step: a
retry, or a yoloctl update when the server no longer has the file. [35](#source-35) Build inputs/logs live under cache-root `vm-build/firecracker`, separate
from installed media. Existing preparation logs retain a 1 MiB current generation
and one previous generation; no new stored composed-image log is added. Host grants reject these managed paths.
[1](#source-1) [4](#source-4) [6](#source-6) [7](#source-7)

[FACT] Ordinary starts also require the artifact stamps recorded at VM creation
(inode, size, mode, modification/change times); a changed host device number
alone, as after a reboot or remount renumbers the filesystem, is accepted
(`sameArtifactFile`). Restoring identical bytes under new inodes still
invalidates those stamps. Explicit recreation with
`--vm-image` pointing to the recorded image directory rechecks its checksums
before teardown; mismatched bytes are rejected. [6](#source-6) [8](#source-8)
[11](#source-11)

[FACT] Plain `space recreate` preserves the selected media;
`space start --update-controller` changes only the controller bundle.
`space recreate --update-vm-image` selects this build's image and controller;
`--vm-image DIR` explicitly replaces them using verified media. Both discard the
disposable VM runtime, retaining the existing native disk/UUID and declarations;
boxes need explicit starts. `InspectImageUpdate` selects the source without
installing it. `Prepare` verifies it before teardown and refuses a different
target on retry. Every recreation that deletes a VM, plain ones too, first
[looks at the shared folders](folder-mounts.md) and asks about missing ones. On
Firecracker it then opens each as the new VM's helper will. If a folder stays
missing or can't be opened, the command ends and the old VM stays. A host-locked,
fsynced bootstrap checkpoint records previous/target image, build and phase.
`prepared` retries termination-proof deletion. A `selected` retry skips the
pre-removal folder check and deletion. Boot still checks the folders. [8](#source-8) [9](#source-9)

[FACT] A pending update blocks ordinary host controller commands, mount changes
and ordinary starts. Retry `space recreate --update-vm-image` with the same build.
`--rollback-vm-image` instead recreates using the checkpoint's previous image,
only if compatible with that build. It is not an account/declaration snapshot
rollback. After success there is no pending rollback record; an explicit
`--vm-image` replacement can select other compatible retained media. Interrupted
updates never grant disk-format authority. An inactive/failed controller permits
deployment recovery; an active or unproven controller requires a successful
drain. [8](#source-8) [9](#source-9) [10](#source-10) [16](#source-16)

[FACT] Tests cover changed recipes, cache reuse, cancellation, unsafe archives,
preparation failures, checkpoint publication failures, selected image identity,
share inspection and retry ordering.
The live lifecycle smoke adds an invalid-image preflight, image replacement and
native-byte/UUID retention. It selects this build's recipe (preparing it if absent)
unless `SMOKE_UPDATE_VM_IMAGE` supplies an explicit compatible bundle. Injected failures
are not VM crash testing. Packaging supports explicit four-member tar.gz bundles;
there is no unified OCI resolver/publisher. [11](#source-11) [12](#source-12)
[13](#source-13) [14](#source-14) [17](#source-17)

[FACT] The bundled kernel is upstream Linux 7.3.6, checksum-pinned with its
complete configuration and compiler provenance. The maintainer recipe adapts
Firecracker's 6.18 configuration with `olddefconfig`, enables pressure telemetry,
checks confinement/resource requirements and fixes build metadata. The audit
update adds BPF JIT, built-in BTF from DWARF4 and probe tracing options with
GCC 13.3.0/pahole 1.25. Packaging strips standalone DWARF after BTF encoding;
`--reproduce` compares two object-directory builds. Build-tool pins and actual
compiler/linker/pahole identities accompany the recipe/output. These checks
do not prove a live modern-eBPF load. It requires
built-in `VIRTUALIZATION`, `KVM`, `KVM_INTEL` and `KVM_AMD`, so nested KVM needs
no guest module tree; `KVM_INTEL` selects `X86_FRED`. Qualification
checks the kernel bundled in the tree against the recipe and selects no image,
so the CLI under test assembles every image of the gate with its embedded
kernel. It fails unless the image the space records holds the checked kernel,
and probes Landlock, cgroups and pressure telemetry. The reported AMD
nested boot used the previous 7.2.11 kernel. Build and recipe checks alone do
not establish runtime results on 7.3.6.
[18](#source-18) [19](#source-19) [20](#source-20) [21](#source-21) [22](#source-22) [23](#source-23)

[FACT] The Firecracker userspace selects the official amd64 nerdctl-full
2.4.5 archive (containerd 2.4.4). Assembly omits its `buildg` debugger. The
kernel provenance and archive pins change the default recipe identity, so
older default media is not selected for new preparations. Existing spaces
adopt the new media through explicit image replacement.
[2](#source-2) [33](#source-33) [34](#source-34)

[FACT] The OpenShell upgrade removes the `openshell.tgz` input and the retired
`/opt/openshell` paths from newly assembled Firecracker images only and bumps
`imageRecipeVersion` from 3 to 4; existing images, VM files and data are not
rewritten. Lima provisioning no longer downloads `/opt/openshell` or the old
shared policy file. [26](#source-26)

[FACT] Recipe 5 removes Python from newly assembled Firecracker images, right
after the pinned packages are unpacked: every path whose
name contains `python` or ends in `.py`, and ten other Python programs of the
base with their four links. Nothing is added or changed, and yoloctl's own files
come after the cut. Existing images are not rewritten; a space adopts the new
one through `space recreate NAME --update-vm-image`. [38](#source-38)

[FACT] Before draining or replacing a Firecracker controller, `space start`
reads the running init's OpenShell capability (a stopped VM is booted to read
it, without updating media or touching boxes); an old image is refused with
the exact `space recreate NAME --update-vm-image` instruction, while a
transport failure stays "unavailable", never a false "old" verdict. Image
replacement remains that explicit operation. [27](#source-27)

[FACT] Lima provisioning now installs the distribution's nftables package with
its own dependencies (not a pinned version), readiness requires the `nft`
executable, and provisioning leaves a version-2 system-provision marker (a
broken version-1 marker is rejected); host commands that would mutate runtime
check that marker from the local Lima configuration before preparing the VM,
controller or box and before sending any request. A
typed mismatch offers an explicit yes/no VM recreation in an interactive
session (the approved host lifecycle recreates, then the unsent operation runs
once); scripts receive the exact `space recreate NAME` instruction and no
mutation. An explicit Lima recreate selects the current build, so no
`--update-controller` loop follows. [28](#source-28)

[FACT] The Lima template adds the guest hostname to `/etc/hosts` at boot if
no whole name or alias already matches it case-insensitively. Existing VMs
adopt the provision change through explicit recreation. [30](#source-30) [31](#source-31)

[FACT] Both OpenShell VM checks use the calling command's context. A deadline
error includes the guest command and quoted stderr. The capture retains the
first 512 bytes and indicates empty or truncated output. Both checks send
discarded stdout directly to the null device. After child exit, inherited
stderr has a two-minute drain fail-safe. Caller cancellation ends the drain
earlier. [32](#source-32)
When SSH can't reach a Lima VM (exit 255), the error names `space stop` and
`space start` instead of the check, or during an upgrade `space stop` and
`space upgrade`. [32](#source-32)

## Sources

1. <a id="source-1"></a> [Installer](../../internal/firecracker/images_linux.go#L32) — `ResolveImage`, `resolveImage`, `copyImageFile`, `copySparse`.
2. <a id="source-2"></a> [Recipe identity](../../internal/firecracker/recipe_linux.go#L24) — `defaultRecipe`, inputs/version.
3. <a id="source-3"></a> [Init verification](../../internal/guestbinary/binary.go#L24) — `ResolveInit`.
4. <a id="source-4"></a> [Preparation](../../internal/firecracker/prepare_linux.go#L23) — `imageLock`, `prepareLocalImage`.
5. <a id="source-5"></a> [Native assembly](../../internal/firecracker/assemble_linux.go#L666) — `assembleLocalImage`: virtual tree, ELF checks and ext4.
6. <a id="source-6"></a> [Media verification](../../internal/firecracker/config.go#L139) — `VerifyImage`, `unchangedImage`.
7. <a id="source-7"></a> [Grant checks](../../cmd/yoloctl/space_lifecycle.go#L31-L83) — `rejectManagedHostPath`, `rejectSpaceHostPath`.
   [Managed roots](../../internal/vm/storage.go#L98-L121).
8. <a id="source-8"></a> [Image transaction](../../cmd/yoloctl/space_image_update.go#L16-L128) — `recreateSpaceImage`, `replaceSpaceImage` and `requireReplacementMounts`.
   [Image and share checks](../../internal/vm/image.go#L18-L158) — `CheckImageUpdate`, `InspectImageUpdate`, `ImageChange.Prepare` and `CheckBootFolders`. [Boot](../../internal/vm/boot.go#L93-L109) rechecks shared folders in `bootConfigured`.
9. <a id="source-9"></a> [Lifecycle routing](../../cmd/yoloctl/controller_lifecycle.go#L30) — flags, host lock, dispatch.
10. <a id="source-10"></a> [Checkpoint](../../internal/spaceconfig/bootstrap.go#L52) — `VMImageUpdate`, `Validate`, `Save`.
11. <a id="source-11"></a> [Installer tests](../../internal/firecracker/images_linux_test.go#L44) — lazy install, failure/retry, cancellation, restored-file verification, identity, archives.
12. <a id="source-12"></a> [Update tests](../../cmd/yoloctl/space_image_update_test.go#L47-L260) — publication, teardown, recovery and selected image identity.
    [Inspection test](../../cmd/yoloctl/space_image_inspect_test.go#L18-L87) — `TestInspectImageAndBootFolders`.
13. <a id="source-13"></a> [Lifecycle smoke](../../scripts/smoke/space-lifecycle.sh#L114) — rejected image, replacement and retained native bytes.
14. <a id="source-14"></a> [Packaging](../../scripts/vm/firecracker/package.py#L1) — `package`.
15. <a id="source-15"></a> [Coordinated build](../../Makefile#L29-L152) — host, Linux companions, init hash linkage and cgo settings.
16. <a id="source-16"></a> [Deployment admission](../../cmd/yoloctl/controller_deploy.go#L182-L191) — pending-image gate, drain/state proof and start.
17. <a id="source-17"></a> [Recipe tests](../../internal/firecracker/recipe_linux_test.go#L16) — all inputs, default isolation and retained media.
18. <a id="source-18"></a> [Linux 7 recipe and gate](../../scripts/vm/firecracker/linux7.py#L50-L92) — `check_recipe`, `verify_bundled` at L65, `kernel`, `smoke` at L78 with no image selector and the checked digest; two object-directory builds via `--reproduce`; the guard in scripts/smoke/linux7.sh L6-L10 and its comparison at L26 through `smoke_expect_image_kernel` (common.sh L219, the image in the space's `vm.image`, decoded by scripts/smoke/space-image.go with yaml.v3), with `test_live_gate_refuses_a_space_that_boots_another_kernel` for a plain and a quoted path; verified at `fec8b391` and accompanying changes, the decoder at `76cd46c0` and accompanying changes.
19. <a id="source-19"></a> [Runtime probe](../../scripts/smoke/linux7.sh#L28) — Landlock, controllers and telemetry before the full gate.
20. <a id="source-20"></a> [Per-phase kernel check](../../scripts/smoke/common.sh#L220-L239) — `smoke_ensure_space`.
21. <a id="source-21"></a> [Bundled recipe](../../assets/vm/firecracker/inputs.py#L23) — `REQUIRED`, `KERNEL_EXTRAS`, `kernel`, `publish_kernel`; exact qualified tool packages in kernel-tools.json.
22. <a id="source-22"></a> [Bundled provenance](../../assets/vm/firecracker/kernel.json#L1) — source, configuration and compiler identities.
23. <a id="source-23"></a> [Effective configuration](../../assets/vm/firecracker/kernel.config#L718-L725) — built-in KVM/Intel/AMD; `X86_FRED` at L371.
24. <a id="source-24"></a> [CA trust stores](trust-stores.md) — package pin and store regeneration.
25. <a id="source-25"></a> [Grow capability](../../internal/firecracker/config.go#L28-L43) — `Image.DataDiskGrow`, `DataDiskGrowVersion`; `verifyRuntime` in assemble_linux.go; `imageRecipeVersion` in recipe_linux.go.
26. <a id="source-26"></a> [Retired inputs](../../internal/firecracker/recipe_linux.go#L21) — `imageRecipeVersion`, 4 from this change and 5 since the Python cut; retired paths in assemble_linux.go; `assets/vm/firecracker/pins.json` without `openshell.tgz`; Lima template without the download/Rego sections (retirement tree `3cc5e841`).
27. <a id="source-27"></a> [Deployment](../../cmd/yoloctl/controller_deploy.go#L253-L356) — `startControllerSpaceImpl` uses
    [the CLI remedies](../../cmd/yoloctl/space_openshell_image.go#L10-L27) and [the guest checks](../../internal/vm/openshell_probe.go#L29-L69).
28. <a id="source-28"></a> [Compatibility](../../cmd/yoloctl/space_vm_compatibility.go#L21-L138) — `checkRunningSpaceVMCompatibility` and `offerSpaceVMRecreate`.
    [RecreateArgs and CheckCommandImage](../../internal/vm/compatibility.go#L12-L46) select the image flag and gate the guest check. [TestCheckCommandImage](../../internal/vm/compatibility_test.go#L12-L40) records lookup and check order. [Lima provisioning](../../internal/lima/openshell_compatibility.go#L31-L63) checks the template marker.
29. <a id="source-29"></a> [Init link](../../Makefile#L148-L153) — `build-vm-init` with `-buildid=`; `TestBoxOnlyAssetEditKeepsVMImageIdentity` in `internal/firecracker/init_identity_linux_test.go`.
30. <a id="source-30"></a> [Lima hostname provisioning](../../assets/lima/yoloctl.yaml.tmpl#L49-L74) — `add_local_hostname`.
31. <a id="source-31"></a> [Retained Lima configuration](../../internal/lima/lima.go#L171-L202) — `SetInstanceMounts` preserves provisioning.
32. <a id="source-32"></a> [OpenShell check context and diagnostics](../../internal/vm/openshell_probe.go#L64-L157) — both guest invocations, context errors and bounded stderr.
33. <a id="source-33"></a> [VM pins](../../assets/vm/firecracker/pins.json#L10-L13) — `nerdctl.tgz` URL and digest.
34. <a id="source-34"></a> [Assembly](../../internal/firecracker/assemble_linux.go#L732) — remaps the archive without `bin/buildg`.
35. <a id="source-35"></a> [Image downloads](../../internal/firecracker/download_linux.go#L1) — `imageDownloadClient` used by `fetchImageInput` (assemble_linux.go) and the VM image release download (images_linux.go); `internal/callerhttp` `Shared`, `Dial`; tests `download_linux_test.go`, `download_sites_linux_test.go`, and `callerhttp/transport_test.go` for the one-request and shared transports.
36. <a id="source-36"></a> [AIRC archive](../../internal/firecracker/airc_linux.go#L20) — the shared `internal/aircrelease` pin and selected guest files.
37. <a id="source-37"></a> [Init dependencies](../../internal/firecracker/init_identity_linux_test.go#L18-L29) — `TestVMInitDoesNotDependOnFeatures`.
38. <a id="source-38"></a> [Python cut](../../internal/firecracker/assemble_linux.go#L92-L112) — `dropPython` and its call after the package loop in `assembleLocalImage` (L720); `imageRecipeVersion` 5 in recipe_linux.go; `TestAssemblyDropsPython`; verified at `fec8b391` and accompanying changes.
39. <a id="source-39"></a> [Inspect record](../../internal/container/container.go#L759-L794) — `inspectBind` embedded in `inspectEntry.Mounts`; init SHA256 `ed6c0b713fcfebee69f739c67e48a163e9acdc4ae25f5c9c93fdf3f1640681d7` on `a95644f7856d929890704d80f6652933cad1ff4e` and with the accompanying changes, built with the Makefile `build-vm-init` flags.
40. <a id="source-40"></a> [Trial selection](../../internal/vm/image.go#L57-L87) — `InspectImageUpdate`.
