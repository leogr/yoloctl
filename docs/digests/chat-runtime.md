# Managed chat runtime

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; output and recreate-offer claims re-read at `eddfb42a14f31c9f8d85069f2a861931367da86d`; re-read cited symbols when changing behavior. Shared-source anchors checked at `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes. Chat wait lifetimes re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes.
Chat CLI, runtime and service anchors re-checked at `7fc8530f` and accompanying changes.

Mounts, rendering, roles and the applied-status proof are in
[membership application](chat-application.md); the confined human stream, its
failures and away/back are in [human stream](chat-stream.md).

SYSTEM posting checked at `ed763248` and accompanying changes. Feature warnings and source anchors checked on rc.6 stack tree `fe7f05e7ab32294b66d073f86b2c4d99146f34a4` and accompanying changes.

[FACT] Host-only `chat` inspects before opening; it ensures only absent,
unprepared or provably stopped servers, including recreation of a deleted
reserved server declaration. Unavailable proof requires explicit
inspection, never automatic recovery. Status/catalog read strict atomic native
snapshots without mutation locks. An optional runtime read gets one minute;
expiry leaves runtime evidence pending while preserving verified server
proof and the native roster, including enrolled and revoked member IDs. Caller cancellation and changed snapshots
fail the read. [8](#source-8) [9](#source-9) Finite
ensure/status/enroll/revoke also permit verified same-space operators. All need
a matching running controller; none boots a VM or adopts unrelated boxes. First
creation defaults to box `chat`, channel `#space` and the host username;
operators must supply `--human`. Existing human identity persists. Named-client
connection is separate from membership. [7](#source-7) Typed mutations retain
admission/receipts and reject partial inventories. Waiting for a newly started
server's control socket has a two-minute fail-safe. Silent status attempts can
expire and retry; invalid peer or status proof is refused.
[14](#source-14) Lifecycle/build diagnostics
use stderr; stdout carries only the final result: JSON with `--json`, otherwise
plain text (`writeChatStatus`). Failures produce no success or replay.
[1](#source-1) [2](#source-2) [5](#source-5) [6](#source-6)

[FACT] The controller's SYSTEM callback reads a native room snapshot without
mutation locks. It checks migration, preparedness and runtime enablement, then
selects the VM service or named chat box using the saved backend. Both status
and publish verify the private-socket peer before writing. Live status must
advertise `system-local` for every post and `system-local-joined-account` for
posts addressed to live joins. The callback logs the missing feature once per
daemon incarnation and drops posts for stopped rooms. It honors the caller's
context, with a two-minute fail-safe when the context has no deadline.
[25](#source-25) [26](#source-26) [27](#source-27)

[FACT] First room creation saves an 8 MiB upload cap when the selected reader
supports it. Rooms without a saved cap render the original AIRC settings
and admit up to 4 MiB. Upgrading media and editing membership preserve the
saved choice. Create the room with ordinary `chat ensure` before selecting
its cap. [24](#source-24) Host `chat ensure --file-limit` checks the server is
stopped before it saves the new cap and generation, then applies the exact
projection and starts the server. An 8 MiB room requires an 8 MiB reader. The
guest advertises its reader capability while stopped, and a box server uses
the receipt of its verified mounted relay. [21](#source-21) [22](#source-22) [23](#source-23)

[FACT] Runtime opt-in is durable; dormant rooms acquire no ordinary-box binds.
The confined agentless server uses the approved image, `yolo.chat.skill`,
ephemeral workdir, no ports/grants and fixed argv with umask 077. Native data
survives replacement. Ensure verifies its reserved declaration, labels and binds;
shared validation rejects substituted workloads before save, teardown or
projection. Drift requires explicit recreation. Enrollment adds the client
feature and immutable declaration ID. Existing participant binds change only
through explicit recreation. [2](#source-2) [3](#source-3)

[FACT] Through that child-environment channel the server's children, not
members', also get `TMPDIR` and `SQLITE_TMPDIR` set to `/tmp`; a conflicting
declared or injected value fails creation without naming it. The channel is read
at container creation, so an older server lacks them until an explicit
`box recreate`. Runtime verification, which gates connections, uploads, roles
and status, checks identity and binds only, so such a server keeps serving.
Full inspection reads the actual envelope (exactly one JSON object of strings
holding both values; an uninspected environment is unverified, never healthy)
and requires recreation: `box diff`/`show`/`inspect` and `box.drift` report it,
the start/restart preflight and `chat ensure` refuse (the latter naming the
server box's exact `box diff` and `box recreate … --space` commands). On a
terminal, `chat ensure` without `--json` first reads `chat.status` and offers to
recreate the room's own server box, sending that recreate on yes
(`offerChatServerRecreate`); `yoloctl chat` makes the same offer only when it is
about to run `chat.ensure` (server not ready), so with a ready server pending
recreation it opens without one. No other chat command recreates it. `chat status` sets
`server.recreate_pending` and `server.reason` beside an otherwise ready server.
No value appears in a reason. [2](#source-2) [3](#source-3) [4](#source-4) [10](#source-10) [11](#source-11)

[FACT] Native creation retains controller-derived chat discovery beside private
account overrides in the sealed child bootstrap; account values stay out of
inspected container ENV, argv and labels. Account overrides still replace
arbitrary image/literal envelopes; reserved chat-key collisions refuse before
container creation. Without private injection, the existing inspected-envelope
selection and server temporary-directory checks remain unchanged. [12](#source-12)

[FACT] On the upgrade integration tree, chat server/member warming before
effects runs under the same native creation context that ordinary creation
uses (`defaultCreationContext`), so a cached server/member image is retained
through the native image lease before any effect; the original post-apply
refusal and no-replay rules are unchanged. [13](#source-13)

[FACT] An explicit human open on a qualified Firecracker image selects the
service for a new room. Existing rooms retain their saved backend. Status
and member connect observe the unit without starting it. An inactive service
permits setup; a failed service needs explicit recovery through chat ensure.
The controller verifies the daemon's PID, executable and mapped identity.
Lima preserves the box-backed first-room path and opens restored service rooms
through its provisioned profile. See [VM chat service](chat-service.md).
[15](#source-15) [16](#source-16)

[FACT] Before stopping a running box for enrollment with `--recreate`,
the controller checks the named inspection against the inventory's full
ID or its displayed 12-character ID. The stop checks the inspected full
run before holder and forward cleanup, uses its full ID for runtime
selection and checks that run again before the engine stop. For a
non-native runtime, enrollment dispatches the checked engine stop before
closing the holder. A privileged holder close can end its marked main.
When a stop check finds the run gone or changed before dispatch, enrollment
returns the refusal before saving membership. [17](#source-17)
[18](#source-18) [19](#source-19) [20](#source-20)

## Sources

1. <a id="source-1"></a> [CLI](../../cmd/yoloctl/chat.go#L26) — `newChatCmd`, `callChatController`, `writeChatStatus`; chat_open.go `offerChatServerRecreate`, `openChatHeader`.
2. <a id="source-2"></a> [Runtime service](../../cmd/yoloctl/chat_runtime.go#L65) — dispatcher, `ensureManagedRoom`, `ensureManagedServer`, membership apply/recreate.
3. <a id="source-3"></a> [Box projection](../../internal/agentbox/chat.go#L15) — creation, discovery, drift and live verification.

4. <a id="source-4"></a> [Observation](../../cmd/yoloctl/chat_status.go#L22) — `observeManagedChat`.

5. <a id="source-5"></a> [Lifecycle output](../../cmd/yoloctl/chat_runtime_output_test.go#L22) — create/start, member recreation, build, preflight image removal and failure; VM subprocesses are stubbed.
6. <a id="source-6"></a> [Actual ensure wiring](../../cmd/yoloctl/chat_runtime_output_test.go#L110) — absent/stopped server paths stop at the native-only feature probe after stubbed lifecycle work.

7. <a id="source-7"></a> [Operator chat](operator-chat.md) — explicit authority, self-enrollment and transient participant connections.
8. <a id="source-8"></a> [Observation](../../cmd/yoloctl/chat_observation.go#L30-L165) — bounded snapshot reads.
9. <a id="source-9"></a> [Open](../../cmd/yoloctl/chat_open.go#L17) — inspect-first decision.

10. <a id="source-10"></a> [Server temporary directory](../../internal/agentbox/chat.go#L176-L326) — `chatServerEnvironment`, `addChatEnvironment`, `chatServerRuntimeReason`, `ChatServerDeploymentDrift`, `chatServerEnvironmentReason`; `recreateReason` in diff.go L326; ensure's refusal `managedServerPlanError` in chat_runtime.go L860; `ServerStatus` in managedchat/status.go L19-L30, set in chat_status.go L103-L115 and printed by `writeChatStatus` in `cmd/yoloctl/chat.go` L239.
11. <a id="source-11"></a> [Temporary directory regressions](../../internal/agentbox/chat_env_test.go#L90-L213) — generated maps, conflicts, envelope cases, Diff and the start preflight, the unchanged literal; native `TestChatServerTemporaryDirectoryIsDeploymentDrift` in cmd/yoloctl/chat_server_tmpdir_test.go: an older server verifies, connects and shows status drift, ensure's decision refuses it, and explicit recreation replaces it.

12. <a id="source-12"></a> [Native chat environment](../../internal/agentbox/openshell_chat_environment_linux.go#L10-L45) — `retainChatEnvironment`; called after chat option assembly in `openshell_create_linux.go`. `openshell_chat_environment_linux_test.go` covers actual plan/bootstrap, account secrecy, reserved collisions and unchanged no-injection/server selection.
13. <a id="source-13"></a> [Native chat warming](../../cmd/yoloctl/chat_runtime.go#L1089) — `runControllerChatRuntime` and `warmChatServer` call `warmBoxBeforeEffects` with `defaultCreationContext`; `TestNativeChatPrewarmRetainsCachedImageBeforeApply` in cmd/yoloctl/chat_native_warm_test.go at L20, re-read at `eb2f9469`.
14. <a id="source-14"></a> [Server socket readiness](../../cmd/yoloctl/chat_runtime.go#L991-L1020) — `waitManagedServer`.
15. <a id="source-15"></a> [Backend selection](../../cmd/yoloctl/chat_service.go#L29) — selection, status, launch and reload. The host opener's upgrade remedy is in chat_open.go.
16. <a id="source-16"></a> [Control peer](../../cmd/yoloctl/chat_service_peer_linux.go#L16) — PID, executable and credentials. Guest projection is in vmguest/chat_service_linux.go.
17. <a id="source-17"></a> [Running enrollment check](../../cmd/yoloctl/chat_runtime.go#L826-L854).
18. <a id="source-18"></a> [Run-bound stop](../../internal/container/stop_run.go#L13-L75) — `WithRequiredStopRun`, `InspectStopTarget`, `resolveStopContainerID`; pre-effect readers in openshell_stop_native.go and openshell_stop.go, dispatch in `container.Client.Stop`.
19. <a id="source-19"></a> [Enrollment apply](../../cmd/yoloctl/chat_runtime.go#L321-L348) — checks stop success before publishing membership. `TestChatEnrollmentMatchesListedContainerBeforeStopThroughLifecycle` exercises the stop through a fake engine.
20. <a id="source-20"></a> [Non-native enrollment stop order](../../cmd/yoloctl/agentbox.go#L2749-L2758) — checked engine stop before holder cleanup.
21. <a id="source-21"></a> [File limit selection](../../cmd/yoloctl/chat_artifact_limit.go#L17-L102) — first reservation, stopped writer and actual readers. Re-read at `86c1afda7764ed5ba941b126a6f65cfdf6a49f75` and accompanying changes.
22. <a id="source-22"></a> [Native room store](../../internal/managedchat/store.go#L335-L353) — `SelectArtifactLimit` saves under the generation check. First reservation sets the cap in `EnsureBackendWithArtifactLimit`.
23. <a id="source-23"></a> [Native room projection](../../internal/managedchat/render.go#L253-L257) — the saved cap becomes the optional AIRC setting in `serverArtifacts`.
24. <a id="source-24"></a> [Room existence check](../../cmd/yoloctl/chat_runtime.go#L154-L174) — the host command requires an existing room before image preparation.
25. <a id="source-25"></a> [Controller SYSTEM callback](../../cmd/yoloctl/chat_system_post.go#L21-L86) — `post` and `chatSystemControl`.
26. <a id="source-26"></a> [Verified publish exchange](../../internal/chatpublish/publish.go#L130-L167) — `exchange` uses the selected control's peer verifier.
27. <a id="source-27"></a> [Verified status exchange](../../internal/managedchat/control.go#L155-L209) — the control client checks the selected peer before writing.
