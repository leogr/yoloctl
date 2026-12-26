# Host recovery of box files

Verification: `ee88de4d528a26a107e3f38384423565b8d773fe` and accompanying changes; re-read cited symbols when changing behavior.
Linux publication diagnostic verified on `f357061bf0f425f6d0a007d6fb31f575f038c827` and accompanying changes.
nerdctl export behavior re-read at `fcd4a112` and accompanying changes.
Updated worker and controller anchors checked at `eb2f9469` and accompanying changes.
Staging location and group inheritance checked at `5e00f928a404` and accompanying changes.

[FACT] Host-only `box cp BOX:PATH DEST|- [--space SPACE] [--overwrite]`
exports a retained running or stopped container without starting, stopping,
reconciling or recreating it. The space and matching controller must already
run. Missing declarations, containers or required ownership evidence refuse.
`box copy` remains settings-only. Source names complete as `BOX:`; the destination
uses host file completion. [1](#source-1) [2](#source-2)

[FACT] The public command stays local; the typed `box.files.export` read has
no operator grant. Both the frontend and server refuse box/operator callers,
even with explicit `--space`. Only box/source metadata crosses the RPC; the
host destination and overwrite policy do not. The private `source_bytes`
field carries the original path bytes as base64. The host before encoding
and the worker after decoding require a nonempty, NUL-free path of at most
4,096 bytes. Selection checks full CID,
name/space/kind labels and explicit runtime state. Native records retain
no-follow/owner/mode checks, current/generation byte equality, disk/box/
incarnation and actual binds, without current helper protocol, launcher or
readiness admission. Immediately before export the same CID is re-inspected
and verified; it alone goes to the producer. Removal fails rather than adopting
a replacement by name. No lifecycle mutation lock spans the stream. [1](#source-1)
[2](#source-2) [3](#source-3) [8](#source-8) [9](#source-9) [10](#source-10)

[FACT] The VM runs rootful `nerdctl cp -- CID:PATH -`, with argv preserved,
stdout streamed unchanged and actual producer/transport failure returned. tar's
status 1, files that changed while it read them, is no failure: the archive is
complete and tar's own line names the file. Pinned
nerdctl resolves relative source paths from container root, follows selected
container-side links/mount mappings, and can mount a stopped snapshot. It passes the tar source directory with
`-C`. An explicit bound path can select its existing VM source, for a host folder
the one that yoloctl [opened for this copy](folder-mounts.md); recursively exporting a
snapshot ancestor does not collect every nested bind. No credential, account
or infrastructure path denylist is applied. Running files are best-effort live
reads, not a consistent snapshot. [4](#source-4) [5](#source-5) [11](#source-11)

[FACT] An existing host directory receives the archive's selected basename;
a directory copied to a missing DEST becomes DEST. A DEST written with a final
`/` or `/.` must be an existing directory: a missing one or a regular file
refuses, also with `--overwrite` (`expandCopyDestination`). Source `.` or a final `/.` component (including a trailing slash) merges its
contents. Filesystem extraction opens the existing destination parent before
receiving and holds its directory authority. It tries to create a private
staging folder beside DEST. If that first mkdir fails because the parent
denies writes or is on a read-only filesystem, an existing destination
directory becomes the staging parent. Creation and cleanup use its held
descriptor. An open or identity failure ends the copy. When staging inside
DEST, a top-level archive name that matches the staging folder under host
filesystem rules stops the copy before publication, even with `--overwrite`.
Every tar entry and successful producer/transport completion precedes
publication. Staging needs space proportional to the contents. Default
publication never replaces a racing entry. Existing directories merge; a later
failure explicitly reports a partially published prefix. `--overwrite` replaces
regular files atomically and never follows a destination link or changes a
file into a directory. Parent paths containing ordinary symlinks refuse;
macOS's system `/tmp`, `/var`, `/etc` aliases are normalized. On Linux, an
`EINVAL` from the exclusive move reports a possible filesystem limitation
and suggests a local folder outside any SSHFS mount. [6](#source-6) [7](#source-7)
[12](#source-12)

[FACT] Extracted files belong to the host caller and retain their staging
inode's group after rename. The OS may inherit the staging parent's group,
notably on macOS or under setgid. The destination directory supplies that
group only when staging inside it.
Ordinary file/directory mode and mtime survive; VM UID/GID,
setid bits, capabilities and xattrs do not. Absolute/traversal/duplicate names,
link parents, escaping or cyclic symlinks, unsupported special entries and
invalid hardlinks refuse before publication. Relative links stay within the
selected tree; hardlinks target validated regular files. This is constrained
file recovery, not complete Docker/nerdctl archive extraction parity. [6](#source-6)
[7](#source-7)

[FACT] DEST `-` emits only the upstream uncompressed tar, with diagnostics on
stderr; no host extraction rules alter that archive. On failure or cancellation
it can be partial and exits nonzero. Filesystem destinations publish nothing
until the stream succeeds; cancellation joins the exact producer before owned
staging cleanup. Existing-directory merges are not transactions. No automatic
retry occurs. [1](#source-1) [6](#source-6)

## Sources

1. <a id="source-1"></a> [CLI and typed request](../../cmd/yoloctl/agentbox_cp.go#L23-L232) — `boxFilesRequest.MarshalJSON`, `decodeBoxFilesRequest`, `boxCPHostAllowed`, `boxCPStream`, `newAgentboxCPCmd`, `expandCopyDestination` and `completeBoxCP`. Source bytes verified at `65fa5b3a84ef` and accompanying changes.
2. <a id="source-2"></a> [Exact container selection](../../cmd/yoloctl/agentbox_cp_worker.go#L19-L105) — `runControllerBoxFiles`, `checkBoxFileContainer`, `exportRetainedBox`.
3. <a id="source-3"></a> [Retained native ownership](../../internal/agentbox/file_export_linux.go#L20-L119) — `VerifyFileExportRuntime`, `verifyFileExportRecords`, `validateFileExportRecord`; reuses `openshell_native_linux.go` `readRuntimeMetadata`.
4. <a id="source-4"></a> [Producer](../../internal/container/copy.go#L15-L61) — `CopyArchive`, `copyArchive`.
5. <a id="source-5"></a> [nerdctl v2.4.5 stopped snapshot and tar arguments](https://github.com/containerd/nerdctl/blob/v2.4.5/pkg/containerutil/cp_linux.go#L389-L440) — container-to-stdout tar and its source directory.
6. <a id="source-6"></a> [Archive validation and publication](../../internal/boxexport/export.go#L50-L494) — `Copy`, `receive`, `publishEntry`, `checkLink`.
7. <a id="source-7"></a> [Host directory authority](../../internal/boxexport/fs_unix.go#L43-L246) — `openHostDirectory`, `newStage`, `moveEntry`, `copyStage.cleanup`. Platform `renameExclusive` uses Linux `RENAME_NOREPLACE` / Darwin `RENAME_EXCL`.
8. <a id="source-8"></a> [Host-only registry](../../cmd/yoloctl/controller_internal.go#L46-L151) — `controllerOperations`;
   `executeControllerWorker` [dispatches the typed read](../../cmd/yoloctl/controller_internal.go#L954-L956).
9. <a id="source-9"></a> [Server authorization](../../internal/controller/protocol.go#L305-L343) — `Authorize`, `BoxAllowed`.
10. <a id="source-10"></a> [Export-only record decoder](../../internal/openshell/export_record_linux.go#L10-L49) — `DecodeExportRecord`.
11. <a id="source-11"></a> [nerdctl v2.4.5 source resolution](https://github.com/containerd/nerdctl/blob/v2.4.5/pkg/containerutil/cp_resolve_linux.go) — relative-root, source-link and mount mapping.
12. <a id="source-12"></a> [Linux exclusive move](../../internal/boxexport/rename_linux.go#L9-L15) — `renameExclusive` diagnoses `EINVAL` while preserving the errno.
