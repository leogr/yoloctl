# Host-definition backup and import review

Verification: `49b9a7e41361d356639c4e8951657144e41f8054` with the accompanying host-definition implementation.

[FACT] The version-2 and version-3 outer manifests separately verify the native and host
tar members by size and SHA-256. Export captures registered host files, including
unused definitions. The inventory includes custom profiles, features, capabilities,
recipes, screen sets, template manifests and `tui.yaml`. The archive index binds
each logical key to its allowed filenames and their digests. Source built-ins are
identified by build version and digest. Version 1 remains importable using the
destination's own catalog. [1](#source-1) [2](#source-2) [3](#source-3)

[FACT] `space import SPACE ARCHIVE --preview` reports the two definitions' digests,
allowed decisions and dependency information. A change to a shared catalog can
affect existing spaces. The preview lists known consumers and identifies spaces
it could not inspect without starting them. If built-ins differ or offline policy
evidence is incomplete, the comparison says so. The inventory stays private and
the preview publishes no catalog entries or native state. [4](#source-4) [5](#source-5)

[FACT] An interactive review accepts a choice for a kind or an individual item
and shows file contents in its terminal only on an explicit diff request.
**Add** publishes an absent item. **Replace** publishes the incoming bytes in place
of an existing different item. **Keep mine** continues with the local definition.
**Skip** omits the archive item, so any existing local definition remains
available to the imported space. Older archives may include standalone
`box-role` entries. Review offers only Skip for those items, and `diff box-role/NAME`
shows the archived Markdown. The normal loaders validate imported boxes,
definitions being published and their dependencies against the prospective catalog.
An unused skipped definition can remain unresolved. Effective policy can change
under Keep mine or Skip. [3](#source-3)
[4](#source-4) [5](#source-5) [6](#source-6) [9](#source-9) [10](#source-10)

[FACT] For unattended import, save the `plan` object from
`space import SPACE ARCHIVE --preview --json`, set one listed `choice` for each
definition, and pass the file using `--host-plan FILE`. Repeating preview with the
plan checks its prospective policies and returns the choices it evaluated. The
review digest binds the archive, destination and import options to the compared contents.
A stale plan cannot apply. An unattended import with identical host definitions
keeps the existing bytes without a decision file. [4](#source-4) [6](#source-6)

[FACT] The import holds the destination lifecycle lock before entering the
host catalog writer lock. It records the reviewed stage and prior digests in
a private receipt before publishing the definitions. It leaves the receipt
available if native preparation fails. Before bootstrap, rerun the import at
a terminal with the original archive and options. The prompt shows the
receipt's recorded choices and asks whether to resume. After confirmation,
the command reopens that receipt under the locks and checks the staged and
live copies. Later catalog edits stop the retry. [4](#source-4) [7](#source-7)

[FACT] `space import SPACE --abandon=keep` retains any host definitions already
published. `--abandon=restore` restores saved versions or prior absence for items
that still match the import, and reports any later edit it preserved. An absent
native destination is required. With a native bootstrap the person uses
`space start` to resume or explicitly discards that destination first. The
abandon commands leave the native disk and VM alone. [7](#source-7) [8](#source-8)

## Sources

1. <a id="source-1"></a> [Outer archive and compatibility](../../internal/spacearchive/archive.go#L27-L61) — manifest fields and validation.
2. <a id="source-2"></a> [Host part](../../internal/hostdefinitions/archive.go#L71-L122) — file and item metadata with canonical keys.
3. <a id="source-3"></a> [Registered inventory](../../internal/hostdefinitions/catalog.go#L86) — explicit config root and catalog-owned paths.
4. <a id="source-4"></a> [CLI review](../../cmd/yoloctl/space_host_import.go#L123) — read-only comparison and interactive/unattended input.
5. <a id="source-5"></a> [Private resolver](../../cmd/yoloctl/space_import_catalog.go#L93) — staged policy, dependency and manifest validation.
6. <a id="source-6"></a> [Decision and review digest](../../internal/hostdefinitions/review.go#L47) — available choices and prospective catalog.
7. <a id="source-7"></a> [Receipt and publication](../../internal/hostdefinitions/receipt.go#L117) — journal, per-item admission and explicit recovery.
8. <a id="source-8"></a> [Abandon command](../../cmd/yoloctl/space_host_import.go#L593) — lock order and native destination guard.
9. <a id="source-9"></a> [Private staging](../../internal/hostdefinitions/catalog.go#L224-L243) — retired roles are skipped when staging the catalog.
10. <a id="source-10"></a> [Archived Markdown diff](../../cmd/yoloctl/space_host_import.go#L484-L499) — the diff reads the original archive items.
