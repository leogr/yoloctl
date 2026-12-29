# Reconcile, native locks and space lifecycle

Verification: `0bfec5a3ac693f226a04d280634025bf35d66e1a` and accompanying changes (saved-declaration errors); `4bc09137374e91d374ba6454cd8cef3d3da44240` and accompanying changes (installer consent removal); exact inspect selection at `820e87cf0fdec4c48c82d51eb2a8296504b61b01` and accompanying changes; runtime target selection at `9169119ca6b27e530064dc49b8b7a1d06c17397b` and accompanying changes; box start/stop results at `19fe5134273d38642397a288132586b4e94dcd10` and accompanying changes; other facts at `1d265df3`; re-read cited sources when changing behavior; holding and source symbols re-read at `eddfb42a14f31c9f8d85069f2a861931367da86d`; legacy DNAT PATH at `f3a4aa1` and accompanying changes. nerdctl inspect sources re-read at `fcd4a112` and accompanying changes; busy namespace unmount after a stop at `ce84dbee72fc9441110b929d9a986eb0799dfb05` and accompanying changes. Manifest-removal error propagation verified at `fa2a45d673df347a33621423a57386ec8a2dbc93` and accompanying changes. Tmpfs mounts verified on `a95644f7856d929890704d80f6652933cad1ff4e` and accompanying changes. Restart extraction anchors re-read at `df91933d7` and accompanying changes. Requested-change planning re-read at `5898f5a36b6527d8d8409993c1eae7e100e8b08e` and accompanying changes. Agentless-entry remedy and membership preservation re-read at `376984ade85a19d853e3448e972c4a8022f4ac46` and accompanying changes; conversation retention re-verified on `c002090ed` and accompanying changes.
Go producer references verified against `98fd14d8` and accompanying changes.
Lifecycle anchors re-checked at `ae8cc5a2` and accompanying changes.
VM shutdown and removal checked at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.
Box removal verified at `8610d5a33463` and accompanying changes.
Replacement port checks verified at `507b9c8c4439` and accompanying changes.

Native stop and smoke verified against `9829771d01bcb3ca14f7ec99e8b064f6ac77d4ba`
and accompanying changes.

