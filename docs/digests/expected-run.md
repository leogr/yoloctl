# Expected run per box

Verification: `32f245c3415ce3a1caf7bd1eec2d4b086cf50188` and accompanying changes; the restart checks verified on `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes; lifecycle capture checked at `40e50190` and accompanying changes. Chat records without a server box re-read at `017926b0a` and accompanying changes. Restart extraction anchors re-read at `df91933d7` and accompanying changes. Requested-change planning verified at `2ce25d045fd50f81c148467cdac763bc978291dc` and accompanying changes.

[FACT] A run is the full container ID with the run's own start time and PID
from inspect: a stopped container started again keeps its ID but not its start
time. Inspect decodes both from `State` for every runtime.
[1](#source-1) [5](#source-5)

[FACT] Each wrapped operation and chat connect/disconnect keep a
per-box record of the run they expect. The container client records the run it
started (read back by ID) and "none" on its own stop; reads record a running
box's run only when nothing is recorded yet: `LiveInspector`'s reads and the
first read that classifies a pre-native box (`actualLegacyRuntimeFirst`). A box without a record is checked by nothing.
It also keeps the last run it started for each box across its own stops
(`Started`), which binds the [pre-native](pre-native-boxes.md) remedy
recreate's cleanup; `SameRun` applies `Check`'s identity rule to a read.
[1](#source-1) [2](#source-2)

[FACT] Set and controller edit keep their expected-run record across unlocked
image preparation. Each re-entry recomputes the requested changes on rechecked
declarations and runtime. A run that disappeared during image preparation
ends that request before saving or replacing the box. [11](#source-11)

[FACT] Before a port forward, the agent version read and install, the session
holder start, each managed chat exec, a restart's own
stop (`box restart` and the restart before a new main session) and a policy
restart's session cleanup, the box's container is read and compared: absent, not running, another ID or a new run
ends the operation with `box NAME stopped during the operation, after its last
start or read, before STEP`, a plain failure with no uncertainty. The read is
not atomic with the effect. An unreadable box before the agent update still
skips it. [2](#source-2) [3](#source-3) [4](#source-4) [6](#source-6)

[FACT] A native policy restart and a native start of an existing box launch only
the box's saved policy: a known or uncertain launch failure, or a cancellation
after the old runtime stopped, never launches the previous policy again; the
launch's own cleanup ran and the box's state is what a read shows. A
[pre-native box](pre-native-boxes.md) is never started or restarted. Engine-call
records nest, so box start still sees the launch's start. [3](#source-3) [4](#source-4)

[FACT] Tests use a fake engine; they are not live VM validation.
[4](#source-4)

[FACT] With lifecycle capture enabled, an explicit `box stop` supplies
`box.stopped` when it selects a running target, requests its stop and then
verifies the same run is inactive or its container is absent. This includes an
exit between the running read and the engine stop. An already stopped target,
a paused task or an uncertain final read supplies no fact. The controller
deduplicates ordinary and busy stops by declaration and ending run.
[7](#source-7) [8](#source-8) [9](#source-9) [10](#source-10)

## Sources

1. <a id="source-1"></a> [internal/container/expected_runs.go](../../internal/container/expected_runs.go#L1) — `Run`, `ExpectedRuns`, `StoppedDuringOperation`, `CheckExpectedRun`; recording in `Client.Start`, `createOrRun`, `Stop`, `StopContainerID`.
2. <a id="source-2"></a> [cmd/yoloctl/space_operation.go](../../cmd/yoloctl/space_operation.go#L78) — record per wrapped operation; chat records in chat_participation.go `applyChatParticipation`.
3. <a id="source-3"></a> [internal/agentbox/live.go](../../internal/agentbox/live.go#L1) — `AddPortForward` check, `LiveInspector.Inspect` read, native-only `Restart`; `openshell_policy_restart_transaction_linux.go` `completeNativePolicyRestart`; `openshell_start.go` `retainNativePreparedStart`.
4. <a id="source-4"></a> [cmd/yoloctl/expected_run_test.go](../../cmd/yoloctl/expected_run_test.go#L1) — agent update, holder start, chat exec; `restart_expected_run_test.go` restarts beside a stop; `internal/container/expected_runs_test.go`, agentbox `expected_run_port_test.go`, `openshell_policy_restart_transaction_linux_test.go`, `openshell_prepared_start_test.go`.
5. <a id="source-5"></a> [Run-marker evidence](../../internal/container/container.go#L757) — `Details.PID`, `Details.StartedAt` decoded from `State`.
6. <a id="source-6"></a> [Restart checks](../../cmd/yoloctl/agentbox.go#L2993-L3004) — `restartManaged` checks the expected run before `stopAgentboxRuntimeRetiring`; `restartForMainSession` in session_client.go; `managedApplier.Restart` before the session cleanup.

7. <a id="source-7"></a> [Ordinary stop](../../cmd/yoloctl/box_stop_result.go#L115-L215) — `stopAgentboxForResult`, `runBoxStop`.
8. <a id="source-8"></a> [Busy stop](../../cmd/yoloctl/box_stop_beside.go#L94-L161) — `stopTargetBeside` selects once and reports a separately observed terminal state.
9. <a id="source-9"></a> [Exact stop evidence](../../cmd/yoloctl/lifecycle_events.go#L105-L121) — `stoppedRunEvidence` checks the selected run and terminal read.
10. <a id="source-10"></a> [Controller deduplication](../../internal/controller/lifecycle_events.go#L108-L144) — `LifecycleScheduler.enqueue` keys stops by declaration and run.

11. <a id="source-11"></a> [Change preparation](../../cmd/yoloctl/controller_images.go#L344-L363) — `runPreparedControllerWorker`, `resolveBoxChangeState` in agentbox_reconcile.go and `TestRequestedChangeKeepsRunAcrossImagePreparation` in controller_images_test.go.
