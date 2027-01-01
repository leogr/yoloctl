# Preparing a Linux guest for the libkrun trial

Use one input directory per target. The guest always runs Linux on the
same architecture as its host. The default host is Linux. The packager
reads local inputs and prints the finished path. It neither downloads
media nor installs or selects an image.

Use only disposable files and a disposable project. For example, on a
Linux arm64 builder with the native build prerequisites, run these steps
from the repository root after preparing the input directory.

```sh
make build-libkrun
mkdir -p out/trial
bin/libkrun/yoloctl-libkrun-image inputs/arm64 out/trial
```

This optional target runs the existing Linux companion targets, including
their native and browser prerequisites. It builds both Linux controllers and
both static init programs. Keep the six outputs together under `bin/libkrun`.
A plain `make build` keeps the standard bundle. Prepare the
[kernel](../kernel/README.md) on Linux arm64 and the
[launcher](../engine/README.md) on the target architecture.

## Apple silicon

To select this trial on Apple silicon, use a build with the `libkrun` tag
and pass `--backend libkrun --vm-image DIR`. For offline assembly, keep
the Linux arm64 guest inputs and matching controller.
Add `"host_os": "darwin"` to `inputs.json`, use the signed arm64 Mach-O
`launcher` from the [Mac link step](../engine/README-mac.md) and supply its
**post-signing** SHA-256 from `SHA256SUMS` beside the launcher. Signing
and entitlement verification happen on the Mac. The packager checks the
supplied digest and executable format. Rebuild the guest so its recipe
and image ID include the new host and launcher. Omit `host_os` for Linux.
The first boot instructions below apply only to Linux hosts.

## Input directory

Put the following files together. Use lowercase SHA-256 from the preparation
receipts in `inputs.json`, replacing all four placeholders.

```json
{
  "arch": "arm64",
  "ubuntu_sha256": "<ubuntu.tar digest>",
  "kernel_sha256": "<kernel digest>",
  "launcher_sha256": "<launcher digest>",
  "box_images_sha256": "<box-images.tar digest>"
}
```

| File | Expected contents |
|---|---|
| `kernel` | Linux trial kernel, raw Image for `arm64` or ELF for `amd64` |
| `launcher` | Matching native trial launcher for the selected host. Its runtime libraries must be present on that host. |
| `ubuntu.tar` | Clean unbooted Ubuntu 24.04 root for that architecture with merged `/usr`, configured packages and dependencies. Include `usr/lib/os-release`, `var/lib/dpkg/status`, standard system users and CA bundle. Omit local users, credentials, host keys, mounted filesystems and runtime data. Use a plain uncompressed tar rooted at `.` with no sparse entries and regular files before their hard links. |
| `nerdctl.tgz` | `nerdctl-full` 2.4.5 archive for that Linux architecture, checked against the same digests as [Lima](../../../lima/yoloctl.yaml.tmpl) |
| `airc.tgz` | Matching [pinned Linux release](../../../../internal/aircrelease/manifest.json), including the server, client and license |
| `box-images.tar` | Uncompressed single-platform `nerdctl save` archive with named base and composed tags for the trial workload from the matching build. Include its Docker manifest, configs and layers. Use a disposable sleep-only profile without a real login. |

Install these packages in the clean Ubuntu input before making its receipt.

```text
base-files bash ca-certificates curl e2fsprogs iproute2 iptables nftables
openssh-client openssh-server socat sudo util-linux
```

## Output and first boot

Use the printed directory as `DIR` with `--backend libkrun --vm-image DIR`
on host `space create` or `space import`. Its name is the
[manifest ID](../../../../docs/digests/libkrun-image.md#assembly-and-manifest).
Keep `image.json`, `kernel`, `rootfs.ext4` and `launcher` together.
The root contains init and `/usr/local/share/yoloctl/guest-recipe.json`.
Record the source and hash of the prepared Ubuntu input. The packager
checks the supplied hash and records package versions.

The host supplies the matching controller on the private boot disk.
The kernel mounts root on `vda`. PID 1 expects data on `vdb`, disposable system
on `vdc` and boot on `vdd`. Before mounting either writable disk, PID 1 checks
both filesystem UUIDs against the launcher's `yoloctl.data_uuid` and
`yoloctl.system_uuid` boot arguments in their assigned slots.
The launcher's `yoloctl.virtiofs=1` selects ordered
`share0`, `share1` and subsequent tags. Without that argument the guest retains
the existing SSHFS path. A missing mount stops boot before readiness.
VirtioFS mounts keep `nodev`, `nosuid` and the grant's read-only flag.
The host selects [shared file memory](../engine/README.md#shared-folders)
for all grants at boot. Expect no `dax` in either mode. On a disposable
regular file in a writable grant, expect a file-backed `MAP_SHARED`
request to succeed with `allow` (default) or fail with `ENODEV` with
`refuse`. Test both the mount and the request inside the guest.

With `allow`, simultaneous edits from two systems can lose changes
silently or damage a database. With `refuse`, a SQLite WAL client can
fail on its first write or while reading an existing database.
For a disposable box that needs WAL, configure the
application to store the entire database in a writable
[native data folder](../../../../docs/digests/box-data-mounts.md).
`box destroy` deletes this folder even with `--keep-manifest`.

A fresh system can spend several minutes loading the offline archive.
`nerdctl load returned` can appear on failure. Only
`offline box images seeded` follows a successful load, a successful
`syncfs` on the containerd store and a marker write.
The same system skips the load on restart when the marker exists.
[Automatic cleanup](../../../../docs/digests/storage-gc.md) includes the
archive's image IDs among its references. Check the intended box offline
to establish whether the archive contains all required tags.
