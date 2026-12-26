# Chat connect at box start, and chat on box copy

Verification: `f03e70a9ab28e56bdf5fd43f76c5a4db823c4aac` and accompanying
changes. Attach startup ordering checked in the P2 change based on
`8041c3aa` with CLI fixtures. The fresh-container branch was re-read at `40e50190` and
accompanying changes.
Updated worker and controller anchors checked at `eb2f9469` and accompanying changes.
Team recovery and start connection outcomes re-read at `b2f297bed451d60fb132cc93b90ac8c72e03cbfa` and accompanying changes. Chat allocation and membership paths re-read at `ae8cc5a25cbb4c6aad6f2b65d8fe262377f48326` and accompanying changes. Service-only status check re-read at `017926b0a` and accompanying changes.

[FACT] After `box start`, `box restart`, `box recreate` or `box reconcile
--rebuild` starts a box, and before its autoupdate and agent session, the start
connects the named `space` client of an active enrolled participant once. A
managed reconcile that creates, recreates or restarts the container does the
same. A no-op, forwards-only change or stopped upgrade allocation does not
connect a client. The already-running no-op returns before it. The room server, a revoked member and
a box outside the room have nothing to connect. Outside the native controller
it does nothing. [1](#source-1) [2](#source-2) [3](#source-3) [13](#source-13) [17](#source-17)

[FACT] Enrollment publishes membership in place. `chat enroll --connect`
uses the verified running target returned by enrollment. Upgrade of a running
legacy participant instead connects the replacement's `space` client once and
requests its detached session with the same run bound from reconcile through
startup. A stop before startup leaves it stopped. [4](#source-4) [18](#source-18) [19](#source-19)

[FACT] Revocation publishes account removal and clears the exact credential
projection after successful application. It leaves the participant container
and holder in place. [20](#source-20)

[FACT] Attach and use share `ensureAgentSession`. When it starts a missing or
stopped container, it calls the same connect before the first holder launch.
A holder-only launch and a second attach keep the running container's client. Any attach path without a confirmed fresh-container transition skips the start connect.
[15](#source-15) [16](#source-16)

[FACT] Before the connect, the start of a box with the operator grant
publishes the box's channel role, because AIRC gives operator mode only when a
client joins. It has no part in the connect's two minutes. After a failure the
connect still runs, and the operation reports the failure at its end.
[1](#source-1) See
[roles](chat-settings.md).

[FACT] The connect shares the explicit `chat connect` path: the old room's
`space upgrade` remedy, declaration ID, running container, expected run, live
binds, VM service status and the confined `airc connect` exec. The launcher and the controller use
the writable directory selected for the current membership. The start calls this path within its existing locks
and effect checkpoint. [4](#source-4)
[10](#source-10) [14](#source-14)

[FACT] A failure never fails the start. It prints one warning with the
service's own reason. An inventory read failure names `box show` and `chat
status --json` for inspection before another action. A server whose status
request failed adds `yoloctl chat connect BOX --space SPACE` for later; a
stopped service's reason names explicit `chat ensure`. When the confined
connect is unacknowledged, one status read decides: `connected;` counts as
connected, AIRC's stopped answer (`! session … is stopped`, or `stopped;`
after an explicit disconnect) keeps the diagnostics and names `yoloctl chat
connect BOX --client space --space SPACE`, and no answer reports the state as
unknown with the status-inspection remedy. The start's cancellation ends
the waits; two minutes is the fail-safe for the whole step. [1](#source-1)
[5](#source-5) [11](#source-11)

[FACT] `box copy` resolves the destination and uses the ordinary creation path.
A team agent destination gets a new member and default invitation; a solo
destination has no membership. Source membership and channel access remain with
the source. The notice follows successful creation before any attach. The
cross-space envelope is still bounded by the request frame. [6](#source-6)
[7](#source-7) [8](#source-8) [9](#source-9) [12](#source-12)

The [Codex resume listener](codex-resume-listener.md) describes the separate
holder launch that can arm delivery after a tracked resume.

## Sources

1. <a id="source-1"></a> [Start connect](../../cmd/yoloctl/chat_participation.go#L229-L346) — `connectStartedChatParticipant`, `publishStartedChatRole`, `startChatConnectWarning`, `chatStartParticipant`, `connectChatParticipantOnStart`, `settleStartedChatConnect`.
2. <a id="source-2"></a> [Start and recreate calls](../../cmd/yoloctl/agentbox.go#L1122-L1165) — connect after create at L1114 and retained start at L1157. Recreate connects at L3400.
3. <a id="source-3"></a> [Rebuild calls](../../cmd/yoloctl/agentbox_reconcile.go#L195-L254).
4. <a id="source-4"></a> [Shared participation path](../../cmd/yoloctl/chat_participation.go#L143-L212) — `applyChatParticipation`.
5. <a id="source-5"></a> [Connected-client check](../../cmd/yoloctl/chat_participation.go#L461-L501) — `chatClientUnacknowledged`, `chatClientStatus`.
6. <a id="source-6"></a> [Copy notice](../../cmd/yoloctl/agentbox_copy_chat.go#L11-L33) — `copySourceDocument`, `decodeCopySource`, `copyChatNotice`.
7. <a id="source-7"></a> [Copy command](../../cmd/yoloctl/agentbox_copy.go#L195) — the notice after success, before attach.
8. <a id="source-8"></a> [Cross-space source](../../cmd/yoloctl/controller_documents.go#L134) — sent by the source controller.
9. <a id="source-9"></a> [Cross-space receipt](../../cmd/yoloctl/controller_internal.go#L975-L987) — the destination decodes the document with `decodeCopySource`.
10. <a id="source-10"></a> [Server status marking](../../cmd/yoloctl/chat_participation.go#L395-L415) — `requireChatParticipationServer` refuses an old room, marks a failed status request and keeps the stopped service's `errChatServiceStopped` (chat_service.go).
11. <a id="source-11"></a> [Start regressions](../../cmd/yoloctl/chat_participation_test.go#L170-L326).
12. <a id="source-12"></a> [Copy regression](../../cmd/yoloctl/agentbox_copy_chat_test.go#L13).
13. <a id="source-13"></a> [Managed reconcile tail](../../cmd/yoloctl/agentbox_reconcile.go#L1531-L1543) — `settleManagedReconcile`.
14. <a id="source-14"></a> [Verified client paths](../../internal/agentbox/chat.go#L596) — `ChatClientPaths`.
15. <a id="source-15"></a> [Attach and use startup](../../cmd/yoloctl/session_client.go#L668-L733) — fresh container branches call connect before holder launch; the living holder returns before the container start.
16. <a id="source-16"></a> [Attach order fixture](../../cmd/yoloctl/agentbox_start_test.go#L247) — `TestAttachConnectsChatBeforeFreshHolder` checks stopped, holder-only and repeated-attach paths.
17. <a id="source-17"></a> [Recreate connect](../../cmd/yoloctl/agentbox.go#L3546-L3566) — connect after replacement while still inside the managed operation.
18. <a id="source-18"></a> [Chat migration startup](../../cmd/yoloctl/controller_chat_data_upgrade.go#L253-L326) — `migrateOneChatDataBox` shares the recorded replacement run with `startDetachedAgent`.
19. <a id="source-19"></a> [Exact allocation inspection](../../cmd/yoloctl/session_client.go#L430) — `inspectSessionRun` compares the current run with the recorded expectation before session startup.
20. <a id="source-20"></a> [In-place revocation regression](../../cmd/yoloctl/revoke_session_test.go#L20) — `TestChatRevokeWorkerLeavesTheParticipantRunInPlace`.