[FACT] Explicit reconcile selects create, recreate, restart, then live port changes. Account,
agent, mounts/workdir access, image, literal env and network mode can require
recreation; operator infrastructure changes also recreate. Other policy changes
restart. Extra agent args affect the next session. The live inspector reports
normalized CPU/memory limits; changing or removing caps recreates, while equivalent
units converge. Old containers recreate to join the workload memory pool.
Missing forwards of a stopped box are neither drift nor live work: its next
start adds the declared ports. A forward left from its last run is removed. [1](#source-1) [2](#source-2)

[FACT] Before ending the session or removing a container, managed recreation
checks the declared host ports against all other boxes' forwarding services.
It also refuses overlaps with the skill, prompt and observation mounts the new
box would receive, before preparing those projections. An inventory error or
conflict stops replacement. The old box may still
hold its own ports at this point. Native creation checks again after
withdrawal and refuses any retained service of that box. Native replacement
with declared ports verifies the forward worker executable before retirement
as well as at actual creation.
[54](#source-54) [55](#source-55) [56](#source-56) [57](#source-57)

[FACT] Reconcile detects removed managed environment keys by looking them up
in the desired environment map. A container without the managed-key label
uses the declared-key check and skips removal detection. [37](#source-37)

[FACT] `PlanChange` compares the old and new declarations with the same
independent recreation causes used by `Diff`. Set and edit inspect the old
runtime before the save. Earlier recreation drift prevents a requested
replacement. A requested skill-set change can replace an in-sync container.
Secret and privilege changes retain explicit recreation admission. Team entry
and exit compare whether each resolved declaration has team mode, including
edits between agentless and real agents. A switch combined with a privilege or
secret mapping change is refused before saving, with the separate setting,
recreate and repeat sequence. For agentless entry with changed secret mappings,
the first edit selects a real agent and account in solo mode with the requested
mappings and any requested privilege. The person recreates explicitly, then
repeats the team switch with the intended profile and features. An already
enrolled box lists `yolo.chat.skill` explicitly in that solo edit to preserve its
existing membership. Earlier recreation drift prevents saving a switch that
would enroll or revoke. A switch that changes no membership saves and reports
the recreation remedy. Identical settings leave the declaration unchanged. Trigger-only and next-session changes have no runtime effect. Repeating an explicit role selection can install a pending role and restart a running box. Repeating an already installed selection alone does nothing.
[34](#source-34) [35](#source-35) [45](#source-45) [46](#source-46) [47](#source-47) [48](#source-48) [49](#source-49) [50](#source-50)

[FACT] When reconciliation fails after `box set` or `box edit` saved the
declaration, a user error says it is saved and applying it failed, preserving
the cause
and naming the applicable remedy after inspecting current state and fixing
the cause. Recreation drift keeps the box recreate remedy, and damaged box
programs keep the space recreate remedy. Partial effects are possible. Removing a
permission adds a warning that the previous container may retain it until
reconcile, recreate or stop succeeds. A failed team apply keeps that warning
while the previous container may still run, with its specific membership or
runtime recovery; confirmed retirement ends the warning. Save/validation failures before that boundary do not claim a saved change. No automatic retry
or rollback is added. [33](#source-33) [34](#source-34) [35](#source-35) [36](#source-36) [51](#source-51)

[FACT] Primary workdir inspection uses the recorded sandbox `--workdir` from
`Path`/`Args`, independent of desired paths and mount order. Other `/workdir`
binds remain extras; moved paths and access changes still reconcile. Missing
or ambiguous metadata aborts inspection before mutation. Inspect keeps only
the entry whose recorded name or full ID equals the request (nerdctl also
returns ID-prefix matches): none is "no such container", several an error.
A look by box name asks with `--type container`: otherwise nerdctl also compares
image names and the start of image digests, and an image hides the container.
An answer with ID-prefix matches only is typed (`NoExactMatch`) and proves, like
nerdctl's own "no such object NAME", that no container has the name.
[2](#source-2) [22](#source-22) [23](#source-23) [24](#source-24) [29](#source-29) [59](#source-59)

[FACT] Ordinary start/stop/remove and maintenance/legacy-DNAT execs use the
exactly selected full canonical container ID, avoiding hex-name/ID-prefix
collisions. Already resolved IDs stay fixed; a failed CID command does not fall
back to name selection. Names still identify sockets and operator cleanup. Scoped native ID/receipt
paths and confined SSH exec stay unchanged; raw log selectors are not covered.
Legacy DNAT add and delete invoke `iptables` with the fixed system PATH.
[30](#source-30) [31](#source-31) [32](#source-32)

[FACT] Starting a running agent box can reuse a live session or start a missing one, even with `--no-attach`. A restart of a running pre-native box stops its exact run before returning the recreation remedy. On current runtimes, starting a stopped box or restarting a box checks for recreate-only drift before image preparation and again afterward. If the check finds such drift, yoloctl refuses the operation and gives the recreation remedy. Post-start restart failures return errors while
retaining the container; `box start` rolls a submitted start back with `box stop`'s
steps and decides from a read ([box stop and start](box-stop-start.md)). Missing containers still materialize; policy restarts and port updates
retain managed cleanup. Explicit reconcile/recreate retains replacement authority.
[25](#source-25) [26](#source-26) [27](#source-27)

[FACT] Observed tmpfs mounts come from nerdctl's inspect `Type` and the one
`size=BYTES` option in `Mode`, read in any order; `HostConfig.Tmpfs` is not
read. Extra-mount drift compares kind, target, mode and bind source or tmpfs
bytes, so a resize, a kind switch, an added or removed tmpfs is a recreate
reason, while order and another spelling of the same size are not. Unreadable
size evidence stops the inspection before any plan. A stopped privileged
replacement must show each prepared tmpfs, writable, at its exact size. A tmpfs
is never selected as the workdir bind. [43](#source-43) [44](#source-44)

[FACT] Managed appliers clean session holders/artifacts before restart/recreate;
a cleanup that positively stopped the holder and removed its state then lets a
managed reconcile record the launch's end before the container operation.
A successful policy restart of an agent box reports the interruption of any
running agent session and names the attach command. The restart itself does
not request a new agent session. [58](#source-58)
`box stop` takes its result from a final read and, when another operation holds
the space lock, stops beside it, as [box stop and start](box-stop-start.md) says. Socket readiness
requires an SSH banner, not just an inode, and reports a confirmed container exit
with a logs hint; only the space controller runs it, and elsewhere it refuses.
Native commands use the local sandbox SSH launch path.
[3](#source-3) [4](#source-4)

[FACT] `box destroy` requires an authoritative runtime inventory before holder,
container or declaration cleanup. An unavailable space or failed container listing
aborts, including with `--force` or `--keep-manifest`; it cannot become successful
declaration-only deletion. A confirmed absent container still permits normal
cleanup, also when the declaration can't be read. For legacy and privileged boxes, removal looks up the name again.
If removal fails, cleanup of data and the declaration proceeds only when
that lookup confirms the named container is absent. After runtime and data
cleanup, destroy removes the conversation record before the declaration. An
unlink failure for the declaration is returned as an error; an already absent
declaration is accepted. A repeated destroy can finish the cleanup.
[20](#source-20) [21](#source-21) [52](#source-52) [53](#source-53)

[FACT] Native confined stop uses `nerdctl stop` on the exact container ID.
The helper handles TERM as PID 1, reaps both children and exits 0 on clean
shutdown. The smoke checks that exit and the selected generation's stopped
status with both child exits observed without SIGKILL. It repeats stop/start,
checks cached recreate below the engine's escalation delay and checks peer
survival. Legacy confined teardown requests `kill -TERM -1` through private
OpenShell SSH with a three-second budget before the engine stop. Modern runc's
obsolete `--all` cannot broadcast SIGTERM.
[15](#source-15) [16](#source-16) [17](#source-17)
[18](#source-18) [19](#source-19) [38](#source-38) [39](#source-39)
[40](#source-40) [41](#source-41)

[FACT] Host boot/adapter locks are separate from native space-before-entity
locks; none cross the host/guest filesystem boundary. Builds/npm updates serialize
setup; readers/existing-holder attaches bypass it. Streaming/editor waits release
it. Editor saves reject changed bytes, file identity, catalogs, defaults or
generation. Lock waits are cancelable with feedback. Cross-space copies snapshot
before destination mutation.
[5](#source-5) [6](#source-6) [7](#source-7)

[FACT] Host lifecycle explicitly boots a space and deploys its selected controller
bundle. Ordinary operations require it running. Mount changes require a running
controller, reject revoked grants used by valid declarations, confirm a restart,
drain, recheck dependents and publish new boot settings/generation. Declining
changes no declaration or host directory. Box starts remain explicit afterward.
`space mount add`, `space create` and `space import` refuse a file before they
change anything: a VM shares only folders.
[8](#source-8) [9](#source-9)

[FACT] Stop persists controller maintenance and drains setup, performs
session-aware cleanup with up to eight boxes stopping concurrently, then stops
the selected VM adapter. Per-box holder/port/container/state ordering is preserved and orphan netns
are reaped once afterward. The drained helper also folds remaining agent reports
under native space and box locks before VM shutdown, including already stopped
boxes. Report-fold failures leave stop results independent. [14](#source-14)
A box whose only failure is a busy (`EBUSY`) unmount
of its namespace pin or directory, after its acknowledged Stop and verified
inactivity, counts as stopped. The sequence ends at that unmount, before endpoint
and session-state cleanup. The recorded attempt lets the next same-boot
retirement resume cleanup after its own Stop acknowledgement. Any other failure,
also one joined to it, still fails the helper. [14](#source-14) [42](#source-42)
The boxes stop once the space is closed, also beside an admitted operation that
goes on. After 90 seconds of draining the command asks the controller, in tries of
up to 10 seconds until two minutes are over, and only its answer that it is in
maintenance counts. Without that answer the VM goes off with a warning and no box
stop. The box stop as a whole has no limit but the command's own deadline and
Ctrl+C; [each engine stop](box-stop-start.md) has one. A box that has not ended
then is named, and the VM goes off all the same. The drain call stays open until the VM is off, so the space stays closed. The helper
tries the native space guard once before the stops and, if it was busy, once after
them to save the reports. The VM's graceful poweroff gets two minutes after
workload cleanup. The older path includes guest cleanup in that interval.
Host storage pause and caller cancellation never trigger a forced stop.
Other failures use a forced stop under the caller’s deadline and Ctrl+C.
The VM driver's own stop limits are separate. Ctrl+C reopens the space, also after a completed drain while the VM still runs.
[10](#source-10) [14](#source-14) Runtime deletion verifies termination
before guarded forced metadata removal. `recreate` preserves the data disk and
native declarations/accounts with their conversations; running sessions stop,
and system-disk images, containers and ephemeral workdirs are lost. `destroy` deletes VM, owned data disk, then host bundle;
on Firecracker it first checks that no other space blocks the disk's deletion;
failures retain recovery metadata. Host projects are never removed.
[8](#source-8) [10](#source-10) [11](#source-11)

[FACT] Host-only export/import preserves declarations/native accounts in versioned
archives. Import creates fresh ownership/disk identity, supports backend selection
and leaves boxes stopped. Schema-2 migration is removed.
[8](#source-8) [12](#source-12) [13](#source-13)

[FACT] Controller restart preserves session units. Interrupted mutations may
resolve from durable evidence or an allowlisted read-only proof; an unproved
outcome is closed as `interrupted` and holds nothing. Recovery never replays a
command. [28](#source-28) Tests cover recovery and export/import/recreate, not
physical power loss.
[7](#source-7) [12](#source-12) [13](#source-13)

## Sources

1. <a id="source-1"></a> [internal/agentbox/diff.go](../../internal/agentbox/diff.go#L237-L286) — `Diff`; `recreateCauses` at L354-L442.
2. <a id="source-2"></a> [internal/agentbox/live.go](../../internal/agentbox/live.go#L82-L266) — `Inspect` and `liveWorkdirMount`.
3. <a id="source-3"></a> [cmd/yoloctl/managed_applier.go](../../cmd/yoloctl/managed_applier.go#L297) — managed session cleanup.
4. <a id="source-4"></a> [internal/agentbox/readiness.go](../../internal/agentbox/readiness.go#L24-L62) — `WaitForSandboxSocket`: SSH readiness and container exit probe, space controller only; verified at `e4aeb915` and accompanying changes.
5. <a id="source-5"></a> [cmd/yoloctl/space_operation.go](../../cmd/yoloctl/space_operation.go#L23) — native setup locks and streaming release.
6. <a id="source-6"></a> [internal/spacelock/lock.go](../../internal/spacelock/lock.go#L17-L43) — stable lock, wait notification and cancellation.
7. <a id="source-7"></a> [Controller evidence](controller.md) — transport, editor revisions, receipt recovery and drain.
8. <a id="source-8"></a> [cmd/yoloctl/controller_lifecycle.go](../../cmd/yoloctl/controller_lifecycle.go#L78-L327) — create/start/recreate/destroy orchestration.
9. <a id="source-9"></a> [cmd/yoloctl/controller_mounts.go](../../cmd/yoloctl/controller_mounts.go#L45) — dependent checks and mount lifecycle.
10. <a id="source-10"></a> [cmd/yoloctl/controller_deploy.go](../../cmd/yoloctl/controller_deploy.go#L483-L616) — `stopControllerSpace`, `spaceDrain`, `reopenStoppedSpace` and space_stop_busy_test.go.
    [Shutdown](../../internal/vm/shutdown.go#L11-L45), [older caller](../../cmd/yoloctl/space_lifecycle.go#L276-L313) and [failure cases](../../internal/vm/shutdown_test.go#L13-L54).
11. <a id="source-11"></a> [cmd/yoloctl/space_lifecycle.go](../../cmd/yoloctl/space_lifecycle.go#L326-L336) — `deleteSpaceRuntime` calls
    [Removal.Remove](../../internal/vm/shutdown.go#L47-L86). See [stale process evidence](../../cmd/yoloctl/account_review_regression_test.go#L455-L489) and [replacement failures](../../cmd/yoloctl/space_recreate_test.go#L169-L221).
12. <a id="source-12"></a> [internal/controller/store.go](../../internal/controller/store.go#L163) — staged publication, checksums and activation.
13. <a id="source-13"></a> [Archive lifecycle](../../cmd/yoloctl/space_archive.go#L1) — export/import and recovery.

14. <a id="source-14"></a> [cmd/yoloctl/space_lifecycle.go](../../cmd/yoloctl/space_lifecycle.go#L136-L210) — stopSpaceBoxes, saveLastReports; concurrent grace, report fold and one reaper; `run` in stop_workloads.go (second try of the guard); `foldLaunchReports` in session_observe.go L126–171 and `stop-workloads` guard in controller_internal.go L274–308; `onlyStoppedRunMountBusy` follows wrappers and one-error joins.
15. <a id="source-15"></a> [internal/sandbox/stop.go](../../internal/sandbox/stop.go#L23) — bounded confined signalling and runtime fallback.
16. <a id="source-16"></a> [runc v1.3.4 kill](https://github.com/opencontainers/runc/blob/v1.3.4/kill.go#L45) — obsolete all flag and init-only signal.
17. <a id="source-17"></a> [scripts/smoke/box-stop.sh](../../scripts/smoke/box-stop.sh#L1) — isolated graceful shutdown acceptance.
18. <a id="source-18"></a> [internal/sandbox/stop_test.go](../../internal/sandbox/stop_test.go#L18) — SSH request, timeout and fallback tests.
19. <a id="source-19"></a> [OpenShell v0.0.72 process runner](https://github.com/NVIDIA/OpenShell/blob/v0.0.72/crates/openshell-supervisor-process/src/run.rs) — supervised entrypoint wait/cleanup.
20. <a id="source-20"></a> [cmd/yoloctl/agentbox_destroy.go](../../cmd/yoloctl/agentbox_destroy.go#L52-L192) — `newAgentboxDestroyCmd` checks the inventory and the removal result before data and declaration cleanup; `cmd/yoloctl/agentbox.go:3234–3246`, `removeAgentboxConfig`; `cmd/yoloctl/agentbox_destroy_manifest_test.go:15`, `TestDestroyReportsManifestRemovalFailure`; `TestDestroyRemovesAnUnreadableBoxWithoutAContainer`.
21. <a id="source-21"></a> [cmd/yoloctl/agentbox_test.go](../../cmd/yoloctl/agentbox_test.go#L30) — `TestAgentboxDestroyUncertainRuntimePreservesDeclaration`: inventory failures, force/keep-manifest combinations.
22. <a id="source-22"></a> [Inspector regressions](../../internal/agentbox/live_inspect_test.go#L21) — convergence, drift and refusal.
23. <a id="source-23"></a> [Inspect selection](../../internal/container/container.go#L738-L879) — `parseContainerIP`, `parseInspect`, `selectInspectEntry`;
    [tests](../../internal/container/inspect_select_test.go#L1-L99).
24. <a id="source-24"></a> [nerdctl v2.4.5](https://github.com/containerd/nerdctl/blob/v2.4.5/pkg/inspecttypes/dockercompat/dockercompat.go#L375-L384) — `Path`/`Args` from OCI argv.
25. <a id="source-25"></a> [reconcile.go](../../internal/agentbox/reconcile.go#L99) — `ReconcileForStart`, `CheckStart`, shared planning.
26. <a id="source-26"></a> [agentbox.go](../../cmd/yoloctl/agentbox.go#L939-L944) — running start.
    [detached session tail](../../cmd/yoloctl/agentbox.go#L336-L350) and [holder reuse](../../cmd/yoloctl/session_client.go#L468-L504).
    [Restart preflight](../../cmd/yoloctl/agentbox.go#L2990-L3035), [pre-native stop and refusal](../../cmd/yoloctl/legacy_runtime.go#L57-L76), [restart entry](../../cmd/yoloctl/agentbox.go#L3082-L3157).
27. <a id="source-27"></a> [Command regressions](../../cmd/yoloctl/agentbox_start_test.go#L29) — early/late drift refusal and teardown ordering.

28. <a id="source-28"></a> [Interrupted-outcome recovery](controller-recovery.md) — durable proofs, interrupted closing without holds and deferred records.
29. <a id="source-29"></a> [nerdctl v2.4.5 container walker](https://github.com/containerd/nerdctl/blob/v2.4.5/pkg/idutil/containerwalker/containerwalker.go#L47-L74) — `Walk` matches the name label or an ID prefix; `container inspect` returns every match.
30. <a id="source-30"></a> [Runtime target](../../internal/container/target.go#L1) — `ValidateContainerID`, `ResolveContainerID`; `Client.Start/Stop/Remove` in container.go; collision/refusal/fixed-ID/error controls in target_test.go; named SSH with retained CID in sandbox/stop.go `StopContainerID`.
31. <a id="source-31"></a> [Maintenance](../../cmd/yoloctl/autoupdate.go#L124) — npm/version helpers; native install in agent_distribution.go and process probe in agent.go; container_target_test.go covers target argv and refusals.
32. <a id="source-32"></a> [Legacy forwarding](../../internal/port/port.go#L94-L172) — inspected bridge/CID and `dnatExecArgs`; `legacyDNATTarget` verifies cleanup routing, and `TestLegacyDNATUsesSystemPathAndExactSelectedID` checks argv, mode and refusals.

33. <a id="source-33"></a> [Saved apply errors](../../cmd/yoloctl/privileged_operator.go#L228) — `savedDeclarationError`.
34. <a id="source-34"></a> [Set/edit apply tail](../../cmd/yoloctl/agentbox_reconcile.go#L931-L1212) — `prepareBoxChange` and `applyBoxChange`; `reconcileAndPrint` at L1470–1484.
35. <a id="source-35"></a> [Controller edit apply](../../cmd/yoloctl/controller_documents.go#L230-L332) — corrective edit before the requested-change plan and common apply.

36. <a id="source-36"></a> [Declaration permission comparison](../../cmd/yoloctl/saved_permissions.go#L16) — immutable prior snapshot and removal warning, not runtime proof.

37. <a id="source-37"></a> [Environment drift](../../internal/agentbox/diff.go#L493) — `envRecreateReason`; verified at `ed0f79a6f4e9e03e8c0777ec612b58315cbf86b1` and accompanying changes.
38. <a id="source-38"></a> [Native engine stop](../../internal/agentbox/openshell_stop_linux.go#L296-L301) — exact container ID.
39. <a id="source-39"></a> [PID 1 signal and cleanup](../../helpers/openshell-go/_src/internal/openshell/runtime_main_linux.go#L40-L80) — TERM handling, child reaping and final status.
40. <a id="source-40"></a> [Helper exit code](../../helpers/openshell-go/_src/internal/openshell/runtime_manifest_linux.go#L19-L34) — `projectedRuntimeResult`.
41. <a id="source-41"></a> [Generation status](../../helpers/openshell-go/_src/internal/openshell/runtime_status_linux.go#L81-L114) — child wait results and the retained observation.
42. <a id="source-42"></a> [Busy unmount mark](../../internal/openshell/namespace_retire_linux.go#L421-L428) — `markStoppedRunMountBusy` at both unmounts of `preparePinRetirementWith` (L543, L563); `StoppedRunMountBusy` in effects.go; controller_shutdown_test.go `TestSpaceShutdownCountsOnlyABusyNamespaceUnmountAsStopped`. The failure returns before `completeNativeStopEndpoint` (internal/agentbox/openshell_stop.go) and the session-state step of `completeNativeCallerStop`; the next same-boot retirement resumes after its own Stop in namespace_recovery_linux.go `runPinRecovery`, and a different boot leaves the old kernel identities alone (namespace_stop_linux.go `runStalePinStop`).
43. <a id="source-43"></a> [Inspect records](../../internal/container/container.go#L893-L919) — tmpfs `DetailMount` built from the `inspectBind` record and its `Type`; `recordedTmpfsSize` at L830.
44. <a id="source-44"></a> [Observation and comparison](../../internal/agentbox/live.go#L169-L175) — inspector tmpfs case; `verifyPreparedMounts` at L525; `extraMountsRecreateReason` in diff.go compares with `SameMount`.

45. <a id="source-45"></a> [Requested changes](../../internal/agentbox/change.go#L171-L195) — `PlanChange`, `TeamModeChange`.
    [Role installation deferral](../../cmd/yoloctl/agentbox_reconcile.go#L1140-L1152), [role apply](../../cmd/yoloctl/agentbox_reconcile.go#L1224-L1242).
46. <a id="source-46"></a> [Declaration projection](../../internal/agentbox/change.go#L46-L123) — `ExpectedActual`.
47. <a id="source-47"></a> [Requested reconciliation](../../internal/agentbox/reconcile.go#L261-L322) — `planRequestedReconcile`.
48. <a id="source-48"></a> [Mixed switch refusal](../../internal/agentbox/change.go#L262-L286) — `TeamSwitchRecreateError`.
49. <a id="source-49"></a> [Team membership admission](../../cmd/yoloctl/chat_team_membership.go#L335-L370) — `prepareTeamBoxChange`.
50. <a id="source-50"></a> [Feature comparison](../../cmd/yoloctl/agentbox_reconcile.go#L1362-L1382) — `applySetOptions`.

51. <a id="source-51"></a> [Team apply failure](../../cmd/yoloctl/chat_team_membership.go#L443-L483) — `warnRetainedTeamPermissions`, `teamAllocationFailure`; caller `applyBoxChange` records the successful enrollment hook and allocation.
52. <a id="source-52"></a> [Named lookup](../../internal/container/container.go#L552-L565) — `Client.Remove` calls `ResolveContainerID` in target.go L26–41.
53. <a id="source-53"></a> [Absence check](../../cmd/yoloctl/box_missing.go#L80-L91) — `containerAbsenceProven` accepts named absence or the selector's typed prefix-only result. `TestBoxDestroyNeedsProofOfContainerAbsence` in agentbox_destroy_failure_test.go covers both.
54. <a id="source-54"></a> [Managed replacement order](../../cmd/yoloctl/managed_applier.go#L236-L264) — `managedApplier.Recreate`.
55. <a id="source-55"></a> [Replacement preflight](../../internal/agentbox/openshell_creation.go#L55-L118) — `PreflightRecreate`, `validateReplacementProjectionMounts`; `addBoxSkillMounts` in skills.go and `validateObservationMountTargets` in observe.go; `TestReplacementPreflightRejectsProjectedMountOverlaps`.
56. <a id="source-56"></a> [Forward inventory](../../internal/agentbox/openshell_start_inventory.go#L21-L65) — `nativeStartForwardInventory`, `preflightDeclaredForwards`, `noNativeForwardConflict`.
57. <a id="source-57"></a> [Native creation](../../internal/agentbox/openshell_create_linux.go#L593-L601) — `preflightNativeCreateForwards`, plus the same `preflightForwardCLI` check from `PreflightRecreate`; `TestReplacementChecksNativeForwardProgramBeforeImageWork`.
58. <a id="source-58"></a> [Agent allocation finish](../../cmd/yoloctl/agentbox_reconcile.go#L206-L216) — reports a successful policy restart for agent boxes without starting another agent.
59. <a id="source-59"></a> [nerdctl v2.4.5 inspect](https://github.com/containerd/nerdctl/blob/v2.4.5/cmd/nerdctl/inspect/inspect.go#L156-L164) — an image wins over a container; `inspect_image_name_test.go`.
