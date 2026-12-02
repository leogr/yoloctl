# Namespace pin recovery

Verification: `856a69a53ffc78fd88d89e7b3573ea4dd018b66d` and accompanying changes; re-read cited sources when changing behavior.

[FACT] An `unconfined_network` generation whose same-boot pin has no
completion marker and is not a present pin (`pin-present`,
`policy-apply-attempt` or `policy-readback` with both mount IDs) is settled
from one observation of the current kernel mapping, the verified start.
`box start`, `box stop` of a running box, `box recreate` and `box destroy` all
reach it; there is no new command. Both entries hold the incarnation's
exclusive lock before reading. [1](#source-1) [2](#source-2) [3](#source-3)

[FACT] The observation goes through the existing observer and validator: same
boot and VM mount namespace, unchanged metadata, and one of bare, a shared or
private directory bind, or a private bind plus an NSFS pin of the recorded
namespace. Validator refusals keep their text. Where the record holds a mount
ID, the observed one must equal it. [4](#source-4)

[FACT] Accepted pairs and their continuation, after this call's fresh Stop:

| Recorded phase | Observed | Continues with | Marker |
|---|---|---|---|
| `pin-planned`, `directory-bind-attempt` | bare | completion | 2 |
| `directory-bind-attempt` | bind | record `directory-bound` with the observed ID, partial suffix | 2 |
| `directory-bound`, `directory-private-attempt`, `partial-private-attempt` | bind, recorded ID | partial suffix (private if shared) | 2 |
| `directory-private`, `partial-private`, `namespace-bind-attempt`, `partial-unmount-attempt` | private bind, no pin | partial suffix (unmount) | 2 |
| `namespace-bind-attempt` | pin | record `pin-present` with the observed ID, full suffix | 1 |
| `retiring`, `table-absent`, `pin-unmount-attempt` | pin, recorded IDs | full suffix | 1 |
| `pin-unmount-attempt`, `unmounted`, `directory-unmount-attempt` | private bind, no pin | directory unmount tail | 1 |
| `directory-unmount-attempt`, `directory-unmounted` | bare | completion | 1 |
| `partial-unmount-attempt`, `partial-unmounted` | bare | completion | 2 |

When an attempt is observed to have taken effect, the phase the dead process
would have written next is published first (`directory-private`,
`partial-private`, `unmounted`, `directory-unmounted`, `partial-unmounted`).
Any other pair keeps the old refusal text and adds the remedy `yoloctl space
stop SPACE, then yoloctl space start SPACE (this ends every session in the
space)`. [5](#source-5)

[FACT] The partial suffix, the full suffix and its directory-unmount tail are
the existing sequences, split at the Stop acknowledgement. Only the marker
writer differs. The observation is repeated before the Stop and after the
inactive check, and must equal the verified start changed only by this call's
acknowledged private change and unmounts. [6](#source-6) [7](#source-7)

[FACT] The verified start never enters `pinRetirementProgress`. A third
writer, `publishRecoveredRetired`, writes the existing marker format. It
requires this call's Stop acknowledgement, a bare re-observation, unchanged
metadata apart from this call's state writes, and coverage of the pin, the
directory and the policy table. The pin and the directory each count as
covered by this call's unmount, or by being absent at the start. The table
counts as covered by this call's removal, or by protocol order on a row with
no pin. The schema is the stored binding's. [8](#source-8)

[FACT] Recreate's inventory check takes each entry's verified start beside
its progress. A pin-absent start allows a directory unmount without a pin
unmount, and then moves the original placeholder to the native base, changing
only its mount ID. A recovered entry may publish a schema-2 marker, and needs
one when it completes with its directory unmounted or absent. A start outside
a same-boot pin is refused. [9](#source-9) [10](#source-10)

[FACT] Not settled: a `.pin-<32 hex>` file left by a cut record write, and
cuts that leave no state record. Start and stop read fixed names, so they
settle the pin and keep a temporary file. Recreate and destroy refuse both
before any effect. [11](#source-11)

[FACT] The tests use owned files and a synthetic kernel. Every observation
goes through the real validator over a synthetic mountinfo, and the effects
are scripted. No mount, NSFS, policy table or engine call is exercised, and
the file fixtures cannot show a bind mount ID. This is not live VM validation.
[12](#source-12)

## Sources

1. <a id="source-1"></a> [Same-boot routing](../../internal/openshell/namespace_retire_linux.go#L417-L443) — `presentPinPhase`, `preparePinRetirementWith`; adapter `prepareNativePinRetirement` at L339.
2. <a id="source-2"></a> [Entries](../../internal/openshell/namespace_retire_prepared_linux.go#L52-L86) — `afterContainerStop` (recreate, destroy), `stopAndRetire` (start, stop).
3. <a id="source-3"></a> [Stop lock](../../internal/openshell/namespace_client_linux.go#L48) — `lockExistingNamespacePinsAt`; the removal scope takes the same lock in container_removal_scope_linux.go L121; flock wait in namespace_files_linux.go L180–L193.
4. <a id="source-4"></a> [Observer](../../internal/openshell/namespace_mount_view_linux.go#L152-L206) — `validateNativePinMountView`; `observeNativePinMounts` L275–L343.
5. <a id="source-5"></a> [Stage table](../../internal/openshell/namespace_recovery_linux.go#L74-L161) — `selectPinRecoveryRow`, `pinRecoveryRefusal`, `observePinRecoveryStart`.
6. <a id="source-6"></a> [Continuation](../../internal/openshell/namespace_recovery_linux.go#L183-L289) — `validatePinRecoveryStage`, `runPinRecovery`, `continueRecoveredPinRetirement`.
7. <a id="source-7"></a> [Split suffixes](../../internal/openshell/namespace_partial_linux.go#L82-L103) — `continueAcknowledgedPartialPinRetirement`; `continuePinDirectoryUnmount` in namespace_retire_linux.go L138.
8. <a id="source-8"></a> [Recovery writer](../../internal/openshell/namespace_recovery_linux.go#L291-L326) — `publishRecoveredRetired`; schema rule in namespace_retired_binding_linux.go L30–L36.
9. <a id="source-9"></a> [Start hand-off](../../internal/openshell/container_retirement_linux.go#L146-L166) — `installRetirementStageCheck`; `retireEntriesAfterStop` L203.
10. <a id="source-10"></a> [Inventory check](../../internal/openshell/container_retirement_stage_linux.go#L52-L164) — ordering, placeholder, marker and omission rules.
11. <a id="source-11"></a> [Inventory refusals](../../internal/openshell/namespace_inventory_linux.go#L164-L236) — unknown member, origin name, incomplete evidence; temporary writer namespace_files_linux.go L510–L562.
12. <a id="source-12"></a> [Recovery tests](../../internal/openshell/namespace_recovery_linux_test.go#L1) — stage table, refusals, start and recreate fixtures, protocol order, stability, lock.
