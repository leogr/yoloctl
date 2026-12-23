# Removal of a box whose first start was cut

Verification: `f1ebef303d7230c357ad1180d177993db3432f26` and accompanying changes.

[FACT] Native create reserves the box's runtime folder, creates the
container, prepares the first generation and publishes `current.json` last.
A create killed in between leaves the container, the folder and any part of
the first generation, but no `current.json`; its own cleanup never runs. [1](#source-1)

[FACT] Reading a box's runtime returns a `NoRuntimeSelection` error when, and
only when, its `current.json` is missing. Any other failure of that read
keeps its own error. [2](#source-2)

[FACT] `box destroy` and `box recreate` (and the chat migration, which uses
the same removal) then admit the box as an abandoned first start, read-only.
The container must be this box's ordinary native container: its launch
evidence, labels, control folder and socket directory bind must match, and
it must be observed inactive. Its folder must:

- hold `origin.json` equal to the origin of that container's launch, and the
  launcher record if present;
- hold nothing else than what create's reservation and a first preparation
  write: `generations/`, root writer temporaries, and generations that are
  either an interrupted preparation or exactly the eight files and a
  `record.json` that decodes for this box, disk and user;
- still have no `current.json`;
- have no namespace state for its incarnation, which only activation writes.

The socket directory must hold no session socket; a missing one (a VM stop
clears the `/run` tmpfs) is admitted and must stay missing. This one
admission serves start's text and the removal alike.
[3](#source-3) [4](#source-4)

[FACT] Otherwise start keeps what the read found: "box NAME has no
current.json, the file that names the runtime it runs; it could not be
confirmed as an interrupted first start: REASON". Destroy and recreate refuse
with it only when the storage or the exact container cannot be confirmed as
this box's native one by its launch evidence, labels and binds; it may be
running. Else that text is one warning, at the removal, not at its
preparation, and the plain path runs: storage and the container again, the
live operator listener retired, one engine stop, the container unchanged and
inactive, one engine removal, storage again, then the operator registrations
and endpoint, the socket and both box folders by the incarnation label. An unconfirmed stop or removal, a changed or
running container, or storage failing after the removal ends it with nothing
more deleted. A selection (`current.json`, the selected record) that could not
be read takes the same path with its error. [4](#source-4) [5](#source-5)

[FACT] An admitted removal does what create's cleanup does after a failed
first start. In order, it:

1. checks storage, the folder's complete inventory against its admission,
   the socket directory and the exact container again;
2. removes the container once, under its own fail-safe;
3. checks storage, the folder and the socket directory again, as create's
   leftover check does;
4. withdraws the operator endpoint, if the container carried one;
5. removes the socket;
6. deletes the folder, which must still be exactly the admitted one.

It then warns "Box NAME's first start had been interrupted before it
finished; its container and runtime folder were removed." [4](#source-4)
[6](#source-6)

[FACT] A removal whose fail-safe cut the rm off returns
`NativeEffectsUncertain`, runs nothing after it and is never retried. An rm
the engine refused is described from the exact container's state. A failure after the rm says the
runtime folder was left and that `box recreate NAME` creates the box again
and `box destroy NAME` removes it; with the container gone, recreate creates
and destroy's sweep deletes the folders no container references. [4](#source-4)
[9](#source-9)

[FACT] Start, policy restart and a session start make the same admission
read. When it holds, they say the first start was interrupted and that
`yoloctl box recreate NAME` creates the box again. Otherwise they keep what
the admission found. Other reads report only that `current.json` is missing.
[7](#source-7)

[FACT] Tests cover:

- the four cut shapes, confined and unconfined, admitted and removed whole;
- admission refusals that leave the folder unchanged (activation evidence,
  forwards, namespace state, a selection, another origin, an unknown entry,
  a changed launcher record, a change after admission);
- the container checks and the error typing;
- start and removal agreeing on one admission, a missing socket directory,
  the step order, no engine call after a change, a lost rm reply, and the
  failure texts, over recording fakes;
- the plain path, its stop and storage checks, and a selection failure;
- the chat migration's refusal.

They run without root. The live engine, VM-root folder and socket reads,
recreate end to end and a whole chat migration of an admitted box are not
covered by them. [8](#source-8)

## Sources

1. <a id="source-1"></a> [Create](../../internal/agentbox/openshell_create_linux.go#L175-L397) — `reserve`, `create`, `prepare`, `start` and `cleanup`; `selectFreshGeneration` publishes `current.json` last (internal/openshell/generation_write_linux.go L137–L177).
2. <a id="source-2"></a> [Typed read](../../internal/agentbox/openshell_selection.go#L13-L33) — `NoRuntimeSelection`, `runtimeSelectionError`, used by `inspectOpenShellRuntime` (openshell_native_linux.go L106).
3. <a id="source-3"></a> [Folder admission](../../internal/openshell/abandoned_first_start_linux.go#L28-L329) — `AdmitAbandonedFirstStart`, `verify`, `preparationOnly`, `Verify` and `unchanged` (L247–L293), `RemoveAfterContainerRemoval`.
4. <a id="source-4"></a> [Agentbox route](../../internal/agentbox/openshell_abandoned_linux.go#L32-L542) — `abandonedFirstStartEnv`, `openAbandonedSocket`, `nativeSocketDirectory.Check`, `admitAbandonedFirstStart`, `nativeBoxContainer`, `abandonedFirstStartContainer`, `abandonedFirstStartRefusal`, `prepareAbandonedFirstStartRemoval`, `prepareSelectionPlainRemoval`, `abandonedPlainIdentity`, `prepareNativePlainRemoval`, `describeAbandonedRemovalFailure`; chosen in `prepareNativeContainerRemoval` (openshell_remove_linux.go L38, L46).
5. <a id="source-5"></a> [Admission sentence](../../internal/agentbox/openshell_remove.go#L121-L136) — `DescribeBoxRemovalAdmission`.
6. <a id="source-6"></a> [Create's cleanup](../../internal/agentbox/openshell_create_cleanup_linux.go#L89) — `cleanupNativeCreatedContainerID`, the model for the removal's order.
7. <a id="source-7"></a> [Start texts](../../internal/agentbox/openshell_abandoned_linux.go#L544-L565) — `describeMissingRuntimeSelection`, called from `snapshotNativeGeneration` (openshell_generation_start_linux.go L388) and `BoxLauncher` (launcher_linux.go L51).
8. <a id="source-8"></a> [Tests](../../internal/openshell/first_preparation_cut_linux_test.go#L94-L228) — the openshell tests; the agentbox tests in internal/agentbox/openshell_abandoned_linux_test.go L24–L623; `TestChatUpgradeOldBoxWithoutCurrentJSONKeepsTheAdmissionRefusal` in cmd/yoloctl/chat_migration_test.go L822.
9. <a id="source-9"></a> [A box with no container](../../cmd/yoloctl/managed_applier.go#L201-L214) — explicit recreate creates it; destroy ends with the sweep (`SweepNativeIncarnations`, internal/agentbox/openshell_sweep_linux.go L36–L40); chat migration's unknown text is `describeChatBoxRemovalFailure` (cmd/yoloctl/chat_migration.go L625–L637).
