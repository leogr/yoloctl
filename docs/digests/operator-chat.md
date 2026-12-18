# Operator managed-chat administration

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; client store at `7ddb897c6819654706e82ab0dac0376cfd998cee` and accompanying changes; the enroll-connect output re-read at `eddfb42a14f31c9f8d85069f2a861931367da86d`; re-read cited symbols when changing behavior. Enrollment extraction anchors re-read at `df91933d7` and accompanying changes.
Chat allocation and membership paths re-read at `ae8cc5a25cbb4c6aad6f2b65d8fe262377f48326` and accompanying changes. Service-only proof and the old server box's refusal verified at `017926b0a` and accompanying changes.

[FACT] The server explicitly allows verified same-space operators to use
`chat.ensure`, `.status`, `.enroll`, `.revoke`, `.connect` and `.disconnect`.
Human `chat.stream`, nickname/view/attachment resolution, desired-only recovery
and controller receipt acknowledgment remain outside that authority. Public
commands use the shared typed transport; no chat prefix grants future methods.
The worker carries the listener's trusted principal, and chat services recheck
the effective grant, running container, incarnation and RO operator endpoint
after acquiring the native space lock. Mutations retain admission and durable
receipts, with no automatic replay. [1](#source-1) [2](#source-2) [11](#source-11)

[FACT] First operator setup needs explicit `--human NAME`; the guest username
cannot become the human identity by default. Existing rooms retain their human.
Enrollment and revocation update membership in place for the caller's own
box or a peer. Public revocation preserves the member selector and removes
private files after the server confirms the withdrawal.
[2](#source-2) [3](#source-3) [9](#source-9)

[FACT] `chat enroll BOX --connect [--client space]` checks client options
before enrollment. The second operation requires acknowledgment of the
member and the same running target. Stopped or absent targets get the
ordinary start remedy. JSON emits enrollment and a connection result or
error. Agents choose and arm their own listeners. [19](#source-19)

[FACT] Connect/disconnect is distinct from durable membership. It selects one
active immutable member and matching running declaration/container, verifies
its current private chat binds, then invokes fixed packaged AIRC argv through
confined SSH. Connect additionally requires exact current proof from the VM
chat service. Disconnect does not need a ready server and stops only the chosen
named client. Requests accept a box and bounded client name, never config/state
paths or credentials. `--` keeps a leading-hyphen client name positional. Both
actions and the image's launcher use the verified membership store under
`/var/lib/yoloctl/box-data/airc`. Listening remains a separate action. Bounded diagnostics use
stderr and stdout contains one acknowledged action. [4](#source-4)

[FACT] Arbitrary operator execution and terminal attachment cannot target the
reserved managed server, including a dormant reservation or missing/reused
declaration. Inspected stale server-role labels or human/config/data/control
binds also protect a target when room metadata is absent; unfiltered runtime
inventory includes targets missing the primary box label. Unreadable room
metadata or uncertain target runtime refuses execution. For the host as for
an operator, exec and attach of a room's old server box get the `space
upgrade` remedy. Ordinary participant credential/endpoint binds do not carry
human authority. Internal fixed chat service commands remain available. [5](#source-5)

[FACT] Operator exec acquires native setup locking; operator attachment skips
the unlocked live-holder shortcut. Execution/attachment guards run before
session revival and actual socket selection, and setup is released only after
the target socket is connected. Native socket selection, including human
attachments, ends with its caller or a two-minute fail-safe, because box attach's
owned setup can outlive its client; the bound is independent of the subsequent
stream lifetime. Release failures close selected attachment/exec transports before
streaming; exec setup does not synchronize roles. Finite lifecycle suppresses
incidental server attachment with a diagnostic; explicit exec/attach/box-use/run
still rejects.
Reserved declaration validation precedes a forced image build. Existing exact
workload validation and copy's omitted ID continue to protect projection.
[6](#source-6) [7](#source-7) [8](#source-8) [12](#source-12)
[13](#source-13) [14](#source-14) [15](#source-15)

[FACT] Focused regressions exercise the allowlist, foreign scope, human/default
identity, in-place self-enrollment, stale participant identities, fixed argv,
bounded output/failure without replay, protected binds, explicit versus
incidental attachment, unlabelled runtimes, bounded setup and release before
streaming. Fixtures substitute runtime calls; they establish no live VM,
confinement or AIRC connection proof.
[10](#source-10) [16](#source-16) [17](#source-17) [18](#source-18)
[20](#source-20)

## Sources

1. <a id="source-1"></a> [Registry and worker](../../cmd/yoloctl/controller_internal.go#L46) — `controllerOperations`, `runControllerWorker`.
2. <a id="source-2"></a> [Operator preflight](../../cmd/yoloctl/chat_operator.go#L43) — `checkOperatorChatRuntime`, `validateOperatorChatRuntime`.
3. <a id="source-3"></a> [Runtime membership](../../cmd/yoloctl/chat_runtime.go#L66) — `runControllerChatRuntime`, `enrollBox` (L362–408), and `publishChatMembership` (L412–424).
4. <a id="source-4"></a> [Participation](../../cmd/yoloctl/chat_participation.go#L93) — dispatcher, `resolveChatParticipant`, server proof and `executeChatParticipation`.
5. <a id="source-5"></a> [Protected target](../../cmd/yoloctl/chat_operator_server.go#L35) — `operatorManagedServerTarget`, `protectedManagedServerTarget`, `guardOperatorChatExecution` and `guardRetiredChatServer`.
6. <a id="source-6"></a> [Native admission](../../cmd/yoloctl/space_operation.go#L78) — `registerSpaceOperations`.
7. <a id="source-7"></a> [Attachment](../../cmd/yoloctl/session_client.go#L53) — `prepareAutoAttach`, `selectSessionTransport`, `ensureAndAttachSession`.
8. <a id="source-8"></a> [Rebuild](../../cmd/yoloctl/agentbox_reconcile.go#L215) — `runRebuild`.
9. <a id="source-9"></a> [Installed guidance](../../assets/embed.go#L19) — `BoxOperatorSkill` embeds the managed chat workflow and independent peer-session rule.
10. <a id="source-10"></a> [Authority tests](../../cmd/yoloctl/chat_operator_test.go#L13-L81) — allowlist, scope, first human identity and in-place self-enrollment.
11. <a id="source-11"></a> [Typed frontend](../../cmd/yoloctl/chat.go#L172) — `callChatControllerInto`.
12. <a id="source-12"></a> [Exec](../../cmd/yoloctl/run.go#L111) — `execInAgentboxInteractive`.
13. <a id="source-13"></a> [Finite tail](../../cmd/yoloctl/agentbox.go#L315) — `maybeAutoAttach`.
14. <a id="source-14"></a> [Server declaration](../../internal/agentbox/chat.go#L120) — `ValidateChatServer`.
15. <a id="source-15"></a> [Copy](../../cmd/yoloctl/agentbox_copy.go#L218) — `copyOptionsFromSource`.
16. <a id="source-16"></a> [Participation tests](../../cmd/yoloctl/chat_participation_test.go#L28) — identity, fixed argv, bounded output and no replay; `chat_participation_airc_test.go` runs that argv with the pinned client beside OpenCode's environment.
17. <a id="source-17"></a> [Server guard tests](../../cmd/yoloctl/chat_operator_server_test.go#L19) — protected targets, attachment intent and selection ordering.
18. <a id="source-18"></a> [Combined identity and target selection](../../cmd/yoloctl/chat_attach_test.go#L88) — `TestChatAttachGuardedSelectionPinsValidatedIdentity`.
19. <a id="source-19"></a> [Enrollment shortcut](../../cmd/yoloctl/chat_enroll_connect.go#L27) — `runChatEnrollCommand`, active acknowledgment, separate receipts and partial JSON.
20. <a id="source-20"></a> [Shortcut CLI regressions](../../cmd/yoloctl/chat_enroll_connect_test.go#L49) — validation before mutation, sequencing, uncertain outcomes, partial success, operator routing and plain output.
