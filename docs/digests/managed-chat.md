# Managed chat native desired state

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; destroy revocation `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited symbols when changing behavior.
Chat allocation and membership paths re-read at `ae8cc5a25cbb4c6aad6f2b65d8fe262377f48326` and accompanying changes. Service-only reservation and the old room's remedy verified at `017926b0a` and accompanying changes.

[FACT] This foundation exposes host-admin-only `chat.state.get`, `.ensure`,
`.enroll` and `.revoke` controller recovery operations. These remain desired-only;
the separate [runtime service](chat-runtime.md) implements public chat behavior.
State API responses always include
`runtime_applied: false` and the missing runtime dependencies. Mutations use
ordinary controller admission/receipts and the native space lock; they require
the authoritative runtime inventory and the same storage and identity check as
public enrollment. A fresh enrollment writes into the verified credential leaf
before saving the member. An interrupted RPC must be inspected, never automatically replayed.
[1](#source-1) [2](#source-2)

[FACT] `config/chat.json` on the verified native disk reserves one room, default
server name `chat` and channel `#space`. The caller supplies the human name.
An existing declaration or runtime with that name cannot be adopted. The
reservation records a separate server declaration ID; future creation must use
it. Storage preparation is distinct from runtime readiness. A reservation is
published before its private leaves, retaining identities after preparation
failure. Prepared storage with missing credentials or an inconsistent owner
marker fails closed instead of minting a replacement identity.
[3](#source-3) [4](#source-4) [10](#source-10)

[FACT] A new room persists its selected service, `vm-service` or the older
`firecracker-service` spelling, with schema 2 in the initial reservation; the
store refuses a first write without one. The decoder rejects an explicit
empty, null or unknown backend. An omitted backend denotes a room still on its
old server box. The room's disk, identity and reserved server name stay bound
across retries, also without a server box. Independent import restores a
`vm-service` room on either supported VM backend. [22](#source-22) [31](#source-31)

[FACT] For a room still on its old server box, or one whose move is in
progress, ordinary use returns one sentence after authorization and identity
checks, with no write, prompt or launch: "Run yoloctl space upgrade SPACE on
the host to move this chat room to the VM service." `legacychat.FromStatus`
recovers that error from a status whose only pending entry is the sentence;
such a status carries the room, no ready or setup claim and unknown upload
support. Upgrade, stop and archive keep their raw reads. The old server box is
matched by its reservation (name and declaration ID), never by its argv: its
save, start, restart, recreate, reconcile, attach, exec and workload restart
get the same sentence before any prompt or effect, its inspection carries it
for the host's recreate offer, which then asks nothing, and its Run cards show
it, except stop and the named reads. Destroying an active participant of such
a room is refused with it. Another agentless box with the same argv stays
ordinary. [34](#source-34) [35](#source-35)

[FACT] Native paths are `chat-state/<room-id>/owner.json`,
`server/config` and `server/data`. Human and legacy participant credentials
live under `members/<member-id>`. A new participant uses its verified
`box-data/<box>/chat-member` leaf and a distinct writable `airc` leaf.
Controller parents
are private to root; projected leaves are private to the space UID/GID, with
0600 credential files. Tokens never appear in declarations or state API replies.
Writes set ownership before publication, fsync the file and parent, and walk
parents without following links. The helper for future volatile endpoints is
`/run/yoloctl/controller/chat/<room-id>`, in the reserved controller namespace. The first allocation can reserve a future room ID in `config/chat-endpoint`
before a room exists. The first room reuses that ID. A saved room supplies its
own endpoint ID. [3](#source-3) [4](#source-4)
[5](#source-5) [11](#source-11) [12](#source-12) [23](#source-23) [25](#source-25)

[FACT] New declarations get an immutable ID when saved after preview checking.
An old declaration without an ID can receive one at its first authorized
Chat allocation, enrollment without a container, first trigger or proven
agent launch. Ordinary edits preserve the old ID state. [36](#source-36)
`box copy` gets its own ID. Identity means the pair
of native disk ID and declaration ID, never the ID alone across spaces.
Membership uses separate random member IDs/tokens, independent of shared
account names. Desired mutations compare the current generation. Name reuse
requires explicit revocation of the old membership before enrollment; a fresh
member gets a fresh token and its own client store. If enrollment returns a preparation or save error,
the controller reads the ledger before clearing the attempted projection. An
exact member already saved to the ledger retains its files.
[1](#source-1) [3](#source-3) [6](#source-6) [13](#source-13) [23](#source-23)

[FACT] A verified pre-layout member selects its existing client store before
allocation finishes the folder claim. A settled allocation requires its saved
selector. Recreation can restore the private mode on the exact claimed
client directory while retaining its contents. Live use and enrollment still
require private mode. [26](#source-26) [27](#source-27)

[FACT] Revocation resolves its argument inside the mutation. A 32-lowercase-hex
argument is always a member ID, revoked or not. Anything else names the one
active member: validation keeps active names unique across members, the human
and the server. The human and the server are not box memberships and are
refused by name; their IDs are not declared members. An unknown or revoked name
gives a quoted refusal that points to `chat status`. A destroyed or replaced
box's membership still resolves by name. Desired-only revocation retains recovery files and
does **not** invalidate loaded ACLs; public runtime revocation separately reloads
and verifies the server. [3](#source-3) [9](#source-9) [10](#source-10)

[FACT] Both destroy forms retire the exact runtime and attempt to revoke the
box's own membership before removing its data and legacy projection. A revoke
failure warns with an exact repair command, and a data-removal failure keeps
the declaration for retry. The ordinary destroy removes the declaration last.
An explicit public revoke by member ID can save the exact desired change even
when several member credentials are missing. Full verification precedes
publication and names the next exact revoke when another member blocks it.
Once live application is confirmed, cleanup empties the old member leaf in
place after matching its private marker to the exact member. A later box's
ordinary folder is left alone. The revoked ledger entry remains for history. [19](#source-19)
[20](#source-20) [23](#source-23) [24](#source-24)
An active membership whose declaration is missing or whose name was reused is
never revoked implicitly: its `chat status` line (in a readable, prepared room)
and the reused-name enroll refusal name `chat revoke <member-id> --space S`.
[21](#source-21)

[FACT] A box with an invalid declaration is in the inventory by name, without an
identity, so the other boxes keep their chat. Its membership and channel grants
stay, but it loses the channel operator role until its declaration is repaired
and roles are synchronized. `chat status`, `chat connect`, `chat disconnect`,
`chat enroll` and attaching from the chat say that its declaration is invalid.
They don't advise `chat revoke`. An incomplete container list, a duplicate name
or a valid declaration with unknown runtime still refuses the whole inventory.
[1](#source-1) [37](#source-37)

[FACT] Archives include the room declaration and server data, after the existing
drain/stop/export gates. The dedicated server-data section excludes generated server configuration and volatile endpoints. New participant credentials are part of the private box-data archive and are replaced during independent import. Chat data accepts private directories
and regular files, rejecting links/special files, missing roots, duplicate
members and undeclared room paths. Import into a fresh disk deterministically
remaps room, server, member and enrolled box IDs, generates fresh credentials
inside that VM, and retains desired enrollment/history/artifacts. A restored
room is unprepared until explicitly ensured. Without a room, inert box IDs need
no remap because their identity scope includes the new disk ID. Identical partial
data can resume; differing data is retained with an error. [7](#source-7)
[8](#source-8) [14](#source-14) [15](#source-15)

[FACT] The destination saves the original member IDs before marking the
archive copy complete. Before activation, import derives each destination
account again and verifies the human against the destination human. The
offline daemon reads the stopped database's schema and recorded room. Its
SQLite connection is read-only and can create WAL sidecars in the private
data directory. Schema 12 remaps verified accounts, and the destination
marker settles an interrupted reply. A completed import retires the source
IDs and can be exported before the room first starts. [28](#source-28)
[29](#source-29) [30](#source-30)

[FACT] Focused tests cover ownership, partial inventories, strict/no-follow I/O,
interrupted and uncertain writes, name reuse, copy, on-demand IDs and independent
archive restoration. These use private temporary files and synthetic data;
they establish no live VM, SQLite, Unix-socket or AIRC revocation behavior.
[9](#source-9) [16](#source-16) [17](#source-17) [18](#source-18)

[FACT] Fresh managed rooms write a roster-free configuration before the
first writer opens the database. A retained room publishes its roster-free
ledger after verified AIRC migration. A pre-schema-12 independent import
opens its saved roster with the matching writer on first use and then
publishes the new ledger with no previous-seed hint. [32](#source-32) [33](#source-33)

## Sources

1. <a id="source-1"></a> [Controller state dispatcher](../../cmd/yoloctl/controller_chat.go#L21) — `chatStateRequest`, `chatInventory`, `runControllerChatState`.
2. <a id="source-2"></a> [Registry and worker](../../cmd/yoloctl/controller_internal.go#L46) — `controllerOperations`, `runControllerWorker`.
3. <a id="source-3"></a> [Native state store](../../internal/managedchat/store.go#L23) — `Store`, `EnsureBackend`, `Prepare`, `Enroll`, `RevokeTarget`, `Revoke`.
4. <a id="source-4"></a> [Ownership verification](../../internal/managedchat/verify.go#L14) — `Verify`.
5. <a id="source-5"></a> [Chat paths](../../internal/layout/chat.go#L24) — path helpers.
6. <a id="source-6"></a> [Declaration identity](../../internal/agentbox/identity.go#L18-L55) — `NewIdentity`, `preserveIdentity`.
7. <a id="source-7"></a> [Chat archive](../../internal/spacearchive/chat.go#L25) — `writeChatState`, `validateChatEntry`, `restoreChatState`.
8. <a id="source-8"></a> [Controller integration](../../internal/controller/chat.go#L14) — `NativeChatStore`, `ReidentifyImportedChat`.
9. <a id="source-9"></a> [Store regressions](../../internal/managedchat/store_test.go#L1) — ownership, interrupted writes, name reuse, revoke by name or ID, paths.
10. <a id="source-10"></a> [Model](../../internal/managedchat/model.go#L61) — `Room`, `Validate`, `Reidentify`.
11. <a id="source-11"></a> [No-follow directories](../../internal/safepath/directory.go#L14) — `VerifyPrivateDirectory`, `PrivateDirectory`.
12. <a id="source-12"></a> [Atomic writes](../../internal/safepath/safepath.go#L166) — `WriteFileOwned`.
13. <a id="source-13"></a> [Copy options](../../cmd/yoloctl/agentbox_copy.go#L230) — `copyOptionsFromSource`.
14. <a id="source-14"></a> [Native archive](../../internal/spacearchive/state.go#L32) — `readDeclarations`, `WriteState`, `inspectState`, `RestoreState`.
15. <a id="source-15"></a> [Import preparation](../../cmd/yoloctl/space_archive.go#L541) — `prepareImportedSpaceWith`.
16. <a id="source-16"></a> [Archive regressions](../../internal/spacearchive/chat_test.go#L1) — independent identities, interrupted restore, unsafe inventories.
17. <a id="source-17"></a> [Identity regressions](../../internal/agentbox/identity_test.go#L1) — ordinary saves, immutability, name reuse.
18. <a id="source-18"></a> [Controller/copy regressions](../../cmd/yoloctl/controller_chat_test.go#L1) — authorization, inventory, copy boundary.
19. <a id="source-19"></a> [Destroy revocation](../../cmd/yoloctl/agentbox_destroy_chat.go#L1) — `revokeDestroyedChatMember`, `activeChatMember`; caller in agentbox_destroy.go; `chatMemberServer` and the `box destroy` case of `spaceOperationIntent` in operation_scope.go.
20. <a id="source-20"></a> [Destroy revocation regressions](../../cmd/yoloctl/agentbox_destroy_chat_test.go#L1) — reuse after destroy, other or unknown identities, warn-only cleanup, footprint, wrapped release (unapplied revocation succeeds without replay; unreadable store keeps the release failure).
21. <a id="source-21"></a> [Stale member messages](../../cmd/yoloctl/chat_status.go#L1) — `staleMemberReason`; `resolveChatEnrollment` in chat_runtime.go; `TestStaleMemberMessagesNameTheExactRevokeCommand` in cmd/yoloctl/chat_reused_name_test.go (main `a27b598` and accompanying changes).
22. <a id="source-22"></a> [Backend reservation](../../internal/managedchat/store.go#L167-L215) — `EnsureBackend` and `EnsureBackendWithArtifactLimit`; `ServerBackend.UnmarshalJSON` in model.go L35–L46.
23. <a id="source-23"></a> [Member directory selection and cleanup](../../internal/managedchat/member_storage.go#L18-L265).
24. <a id="source-24"></a> [Desired-only exact-ID repair](../../internal/managedchat/store.go#L439-L472).

25. <a id="source-25"></a> [Native endpoint reservation](../../internal/managedchat/endpoint_reservation.go#L14) — `EndpointRoom` and `PreparePublicEndpoint`.
26. <a id="source-26"></a> [Member store verification](../../internal/managedchat/client_store.go#L49) — `participantClientStore`.
27. <a id="source-27"></a> [Native participant allocation](../../internal/managedchat/participant_layout.go#L152-L177) — `ReadParticipantFolders`, `CheckParticipantAllocation` (L225–236) and `PrepareParticipantAllocation` (L302–319).
28. <a id="source-28"></a> [Native remap state](../../internal/spacearchive/chat_import.go#L124-L284) — `accountMap`, `FinishChatImport`, and the committed database proof. Verified on `4870cc3d` and accompanying changes.
29. <a id="source-29"></a> [Activation](../../cmd/yoloctl/controller_deployment.go#L100-L116) — `activateNativeStore` completes the import under the native lock.
30. <a id="source-30"></a> [Offline AIRC projection](../../internal/vmguest/chat_import_linux.go#L24-L33) — `chatImportProjections` keeps the executable and configs read-only and permits SQLite sidecars in the stopped destination.
31. <a id="source-31"></a> [Independent room identity and backend](../../internal/controller/chat.go#L88-L111) — `ImportedChatRoom`.
32. <a id="source-32"></a> [Room setup and first use](../../cmd/yoloctl/chat_runtime.go#L230-L276) — the ensure path. Re-read at `df91933d7` and accompanying changes.
33. <a id="source-33"></a> [Access ledger](../../internal/managedchat/access_upgrade.go#L8) — `UpgradeInviteAccess`, `StartRoomWithInvites`. Verified against `3394ea212` and accompanying changes.
34. <a id="source-34"></a> [One remedy](../../internal/legacychat/legacychat.go#L16-L61) — `Remedy`, `Error`, `Is`, `FromStatus`, `ErrRoom`; `requireServiceChatRoom` in cmd/yoloctl/chat_service.go; the status in `legacyChatStatus` (cmd/yoloctl/chat_observation.go); `checkChatDestroyMigration` in cmd/yoloctl/agentbox_destroy_chat.go; `TestRemedyRoundTrip` in legacychat_test.go, `TestLegacyRoomGetsTheOneRemedyAtEveryBoundary` in cmd/yoloctl/chat_legacy_boundary_test.go and `TestDestroyKeepsAMemberOfARoomThatHasToMove` in cmd/yoloctl/chat_destroy_fence_test.go.
35. <a id="source-35"></a> [Old server box](../../internal/agentbox/chat.go#L41-L221) — `RequireNotOldChatServer` (reservation name and declaration ID), the server branch of `refreshChatProjection`, `ValidateChatDeclaration` (saves, recreation and reconcile) and `RequireNotRetiredChatServer`; `VerifyChatServerStart` (L305–L318) for launches; the start, restart and recreate preflights in cmd/yoloctl/agentbox.go, `restartableWorkload` in controller_sessions.go, `inspectIdentity.ChatMove` with the recreate offer and `oldChatServerRemedy` for Run cards; `guardRetiredChatServer` and `guardOperatorChatExecution` in cmd/yoloctl/chat_operator_server.go for attach, exec and run. `TestOldChatServerGetsTheOneRemedyAtTheBoxBoundary` in chat_old_server_boundary_test.go.
36. <a id="source-36"></a> [First ID on launch](../../cmd/yoloctl/session_client.go#L1495-L1516) — `ensureLaunchIdentity`, the untracked proof at L891 and the tracked proof in cmd/yoloctl/session_identity.go L613–627. The first trigger uses internal/agentbox/identity.go L47–51. Verified on tree `c963d21bda6d` with these changes.
37. <a id="source-37"></a> [Invalid declarations in the chat](../../cmd/yoloctl/controller_chat.go#L36-L81) — `chatInventory`, `unreadableBox`; its callers in chat_status.go, chat_participation.go, chat_enrollment_target.go, chat_attach.go and chat_import_invites.go; `desiredChatOperators` in chat_roles.go. See `TestUnreadableBoxLeavesTheChatToTheOthers`, `TestUnreadableBoxGetsNothingInTheChat` and `TestUnreadableBoxHidesNoIncompleteList` in chat_unreadable_box_test.go. Verified on `7ef70a2d2623` and accompanying changes.
