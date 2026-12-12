# Box removal after an interrupted preparation

Verification: `aa0eb4b54e39fed38dea9f9b45531489c983c1e0` and accompanying changes. Updated source anchors checked at `eb2f9469` and accompanying changes.

[FACT] `prepareNative` builds a native runtime generation in a fixed order:
the generation directory; the role directories `boundary`, `supervisor` and
`status`, each created by root and then given to its role; eight files, each
written as a root-owned writer temporary that is chmodded, chowned and
renamed; `record.json`; then `current.json` in the box's runtime folder. Before
these, an absent `origin.json` is published through an `.issuer-` temporary.
A Go error before `current.json` is published removes the generation; one
returned after that rename keeps it. A killed worker (SIGKILL, OOM, a VM
crash, or a cancellation that the worker escalates to SIGKILL after three
seconds) can leave any prefix of that order. Removal cannot tell how a prefix
came about, so its history is unknown. [1](#source-1) [2](#source-2)
[3](#source-3)

[FACT] Every read that removal makes of a box's runtime folder keeps each
directory's complete listing and classifies each generation from it. These are
the pre-Stop ownership capture, the full inventory, its `Check` and the
post-Stop refresh. The listing also covers the observation files that the
ownership capture does not open. A generation without `record.json` that is
not the selected one is eligible for removal, with unknown history, when:

- its role directories and files are a prefix of the creation order, from none
  up to all eight files;
- it holds at most one writer temporary, only once all three role directories
  exist, and only in the directory of the next file to write (the generation
  itself once all eight exist);
- only the last role directory created is still owned by root, and only while
  no file or temporary exists.

Writer temporaries of `current.json` and of the origin offer are admitted in
the runtime folder itself. Type, device, link, mode, owner and mount-identity
checks still apply to every member. A temporary or root-owned role directory
outside `status/` is still refused in a generation that has its record.
[4](#source-4) [5](#source-5) [6](#source-6)

[FACT] These reads refuse anything else, such as a recordless generation
holding `status/runtime.json` (it ran), a gap, two temporaries, a temporary
in the wrong directory, the selected generation without its record, a mounted
member or an unknown entry. Such a refusal no longer stops a destroy: it is
one warning, and the plain path of
[generation retirement](generation-retirement.md) removes the box. The `RuntimeFolderRefusal` names the box and
the reason, Go-quotes the entry (no control characters) and quotes any cause,
such as the `EXDEV` that a same-filesystem directory bind gives at its
no-cross-mount open. It says only what holds at every stage: the entry was
left in place and yoloctl has no automatic action for it yet. It contains no
command. A namespace generation outside the runtime records still refuses
and now names its evidence: origin record, pin folder or no-initialization
record.
[4](#source-4) [6](#source-6) [7](#source-7)

[FACT] Earlier reads keep their own errors: runtime inspection reads the
selected record before this inventory, so damage to it can stop removal there
first. [11](#source-11)

[FACT] The cleanup plan removes each interrupted generation's members, then
its directory, before any recorded generation. The runtime folder's
temporaries go with its other leaves, before `current.json` and `origin.json`.
Recorded generations, namespace retirement and the record set are unchanged.
Each observation while unlinking must equal the original inventory minus the
acknowledged unlinks; it is not classified again. Once an
interrupted generation's directory is unlinked and its parent synced, a
warning says: "Box NAME removed unselected runtime generation G. Its record
was missing and its history is unknown." No warning is given for a
generation that remains. [8](#source-8) [9](#source-9)

[FACT] Tests run each shape through both reads and the whole removal
protocol, with the warning present and absent. They also cover a real
preparation without its record, root-owned stages on synthetic stats, a
hostile name, a refusal after removal and one unlink, a simulated `EXDEV`, the
post-Stop listing comparison, the orphan evidence and the next start. Role
owners are the test user and the bind-mount test skips without root; no live
VM run is established. [10](#source-10)

## Sources

1. <a id="source-1"></a> [Preparation order](../../internal/openshell/generation_write_linux.go#L56-L177) — `writeGeneration` writes prepareNative's lists (prepare_linux.go L201–L219) in order, then `record.json`; `selectFreshGeneration` removes the generation before `current.json` (L149), keeps it after (L168–L172).
2. <a id="source-2"></a> [Origin publication](../../internal/openshell/issuer_linux.go#L102-L123) — `publishPrivateOnce` and its `.issuer-` temporary; `ensureOrigin` (generation_write_linux.go L100) uses it only when no origin exists.
3. <a id="source-3"></a> [Worker cancellation](../../internal/controller/worker.go#L269-L282) — SIGTERM, then SIGKILL after three seconds.
4. <a id="source-4"></a> [Runtime folder walk](../../internal/openshell/reservation_cleanup_linux.go#L365-L529) — `inventoryContainer`, `inventoryContainerDuringRemoval`, `inventoryReservationOwnership`, `reservationView`; admission of temporaries at L436 and of root-owned stages at L481; the `EXDEV` refusal at L487–L499; classification at L519.
5. <a id="source-5"></a> [Inventory and Check](../../internal/openshell/container_inventory_linux.go#L107-L255) — `readNativeContainerInventoryAt` (recordless generations at L164, selected refusal), `Check` compares the interrupted set; `compareRuntimeInventories` and `sameListing` in container_refresh_linux.go at L45–L99.
6. <a id="source-6"></a> [Classification](../../internal/openshell/interrupted_generation_linux.go#L74-L286) — `preparationFiles`, `preparationTemporaryMember`, `preparationRootOwned`, `classifyGeneration`, `classifyRecordlessGeneration`.
7. <a id="source-7"></a> [Refusals](../../internal/openshell/interrupted_generation_linux.go#L14-L62) — `RuntimeFolderRefusal`, `runtimeFolderRefusalCause`, `refusalForBox`; `orphanGenerationRefusal` at L291 is used at namespace_inventory_linux.go L227; the post-removal leftover check is in container_remove_client_linux.go at L102–L107.
8. <a id="source-8"></a> [Cleanup plan](../../internal/openshell/runtime_cleanup_linux.go#L62-L159) — `snapshotRuntimeCleanupAt` adds interrupted generations at L133; `checkExpected` at L232 uses the unclassified view and names the box.
9. <a id="source-9"></a> [Warning](../../internal/openshell/runtime_cleanup_linux.go#L419-L514) — `removeWithCurrentVerifier` calls `nativeRemovedRecordlessGeneration` at L493, after unlink and parent sync; `recordlessGenerationNotice` in interrupted_generation_linux.go at L64–L72.
10. <a id="source-10"></a> [Tests](../../internal/openshell/interrupted_generation_linux_test.go#L72-L619) — `TestRemovalAfterAnInterruptedPreparation`, `TestRecordlessGenerationClassification`, `TestPreparationRootOwnership`, `TestRemovalProtocolRecoversInterruptedPreparations`, `TestARealPreparationWithoutItsRecordIsInterrupted`, `TestRuntimeFolderRefusalRendersAHostileNameSafely`, `TestRuntimeFolderRefusalAfterAnUnlink`, `TestRuntimeFolderRefusalKeepsAMountCause`, `TestRuntimeFolderRefusalNamesAMountedMember`, `TestNamespaceOrphanRefusalNamesItsEvidence`, `TestStatusRefreshKeepsTheInterruptedClassification`, `TestRemovalAdmitsAStatusWriterTemporary`, `TestStartAfterAnInterruptedPreparation`.
11. <a id="source-11"></a> [Runtime inspection](../../internal/agentbox/openshell_native_linux.go#L110-L125) — the selected `record.json` is read and compared with `current.json` before removal's inventory.
