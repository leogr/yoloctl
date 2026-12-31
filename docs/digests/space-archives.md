# Space archives and restore

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying fixes; audit rules payload `eddfb42a14f31c9f8d85069f2a861931367da86d`; archive-path expansion `1d265df3` and accompanying changes; grow guard `1d265df3cfae49026ec4202fe88e9cce83ad1ca9`; native links `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited sources when changing behavior.
Import source handling and temporary export startup recovery re-read at `5e00f928a404fb7027186acd35df045a548ff1c8` and accompanying changes. Export progress verified at `f03e70a9` and accompanying changes. Chat archive conversion to the VM service verified at `017926b0a` and accompanying changes.
Trial import checked at `46756643c08eb659155d2325d70e7a7b4a9c5590` and accompanying changes.

[FACT] Host-only `space export SPACE ARCHIVE.tar.gz` stores a version-3
manifest, `state.tar` and a separate [host-definition part](space-host-definitions.md)
in gzip. The manifest records source boot settings plus each part’s size and
SHA-256. The importer accepts versions 1, 2 and 3. Native payloads contain declarations, account files, all box data folders,
declared managed chat server data and, when the space selects audit rules, that
rule generation's manifest and source files under `audit-rules/` (checked
against the native settings' fingerprint; tools, logs and generated
configuration are not kept) [18](#source-18);
VM disks, container/image caches, running sessions, ephemeral workdirs, host projects
and old controller receipts are excluded. Archives can contain account and box credential files in plaintext. Output is private (0600), flushed and published
without replacing an existing path. Both export and import expand a leading
literal `~/` in the archive path to the host user's home directory. Import
requires a regular input file and refuses a named pipe without waiting for a
writer. [1](#source-1) [2](#source-2)

[FACT] Export and import keep unpacked space data on the host in private
temporary files without a name, so a killed command leaves none of it. A killed
export can leave a partial archive (`.yoloctl-export-N`, 0600) beside its target.
A killed native restore can leave `.controller/.restore-*`; the resumed
restore removes it under the space lock. A kill while import stages the payload
leaves a private copy in the new space's bundle, which a retry of that import
replaces. [1](#source-1) [5](#source-5) [34](#source-34)

[FACT] Export takes the host lifecycle lock, requires the selected controller
build, and temporarily starts a stopped VM. It drains admission and requires
stopped workloads. With `--stop` it uses shared teardown. A schema-1 box
requires `space upgrade` before export. The native inventory check precedes
the first box stop and chat shutdown [31](#source-31) [32](#source-32).
[VM chat writers](chat-service.md) also follow this drain.
The native exporter takes the VM operation lock and verifies native storage.
It skips the temporary file that a cut-off save left beside a declaration
(`controller.WriterLeftover`) and refuses every other unknown entry there [5](#source-5).
Export refuses while a [data disk grow](data-disk-grow.md) is pending, since
its temporary start would perform it [17](#source-17).
A previously running controller resumes admission without restarting workers
after successful startup; a previously stopped VM is stopped afterward,
including when temporary startup fails. Only an absent or stopped VM gets
restoration registered before startup. For other VM states, export registers
restoration only after successful startup. Boxes are never automatically
restarted. Resume cannot clear uncertain receipts or a receipt-storage failure.
[1](#source-1) [3](#source-3) [4](#source-4)

[FACT] The export step shows bytes received while the guest state tar is
streaming. After staging, both the checksum pass and the compression pass
show processed bytes and a percentage of the combined uncompressed payload.
After gzip closes, the step labels publication, which flushes and links the
archive. Redirected stderr receives plain progress milestones.
[20](#source-20) [21](#source-21)

[FACT] `space import SPACE ARCHIVE.tar.gz` refuses an existing destination.
It validates the complete compressed stream, inventory, declarations,
size and checksum before allocating a VM. Backend selection defaults to Firecracker on Linux amd64 and Lima elsewhere;
`--backend` explicitly selects the destination adapter. Import creates fresh disk, space
and generation identities. Box declarations are renamed to the destination;
accounts retain their names and native contents. Boxes stay stopped and their
runtime is rebuilt on explicit start. [1](#source-1) [2](#source-2)
A destroyed account stays absent, also when it is the default or a box still
selects it: the names are kept, and that box does not start until the account
exists. Files under an undeclared account are refused.
[5](#source-5) [30](#source-30)

[FACT] A libkrun destination requires a matching trial build and
`--backend libkrun --vm-image DIR`. Import resolves the destination
image once, after grant remapping, the folder limit and applicable
catalog checks. A folder or catalog error can therefore appear before a
media error on an ordinary import too. [35](#source-35) [36](#source-36)

[FACT] Export carries the optional `vm.shared_file_memory` choice.
Import keeps it for libkrun. A Lima or Firecracker destination warns
and clears an explicit choice. An absent value gives no warning.
An invalid value requires an archive with the choice omitted or set
to `allow` or `refuse`. [21](#source-21) [36](#source-36) [38](#source-38)

[FACT] Host grants are reused from the archive unless remapped with `--workdir`
or repeated `--mount-map OLD=NEW`. An OLD that covers no host folder of the
backup is refused before anything is created, with the list of its folders.
Destination directories must already exist; changed host aliases,
managed-storage intersections and box binds exceeding grants are rejected. An ephemeral box whose archived settings name another
folder imports with a notice and uses its own folder. Destination catalogs
must resolve imported boxes.
Version-1 backups use the existing destination catalog. Archives with a host-definition part
review proposed host writes separately before restoring native state. Arbitrary
strings inside agent files, environment values and `session_command` argv are
not rewritten. AIRC feature selections and literal agentless session arguments
survive backend/workdir remapping. [1](#source-1) [10](#source-10)

[FACT] Export translates clean absolute symlinks beneath the same native leaf,
its VM bind alias or the profile's `state_container_path` into relative links.
It never follows targets or changes source files. Other clean absolute symlink
targets are retained verbatim, including dangling targets; their contents are
not archived. Unclean absolute targets fail with the entry name. Unix socket
inodes are omitted. Optional profile
`state_archive_excludes` names literal relative paths/subtrees, never globs or
the leaf root. Codex declares `tmp/arg0` and `tmp/arg0-linux`, its control socket path and four daemon
PID files. Settings, logs, saved history, credentials and installed releases
remain. Other profiles retain ordinary files unless explicitly excluded.
[11](#source-11) [12](#source-12) [13](#source-13) [14](#source-14)

[FACT] Native account regular files preserve bytes, ordinary permission bits and
modification times; directory modes/times, relative in-leaf symlinks (including
links to the leaf root), and hardlinks are retained. Files/directories use the
importing developer's UID/GID; account roots stay private to root. Import still
rejects absolute/escaping hardlinks, relative symlinks escaping the leaf, unclean
absolute symlinks, special files, duplicate entries, missing/link
parents and unknown accounts. Export rejects non-socket special files too.
Extraction stages beneath a verified native disk, validates all payload bytes,
then publishes complete account directories. Extended attributes/ACLs are not
stored. [5](#source-5)

[FACT] The `box-data` section contains every declared box's native folders,
including inactive leaves and ordinary file metadata. A verified owned leaf
with changed permissions is archived with private directory mode. Export
leaves the source mode as it found it and omits runtime sockets. Hardlinks and
relative symlinks are confined to one folder. A symlink can use leading parent
steps that stay inside its leaf. Parent steps after a named component can
depend on an intermediate symlink and are refused. Clean
absolute symlinks within the same native folder or guest bind translate to
relative links. Other clean absolute symlinks, such as a Python virtualenv's
interpreter, are retained verbatim and never followed; builds before this
change refuse such a backup. Import refuses an entry beneath a link. Restore
stages complete roots, gives leaves and their files the destination UID/GID,
and keeps controller parents private. For
Codex, only a `requirements.toml` verified as a source-generated projection
is omitted. Explicitly mounted and unverified files retain their bytes.
[22](#source-22) [24](#source-24) [5](#source-5)

[FACT] A compatible managed creation on the destination composes a new
`requirements.toml` from the destination image's requirements, the imported
declaration's model and effort, and the installed solo or team prompt.
An explicit mount still conflicts. After its removal, allocation
replaces an unverified file in the managed leaf without a backup and
reports the loss once with the box name. Import itself preserves the file.
[25](#source-25) [26](#source-26)

[FACT] Chat retains desired membership and private server data. The separate
server-data archive contains private directories and regular files. Export
keeps the room's original declaration and the presence or absence of its
backend, converting nothing. A pending channel lifecycle blocks a public
export (a room still on its old server box gets the `space upgrade` remedy);
only the move's private backup carries it. A moved room exports its active
server data. The retired box's recovery files stay on the source disk. An
independent import gives the room and members fresh identities and
credentials. One transform, shared by the host seed and the native restore,
validates the source, materializes a schema-1 room's default channel and
restores the room as `vm-service` for every accepted destination backend,
including a tagged libkrun destination. [37](#source-37)
It drops only the verified old server declaration before box IDs are remapped;
any other box at the reserved name is refused before import. The old server's
archived box-data folders go to the new room's private
`pre-service-box-data`, outside live box data, and a retry accepts only the
same content. Import creates no box and asks nothing.
It clears the `airc` store when the archived room ledger and private mounted
member projection prove that the source used it for managed chat. It replaces
the generated `chat-member` files and preserves other files under the box
root. Unclassified and ordinary `airc` folders retain their contents across
destination profile changes. An older
archive with no box-data section still restores.
[15](#source-15) [16](#source-16) [19](#source-19) [22](#source-22) [23](#source-23) [29](#source-29)
Before activating the imported space, yoloctl resolves a stopped schema-12
chat database's account map against aircd's committed room marker. It derives each pair from the saved source IDs and verifies the destination ledger. A second
export can include the restored database before chat starts. The private
import metadata stays on the destination disk. [27](#source-27) [28](#source-28)

[FACT] The remap clears open invitations, and an imported box starts with an
empty chat client store, so no box would join by itself. The same metadata
records that invitations are due, also when an interrupted earlier run had
already remapped the database. As its last step, `chat ensure` invites each
enrolled, declared box again to every active channel it has a grant for. It
adds no grant and skips revoked members and members without a box. A member
whose declaration is invalid is noted for a later `chat ensure`. Then it
removes the record; after a failure the next `chat ensure` repeats the step.
A box that had left a channel but kept its grant is invited too, since the
archive holds grants and not who was joined. Spaces imported by earlier builds
have no record.
[27](#source-27) [33](#source-33)

[FACT] A private host initialization seed and checked `import-state.tar` remain
until native restore and controller activation complete. Import publishes the
complete payload before the bootstrap. Before a bootstrap exists, retrying
import can replace a prior private regular payload and clear a partial
staging file. A native completion
marker identifies the payload. Explicit retry accepts identical previously
published directories; differing partial state fails closed. Completed restore
never overwrites later account changes. No existing disk is reformatted and no
ordinary command reads declarations from archive/recovery files.
[1](#source-1) [3](#source-3) [5](#source-5) [6](#source-6)

[FACT] The old schema-2 migration command is removed. Unsupported schema-2
records give a previous-build recovery hint. The old optional migration field
is accepted only for reading existing schema-3 bootstrap records.
[6](#source-6) [7](#source-7)

[FACT] Unit tests cover Codex/custom-profile artifacts, unchanged source state,
link boundaries, checksum/CRC failures and completed-import retry. The isolated
archive smoke checks rejected-link diagnostics, portable daemon links and runtime
exclusions as well as CLI export/import, remapping, new filesystem identity, recreate
and stopped-space export; `SMOKE_IMPORT_BACKEND` selects cross-adapter restore; its existence does not establish a host runtime pass.
[8](#source-8) [9](#source-9) [12](#source-12)

## Sources

1. <a id="source-1"></a> [Host archive lifecycle](../../cmd/yoloctl/space_archive.go#L1) — command contracts, export/import, publication and remapping.
2. <a id="source-2"></a> [Archive envelope](../../internal/spacearchive/archive.go#L1) — `Manifest`, `Read`, `Write`, bounded trailer verification.
3. <a id="source-3"></a> [Native archive entry points](../../cmd/yoloctl/space_archive_internal.go#L1) — `restoreNativeSpace`, `exportNativeSpace` and native locks.
4. <a id="source-4"></a> [Controller admission](../../internal/controller/server.go#L1) — `Drain`, `Resume`, host-only control methods.
5. <a id="source-5"></a> [Native inventory and publication](../../internal/spacearchive/state.go#L1) — `WriteState`, `inspectState`, `RestoreState`.
6. <a id="source-6"></a> [Host lifecycle](../../cmd/yoloctl/controller_lifecycle.go#L1) — initialization seeds, explicit start and seed retirement.
7. <a id="source-7"></a> [Bootstrap](../../internal/spaceconfig/bootstrap.go#L1) — `ImportState`, `ErrLegacySchema`, strict decoding.
8. <a id="source-8"></a> [Archive regressions](../../internal/spacearchive/archive_test.go#L1) — round trip and unsafe archive tests.
9. <a id="source-9"></a> [Archive runtime gate](../../scripts/smoke/space-archive.sh#L1) — isolated export, independent restore and lifecycle checks.
10. <a id="source-10"></a> [Import mapping regression](../../cmd/yoloctl/space_archive_test.go#L56-L239) — canonical grants and a symlink destination exercise Firecracker-to-Lima mapping, preserving AIRC features and the resolved session argv; `checkImportMappings` with space_import_mapping_test.go.
11. <a id="source-11"></a> [Native export policy](../../internal/spacearchive/native_export.go#L35) — `nativeExportPolicy.skip`, `relativeLink`; bounded runtime exclusions and portable targets.
12. <a id="source-12"></a> [Native export regressions](../../internal/spacearchive/native_export_test.go#L63) — Codex and custom-profile round trips, original bytes/links retained and unsafe targets rejected by name.
13. <a id="source-13"></a> [Codex profile](../../internal/agentprofile/builtin/codex.yaml#L50-L61) — `state_archive_excludes` identifies disposable process state.
14. <a id="source-14"></a> [Profile validation](../../internal/agentprofile/profile.go#L545-L552) — `Profile.Validate` rejects unsafe exclusion paths.
15. <a id="source-15"></a> [Managed chat archive implementation](../../internal/spacearchive/chat.go#L21-L114) — `writeChatState` (the pending-lifecycle refusal outside the backup), `validateChatEntry`, `restoreChatState`, `WriteChatBackup`; the old room's refusal in `exportNativeSpace` (cmd/yoloctl/space_archive_internal.go).
16. <a id="source-16"></a> [Managed chat archive regressions](../../internal/spacearchive/chat_test.go#L1) — independent identities, interrupted restore and unsafe inventories; `TestPendingLifecycleIsExportedOnlyInThePrivateBackup` in chat_fence_test.go.
17. <a id="source-17"></a> [Export grow guard](../../cmd/yoloctl/space_archive.go#L135-L146) — the `DataDiskGrow` refusal in `exportSpace`.
18. <a id="source-18"></a> [Audit rules archive](../../internal/spacearchive/audit.go#L19) — `writeAuditRuleState`, `auditArchiveReader`; state.go reads `audit-rules/` beside `accounts` and `chat`.

19. <a id="source-19"></a> [Import transform](../../internal/controller/chat.go#L29-L112) — `ReidentifyImportedChat`, `ArchivedChatServer` and `ImportedChatRoom`; tests in chat_import_room_test.go.
20. <a id="source-20"></a> [Export progress](../../cmd/yoloctl/space_archive.go#L203-L307) — `exportSpace`, `spaceExportProgress`, `writeExclusiveArchive`.
21. <a id="source-21"></a> [Payload passes](../../internal/spacearchive/archive.go#L101-L162) — `WriteWithProgress`, `writePart`.
22. <a id="source-22"></a> [Native box-data state](../../internal/spacearchive/box_data.go#L25-L74) — writer, link validation and restore; `TestImportNeverFollowsAnArchivedLink`.
23. <a id="source-23"></a> [Imported chat projections](../../internal/managedchat/archive_member.go#L17) — generated credential files and ownership.
24. <a id="source-24"></a> [Verified projection](../../internal/agentbox/codex_projection.go#L152-L164) — `GeneratedCodexRequirements`, the export skip's test; verified at `1f405f25`.
25. <a id="source-25"></a> [Creation projection](../../internal/agentbox/codex_projection.go#L336-L371) — `prepareCodexProjection`, verified at `df91933d7` and accompanying changes.
26. <a id="source-26"></a> [Overwrite and notice](../../internal/agentbox/codex_projection.go#L775-L835) — `writeCodexProjection`, verified at `df91933d7` and accompanying changes.
27. <a id="source-27"></a> [Restore completion and recovery](../../internal/spacearchive/chat_import.go#L173-L284) — `FinishChatImport`, its database proof and `InviteAfterChatImport`, verified on `4870cc3d` and accompanying changes.
28. <a id="source-28"></a> [Second export regression](../../internal/spacearchive/chat_import_test.go#L72-L186) — completed import exports before chat starts.
29. <a id="source-29"></a> [Old server folders](../../internal/spacearchive/box_data.go#L157-L306) — `restoreBoxData` classifies the archived server folder with `ArchivedChatServer`; `restoreRetiredChatServerData`; `TestRC5LegacyRoomJourney` in cmd/yoloctl/chat_rc5_journey_test.go runs an AIRC rc.5 room through export, both restore paths and repeat exports.
30. <a id="source-30"></a> [Declaration checks](../../internal/controller/store.go#L77) — `StoreBundle.Documents`; `requireAccountForLifecycle` in cmd/yoloctl/agentauth.go refuses the start.
31. <a id="source-31"></a> [Export stop](../../cmd/yoloctl/stop_workloads.go#L83) — `stopWorkloadsRequest.stop`, verified at `b2a4c8191` with these changes.
32. <a id="source-32"></a> [Native export](../../cmd/yoloctl/space_archive_internal.go#L92) — `checkExportSchema`, verified at `b2a4c8191` with these changes.
33. <a id="source-33"></a> [Invitations after an import](../../cmd/yoloctl/chat_import_invites.go#L19-L34) — `inviteImportedMembers`, called at the end of `chat.ensure` in chat_runtime.go; `TestImportedBoxesAreInvitedOnceToTheChannelsTheyHaveAGrantFor` and `TestChatEnsureInvitesImportedBoxesLast`. Verified on `4870cc3d` and accompanying changes; the note, `noteMovedInvite`, on `7ef70a2d2623` and accompanying changes, with `TestInvitationWaitsForAnUnreadableBox`.
34. <a id="source-34"></a> [Killed commands](../../cmd/yoloctl/space_archive_killed_test.go#L1) — nothing named while an archive is unpacked; the native stage in `TestInterruptedImportAcceptsOnlyIdenticalPartialState`.
35. <a id="source-35"></a> [Trial import flags](../../cmd/yoloctl/space_archive.go#L94-L96) — `trialImageHelp`.
36. <a id="source-36"></a> [Import order](../../cmd/yoloctl/space_archive.go#L541-L692) — `importedVMSettings` and `prepareImportedSpaceWith`.
37. <a id="source-37"></a> [Backend recognition](../../internal/vmapi/driver.go#L8-L22) — `KnownBackend` in the `ImportedChatRoom` check.
38. <a id="source-38"></a> [Archive settings](../../internal/spacearchive/archive.go#L42-L69) — `Manifest.Validate`.
