# Linux launcher for the libkrun trial

Use this maintainer build only with disposable data on Linux amd64 or
arm64 with KVM. Shared files can be damaged. The launcher uses the
public Rust API of [libkrun 2.0.0](https://github.com/libkrun/libkrun/tree/35010041be248e17d662730b1869d249151918e2)
(Apache-2.0, see LICENSE in the archive). Keep the upstream source,
licence and Cargo.lock together. No engine library is looked up at launch.

Use a Linux GNU builder of the target architecture with Rust and Cargo
1.95.0, a native C toolchain, `patch` and the locked crates already
available offline. Run as a regular user from this directory. Set `LIBKRUN` to the
root of the local upstream checkout and `WORK` to an existing empty
directory using an absolute path. Keep both archive exclusions below.

```sh
git -C "$LIBKRUN" archive --format=tar 35010041be248e17d662730b1869d249151918e2 -- . ':!examples' ':!.claude' > "$WORK/source.tar"
bash build.sh "$WORK/source.tar" "$WORK/engine"
(cd "$WORK/engine" && sha256sum -c SHA256SUMS)
```

[build.sh](build.sh) checks the source archive and lock file, applies
[folder-server.patch](folder-server.patch), adds the binary and
[Go fixture](../../../../internal/libkrun/testdata/launch.json) to a
private copy, runs its Rust tests and those of the folder server and
builds the native launcher.
Supply the launcher and its SHA-256 with the [kernel](../kernel/README.md)
to the [guest packager](../guest/README.md). The normal host build skips
this step.

The helper records the child and writes the
[launch record](../../../../internal/libkrun/launch.go) as one LF-terminated
line on stdin. Launch schema 2 requires the boolean
`refuse_shared_file_memory` even when false. It keeps the pipe open. It supplies read-only kernel, root
and boot files on 3, 4 and 7,
locked writable data and system files on 5 and 6, then directory handles
in mount order from 8. The launcher retains these handles through exit.
Drain stdout for the console and stderr for diagnostics separately. Check
kernel output on ttyS0 for amd64 and hvc0 for arm64. Readiness comes
from the guest and controller handshake.

| Exit | Meaning |
|---|---|
| 10 or 11 | Invalid launch line or inherited file |
| 13 or 14 | Engine setup or run error, or panic |
| 20 | Helper pipe closed, failed or carried more input |
| 30 | Guest reset |
| Other | Engine status or signal. The helper must still check shutdown and release. |

## Shared folders

[The launcher](launcher.rs) uses no DAX window. The
[guest](../../../../internal/vmguest/boot_libkrun_linux.go) passes empty
VirtioFS mount options. The helper resolves the space's saved choice at
boot. With `allow` (the default), each device keeps the ordinary library
policy. With `refuse`, each uses `CachePolicy::Never`. Both writable and
read-only devices follow this choice. The folder server keeps files open
while the guest uses them, for all folders of the VM together. The
[helper](../../../../internal/libkrun/open_files.go) raises the
launcher's limit for open files as far as the hard limit (`ulimit -Hn`)
allows.

[folder-server.patch](folder-server.patch) changes the Linux server for
shared folders. In writable folders the guest's locks on files reach the
computer's files, also on a file opened only for writing. Locks on
directories and in read-only folders stay inside the VM. The entry of a new
file comes from the file just opened, and a write of up to 2 MiB and 17
bytes stays one write. Reads and writes always go to the computer's file,
with either choice, also those of aio and io_uring. With `allow` the guest
caches only what programs map. Taking or giving back a lock neither writes
out nor refreshes mapped pages.

The [kernel](../kernel/README.md) has to be built without `--plain`. It
waits for locks and keeps aio and io_uring requests from relying on an old
file size. The guest refuses to mount shared folders with another one.
Programs that wait for each other's lock wait until a signal comes. To file
watchers on the computer, a lock can look like a finished write. Any value
of KRUN_FS_TRACE in the launcher's environment turns on lines on stderr for
the start, lock calls, `flush`, `release` and writes, each with that value.
Concurrent file creation in shared folders remains unverified.

Check the mount without `dax` in the guest. On a disposable regular file
in a writable grant, expect a file-backed `MAP_SHARED` request to succeed
with `allow` or fail with `ENODEV` with `refuse`. The launcher's Rust tests
check record decoding and setup source. See the [mapping limits](../../../../docs/digests/libkrun.md#shared-folders)
before using software that stores databases in a project folder.
