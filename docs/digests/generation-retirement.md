# Retirement of superseded generations and unreferenced box folders

Verification: `859b9e0d8dfba218fc0ca63051cb69c01a251b10` and accompanying changes.
Sweep warning wording verified at `f03e70a9` and accompanying changes. Inventory identifiers re-read at tree `65fa5b3a84ef0d0c8b93103ab55091a71869a8df` and accompanying changes.

[FACT] Every start of a stopped native box runs a cleanup in its own worker,
after `stopPrevious` and before `prepare`, while `current.json` still names
the previous generation. It returns only the start's cancellation. [1](#source-1) [2](#source-2)

[FACT] The cleanup deletes `retired/` in the box's runtime folder, lists
`generations/` to the end, and handles every entry except the selected
generation in this order. First, on an unconfined box, it settles a pin with
a state record and no retired marker through the stop entry
under the namespace lock. Second, it detaches
every mount at or below the generation folder and its pin folder. Third, it
runs removal's checks (record decode and origin, the folder walk and
`classifyGeneration`, and for namespace entries the no-init, abandoned and
removal readers). Fourth, it deletes `retired.json`, `state.json`, the
origin, `namespace` and the pin folder, then the no-init marker; names are
unlinked through the pin folder opened without following a link, and a pin
that is not a folder goes whole; an `origins/`, `pins/` or `no-init/` that is
not a folder is deleted with one warning. Fifth, it
renames the folder into `retired/`. Then it deletes entries of `origins/`,
`pins/` and `no-init/` that belong to no listed generation, and finally
`retired/` again. No step flushes. [1](#source-1) [3](#source-3)

[FACT] A check only decides whether a warning is printed: a failed check or
settle, a foreign or orphan entry is one warning and is deleted all the
same; cut preparations and temporaries go silently. A failed system call is
one warning with the call, path and error; that unit stays (with namespace
entries left, the generation is not moved) and the next start tries again. [1](#source-1)
[3](#source-3)

[FACT] Mounts are found by path in the VM's mount inventory, which is read
once and again after each detach; a round in which every mount was already
gone is followed by one more read. Each one is named in a warning. It is
opened beneath the unit's descriptor without following a link, required to be
a mount the inventory listed under the unit, made `MS_REC|MS_PRIVATE` and
detached with `MNT_DETACH`, deepest first, until none is left. Deletes go through
descriptors and never cross a mount (`RESOLVE_NO_XDEV`).
[4](#source-4)

[FACT] Every native create runs the sweep between its preflight and its
reservation, and every destroy ends with it. It reads all containers twice:
a full-ID `ps -a --no-trunc` listing for incarnation labels, and the mount
inventory for absolute sources. Both accept the full listed containerd
identifier, including the 25-character BuildKit executor identifiers.
An unlabelled executor still protects its bind sources; the sweep never
removes any container. A failed read, ambiguous inspection, or disagreeing
reads skip it with one warning. [5](#source-5) [6](#source-6)

[FACT] A folder under `containers/` or `namespace-pins/` is protected when a
label names it, or when a source is it, lies inside it or contains it,
compared by device and inode up the folder chain; a file source (each box
binds its `policy.yaml`) starts that chain at the folder that holds it. A
source that does not exist protects only the folder that its nearest existing
folder lies in. A source that exists but cannot be opened skips the sweep. A
missing `namespace-pins/` holds nothing to delete, and an entry that is not
a folder is deleted as it is. Every other folder
gets one warning before removal about runtime bookkeeping left by an earlier
box, naming the box when the origin is readable. Its mounts
are detached, then the namespace folder is deleted first and the runtime
folder last, with `origin.json` removed after everything else.
[7](#source-7)

[FACT] Every native removal deletes `retired/` before the ownership read. A
refusal of those reads, or a failure after the removal began, is one warning
at the removal, and the plain path goes on from where it is: the one engine
stop if none was made, the engine removal, storage again, the endpoints, then
both incarnation folders whole. An unconfirmed stop or removal, a failed
ownership, inactivity or storage check anywhere in the removal (right after
the rm and inside the endpoints' withdrawal included), or a cancellation ends the destroy with
its error: no plain path and nothing more deleted. Once the retirement is prepared, a failed check
before the stop is one warning, so its one stop still reaches the
continuation. A selection that could not be read, or a cut first start with
unexpected contents, takes the same path on the container's own labels, with
the ordinary removal's operator steps owned by those labels (the live
listener retired before the stop, registrations withdrawn after the rm); a
container that cannot be confirmed as this box's still refuses. A destroy
whose container is gone prints no notices; its folders go with the sweep.
[8](#source-8) [9](#source-9) [11](#source-11)

[FACT] Unit tests cover each rule above, over fake mounts and engine calls,
and a create holding the space lock while a sweep waits. Real mounts, NSFS
pins and policy retirement need VM root and are not exercised.
[10](#source-10)

## Sources

1. <a id="source-1"></a> [Start cleanup](../../internal/openshell/generation_linux.go#L445-L604) — `RetireSupersededGenerations`, `generationRetirer.run`; `retireGeneration`, `readRecord`, `classify`, `moveToRetired` at L606–L738.
2. <a id="source-2"></a> [Start wiring](../../internal/agentbox/openshell_generation_start_transaction_linux.go#L12-L58) — `retireSuperseded`; hooks in openshell_generation_start_linux.go L203–L213.
3. <a id="source-3"></a> [Namespace](../../internal/openshell/generation_linux.go#L945-L1334) — `namespaceRetirer`: `settle`, `finish`, `removeChain`, `removeOrphans`, `judgeExisting`, `settleExisting`.
4. <a id="source-4"></a> [Detach and delete](../../internal/openshell/generation_linux.go#L740-L943) — `removeUnit`, `detachUnder`, `detachMountAt`, `removeTreeAt`.
5. <a id="source-5"></a> [Create stage](../../internal/agentbox/openshell_create_transaction.go#L78-L118) — `sweep`; wired in openshell_create_linux.go L174; destroy's call in cmd/yoloctl/agentbox_destroy.go L181–L187.
6. <a id="source-6"></a> [Two reads](../../internal/agentbox/openshell_sweep_linux.go#L14-L112) — `runNativeSweep`, `nativeSweepReferences`; `Client.ListAllFull` in internal/container/container.go L687–L701; the mount inventory in internal/container/mount_inventory.go L52–L127 and L215–L259.
7. <a id="source-7"></a> [Sweep](../../internal/openshell/container_removal_scope_linux.go#L289-L677) — `SweepUnreferencedIncarnations`, `sourceChain`, `incarnationSweep.run`, `removeIncarnation`, `RemoveNativeIncarnationFolders`, `announce`, `originBox`.
8. <a id="source-8"></a> [retired/ first](../../internal/openshell/container_removal_scope_linux.go#L117-L129) — in `withNativeRemovalReadScope`, before `captureNativeContainerOwnershipAt`.
9. <a id="source-9"></a> [Plain path](../../internal/agentbox/openshell_remove_linux.go#L35-L339) — the selection's route (L35–L47), `nativeDestroy`; `prepareSelectionPlainRemoval`, `prepareNativePlainRemoval` in openshell_abandoned_linux.go L287–L513; the operator steps, `prepareNativeOperatorCleanup`, in openshell_operator_remove_linux.go.
10. <a id="source-10"></a> [Tests](../../internal/openshell/generation_retire_linux_test.go#L103-L664) — `TestRetireSuperseded…`; `TestSweep…`; `TestPreparedRemoval…`; in internal/agentbox `TestNativeDestroy…`, `TestNativeSweep…`, `TestNativeCreateHoldsTheSpaceLock…`.
11. <a id="source-11"></a> [Before the stop](../../internal/openshell/container_remove_client_linux.go#L38-L58) — the removal scope checked before the retirement is prepared, and `warnBeforeStop` (L140–L157).
