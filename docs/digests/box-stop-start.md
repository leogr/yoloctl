# Box stop and start results

Verification: `54e0df18de728fadc88d0fae984ece2cee237083` and accompanying changes; result-policy users, storage failure and source symbols re-read at `eddfb42a14f31c9f8d85069f2a861931367da86d`; space teardown's busy unmount at `ce84dbee72fc9441110b929d9a986eb0799dfb05` and accompanying changes; re-read cited sources when changing behavior.
Detached cleanup waits verified at `c33648af` and accompanying changes.
Namespace pin recovery and the retirement worker source verified at `856a69a53ffc78fd88d89e7b3573ea4dd018b66d` and accompanying changes.
Restart's stop and `Stop` re-read at `bcb511e3` and accompanying changes.
Updated worker and controller anchors checked at `eb2f9469` and accompanying changes.
Stable text declaration upgrade and final stops verified on `df91933d70c1c43e769e7f112271a3415307ebf3` and the accompanying foundation and upgrade changes.

[FACT] `box stop` runs each step once, in order: read the box's exact container;
withdraw the session holder; withdraw the box's forwards; one engine stop when the
read saw it running (on `unconfined_network` the namespace retirement performs it);
on the native route remove the endpoint socket; clean the session state; on the
generic route reap orphan network namespaces; read again. A failing step is
recorded and the next one runs. The last read determines success: a stopped or
absent container exits 0 and prints one warning per leftover. When both
reads affirm container absence and the declaration leaf is absent, the notice
is `box "NAME" does not exist in space "SPACE"`. Otherwise a successful
ordinary stop says `box NAME stopped`. A running container fails with
`stop failed: box NAME is still running` and the step notes. A failed
first read changes nothing; a failed last read fails the command. No step's error, including a typed uncertainty marker, leaves it.
[1](#source-1) [2](#source-2) [6](#source-6)

[FACT] The command then synchronizes the chat roles before it releases the
space lock. If that fails after a successful stop, the stop still exits 0,
records its completion and publishes `box.stopped`. One warning names the cause
and its remedy: `space upgrade` for a schema 1 box, `box edit` for an invalid
declaration, the original declaration from a backup when `box edit` cannot
establish its identity, otherwise `chat ensure`. A failed stop and every other
command keep the synchronization error. [24](#source-24)

[FACT] The engine stop targets the full ID of the first read: it inspects that ID,
never the name, requires the box and space labels, and stops nothing when the
ID now belongs to another box or no longer runs; a replacement is never stopped.
It keeps the native ownership checks but drops the precondition that no forward
is listed and does not remove the endpoint. Storage verification runs at its usual
points; a failure before the engine stop stops the container, still the box's by
its engine labels, once by ID and reports the runtime-record checks or, on
`unconfined_network`, the namespace retirement as a leftover; one after it is a
leftover and stops nothing again. [3](#source-3) [5](#source-5) [12](#source-12)

[FACT] Every engine stop, whichever command asks for it, waits at most two
minutes beyond its grace of 30 seconds (none when forced), then fails with
`StopUnfinished`: `the container has not ended two minutes after kill -9;
stopping the space ends it`. `nerdctl stop` itself waits without a limit after
its SIGKILL, and a process that waits in the kernel does not end by it. `box
stop` then reports the box as still running, whatever the last read shows while
the same container is there; restart, recreate and destroy
fail there and start or remove nothing. A caller that leaves earlier keeps its
own error. [25](#source-25)

[FACT] The endpoint socket is removed by its own step after its own storage
verification, and only when the directory, opened
without following links, holds a socket, the exact container reads not running,
no forward of the box is listed, the reopened directory is the same file, and the
socket is the protected runtime socket. Otherwise it is kept and named; with no
container it is kept for recreate or destroy. Generation directories of earlier
starts are retained. [3](#source-3) [7](#source-7)

[FACT] The host-only final upgrade stop reuses the result-mode stop with a
binding to the original running target and a recheck that recreation is still
needed. The first read must match before holder and forward withdrawal. An
already ended run or an uncertain result earns no stop report. An acknowledged
stop and a final observation of the same inactive retained container earn a
stop line. This operation publishes no explicit `box.stopped` trigger.
[23](#source-23)

[FACT] `box start` of a stopped container first removes the holder unit that the
holder inventory lists and, on the native route, the endpoint socket under the
same checks; one it cannot remove fails the start before any engine start. The
container client records the engine starts and stops of the attempt (engine
start, activation, readiness, session start and autoupdate, for a stopped or a
missing container) right before invoking the engine; a stop counts only after
the latest start. After an engine start, any failure, or a final read that is not running,
is rolled back with the `box stop` steps, which make no engine stop when the
start's own cleanup already invoked one: `start failed: REASON` with the
rollback's leftovers, plus `; box NAME is still running` when its read still sees
it running. Without an engine start the start's own error stands, including
recreate-only drift and pre-engine native refusals.
[1](#source-1) [4](#source-4) [6](#source-6) [8](#source-8) [13](#source-13)

[FACT] On `unconfined_network`, a same-boot namespace pin that a dead process
left mid-step is settled by the retirement that start, stop of a running box,
recreate and destroy already run, from the current kernel observation and after
a fresh Stop. [21](#source-21)

[FACT] A foreground native stop checks storage under the caller's deadline.
After a failed start, the detached cleanup gives each engine inspection,
Stop request and namespace retirement worker a fresh two-minute allowance.
A lost Stop or retirement reply leaves the start uncertain. The cleanup
attempts each effect once. [3](#source-3) [17](#source-17) [18](#source-18)

[FACT] Whole-container removal keeps the original Stop acknowledgement
through retirement and the pre-removal snapshots. Storage verification and
the exact engine inspection each get a fresh wait in that detached work.
After the exact-CID removal reply, each metadata check gets a fresh storage
wait under the same removal acknowledgement. [19](#source-19) [20](#source-20)

[FACT] Restart, recreate, destroy, account and space teardown keep today's
native stop with its forward precondition, endpoint removal and early returns.
Space teardown alone counts a box as stopped when that stop's only failure is
a busy namespace unmount after its verified stop. [22](#source-22)
Restart's completed native stop spares its own start a second one, and that
start acts only on the stopped run ([restart retirement](restart-retirement.md)).
The `box start` command passes the result policy; the one other user is a
recreate accepted from the pre-native recreation offer (hidden
`--legacy-remedy`), whose failure after the replacement started stops only that
exact run through `runStartForResult`. [4](#source-4) [5](#source-5) [8](#source-8)

[FACT] A `box.start` or `box.stop` receipt that ended without a result after its
effects were authorized (not setup-complete, scoped, no image writes) is
classified `interrupted` at server finalization and at recovery. It is final,
evictable, holds nothing and needs no review; its caller gets an interrupted
failure with a closing observation or state-read advice. Recorded-completion and
live not-applied evidence keeps precedence; stored waiting history after
restart closes interrupted. Live pending admissions still reserve. The shared
interruption rule now applies to every operation, including restart and recreate.
[9](#source-9) [10](#source-10) [11](#source-11)

[FACT] `box stop` tries the space lock once. Free: the steps above. Held
(contention only; other lock failures fail): a branch revalidates an operator,
gates the named box only, selects the box's container once (T), stops T by ID
if running, reads the box again and records its completion, with no cleanup or
role sync. Absent, T or a replacement not running: stopped ("was not running" if T
already was), leftovers named;
running: failure saying "this stop targeted container T". Engine errors stay
diagnostics; a failed read fails. The `box.stop` gate never waits for running
executions and is admitted during drain; ended outcomes hold nothing. A
receipt-storage failure keeps the record in controller memory and never
refuses the stop (`persistExecution`, `deferExecution` in live_receipts.go). [14](#source-14) [15](#source-15) [16](#source-16)

[FACT] Tests stub the engine; they are not live VM validation.
[6](#source-6) [7](#source-7) [11](#source-11)

## Sources

1. <a id="source-1"></a> [cmd/yoloctl/box_stop_result.go](../../cmd/yoloctl/box_stop_result.go#L44-L281) — `liveBoxStopSteps`, `stopAgentboxForResult`, `runBoxStop`, `removeStartLeftovers`, `runStartForResult`, `settleStartForResult`.
2. <a id="source-2"></a> [cmd/yoloctl/agentbox.go](../../cmd/yoloctl/agentbox.go#L2845-L2856) — `box stop` RunE calls `runBoxStop`.
3. <a id="source-3"></a> [internal/agentbox/openshell_stop_linux.go](../../internal/agentbox/openshell_stop_linux.go#L24-L329) — `stopNativeRuntimeForResult`, `stopForResultWithStorageFallback`, `stopExactContainerWithoutStorage`, `stopNativeRuntimeMode`, `readNativeStopOwnership`. Endpoint removal is at L403–L477.
4. <a id="source-4"></a> [cmd/yoloctl/agentbox.go](../../cmd/yoloctl/agentbox.go#L868-L1070) — `startAgentboxCore` `resultPolicy`; `startExistingAgentboxContainerPrepared`; the recreate's `legacyRemedyFlag` branch (legacy_runtime.go L137).
5. <a id="source-5"></a> [internal/agentbox/openshell_stop.go](../../internal/agentbox/openshell_stop.go#L13-L90) — `Stop` (today's mode) and `StopRetiring`, `StopRuntimeForResult` and `ResultLeftover`.
6. <a id="source-6"></a> [cmd/yoloctl/box_stop_result_test.go](../../cmd/yoloctl/box_stop_result_test.go#L61) — stop step failures, lost replies, reads, absent/exited, start leftovers and rollback.
7. <a id="source-7"></a> [internal/agentbox/openshell_stop_endpoint_linux_test.go](../../internal/agentbox/openshell_stop_endpoint_linux_test.go#L52) — endpoint kept unless every check holds.
8. <a id="source-8"></a> [cmd/yoloctl/agentbox_start_test.go](../../cmd/yoloctl/agentbox_start_test.go#L29) — `TestBoxStartAndRestartPreserveExistingContainer`: start rollback, restart unchanged.
9. <a id="source-9"></a> [internal/controller/receipts.go](../../internal/controller/receipts.go#L80-L186) — `interrupt`, `terminal`.
10. <a id="source-10"></a> [internal/controller/server.go](../../internal/controller/server.go#L1163-L1170) — finalization exit state; interruption text in observation.go; `explainOutcome` in holds.go.
11. <a id="source-11"></a> [internal/controller/interrupted_test.go](../../internal/controller/interrupted_test.go#L13) — classification, holds and reservations.
12. <a id="source-12"></a> [internal/agentbox/openshell_stop_result_test.go](../../internal/agentbox/openshell_stop_result_test.go#L65) — replacement never targeted; `openshell_stop_result_linux_test.go` storage failure and transaction accounting.
13. <a id="source-13"></a> [internal/container/engine_calls.go](../../internal/container/engine_calls.go#L1-L87) — `EngineCalls`, marked in `Client.Start`, `createOrRun`, `Stop`, `StopContainerID`.
14. <a id="source-14"></a> [cmd/yoloctl/box_stop_beside.go](../../cmd/yoloctl/box_stop_beside.go#L1) — `stopBoxBeside`, `stopTargetBeside`; wired in `registerSpaceOperations`.
15. <a id="source-15"></a> [internal/controller/server.go](../../internal/controller/server.go#L268-L273) — `Operation.Beside` in admission. The effect gate uses it at L807–L814 and L832–L840 with `holds.unresolvedOnly`.
16. <a id="source-16"></a> [cmd/yoloctl/box_stop_beside_test.go](../../cmd/yoloctl/box_stop_beside_test.go#L1) — results, wrapper; controller `beside_test.go`.
17. <a id="source-17"></a> [Failed-start result](../../internal/agentbox/openshell_generation_start_transaction_linux.go#L75-L96) — the original failure and lost cleanup reply retain their causes.
18. <a id="source-18"></a> [Retirement worker wait](../../internal/openshell/namespace_retire_linux.go#L392-L413) — `runNativeRetirementChild`: the worker owns its deadline through its exit or reply.
19. <a id="source-19"></a> [Removal ownership checks](../../internal/agentbox/openshell_remove_linux.go#L341-L359) — each detached read owns its wait.
20. <a id="source-20"></a> [Removal acknowledgements](../../internal/openshell/container_remove_protocol_linux.go#L171-L218) — original Stop, CID removal and metadata stages.
21. <a id="source-21"></a> [Namespace pin recovery](namespace-pin-recovery.md) — the stage table, proofs and verified start.
22. <a id="source-22"></a> [Teardown stop result](../../cmd/yoloctl/space_lifecycle.go#L137-L211) — `stopSpaceBoxes`, `onlyStoppedRunMountBusy`; strict native stop unchanged in openshell_stop_native.go `completeNativeCallerStop`.

23. <a id="source-23"></a> [Bound upgrade stop](../../cmd/yoloctl/space_upgrade_stop.go#L98-L299) — `runControllerUpgradeStop`, `boundUpgradeStop`. First-read binding and final observation (`cmd/yoloctl/box_stop_result.go:L115-L188`), verified on `5898f5a36` and accompanying changes.
24. <a id="source-24"></a> [Roles after a stop](../../cmd/yoloctl/space_operation.go#L213-L250) — `release` in `registerSpaceOperations`; `warnChatRolesNotUpdated` and `unprovenIdentity` in chat_roles.go, `chatInventoryError` in controller_chat.go; `TestBoxStopSucceedsWithoutChatRoles` in box_stop_chat_roles_test.go.
25. <a id="source-25"></a> [Engine stop](../../internal/container/stop_id.go#L10-L35) — `stopKillWait`, `StopUnfinished`, `stopEngine`, called by `StopContainerID` and `Stop` (container.go); `plainStopError`, `afterUnfinishedStop` in cmd/yoloctl/box_stop_result.go; stop_unfinished_test.go in both packages; nerdctl's wait: `Stop` in its pkg/containerutil/containerutil.go, the same in 2.4.2 and 2.4.5.
