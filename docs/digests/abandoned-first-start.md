# Removal of a box whose first start was cut

Verification: `f1ebef303d7230c357ad1180d177993db3432f26` and accompanying changes.

[FACT] Native create reserves the box's runtime folder (`origin.json` and the
launcher record), creates the container, prepares the first generation and
publishes `current.json` last, then starts the box. A create killed between
the container's creation and that publication leaves the container, the
folder and none, part or all of the first generation, but no `current.json`.
Its own cleanup, which needs the create call's reservation handle, never
runs. [1](#source-1)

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

The socket directory must hold no session socket. It is on the `/run`
tmpfs, so a VM stop removes it while the container survives: a missing
directory holds none, is admitted, and must stay missing; any other open
error refuses. This one admission serves start's text and the removal alike.
[3](#source-3) [4](#source-4)

[FACT] Anything else, a failed read included, refuses before any effect,
with what the read found: "box NAME has no current.json, the file that names
the runtime it runs; it could not be confirmed as an interrupted first start:
REASON". Destroy and recreate then add that the container, session and port
forwards were not touched. [4](#source-4) [5](#source-5)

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
`NativeEffectsUncertain`, runs nothing after it and is never retried; chat
migration reports it as an unknown result. An rm the engine refused is
described from the exact container's state. A failure after the rm says the
runtime folder was left and that `box recreate NAME` creates the box again
and `box destroy NAME` removes it; with the container gone, recreate creates
and destroy only names native records it leaves. [4](#source-4)
[9](#source-9)

[FACT] Start, policy restart and a session start make the same admission
read. When it holds, they say the first start was interrupted and that
`yoloctl box recreate NAME` creates the box again. Otherwise they keep what
the admission found. Other reads report only that `current.json` is missing.
[7](#source-7)

[FACT] Tests cover:

- the four cut shapes, confined and unconfined, admitted and removed whole;
- refusals that leave the folder unchanged: activation evidence, a forwards
  directory, namespace state, a selection, another box's origin, an unknown
  entry, a changed launcher record, and a change after admission, refused
  already by the check before rm;
- the container checks and the error typing;
- start and removal agreeing on one admission, a missing socket directory,
  the step order, no engine call after a change, a lost rm reply, and the
  failure texts, over recording fakes;
- the chat migration's refusal.

They run without root. The live engine, VM-root folder and socket reads,
recreate end to end and a whole chat migration of an admitted box are not
covered by them. [8](#source-8)

## Sources

1. <a id="source-1"></a> [Create](../../internal/agentbox/openshell_create_linux.go#L155-L373) — `reserve`, `create`, `prepare`, `start` and `cleanup`; `selectFreshGeneration` publishes `current.json` last (internal/openshell/generation_write_linux.go L137–L177).
2. <a id="source-2"></a> [Typed read](../../internal/agentbox/openshell_selection.go#L13-L33) — `NoRuntimeSelection`, `runtimeSelectionError`, used by `inspectOpenShellRuntime` (openshell_native_linux.go L106).
3. <a id="source-3"></a> [Folder admission](../../internal/openshell/abandoned_first_start_linux.go#L28-L329) — `AdmitAbandonedFirstStart`, `verify`, `preparationOnly`, `Verify` and `unchanged` (L247–L293), `RemoveAfterContainerRemoval`.
4. <a id="source-4"></a> [Agentbox route](../../internal/agentbox/openshell_abandoned_linux.go#L32-L373) — `abandonedFirstStartEnv`, `openAbandonedSocket`, `nativeSocketDirectory.Check`, `admitAbandonedFirstStart`, `abandonedFirstStartContainer`, `abandonedFirstStartRefusal`, `prepareAbandonedFirstStartRemoval`, `describeAbandonedRemovalFailure`; chosen in `prepareNativeContainerRemoval` (openshell_remove_linux.go L39).
5. <a id="source-5"></a> [Admission sentence](../../internal/agentbox/openshell_remove.go#L121-L136) — `DescribeBoxRemovalAdmission`.
6. <a id="source-6"></a> [Create's cleanup](../../internal/agentbox/openshell_create_cleanup_linux.go#L118-L159) — `cleanupNativeCreatedContainerID`, the model for the removal's order.
7. <a id="source-7"></a> [Start texts](../../internal/agentbox/openshell_abandoned_linux.go#L379-L400) — `describeMissingRuntimeSelection`, called from `snapshotNativeGeneration` (openshell_generation_start_linux.go L377) and `BoxLauncher` (launcher_linux.go L42).
8. <a id="source-8"></a> [Tests](../../internal/openshell/first_preparation_cut_linux_test.go#L94-L228) — the openshell tests; the agentbox tests in internal/agentbox/openshell_abandoned_linux_test.go L24–L442; `TestChatUpgradeOldBoxWithoutCurrentJSONKeepsTheAdmissionRefusal` in cmd/yoloctl/chat_migration_test.go L537.
9. <a id="source-9"></a> [A box with no container](../../cmd/yoloctl/managed_applier.go#L98-L103) — recreate creates it; destroy calls `CheckMissingNativeRemoval` (internal/agentbox/openshell_remove_missing_linux.go L29–L52), which reports and never refuses; chat migration's unknown text is `describeChatBoxRemovalFailure` (cmd/yoloctl/chat_migration.go L474–L486).
