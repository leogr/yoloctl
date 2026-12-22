# Tracked agent launches and settlement

Verification: `b2a4c819146b9df1831c0e59d74c99d5244df899` with the accompanying changes.

[FACT] The controller checks the holder unit before selecting any mode.
A live holder wins. Even the lock-free admin attach reads its marker
before dialing and passes that identity in the subscription. Setup ends
only after transport selection and worker terminal preparation.
A replacement holder refuses the view. Without a holder,
a running box with a marker needs an explicit restart or its stronger repair.
An undecidable probe fails. A missing session with a clear marker check can
start in place. The controller checks the run and holds the native space
operation and box lock for agent launches, including unmanaged launches.
[1](#source-1) [2](#source-2) [3](#source-3)

[FACT] Once the controller proves the agent launch it dispatched, it can
save a first ID on an old declaration. For a tracked launch it then saves
that ID on the reserved generation before publishing the association.
An identity save failure leaves the launch result intact. The next tracked
reservation takes any ID already issued. Joins and later settlement never
issue an ID. [22](#source-22)

[FACT] A tracked launch moves from `allocated` to `dispatching` before
holder startup. A matching marker binds it as `launched`. A confirmed
refusal, pre-start failure, matching exit or proven end closes it. An
unconfirmed dispatch remains dispatched. The client preserves the operation
result and never resends that attempt. Loading an older `uncertain` record
treats it as dispatched without a write.
[4](#source-4) [5](#source-5) [6](#source-6) [7](#source-7) [19](#source-19)

[FACT] After a new detached agent holder starts, the CLI says when it
still lacks a complete model and effort report. Reusing the holder skips
that notice. If the startup conversation check already saw a complete
selection for this generation, the notice is also omitted.
[20](#source-20) [21](#source-21)

[FACT] A fresh request retires the prior IDs and reserves its new target
in one save. Preparation precedes the separate dispatch save. A retry of
an undispatched fresh allocation keeps its generation, token and assignment.
A reserved resume is checked again for ownership and any required transcript.
A fresh request can replace it. Confirmed absence of a required file selects
fresh, and a read failure prevents dispatch.
[4](#source-4) [5](#source-5) See [probe limits](resume-file-presence.md).

[FACT] A previous attempt can settle even when the new launch is unmanaged.
The controller checks the prior scope and token, records a complete matching
exit before a generic closure and folds available reports before deciding a
failed resume. A missing receipt never supplies an exit code. A stop beside
another operation leaves a complete token-bearing exit for locked consumption.
Reservations stay unstarted. [8](#source-8) [9](#source-9)

[FACT] Reconcile, rebuild and recreate use the same settlement after holder
withdrawal or proven end, including when a later replacement step fails.
A stopped or missing runtime supplies proof before a new engine start.
Reconcile records the completed container change before reporting a
failure to settle the prior conversation.
[10](#source-10) [11](#source-11) [12](#source-12) [13](#source-13)

[FACT] Claude, Pi, Codex and agy assemble profile arguments, prompt,
identity, applicable settings and carry before appending the complete
personal argument list once. A Pi subcommand can consequently follow
generated options. Resume and unmanaged launches omit the saved pair.
The OpenCode adapter selects its own launch profile before observation
and delivery setup. Joining a holder skips preparation.
[17](#source-17) [18](#source-18)
Claude uses its profile's
append file with snapshots disabled. The Codex adapter refreshes its
private requirements from the installed prompt and any eligible fresh request.
A launch overwrite of an unverified managed file reports the box name
once on stderr. Legacy containers get
no new publication. Only a selected reminder supplies
`YOLOCTL_TEAM_SELECTOR`. Other managed agent launches clear it. [14](#source-14)
[15](#source-15) [16](#source-16)

## Sources

1. <a id="source-1"></a> [space_operation.go](../../cmd/yoloctl/space_operation.go#L47-L92) — `spaceOperationHeld`, `joinActiveSession` and `attachFastPathEligible`. See the holder check in `internal/session/holder_view.go` L256–264.
2. <a id="source-2"></a> [session_identity.go](../../cmd/yoloctl/session_identity.go#L57-L89) — `trackingForLaunch` and `resolveSessionTracking`.
3. <a id="source-3"></a> [session_client.go](../../cmd/yoloctl/session_client.go#L468-L595) — `ensureAgentSession` and `joinHolderIdentity` at L1456–1465. Transport selection and release are at L103–135 and L165–173.
4. <a id="source-4"></a> [launch.go](../../internal/agentsession/launch.go#L107-L243) — `Allocate`, `Dispatch`, `Bind`, `CloseExit`, `SettleResume`, `Close` and `SandboxReplaced`.
5. <a id="source-5"></a> [session_identity.go](../../cmd/yoloctl/session_identity.go#L195-L520) — `plan`, `checkOwner`, `launch` and `settle`.
6. <a id="source-6"></a> [tombstone.go](../../internal/session/tombstone.go#L13-L76) — `LaunchToken`, `ValidLaunchToken`; holder writes at holder.go L283, L460.
7. <a id="source-7"></a> [unit.go](../../internal/session/unit.go#L36-L196) — `UnitSpec.LaunchToken`, `--launch-token`, `HolderUnitState`, `ProbeVMMarker`; parsed in session_hold.go L59-L61.
8. <a id="source-8"></a> [session_end.go](../../cmd/yoloctl/session_end.go#L16-L75) — `settlePreviousLaunch` and `cleanupStoppedSessionState`.
9. <a id="source-9"></a> [agentbox.go](../../cmd/yoloctl/agentbox.go#L977-L1146) — `startAgentboxCore` and `recreateAgentbox` at L3386.
10. <a id="source-10"></a> [agentbox_reconcile.go](../../cmd/yoloctl/agentbox_reconcile.go#L1468-L1517) — `reconcileManagedWithAllocation` and `settleManagedReconcile`.
11. <a id="source-11"></a> [replacement_settlement_test.go](../../cmd/yoloctl/replacement_settlement_test.go#L126-L364) — Managed cleanup, policy restart and replacement outcomes.
12. <a id="source-12"></a> [managed_applier.go](../../cmd/yoloctl/managed_applier.go#L343-L380) — `endSession` and `clearConsumedSessionState`.
13. <a id="source-13"></a> [Controller edit apply](../../cmd/yoloctl/controller_documents.go#L247-L295) — `runControllerDocument` plans and applies the requested change; allocations enter `reconcileAndPrint`.
14. <a id="source-14"></a> [Selected launch paths](../../cmd/yoloctl/session_client.go#L735-L846) — preparation before tracked and untracked launch.
15. <a id="source-15"></a> [Observed prompt preparation](../../cmd/yoloctl/box_prompt.go#L22-L51) — expected run and Codex refresh.
16. <a id="source-16"></a> [Routes and environment](../../cmd/yoloctl/agent_prompt.go#L21-L44) — `sessionPromptProfile`; `agentLaunchArgv` in opencode_launch.go L28-L53.
17. <a id="source-17"></a> [session_identity.go](../../cmd/yoloctl/session_identity.go#L331-L421) — `trackedLaunch.launch`.
18. <a id="source-18"></a> [session_client.go](../../cmd/yoloctl/session_client.go#L1024-L1069) — `untrackedArgv`.
19. <a id="source-19"></a> [record.go](../../internal/agentsession/record.go#L633-L664) — `Load`.
20. <a id="source-20"></a> [Detached result](../../cmd/yoloctl/agentbox.go#L385-L430) — `startDetachedAgent`, with the tracked decision in cmd/yoloctl/session_identity.go L431–451 and the untracked decision in cmd/yoloctl/session_client.go L866–893.
21. <a id="source-21"></a> [Startup sample](../../internal/agentsession/apply.go#L173-L217) — `StartupObservation` and `trackedLaunch.startupObservation` in cmd/yoloctl/session_observe.go L332–354. Verified with the changes on tree `175ecfa98aec`.
22. <a id="source-22"></a> [First launch identity](../../cmd/yoloctl/session_identity.go#L619-L633) — `trackedLaunch.publishLaunch`, reservation at L324–334, untracked publication and `ensureLaunchIdentity` in cmd/yoloctl/session_client.go L881–893 and L1486–1507. Verified on tree `c963d21bda6d` with these changes.
