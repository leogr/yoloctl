# Explicit libkrun images

Verification: `46756643c08eb659155d2325d70e7a7b4a9c5590` and accompanying changes.

## Assembly and manifest

[FACT] `make build-libkrun` puts the tagged host CLI, offline packager,
two Linux controllers and two Linux init binaries in `bin/libkrun`. The
packager checks the target companions and takes local inputs. Its
`inputs.json` supplies `arch`, the Ubuntu, kernel, launcher and box
archive digests and, for a Mac host, `host_os`. The recipe also records
package versions, companion hashes, AIRC and nerdctl inputs. [1](#source-1) [2](#source-2)

[FACT] The output is a directory named by the image ID. Its four files
are `image.json`, `kernel`, `rootfs.ext4` and `launcher`. The ID is the
lowercase SHA-256 of Go's compact JSON encoding of the following fields
in declaration order, without a trailing newline. The decoder requires
each exact key once and rejects trailing data. [3](#source-3) [4](#source-4)
[5](#source-5) [7](#source-7) [17](#source-17)

| Fields in order | Contract for the Linux packager |
|---|---|
| `schema`, `engine`, `recipe` | Integer 2, string `libkrun`, SHA-256 of the recipe record |
| `host_os`, `host_arch`, `guest_arch` | `linux`, then the same architecture twice, either `amd64` or `arm64`. For a Mac host `darwin`, then `arm64` twice |
| `guest_protocol`, `data_disk_grow` | Integers matching the boot protocol (4) and grow capability (1) |
| `kernel_sha256`, `rootfs_sha256`, `init_sha256`, `launcher_sha256` | Lowercase 64-digit hexadecimal SHA-256 values, as for `recipe` |

[FACT] The packager embeds init in the root. When opening media, the
host hashes the kernel, root and launcher. It validates the syntax of
the recipe and init hashes without extracting init from the filesystem.
The selected image must match the host and guest protocol. Compatible
metadata alone cannot register a driver. [2](#source-2) [3](#source-3)
[6](#source-6) [8](#source-8) [16](#source-16)

[FACT] Image schema 2 accompanies private launch schema 2. That record
requires a boolean for shared file memory. Use the original build with
schema-1 media. A stopped space with that recorded image cannot save a
new shared file memory choice. [3](#source-3) [18](#source-18) [19](#source-19)
[20](#source-20) [21](#source-21)

## Installation and replacement

[FACT] Explicit selection requires the ID as the directory basename.
Resolution uses the local `vm-images/libkrun/ID` store under the config
root. It locks the store, installs a new ID and rechecks the
installed files, including owner execute permission on the launcher.
Selecting the same ID again reuses its directory. Resume and rollback
check the saved ID on the first read. If an installed file changes or
goes missing, or its directory disappears, the error names the file or
directory to restore from the matching package.
[6](#source-6) [9](#source-9) [10](#source-10) [15](#source-15)

[FACT] Plain recreation checks the controller build and retained media.
An initialized space can request a replacement with `--vm-image DIR`.
There is no automatic libkrun image. With an update pending, the same
build uses `--update-vm-image` to resume the saved target or
`--rollback-vm-image` to select the previous compatible image. Preparation
precedes removal. A selected retry keeps the replacement VM. The
checkpoint conveys no authority to initialize the native disk.
[10](#source-10) [11](#source-11) [12](#source-12)

[FACT] The install and upgrade comparisons skip automatic libkrun
image selection. The Chat upgrade check keeps a prepared, enabled
room on the selected trial build when it finds no upgrade target. [13](#source-13) [14](#source-14)

## Sources

1. <a id="source-1"></a> [Build](../../Makefile#L64-L72) — `build-libkrun`.
2. <a id="source-2"></a> [Inputs](../../assets/vm/libkrun/guest/main.go#L92-L213) — `companions` and `assemble`, also `inputs` and `normalizeHost` at lines 29–51.
3. <a id="source-3"></a> [Manifest](../../internal/vmapi/libkrun_image.go#L13-L65) — `LibkrunImage`, `ID` and `Validate`.
4. <a id="source-4"></a> [Publication](../../assets/vm/libkrun/guest/main.go#L292-L313) — `publish`.
5. <a id="source-5"></a> [Parser](../../internal/libkrun/media.go#L35-L71) — `decodeImage`.
6. <a id="source-6"></a> [Read](../../internal/libkrun/media.go#L101-L198) — `openImageReporting` and `openImageFile`.
7. <a id="source-7"></a> [Boot contract](../../internal/vmwire/boot.go#L11) — `Protocol`.
8. <a id="source-8"></a> [Registration](../../internal/vm/libkrun.go#L1-L12) — `init`.
9. <a id="source-9"></a> [Store](../../internal/libkrun/media.go#L238-L394) — `resolveImage` and `installImage`.
10. <a id="source-10"></a> [Selection](../../internal/vm/image.go#L19-L100) — `CheckRetainedImage`, `InspectImageUpdate` and `Prepare`.
11. <a id="source-11"></a> [Replacement](../../cmd/yoloctl/space_image_update.go#L62-L127) — `replaceSpaceImage`.
12. <a id="source-12"></a> [Checkpoint](../../internal/spaceconfig/bootstrap.go#L50-L57) — `VMImageUpdate`.
13. <a id="source-13"></a> [Comparisons](../../internal/vm/image_comparison.go#L51-L90) — `InstallDifference`, `HasChatUpgradeTarget` and `UpgradeDifference`.
14. <a id="source-14"></a> [Room upgrade](../../cmd/yoloctl/space_upgrade_chat_room.go#L75-L88) — `checkSpaceUpgradeChatRoom`.
15. <a id="source-15"></a> [Config root](../../internal/layout/layout.go#L273-L279) — `VMImagesDir`.
16. <a id="source-16"></a> [Guest root](../../assets/vm/libkrun/guest/root.go#L262-L294) — `guestTree.configure`.
17. <a id="source-17"></a> [Manifest fixture](../../internal/libkrun/media_test.go#L34-L76) — `TestImageFixture` fixes the ID and checks incompatible and malformed input.
18. <a id="source-18"></a> [Launch record](../../internal/libkrun/launch.go#L22-L38) — `LaunchVersion` and the required field.
19. <a id="source-19"></a> [Launcher](../../assets/vm/libkrun/engine/launcher.rs#L22-L68) — deserialization and version check.
20. <a id="source-20"></a> [Stopped-space check](../../internal/libkrun/preflight.go#L52-L66) — `CheckSharedFileMemory`.
21. <a id="source-21"></a> [Before save](../../cmd/yoloctl/space_resources.go#L265-L312) — `changeSpaceResources`.
