# Linux 7.4 guest for the libkrun trial

Use the pinned Linux 7.4 archive and one microVM seed configuration
per architecture from [inputs.json](inputs.json). The seed comes from
Firecracker v1.17.0. The independent settings in [build.py](build.py)
enable VirtioFS, 4 KiB guest pages on Arm, the guest network and audit
facilities. No Firecracker image or boot recipe changes.

This offline maintainer step uses an unprivileged Linux arm64 builder,
Python 3.11 or later, GCC 13.3.0, binutils 2.42, pahole 1.25, make, flex,
bison, bc, patch, Perl, tar, xz, libelf and OpenSSL development headers.
Put the native aarch64-linux-gnu tools and x86_64-linux-gnu cross tools
on PATH as applicable. Both targets use the `linux/arm64` entry under `tools` in
[inputs.json](inputs.json). The recipe checks the target-prefixed GCC,
linker and objcopy and the builder's pahole before extraction. It checks
the executable bytes behind a linker alias. The amd64 cross packages
and common tools are listed in [kernel-tools.json](../../firecracker/kernel-tools.json).
Build the amd64 kernel here with the cross tools. Build its
[launcher](../engine/README.md) on Linux amd64.

Set INPUTS to the directory containing the three downloads under their URL
basenames and WORK to an existing absolute folder. Use a new output
directory per build. From this directory run the following separately.

```sh
python3 -B test_build.py
python3 -B build.py arm64 "$INPUTS/linux-7.4.tar.xz" "$INPUTS/microvm-kernel-ci-aarch64-6.18.config" "$WORK/arm64"
python3 -B build.py amd64 "$INPUTS/linux-7.4.tar.xz" "$INPUTS/microvm-kernel-ci-x86_64-6.18.config" "$WORK/amd64"
```

Each output keeps the source, object directory, resolved kernel.config and
SHA256SUMS. The file named kernel is a raw Image on arm64 and a stripped
ELF on amd64. Record its own SHA-256 with the matching native launcher.
Verify each result from its output directory with `sha256sum -c SHA256SUMS`.
The recipe checks BTF in the arm64 build's `vmlinux` or the stripped
amd64 ELF. Those checks leave boot, audit operation and device discovery
unverified. Guest DAX support can remain compiled in. The launcher
allocates no DAX window and init passes no `dax` mount option.

By default the build applies [fuse.patch](fuse.patch) to `fs/fuse`, for waiting
locks and asynchronous requests in shared folders, and names the kernel
`7.4.0-folder-locks`. The [engine](../engine/README.md) needs it. The guest
refuses to mount shared folders with any other kernel. For comparisons,
`--plain` leaves the patch out and names the kernel `7.4.0`.

Linux is GPL-2.0-only with the Linux syscall exception. Retain the source
archive, COPYING, LICENSES, `fuse.patch`, configuration and build instructions with
the kernel when preparing redistribution.

Use the result only with the matching [guest image](../guest/README.md)
and disposable data. Verify the actual kernel and configuration hashes
for the image being evaluated.
