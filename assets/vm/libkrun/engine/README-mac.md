# Apple silicon launcher for the libkrun trial

libkrun on a Mac needs macOS 15.3 or later. Older Macs stay with Lima.
Use this trial only with folders created for testing. Only builds with
the `libkrun` tag offer the trial. Lima stays the default.

Build a signed Apple silicon launcher for
[offline image assembly](../guest/README.md). Neither step starts the
launcher or a VM.

## Shared folders

The build applies [folder-server.patch](folder-server.patch), as on Linux,
and then [folder-server-mac.patch](folder-server-mac.patch) for the code
that only a Mac uses. Reads and writes always go to the Mac's file, with
`allow` and with `refuse`, and a write of up to 2 MiB and 17 bytes stays
one write. The entry of a new file comes from the file just opened. A file
that a program in the VM has open stays readable there after somebody on
the Mac replaces or deletes it. The [kernel](../kernel/README.md) has to be
built without `--plain`.

In writable folders the guest's locks on files reach the Mac's files. A Mac
keeps `flock` and locks on parts of a file in one list, so there the two
exclude each other, also between two VMs. Programs in one VM see them apart,
as on Linux. An exclusive lock through a file opened only for reading fails
when the file cannot be opened for writing. Locks on directories and in
read-only folders stay inside the VM.

A network folder, for example over SMB, can lack such locks. There they stay
inside the VM too. Do not use one database there from the VM and from the
Mac at the same time.

The patch brings unit tests for the Mac's code. They compile only for a
Mac, and the build here does not run them.

Run the scripts from this directory as a regular user. They work offline,
install nothing and keep caches and temporary files inside each build's
fresh output directory. Use absolute paths to override the defaults.
If a build stops, keep its output for diagnosis and choose a new directory
for the next build.

## Build the static library on Linux

Use a GNU/Linux builder with a C toolchain. Stage these inputs in
`$HOME/yoloctl-libkrun-mac` or another private directory.

- `source.tar` from the [pinned git archive command](README.md).
- `vendor/` for that archive's `Cargo.lock`. Set `INPUT` to the input
  directory. With the locked crates already cached, run
  `cargo vendor --locked --offline "$INPUT/vendor"` from a clean
  extraction of the archive.
- `rust/` containing Rust 1.95.0 with `bin/cargo`, `bin/rustc` and standard
  libraries for the builder and `aarch64-apple-darwin`.

[build-mac.sh](build-mac.sh) checks the source and lock digests, applies
both patches, builds the static library with block devices and prints the
SHA-256 of the manifest. With the defaults, run `bash build-mac.sh` and keep the digest
separately. The output is `archive/` inside the input directory.

## Link and sign on the Mac

Only Apple's Command Line Tools are needed on the Mac. Check the selected
directory with `xcode-select -p`. Copy `libkrun.a`, `native-libs`,
`hvf-entitlements.plist` and `SHA256SUMS` from the Linux output to
`$HOME/yoloctl-libkrun-mac/archive` on the Mac. Set `MANIFEST_SHA256`
to the digest printed on Linux. Run this one command.

```sh
bash link-mac.sh "$MANIFEST_SHA256"
```

[link-mac.sh](link-mac.sh) checks the manifest and all three inputs,
links once and applies an ad hoc signature. It verifies the signature
and compares the signed entitlements against the hypervisor-only plist.
Use `linked/launcher` and its **post-signing** digest in `linked/SHA256SUMS`,
both under the archive directory.

For separate input and output directories, use these forms on the
respective machines. Supply an existing parent for each new directory.

```sh
# Linux
bash build-mac.sh "$INPUT" "$NEW_ARCHIVE"
# Mac
bash link-mac.sh "$ARCHIVE" "$MANIFEST_SHA256" "$NEW_OUTPUT"
```
