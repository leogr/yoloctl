# Managed chat roles, nicknames and attachment

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; native nickname entry points verified at `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited symbols when changing behavior. Chat wait lifetimes re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. Choice operator history was checked at `e1a17226ff4f92ed9f763d15d89321e6ee78cc3d` and accompanying changes.
Chat CLI, runtime and service anchors re-checked at `7fc8530f` and accompanying changes.

[FACT] An enrolled box receives configured IRC channel `+o` only when its
current declaration ID matches membership, its effective capabilities include
`yolo.space.operator`, and its running container has matching scope,
operator-incarnation/endpoint and exact managed-chat labels/binds. Shared
accounts and nicknames confer no authority. This is channel moderation, not
server OPER or controller authorization. Human channel ownership remains
configured independently. [1](#source-1) [2](#source-2)

[FACT] The native room stores a controller-derived `channel_operator` snapshot.
Changed roles advance generation, publish private configuration and reload the
verified server once, followed by exact generation/digest proof. Existing
box mutation guards, box editor application and chat membership/settings/ensure
own synchronization. Attachment setup propagates synchronization errors before
releasing admission for its stream. Exec selection, participation connections,
dry-run and status do not repair roles.
External runtime changes remain pending until a managed mutation/ensure
synchronizes them. Failed inventory or
inspection cannot grant authority. Failed application retains desired state and
reports pending recovery; unchanged roles do not automatically replay an earlier
uncertain reload. Missing/stopped servers retain published configuration for
explicit start. Identity/binds and authoritative service state precede control.
Stopped/absent holders get one verified status probe: only dial ENOENT/ECONNREFUSED
defer with a pending notice; live orphan servers reload once. Other errors fail.
Active/activating holders get a two-minute startup wait with retryable
read-only probes. Other role checks follow the initiating context. When
authorized attach setup outlives its viewer, each external check or exchange
has its own two-minute fail-safe. Reload
acknowledgment and fresh proof must match the readiness incarnation; no holder
starts. [1](#source-1) [23](#source-23) Container preparation and every fresh server-holder launch
refuse stale/unavailable published bytes after an interrupted publication,
including normal child exit inside a still-running container. Existing live
holders are reused without a new launch or implicit reload; explicit ensure
renders before recovery.
A desired snapshot is not proof of live MODE removal.
[1](#source-1) [3](#source-3) [4](#source-4) [13](#source-13)
[17](#source-17) [18](#source-18)

[FACT] After verifying application, the controller reads the published ACL using
the same configuration digest and unions its effective operator slots into a private
`chat-state/<room-id>/operators-ever/<channel-id>.json` file per channel.
The slots refer to the append-only enrollment ledger. The manifest,
generation and operation receipt are untouched. A stopped or unconfirmed
application adds no evidence. An ordinary box-backed server launch records
its grants under the operation guard after the verified control peer reports
matching applied status. A pre-launch publication check alone adds nothing.
Explicit `chat ensure` can also seed or retry history from matching status
without another reload. A history write failure is reported separately from
the applied change.
[29](#source-29) [30](#source-30) [31](#source-31) [32](#source-32)

[FACT] Host-only `chat nickname NICK` uses admitted, receipted `chat.nickname`
with `nickname` and optional `generation`. The host native view's `/nick NAME`
and Settings › Nickname use that same operation, then explicitly reconnect
after a successful save. [27](#source-27) It changes the human's saved display
preference, preserving canonical name, room/member/account IDs and tokens.
Supported nicknames are 1–24 ASCII letters, digits, underscores and hyphens,
starting with a letter or underscore. Case-insensitive collisions with another
member's nickname or any immutable account are rejected. The next human stream
registers it [26](#source-26); existing clients keep the nickname they
connected with. The UI must explicitly save
and reconnect without replaying sends; no server/box restart or unsupported
JSONL NICK operation is introduced. Generated identity metadata includes the
chosen `nick` and enrolled `box_id`. Import preserves the nickname but clears
runtime-derived operator grants for the independent restored space.
[2](#source-2) [5](#source-5) [6](#source-6) [11](#source-11)
[12](#source-12) [14](#source-14)

[FACT] Host-admin `chat.attach-target` accepts only an immutable `member_id`
and never waits for the native space lock. With the click's request context
it reads one strict manifest snapshot and a complete runtime inventory, then
re-reads the manifest:
a changed room, an unavailable inventory or the deadline is an error, never a
stopped box. It returns room/member/box IDs, state and a box name only when the
current declaration matches. Human, unknown, revoked and replaced identities
cannot select a box by display name. A matching declaration with absent runtime
has a nonempty box and `missing` state; an absent/replaced declaration has no
box target. The preview grants nothing; the guarded attach below rechecks under
the lock. [7](#source-7) [24](#source-24) [25](#source-25)

[FACT] The host chat view allows one minute to look up the optional default
workdir for file links. If the lookup fails, the transcript still opens
with the links-unavailable notice. The view cancels the lookup on exit.
[28](#source-28)

[FACT] Typed attachment carries all three IDs in hidden ordinary-attach guard
flags. The native mutation guard bypasses the unguarded live-holder shortcut,
rechecks membership and declaration identity, and verifies existing chat binds
using the command's context before session setup is authorized. `--chat-allow-start` records explicit start
consent; without it, a target that stopped after lookup is refused. These fields
constrain an already-authorized attachment and grant no new authority. UI tab
reuse must also perform fresh validation instead of dropping these guards.
An attachment to an exact running session adds its launch and holder and
never starts one; see [exact-session attachment](exact-session-attach.md).
Native socket selection remains under the identity guard's lock, has a bounded
setup context, and completes before release. A release error closes the selected
transport before streaming. [3](#source-3) [7](#source-7) [20](#source-20)

[FACT] Focused regressions exercise private nickname publication/recovery,
identity/token retention, role revocation/import, partial inventories, live-bind
verification and lookup/action name reuse. A combined guarded-attachment fixture
uses private native declarations and inert inspection to check selection before
release-induced name reuse. The opt-in AIRC control fixture
observes connected-peer `+o`/`-o` and account revocation over private Unix
listeners; its peer verifier is stubbed. The real channel fixture checks
human/operator MODE, NAMES and WHO in default/new channels, ordinary first
join, part/rejoin and connected role grant/revoke. [22](#source-22)
These checks do not establish VM
confinement, actual UID/cgroup verification, UI reconnection or tab routing.
[8](#source-8) [9](#source-9) [10](#source-10) [15](#source-15) [16](#source-16)
[19](#source-19)
[21](#source-21)

## Sources

1. <a id="source-1"></a> [Role synchronization](../../cmd/yoloctl/chat_roles.go#L26) — `desiredChatOperators`, `synchronizeChatRoles`, `applyChangedChatRoles`, `syncNativeChatRoles`.
2. <a id="source-2"></a> [Native settings](../../internal/managedchat/settings.go#L26) — `SetHumanNickname`, `SetOperators`.
3. <a id="source-3"></a> [Mutation guard](../../cmd/yoloctl/space_operation.go#L57) — `releaseSpaceOperation`, `registerSpaceOperations`.
4. <a id="source-4"></a> [Observation](../../cmd/yoloctl/chat_status.go#L22) — `observeManagedChat`.
5. <a id="source-5"></a> [CLI](../../cmd/yoloctl/chat.go#L26) — `newChatCmd`.
6. <a id="source-6"></a> [Trusted header](../../internal/chatstream/protocol.go#L41) — `RoomHeader`.
7. <a id="source-7"></a> [Attachment boundary](../../cmd/yoloctl/chat_attach.go#L20) — lookup, complete guard validation and action-time checks.
8. <a id="source-8"></a> [Settings regressions](../../internal/managedchat/settings_test.go#L17).
9. <a id="source-9"></a> [Role regressions](../../cmd/yoloctl/chat_roles_test.go#L27).
10. <a id="source-10"></a> [Real AIRC fixture](../../internal/managedchat/airc_integration_test.go#L22) — `TestRealAIRCControlContract`.
11. <a id="source-11"></a> [Renderer](../../internal/managedchat/render.go#L193) — private nick/role metadata and `VerifyPublished`.
12. <a id="source-12"></a> [Import](../../internal/managedchat/model.go#L208) — `Reidentify`.
13. <a id="source-13"></a> [Editor](../../cmd/yoloctl/controller_documents.go#L149) — deferred synchronization.
14. <a id="source-14"></a> [Dispatcher](../../cmd/yoloctl/chat_runtime.go#L65) — `runControllerChatRuntime`.
15. <a id="source-15"></a> [Header regression](../../internal/chatstream/settings_test.go#L9).
16. <a id="source-16"></a> [Attachment regressions](../../cmd/yoloctl/chat_attach_test.go#L26).
17. <a id="source-17"></a> [Server preparation](../../internal/agentbox/chat.go#L104-L130) — shared `VerifyChatServerStart` publication and reader checks.
18. <a id="source-18"></a> [Fresh holder launch](../../cmd/yoloctl/session_client.go#L456) — publication verification even when the container is running.
19. <a id="source-19"></a> [Holder revival regression](../../cmd/yoloctl/chat_session_publication_test.go#L29) — actual session path with isolated native files and inert service-command spies.
20. <a id="source-20"></a> [Locked transport selection](../../cmd/yoloctl/session_client.go#L82) — `selectSessionTransport`.
21. <a id="source-21"></a> [Release failure regressions](../../cmd/yoloctl/chat_operator_server_test.go#L334) — selection/attachment/exec close connected transports before streaming on release errors.
22. <a id="source-22"></a> [Real channel role fixture](../../internal/managedchat/airc_channel_integration_test.go#L108) — `TestRealAIRCChannelAdditionAndACLRemovalWithoutRevocation`; production rendering plus isolated aircd, stubbed peer verification.
23. <a id="source-23"></a> [Holder readiness regressions](../../cmd/yoloctl/chat_roles_readiness_test.go#L30) — lifecycle guard, real publication/private Unix control, inert runtime/service inspection, including live orphans.
24. <a id="source-24"></a> [Lock-free lookup](../../cmd/yoloctl/chat_attach_observe.go#L22-L71) — `observeChatAttachTarget`, dispatched before the lock in chat_runtime.go `runControllerChatRuntime`.
25. <a id="source-25"></a> [Lookup regressions](../../cmd/yoloctl/chat_attach_observe_test.go#L82) — held lock, deadline, unavailable inventory, room change, name reuse, revocation.
26. <a id="source-26"></a> [Stream nickname](../../cmd/yoloctl/chat_stream.go#L50-L74) — `runControllerChatStream` registers `RoomHeader`'s saved human nickname.
27. <a id="source-27"></a> [Native nickname save](../../cmd/yoloctl/chat_view.go#L236-L249) — `runChatView` wires `SaveNick` to `chat.nickname` and returns `NickSavedMsg`; chatui/model.go `slashCommand`/`nickSaved` and overlay.go `saveNick`/`activateSetting`; nickname_display_test.go `TestNicknameSaveReconnectRefreshesOpenLabels` exercises the component with fake callbacks, not the host/controller stream.
28. <a id="source-28"></a> [File link settings](../../cmd/yoloctl/chat_view.go#L174-L195) — optional workdir and link-admission setup.

29. <a id="source-29"></a> [Verified channel history](../../cmd/yoloctl/chat_choice_operator_store.go#L65-L154) — derived from the exact rendered operators, scoped ledger and atomic private union.
30. <a id="source-30"></a> [Recording after application](../../cmd/yoloctl/chat_choice_operators.go#L24-L80) — ordinary startup checks the applied digest; history failure is reported separately.
31. <a id="source-31"></a> [Service ensure](../../cmd/yoloctl/chat_service.go#L140-L190) — matching status and successful application paths record evidence.
32. <a id="source-32"></a> [Box-backed ensure](../../cmd/yoloctl/chat_runtime.go#L630-L654) — matching status without a reload; `TestChoiceOperatorsFirstSeedViaMatchingEnsure` covers both schemas.
