# Removal of a box with a long runtime history

Verification: `444d56b1b688363f8f2a2c7ae1c4509f355fccc4` and accompanying changes.

[FACT] Every start of a native box adds a generation directory to its runtime
folder. The same start first retires every generation except the selected
one ([generation retirement](generation-retirement.md)), so a box keeps the
current and the previous generation. Removal reads and removes the whole
folder, every generation included: its Stop and rm acknowledgements and the
retirement of each generation's namespace selection cover every record.
[1](#source-1)

[FACT] The removal reads count the names they list. The folder root and the
`generations` listing share one budget of 1,024 names; below each
`generations/<g>` directory the walk starts a fresh budget of 1,024. Each
listing of an unconfined box's namespace bookkeeping (the incarnation,
`origins`, `pins`, the no-initialization records and each `pins/<g>`) has its
own 1,024. Every name is still read and judged. Past a budget the read
refuses with `RemovalInventoryBound`. [2](#source-2) [3](#source-3)

[FACT] `PrepareNativeContainerRemoval` opens and closes the same read scope
that the removal opens first, `AdmitNativeContainerRemoval`, before `box
destroy` or `box recreate` withdraws the session holder or port forwards or
acts on the container; recreate may already have saved settings or prepared
account storage. It takes and releases the namespace lock and writes nothing but the
deletion of a left `retired/` folder. Its refusal is one warning, and the
removal takes the plain path of [generation retirement](generation-retirement.md):
the box is removed without the per-generation checks. A fresh chat migration runs it for the exact container it observed and
will record, before its pending record, and says the migration was not
started; a different container under the name is refused. [4](#source-4) [5](#source-5)

[FACT] Destroy and recreate describe a failed removal from a fresh inspection
of the exact original container (`DescribeBoxFailure`); the removal's own
error carries no stage text: running (without its session or forwards;
`box restart` restarts it), stopped by the native inactive observation (`box
start` starts it again), or otherwise ambiguous, unconfirmed or unreadable
(`box show`, then `box start` if stopped or `box restart` if running). A lost result keeps its existing handling;
every other answer, a read error or an absence included, gets the show-first
text with what was read. A resumed chat migration, which stopped the old box and withdrew its
declaration itself, gives only its own guidance: `space upgrade` resumes it,
and a lost result stays unknown. [6](#source-6) [5](#source-5)

[FACT] Removal keeps about 30 directory descriptors per started generation
open at its peak (three trees). The Firecracker controller and its workers
inherited a hard open-file limit of 4,096 (devOpUs limits run, 2026-12-05).
At start, `controller-internal serve` raises its hard limit to `fs.nr_open`
and keeps its soft limit; workers inherit it and the Go runtime raises their
soft limit. Every program the controller and its workers start now
inherits the controller's soft limit and the raised hard limit, because Go
no longer restores a child's original soft limit after `syscall.Setrlimit`;
containers, started by the engine, are not affected. A failed raise only warns: a removal that then exhausts
descriptors after Stop leaves the box stopped with the `box start` text.
[7](#source-7)

[FACT] Tests cover 50 started generations through the ownership read, the
full read, its check and the whole removal; per-generation and shared bounds
with lowered budgets; 260 pinned generations through both namespace reads;
the per-listing namespace bound; the stage texts and that only destroy and
recreate add them; the fresh migration's refusal before any effect and its
binding to the observed container; the chat texts; and the limit raise. The admission's root-only
wiring is not exercised by ordinary tests. [8](#source-8)

## Sources

1. <a id="source-1"></a> [Whole-incarnation removal](../../internal/openshell/container_remove_client_linux.go#L25-L123) — `RemoveNativeContainer`; ACK coverage in container_remove_protocol_linux.go; one namespace selection per generation in container_retirement_linux.go.
2. <a id="source-2"></a> [Container budgets](../../internal/openshell/reservation_cleanup_linux.go#L499-L566) — `childRemaining` for `generationSubtree`, `containerGenerationBudget`; `RemovalInventoryBound` in effects.go.
3. <a id="source-3"></a> [Namespace budget](../../internal/openshell/namespace_inventory_linux.go#L391-L420) — `namespaceInventoryNames`, `namespaceListingBudget`, `namespaceInventoryNamesBounded`.
4. <a id="source-4"></a> [Admission](../../internal/openshell/container_remove_client_linux.go#L125-L138) — `AdmitNativeContainerRemoval`; its call, a refusal as one warning and `plainCause`, in internal/agentbox/openshell_remove_linux.go at L110–L121.
5. <a id="source-5"></a> [Chat migration](../../cmd/yoloctl/chat_migration.go#L137-L144) — `admitChatBoxRemoval` with the observed CID before the record; the seams at L392–L402 and `admitMigratedChatBoxRemoval` at L422–L434; `describeChatBoxRemovalFailure` at L578–L590.
6. <a id="source-6"></a> [Stage text](../../internal/agentbox/openshell_remove_stage_linux.go#L14-L44) — `describeRemovalFailure`; `nativeInactiveCleanupObservation` in openshell_create_cleanup_linux.go; `DescribeBoxFailure` (L44–L60), `DescribeBoxRemovalAdmission` and `describeRemovalAdmission` (L117–L136) in openshell_remove.go; used by cmd/yoloctl/agentbox_destroy.go at L85 and L92 and openshell_recreate.go at L27 and L41.
7. <a id="source-7"></a> [Open-file raise](../../cmd/yoloctl/controller_nofile_linux.go#L13-L64) — `raiseControllerFileLimit` with its side-effect comment, `raiseFileLimit`; called in `serveController`, controller_internal.go L377.
8. <a id="source-8"></a> [Tests](../../internal/openshell/superseded_generations_linux_test.go#L95-L345) — `TestRemovalReadsAcceptManyStartedGenerations`, `TestRemovalCompletesForManyStartedGenerations`, `TestRemovalBudgetsArePerGeneration`, `TestNamespaceReadsAcceptManyPinnedGenerations`, `TestNamespaceListingBoundIsPerListing`; internal/agentbox/openshell_remove_stage_linux_test.go and openshell_remove_describe_test.go; `TestChatUpgradeRefusesBeforeAnyEffectWhenOldBoxCannotBeRemoved`, `TestChatUpgradeChangedOldBoxLeavesTheRoomUntouched`, `TestChatMigrationAdmissionIsBoundToTheObservedContainer`, `TestChatMigrationRemovalFailureNamesTheResumeAction`, `TestChatMigrationUncertainRemovalDoesNotClaimTheOldBoxRemains` and `TestChatMigrationRemovalTextCarriesNoBoxStageAdvice` in cmd/yoloctl/chat_migration_test.go; controller_nofile_linux_test.go.
