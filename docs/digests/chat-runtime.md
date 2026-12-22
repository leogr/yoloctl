# Managed chat runtime

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; output claims re-read at `eddfb42a14f31c9f8d85069f2a861931367da86d`; re-read cited symbols when changing behavior. Shared-source anchors checked at `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes. Chat wait lifetimes re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. Enrollment extraction anchors re-read at `df91933d7` and accompanying changes.
Chat CLI, runtime and service anchors re-checked at `7fc8530f` and accompanying changes.
Chat allocation and membership paths re-read at `ae8cc5a25cbb4c6aad6f2b65d8fe262377f48326` and accompanying changes.
Service-only runtime and the old room's remedy verified at `017926b0a` and accompanying changes.

Mounts, rendering, roles and the applied-status proof are in
[membership application](chat-application.md); the confined human stream, its
failures and away/back are in [human stream](chat-stream.md).

SYSTEM posting checked at `ed763248` and accompanying changes. Feature warnings and source anchors checked on rc.6 stack tree `fe7f05e7ab32294b66d073f86b2c4d99146f34a4` and accompanying changes.

[FACT] Host-only `chat` inspects before opening; it ensures only an absent
room or a proven unprepared or stopped service. A room still on its old
server box gets only the one `space upgrade` remedy, before passive
restore, ensure or reconnect. Unavailable proof requires explicit
inspection, never automatic recovery. Status/catalog read strict atomic native
snapshots without mutation locks. An optional runtime read gets one minute;
expiry leaves runtime evidence pending while preserving verified server
proof and the native roster, including enrolled and revoked member IDs. Caller cancellation and changed snapshots
fail the read. [7](#source-7) [8](#source-8) Finite
ensure/status/enroll/revoke also permit verified same-space operators. All need
a matching running controller; none boots a VM or uses a box as the server. First
creation reserves the server name `chat` (`--box`), channel `#space` and the host username;
operators must supply `--human`. Existing human identity persists. Named-client
connection is separate from membership. [6](#source-6) Typed mutations retain
admission/receipts and reject partial inventories. Waiting for a newly started
server's control socket has a two-minute fail-safe. Silent status attempts can
expire and retry; invalid peer or status proof is refused.
[10](#source-10) Lifecycle/build diagnostics
use stderr; stdout carries only the final result: JSON with `--json`, otherwise
plain text (`writeChatStatus`). Failures produce no success or replay.
[1](#source-1) [2](#source-2) [4](#source-4) [5](#source-5)

[FACT] The controller's SYSTEM callback reads a native room snapshot without
mutation locks. It checks migration, preparedness and runtime enablement, then
selects the VM service. A room still on its old server box gets no Activity
post. Both status
and publish verify the private-socket peer before writing. Live status must
advertise `system-local` for every post and `system-local-joined-account` for
posts addressed to live joins. The callback logs the missing feature once per
daemon incarnation and drops posts for stopped rooms. It honors the caller's
context, with a two-minute fail-safe when the context has no deadline.
[21](#source-21) [22](#source-22) [23](#source-23)

[FACT] First room creation saves an 8 MiB upload cap when the selected reader
supports it. Rooms without a saved cap render the original AIRC settings
and admit up to 4 MiB. Upgrading media and editing membership preserve the
saved choice. Create the room with ordinary `chat ensure` before selecting
its cap. [20](#source-20) Host `chat ensure --file-limit` checks the server is
stopped before it saves the new cap and generation, then applies the exact
projection and starts the server. An 8 MiB room requires an 8 MiB reader. The
guest advertises its reader capability while stopped. [17](#source-17) [18](#source-18) [19](#source-19)

[FACT] The room runs as a [VM chat service](chat-service.md) on Firecracker
and Lima; no box serves it and no ensure builds a server image. An allocation
with `yolo.chat.skill` installs the chat tools, stable discovery path and
private mounts before enrollment. Every chat box is a participant. An enrolled
participant uses the current room membership rather than a creation-time
member label. [2](#source-2) [3](#source-3) [13](#source-13)

[FACT] Native creation retains controller-derived chat discovery beside private
account overrides in the sealed child bootstrap; account values stay out of
inspected container ENV, argv and labels. Account overrides still replace
arbitrary image/literal envelopes; reserved chat-key collisions refuse before
container creation. Without private injection, the existing inspected-envelope
selection remains unchanged. [9](#source-9)

[FACT] Plain ensure, explicit Chat and private-state creation select the
service for a new room on either adapter. Existing rooms retain their saved
service spelling. Status and member connect observe the unit without starting
it. An inactive service permits setup; a failed service needs explicit
recovery through chat ensure. Without a room, status names the ensure command
for the space it read, for an operator with the `--human NAME` it needs. The controller verifies the daemon's PID,
executable and mapped identity. See [VM chat service](chat-service.md).
[1](#source-1) [11](#source-11) [12](#source-12)

[FACT] Enrollment verifies the actual target and native folder identities
before publishing credentials. Revocation applies the desired withdrawal to the
server, then clears the exact private files. Neither operation changes the
container. A combined connect carries the first exact run and membership
through the second RPC. [13](#source-13) [14](#source-14) [15](#source-15)
[16](#source-16)

## Sources

1. <a id="source-1"></a> [CLI](../../cmd/yoloctl/chat.go#L26) — `newChatCmd`, `callChatController`, `writeChatStatus`; chat_open.go `inspectOrEnsureChat` (old-room remedy through `legacychat.FromStatus`) and `openChatHeader`.
2. <a id="source-2"></a> [Runtime service](../../cmd/yoloctl/chat_runtime.go#L67) — `runControllerChatRuntime` (old-room refusal through `requireServiceChatRoom` before roles, limits, invitations, restart or start), `ensureManagedRoom`, `applyManagedMembership`; `ensureManagedChatService` in chat_service.go.
3. <a id="source-3"></a> [Box projection](../../internal/agentbox/chat.go#L40) — participant discovery, drift and live verification; `RuntimeFeatures` in privileged.go selects the participant runtime for every chat box.
4. <a id="source-4"></a> [Lifecycle output](../../cmd/yoloctl/chat_runtime_output_test.go#L1) — member recreation, build, preflight image removal and failure; VM subprocesses are stubbed.
5. <a id="source-5"></a> [Actual ensure wiring](../../cmd/yoloctl/chat_service_test.go#L108) — `TestChatServiceExplicitOpenReachesEffectGateWithoutAnImageRequest` and `TestChatServiceOpenOnlyEnsuresAnInactiveUnit`.
6. <a id="source-6"></a> [Operator chat](operator-chat.md) — explicit authority, self-enrollment and transient participant connections.
7. <a id="source-7"></a> [Observation](../../cmd/yoloctl/chat_observation.go#L30-L165) — bounded snapshot reads.
8. <a id="source-8"></a> [Open](../../cmd/yoloctl/chat_open.go#L17) — inspect-first decision.
9. <a id="source-9"></a> [Native chat environment](../../internal/agentbox/openshell_chat_environment_linux.go#L10-L45) — `retainChatEnvironment`; called after chat option assembly in `openshell_create_linux.go`. `openshell_chat_environment_linux_test.go` covers actual plan/bootstrap, account secrecy, reserved collisions and unchanged no-injection/server selection.
10. <a id="source-10"></a> [Server socket readiness](../../cmd/yoloctl/chat_runtime.go#L558) — `waitManagedServer`, called by the service start and reload in chat_service.go.
11. <a id="source-11"></a> [Backend selection](../../cmd/yoloctl/chat_service.go#L32) — selection, status, launch and reload. The host opener's upgrade remedy is in chat_open.go.
12. <a id="source-12"></a> [Control peer](../../cmd/yoloctl/chat_service_peer_linux.go#L16) — PID, executable and credentials. Guest projection is in vmguest/chat_service_linux.go.
13. <a id="source-13"></a> [Enrollment target](../../cmd/yoloctl/chat_enrollment_target.go#L108) — target admission and exact run.
14. <a id="source-14"></a> [Run-bound connect](../../cmd/yoloctl/chat_participation.go#L143) — `applyChatParticipation` retains the expected run through confined execution.
15. <a id="source-15"></a> [Enrollment and revocation](../../cmd/yoloctl/chat_runtime.go#L367-L434) — `enrollBox` verifies and publishes membership, then applies it, refreshes roles and applies invitations. `publishChatMembership` also serves the revoke and nickname paths (L281–332).
16. <a id="source-16"></a> [Verified credential leaves](../../internal/managedchat/participant_layout.go#L120) — native box folder claims.
17. <a id="source-17"></a> [File limit selection](../../cmd/yoloctl/chat_artifact_limit.go#L17-L73) — first reservation, stopped service and actual readers. Re-read at `86c1afda7764ed5ba941b126a6f65cfdf6a49f75` and accompanying changes.
18. <a id="source-18"></a> [Native room store](../../internal/managedchat/store.go#L335-L353) — `SelectArtifactLimit` saves under the generation check. First reservation sets the cap in `EnsureBackendWithArtifactLimit`.
19. <a id="source-19"></a> [Native room projection](../../internal/managedchat/render.go#L253-L257) — the saved cap becomes the optional AIRC setting in `serverArtifacts`.
20. <a id="source-20"></a> [Room existence check](../../cmd/yoloctl/chat_runtime.go#L158-L181) — the host command requires an existing room before image preparation.
21. <a id="source-21"></a> [Controller SYSTEM callback](../../cmd/yoloctl/chat_system_post.go#L20-L78) — `post` and `chatSystemControl`, which refuses a room still on its old server box through `requireServiceChatRoom`.
22. <a id="source-22"></a> [Verified publish exchange](../../internal/chatpublish/publish.go#L130-L167) — `exchange` uses the selected control's peer verifier.
23. <a id="source-23"></a> [Verified status exchange](../../internal/managedchat/control.go#L155-L209) — the control client checks the selected peer before writing.
