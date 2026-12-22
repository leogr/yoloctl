# Restart's completed native stop

Verification: `bcb511e3a227526b99438315a29d1ca6c8aa7580` and accompanying changes. Restart extraction anchors re-read at `df91933d7` and accompanying changes.

[FACT] `box restart` stops through `stopAgentboxRuntimeRetiring`, the same
session-aware stop as before. On the native route it also returns a
`NativeRetirement` holding the run that stop selected before its effects. The
retirement is returned only when the whole caller sequence succeeded: holder,
forwards, the engine stop with its ownership and inactive checks, namespace
retirement on `unconfined_network`, endpoint removal and session state. A
failed step, a stop without an engine stop, the legacy route and a missing
container return none. [1](#source-1) [2](#source-2) [3](#source-3)
[4](#source-4)

[FACT] The restart puts the retirement on its start leg's context. It is
never stored, and the first native generation start of the operation takes it
whatever happens next, so no later start in that operation can use it.
`box start`, revive and the policy restart carry none. [5](#source-5)
[6](#source-6)

[FACT] With a retirement, the start acts only on the retired run. Its first
lookup reads the container behind the name once (no read when the listing
shows none). It refuses before any effect when the container:

- is gone;
- is running, or listed running;
- has another ID;
- shows a launch since the stop.

A pre-native or non-native route then refuses the same way. So does a native
selection or previous-run read that differs from the retired run in
container, control root, runtime record, launch, generation or launch
history. Missing or zero history is not counter-evidence. A refusal names
`box start`, or `box restart` for a running box. [7](#source-7)
[8](#source-8) [9](#source-9)

[FACT] The previous-run step still makes one fresh read and verifies that the
selected run is inactive. It skips the native stop only for the retired run.
Without a retirement it stops the run as before. Preflight,
`PrepareNextOwned`, saved-policy, socket and pre-effect checks are unchanged.
A run lost at the handoff fails the read before any effect. [9](#source-9)
[10](#source-10)

[FACT] Tests cover:

- the single-use context;
- the target check for each case above;
- the skip for the retired run, with history kept or erased;
- no stop and no preparation for a replacement or a later launch;
- read and stop failures;
- no retirement from a failed stop.

A command test changes the name's target between the stop and the start. A
replacement or removal then ends the restart with no preparation or effect
call, while no retirement keeps today's start. It substitutes the comparison,
which the agentbox tests cover. No live VM measurement is established by them.
[11](#source-11) [12](#source-12)

## Sources

1. <a id="source-1"></a> [Restart stop](../../cmd/yoloctl/agentbox.go#L2910-L2918) — `stopAgentboxRuntimeRetiring`; `stopAgentboxRuntimeRetiringParts` follows.
2. <a id="source-2"></a> [Caller stop](../../cmd/yoloctl/openshell_stop_native.go#L14-L62) — `tryNativeAgentboxStop`, `completeNativeCallerStopRetiring`; `stopManagedAgentboxContainerRetiring` in managed_applier.go at L394–L398.
3. <a id="source-3"></a> [Applier](../../internal/agentbox/openshell_stop.go#L20-L43) — `StopRetiring`; `Stop` delegates to it.
4. <a id="source-4"></a> [Native stop](../../internal/agentbox/openshell_stop_linux.go#L25-L34) — `stopNativeRuntimeRetiring`; `stopNativeRuntimeMode` writes the selected run after its route succeeds at L290–L292.
5. <a id="source-5"></a> [Handoff](../../cmd/yoloctl/agentbox.go#L3103-L3125) — `restartManaged` passes the retirement to `startAgentboxCore`'s context after the optional publication callback.
6. <a id="source-6"></a> [Transport](../../internal/agentbox/openshell_retirement.go#L9-L86) — `NativeRetirement`, `WithNativeRetirement`, `HasNativeRetirement`, `RestartTargetChanged`, `takeNativeRetirement`; taken in `startNativeStoppedGenerationWithCheckpoint` at openshell_generation_start_linux.go L36–L38.
7. <a id="source-7"></a> [First lookup](../../cmd/yoloctl/agentbox.go#L1011-L1018) — `startAgentboxCore`; `checkRestartTarget` at L2808–L2819; legacy and non-native refusals at L1048–L1057 and L1073–L1086.
8. <a id="source-8"></a> [Target check](../../internal/agentbox/openshell_retirement_linux.go#L42-L66) — `CheckRestartTarget`.
9. <a id="source-9"></a> [Native match](../../internal/agentbox/openshell_retirement_linux.go#L17-L104) — `sameRun`, `retires`, `refuseChangedRetiredRun` (called at openshell_start_linux.go L16–L21), `stopPreviousNativeRun`.
10. <a id="source-10"></a> [Start step](../../internal/agentbox/openshell_generation_start_linux.go#L202-L205) — `stopPrevious` calls `stopPreviousNativeRun`.
11. <a id="source-11"></a> [Agentbox tests](../../internal/agentbox/openshell_retirement_linux_test.go#L37-L278) — `TestStartSkipsOnlyTheRetiredRun`, `TestCheckRestartTarget`, `TestChangedRunHasNoSubsequentEffect` and the rest; `TestNativeRetirementIsTakenOnce` in openshell_retirement_test.go.
12. <a id="source-12"></a> [Command tests](../../cmd/yoloctl/restart_retirement_test.go#L24-L130) — `TestRestartStartRefusesAnotherRunBeforeAnyEffect`; `TestNativeCallerStopRetiresOnlyAfterTheWholeSequence` in openshell_stop_native_test.go.
