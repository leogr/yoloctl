# Tracked agent launches and settlement

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; resume-file preflight on `f5928f39223f8851c230b898d6eb2fcfab16cc2c` and accompanying changes; re-read cited sources when changing behavior. Sources 10 and 13 verified on `ea2f6d0b`. Restart extraction anchors re-read at `df91933d7` and accompanying changes; launch-only Codex changes verified at `c449b6f58` and accompanying changes.
Startup prompt verified at `df91933d7` and accompanying changes.
Chat CLI, runtime and service anchors re-checked at `7fc8530f` and accompanying changes.

[FACT] A tracked start requires the command wrapper's native space-operation
lock to be still held (a context witness) and takes only the box lock, kept
until the holder is bound. Agentless
paths, including chat ensure, take no lock; the admin attach fast path skips
`--new-session`. Identity decisions probe the unit and marker with errors kept:
an undecidable probe refuses before any change. [1](#source-1) [2](#source-2)
[3](#source-3)

[FACT] A launch moves `allocated` → `dispatching` → `launched`, `closed` or
`uncertain`:

- **Allocated.** An ordinary retry reuses the generation and token before dispatch.
- **Dispatching.** Written, with request ID and controller generation, before
  `StartHolderUnit`.
- **Token.** A fresh 128-bit `--launch-token` goes into the holder's marker and
  tombstone.
- **Binding.** Only same-token evidence binds or closes a launch; tokenless
  holders are untracked and mint nothing.
- **Uncertain.** A dispatched launch with no unit, marker or exit record refuses
  until `--new-session`. Receipts are never consulted.

Closing ends a launch, not its conversation. [4](#source-4) [5](#source-5)
[6](#source-6) [7](#source-7)

[FACT] Before a new resume allocation, after the Target ownership check, a
profile may check its saved file. Confirmed absence retires the prior IDs and
allocates one fresh assignment through the ordinary record writes. Unknown
storage or a failed save dispatches nothing. Allocated replay preserves its
kind, ID and token and skips the probe; no retry occurs after dispatch.
Original closed-launch proof is retained for observation preparation.
[5](#source-5) See [probe limits](resume-file-presence.md).

[FACT] Proof that no holder or agent survived is a positively stopped or
missing runtime followed by a successful start or reconcile, or a managed
restart or recreate whose session cleanup positively stopped the holder and
removed its state.
With it, a launched launch and an interrupted resume close and resume next
time; an interrupted first assignment stays uncertain, because whether its
conversation exists is unknown. The transition is written at the proving start
under its locks; no proof is stored. [8](#source-8) [9](#source-9)

[FACT] Every managed reconcile records the end of a launch, under the caller's
space and box locks: `box edit`/operator apply, `set`, `reconcile`/`--rebuild`
and port changes. A restart or recreate records it at its
proved session cleanup, before the container operation, so a later failure
still leaves a closed, resumable launch; a created container records it
afterwards. An unproved cleanup or in-sync reconcile records nothing.
[10](#source-10) [11](#source-11) [12](#source-12) [13](#source-13)

[FACT] Before a new holder starts, the controller selects instructions from
the inspected run. It passes the same selection to tracked and untracked
launches so native model and conversation args compose with the selected
route. Reattaching to a live holder skips selection. For a leading Pi subcommand, yoloctl omits its prompt and recipe extensions and its model and effort flags. For Pi and OpenCode, both launch
paths evaluate the assembled arguments after prompt composition and
before wrapping. OpenCode uses the returned launch profile for the
variant default before adding the observer or delivery plugin. A managed
resume omits fresh box settings. [17](#source-17) [18](#source-18)
Claude uses its profile's
append file with snapshots disabled. The Codex adapter refreshes its
private requirements from the installed prompt and current model request.
A launch overwrite of an unverified managed file reports the box name
once on stderr. Legacy containers get
no new publication. Only a selected reminder supplies
`YOLOCTL_TEAM_SELECTOR`. Other managed agent launches clear it. [14](#source-14)
[15](#source-15) [16](#source-16)

## Sources

1. <a id="source-1"></a> [space_operation.go](../../cmd/yoloctl/space_operation.go#L47) — `spaceOperationHeld`, `attachFastPathEligible`; witness at L285-L288.
2. <a id="source-2"></a> [session_identity.go](../../cmd/yoloctl/session_identity.go#L60-L113) — `sessionTrackingFor`, `beginTrackedSession`.
3. <a id="source-3"></a> [session_client.go](../../cmd/yoloctl/session_client.go#L442-L575) — `ensureAgentSession`.
4. <a id="source-4"></a> [launch.go](../../internal/agentsession/launch.go#L107) — `Allocate`, `Dispatch`, `Bind`, `CloseExit`, `SettleResume`, `Close`, `SandboxReplaced`, `Uncertain`.
5. <a id="source-5"></a> [session_identity.go](../../cmd/yoloctl/session_identity.go#L177-L477) — `plan`, `launch`, `settle`. Verified at `680ccdde26f2` and accompanying changes.
6. <a id="source-6"></a> [tombstone.go](../../internal/session/tombstone.go#L13-L76) — `LaunchToken`, `ValidLaunchToken`; holder writes at holder.go L283, L460.
7. <a id="source-7"></a> [unit.go](../../internal/session/unit.go#L36-L196) — `UnitSpec.LaunchToken`, `--launch-token`, `HolderUnitState`, `ProbeVMMarker`; parsed in session_hold.go L59-L61.
8. <a id="source-8"></a> [session_identity.go](../../cmd/yoloctl/session_identity.go#L534-L570) — `applySessionStart`, `recordSessionEnded`.
9. <a id="source-9"></a> [agentbox.go](../../cmd/yoloctl/agentbox.go#L964) — `startAgentbox`; `recreateAgentbox` at L3347 and `removeAgentboxConfig` at L3199.
10. <a id="source-10"></a> [Managed reconcile](../../cmd/yoloctl/agentbox_reconcile.go#L1447-L1515) — `reconcileManaged` wires `onSessionEnded` before reconcile and passes the creation result to `applySessionStart`.
11. <a id="source-11"></a> [replacement_settlement_test.go](../../cmd/yoloctl/replacement_settlement_test.go#L126-L364) — Managed cleanup, policy restart and replacement outcomes.
12. <a id="source-12"></a> [managed_applier.go](../../cmd/yoloctl/managed_applier.go#L338-L378) — `endSession`, `cleanupManagedSession`, the restart and recreate close details.
13. <a id="source-13"></a> [Controller edit apply](../../cmd/yoloctl/controller_documents.go#L247-L295) — `runControllerDocument` plans and applies the requested change; allocations enter `reconcileAndPrint`.
14. <a id="source-14"></a> [Selected launch paths](../../cmd/yoloctl/session_client.go#L735-L846) — preparation before tracked and untracked launch.
15. <a id="source-15"></a> [Observed prompt preparation](../../cmd/yoloctl/box_prompt.go#L22-L51) — expected run and Codex refresh.
16. <a id="source-16"></a> [Routes and environment](../../cmd/yoloctl/agent_prompt.go#L21-L44) — `sessionPromptProfile`; `agentLaunchArgv` in opencode_launch.go L28-L53.
17. <a id="source-17"></a> [Tracked argument order](../../cmd/yoloctl/session_identity.go#L364-L418) — `trackedLaunch.launch`. Verified at `680ccdde26f2` and accompanying changes.
18. <a id="source-18"></a> [Manual argument order](../../cmd/yoloctl/session_client.go#L972-L997) — `resolveSessionArgvWithPiBinding`. The final arguments are checked by `TestPiModelWithStablePromptAndRecipe` and `TestOpenCodeModelWithStablePrompt` in `cmd/yoloctl/agent_prompt_test.go`.
