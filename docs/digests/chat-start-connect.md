# Chat connect at box start, and chat on box copy

Verification: `f03e70a9ab28e56bdf5fd43f76c5a4db823c4aac` and accompanying
changes. Attach startup ordering checked in the P2 change based on
`8041c3aa` with CLI fixtures. The fresh-container branch was re-read at `40e50190` and
accompanying changes.
Updated worker and controller anchors checked at `eb2f9469`. Enrollment allocation checked on `ae8cc5a25cbb4c6aad6f2b65d8fe262377f48326` and accompanying changes.

[FACT] After `box start`, `box restart`, `box recreate` or `box reconcile
--rebuild` starts a box, and before its autoupdate and agent session, the start
connects the named `space` client of an active enrolled participant once. A
managed reconcile that creates, recreates or restarts the container does the
same. Policy-only restarts retain that connection path. A no-op or forwards-only change does not connect. An already-running box can start a missing holder without connecting again. The room server, a revoked member and
a box outside the room have nothing to connect. Outside the native controller
it does nothing. [1](#source-1) [2](#source-2) [3](#source-3) [13](#source-13) [17](#source-17)

[FACT] After `chat enroll --recreate` successfully creates or replaces an
agent container and publishes membership, the worker gives it the ordinary
`space` connect before detached startup. With `--connect`, the worker instead
returns the exact allocation to the CLI. The requested client connects first
and a separate authorized detached start uses that same run and membership.
Both follow-ups inspect the allocation's full container ID and require the
same box name, start time and PID. The runtime list supplies the declaration
and server view. The exact inspection establishes liveness for the bound
action. Revoke and chat-data migration have separate ownership.
[4](#source-4) [18](#source-18) [19](#source-19)

[FACT] `chat revoke --recreate` prepares an agent session from the locked
declaration whose ID matched the member, before teardown. After an actual
allocation, member unlock and publication it requests the ordinary detached
session, with no enrollment target, connect or re-enrollment. A later session
failure is reported after "Chat membership ID for box NAME is revoked."
[20](#source-20)

[FACT] Attach and use share `ensureAgentSession`. When it starts a missing or
stopped container, it calls the same connect before the first holder launch.
A holder-only launch and a second attach keep the running container's client. Any attach path without a confirmed fresh-container transition skips the start connect.
[15](#source-15) [16](#source-16)

[FACT] The connect shares the explicit `chat connect` path: migration check,
declaration ID, running container, expected run, live binds, server status
and the confined `airc connect` exec. The launcher and the controller use
the same mounted client directory after cutover, and a verified legacy runtime
uses its original store. The start calls this path within its existing locks
and effect checkpoint. [4](#source-4)
[10](#source-10) [14](#source-14)

[FACT] A failure never fails the start. It prints one warning with the
service's own reason. Only a server whose status request failed adds `yoloctl
chat connect BOX --space SPACE` for later; a stopped or missing server box adds
`yoloctl chat ensure --space SPACE`. When the confined connect is not
acknowledged, one status read decides: `connected;` counts as connected, AIRC's
stopped answer (`! session … is stopped`, or `stopped;` after an explicit
disconnect) keeps the warning with its diagnostics, and no answer reports
the state as unknown with the status-inspection remedy. The start's cancellation ends
the waits; two minutes is the fail-safe for the whole step. [1](#source-1)
[5](#source-5) [11](#source-11)

[FACT] `box copy` copies no chat enrollment or channel access. When the source
declaration ID is an active member of its own space's room, a successful copy,
including `--manifest-only`, prints a notice before any attach. It names the
source's channels beyond the room default and gives `chat enroll` and a
conditional `chat channel add` for the copy. For a cross-space copy the source
controller sends that enrollment beside the manifest; the request frame, not
the document limit, bounds that envelope, so the accepted declaration size is
unchanged. A failed lookup prints
nothing. [6](#source-6) [7](#source-7) [8](#source-8) [9](#source-9)
[12](#source-12)

The [Codex resume listener](codex-resume-listener.md) describes the separate
holder launch that can arm delivery after a tracked resume.

## Sources

1. <a id="source-1"></a> [Start connect](../../cmd/yoloctl/chat_participation.go#L226-L304) — `connectStartedChatParticipant`, `startChatConnectWarning`, `chatStartParticipant`, `connectChatParticipantOnStart`.
2. <a id="source-2"></a> [Start and recreate calls](../../cmd/yoloctl/agentbox.go#L1097-L1140) — connect after create at L1097 and retained start at L1140. Recreate connects at L3260.
3. <a id="source-3"></a> [Rebuild calls](../../cmd/yoloctl/agentbox_reconcile.go#L215-L270).
4. <a id="source-4"></a> [Shared participation path](../../cmd/yoloctl/chat_participation.go#L144-L205) — `applyChatParticipation`.
5. <a id="source-5"></a> [Connected-client check](../../cmd/yoloctl/chat_participation.go#L448-L477) — `chatClientUnacknowledged`, `chatClientStatus`.
6. <a id="source-6"></a> [Copy notice](../../cmd/yoloctl/agentbox_copy_chat.go#L18-L112) — `copySourceDocument`, `decodeCopySource`, `sourceChatEnrollment`, `chatEnrollmentOf`, `copySourceChatFor`, `copyChatNotice`.
7. <a id="source-7"></a> [Copy command](../../cmd/yoloctl/agentbox_copy.go#L183) — the notice after success, before attach.
8. <a id="source-8"></a> [Cross-space source](../../cmd/yoloctl/controller_documents.go#L129) — sent by the source controller.
9. <a id="source-9"></a> [Cross-space receipt](../../cmd/yoloctl/controller_internal.go#L921-L934) — the destination decodes the document with `decodeCopySource`.
10. <a id="source-10"></a> [Server status marking](../../cmd/yoloctl/chat_participation.go#L359-L405) — `requireChatParticipationServer` marks a failed status request; `serverControlRemedy` adds `chat ensure`.
11. <a id="source-11"></a> [Start regressions](../../cmd/yoloctl/chat_participation_test.go#L167-L290).
12. <a id="source-12"></a> [Copy regression](../../cmd/yoloctl/agentbox_copy_chat_test.go#L14).
13. <a id="source-13"></a> [Managed reconcile tail](../../cmd/yoloctl/agentbox_reconcile.go#L1064-L1073) — `settleManagedReconcile`.
14. <a id="source-14"></a> [Verified client paths](../../internal/agentbox/chat.go#L349) — `ChatClientPaths`.
15. <a id="source-15"></a> [Attach and use startup](../../cmd/yoloctl/session_client.go#L661-L726) — fresh container branches call connect before holder launch; the living holder returns before the container start.
16. <a id="source-16"></a> [Attach order fixture](../../cmd/yoloctl/agentbox_start_test.go#L199) — `TestAttachConnectsChatBeforeFreshHolder` checks stopped, holder-only and repeated-attach paths.
17. <a id="source-17"></a> [Recreate connect](../../cmd/yoloctl/agentbox.go#L3246-L3261) — connect after replacement while still inside the managed operation.
18. <a id="source-18"></a> [Enrollment allocation](../../cmd/yoloctl/chat_runtime.go#L394-L467) — ordinary start connect and session or the bound explicit connect flow in `runChatEnrollCommand`.
19. <a id="source-19"></a> [Exact allocation inspection](../../cmd/yoloctl/session_client.go#L388-L419) — `inspectSessionRun`. `startBoundEnrollmentSession` installs that expectation before the detached startup. `TestChatEnrollConnectRecreateStartsTheReplacement` exercises the combined CLI sequence with a stale list row and verifies the holder starts on the allocation.
20. <a id="source-20"></a> [Revoke allocation and session](../../cmd/yoloctl/chat_runtime.go#L394-L493) — the revoke allocation callback and its dispatch at L469 in `runControllerChatRuntime`, `startRevokedAgentSession`, `revokedSessionError`; revoke_session_test.go `TestChatRevokeWorkerStartsTheReplacementRun` drives the worker through publication.
