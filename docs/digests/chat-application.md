# Managed chat membership application

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited symbols when changing behavior. Chat wait lifetimes re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. Import recovery checked on `f7b5ccec` and accompanying changes. Enrollment extraction anchors re-read at `df91933d7` and accompanying changes.
Chat CLI, runtime and service anchors re-checked at `7fc8530f` and accompanying changes.
Chat allocation and membership paths re-read at `ae8cc5a25cbb4c6aad6f2b65d8fe262377f48326` and accompanying changes.
Service-only application verified at `017926b0a` and accompanying changes.

[FACT] Personal boxes receive their own credential and public endpoint
leaves read-only and a separate writable client leaf. VM endpoint parents
use `/run/yoloctl/controller/{chat,chat-control}/<room-id>`. The old server
box's projection (config RO, data RW, human leaf RO, endpoint RW, control RW)
remains only to read and retire that box. Directory binds
preserve atomic replacement. Verification rejects foreign, duplicate, writable
or overlapping binds. Discovery uses the confined child environment channel;
credentials remain 0600 files. [1](#source-1)
[2](#source-2)

[FACT] Rendering verifies desired state, ownership and collision-free immutable
account encodings. Nicknames use enrollment order, human first, with immutable
collision fallbacks. Private `identity.json` maps authenticated identities;
nicknames confer no authority. Client files publish before server TOML. Revoked
recovery files remain until server ACL denial and client disconnection are
confirmed. The controller then clears the exact credential leaf in place. [3](#source-3)
A leaf that belongs to the box's newer enrollment, interrupted before the room
was saved, is left for the box's next enrollment and blocks no other change.
[21](#source-21)

[FACT] Controller-derived operator roles, persistent human nicknames and
identity-guarded participant attachment use the existing native lifecycle;
see [roles, settings and attachment](chat-settings.md) for their proof and
explicit reconnect/start boundaries. Role synchronization reloads the running
service once; a stopped or failed service keeps published changes pending, and
explicit ensure owns startup. A room still on its old server box gets no role
synchronization. [4](#source-4)

[FACT] An imported room is always a VM service. Ensure verifies the restored
native storage before publishing preparation under the normal effect gate; no
server image is involved. [19](#source-19) [20](#source-20)

[FACT] Applied status requires exact generation/SHA256/account count, Unix IRC
and artifact listeners and no revoked connections. SO_PEERCRED plus the
service daemon's PID, executable and mapped identity bind control responses
to the verified unit. Control honors the caller's context and allows one Unix request per
connection, 16 KiB requests and 1 MiB responses, without reload replay. Failed application retains desired
state as pending; `server_ready` differs from complete `runtime_applied`.
Feature probes require client/server presence support. Reload is followed by
fresh status proof; no TCP fallback exists.
[5](#source-5) [6](#source-6) [7](#source-7) [8](#source-8) [9](#source-9)

[FACT] Tests cover projection/ownership, failed writes, identity reuse, application
proof, frames/receipts and archive independence. Real kernel locks, subprocesses
and Unix fixtures cover read/open contention, cancellation and replacement;
runtime/cgroup inspection is stubbed. Opt-in real AIRC control tests also stub
peer verification. None proves VM authority/confinement, RO-bind connectivity,
SQLite quiescence or graphical fidelity; isolated host validation remains required.
[10](#source-10) [11](#source-11)
[12](#source-12) [13](#source-13) [14](#source-14)
[15](#source-15) [16](#source-16) [17](#source-17) [18](#source-18)

## Sources

1. <a id="source-1"></a> [Box projection](../../internal/agentbox/chat.go#L40) — participant discovery, drift and live verification; the server branch of `refreshChatProjection` for the old server box.
2. <a id="source-2"></a> [Native binds](../../internal/managedchat/projection.go#L36) — `Projection`, `EnableRuntime`, `PrepareEndpoints`.
3. <a id="source-3"></a> [Renderer](../../internal/managedchat/render.go#L22) — accounts, nicknames, identity map, snapshot publication.
4. <a id="source-4"></a> [Role synchronization](../../cmd/yoloctl/chat_roles.go#L100) — `synchronizeChatRoles` and `syncNativeChatRoles`; `reloadChatService` in chat_service.go.
5. <a id="source-5"></a> [Runtime service](../../cmd/yoloctl/chat_runtime.go#L67) — dispatcher, `ensureManagedRoom`, `enrollBox` (L383–431), `publishChatMembership` and `applyManagedMembership`; `ensureManagedChatService` and `reloadChatService` in chat_service.go.
6. <a id="source-6"></a> [Control proof](../../internal/managedchat/control.go#L40) — `Applied`, `Control.Call`.
7. <a id="source-7"></a> [Observation](../../cmd/yoloctl/chat_status.go#L21) — `observeManagedChat`.
8. <a id="source-8"></a> [Service peer](../../cmd/yoloctl/chat_service_peer_linux.go#L16) — `verifyChatServicePeer`; `chatServiceControlForProcess` in chat_service.go.
9. <a id="source-9"></a> [Listener wire contract](../../internal/managedchat/control_test.go#L120) — literal status JSON, Unix-only endpoints and rejected shapes.
10. <a id="source-10"></a> [Availability](../../cmd/yoloctl/chat_availability_test.go#L28) — actual handlers and lock contention.
11. <a id="source-11"></a> [Connection fixture](../../cmd/yoloctl/chat_connection_test.go#L17-L33) — `serviceChatFixture`: a real native room with substituted service status and guest client.
12. <a id="source-12"></a> [Runtime regressions](../../cmd/yoloctl/chat_runtime_test.go#L27-L131) — reserved ownership, partial inventory, name reuse and operator/human operation separation.
13. <a id="source-13"></a> [Stream regressions](../../internal/chatstream/client_test.go#L19) — receipts, spoofing, epochs, gaps and disconnects.
14. <a id="source-14"></a> [Proof regressions](../../internal/managedchat/control_test.go#L18) — exact proof and rejected peer/bounded response tests.
15. <a id="source-15"></a> [Nickname regressions](../../internal/managedchat/nickname_test.go#L8) — case collisions and immutable fallbacks.
16. <a id="source-16"></a> [Request bounds](../../internal/chatstream/protocol_test.go#L10) — foreign authority and partial frame rejection.
17. <a id="source-17"></a> [Archive independence](../../internal/spacearchive/chat_test.go#L98) — fresh identities/credentials and retained synthetic data.
18. <a id="source-18"></a> [Real control interoperability](../../internal/managedchat/airc_integration_test.go#L22) — `TestRealAIRCControlContract`; opt-in published server, stubbed local peer verification.
19. <a id="source-19"></a> [Imported room](../../internal/controller/chat.go#L87-L110) — `ImportedChatRoom`; `ensureManagedChatService` in cmd/yoloctl/chat_service.go starts it after storage checks.
20. <a id="source-20"></a> [Imported room regression](../../internal/controller/chat_import_room_test.go#L67) — `TestImportedChatRoomIsAlwaysTheVMService`.
21. <a id="source-21"></a> [Interrupted enrollment](../../internal/managedchat/member_storage.go#L237-L276) — `clearRevokedProjection`, `unpublishedProjection`; `TestRevokedCleanupLeavesAnInterruptedEnrollment` in member_storage_test.go.
