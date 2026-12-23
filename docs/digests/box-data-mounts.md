# Per-box data mounts

Verification: `8041c3aaccfb5b4fe3d36eab77b16f410effbfe1` and accompanying changes; launch-only Codex changes verified at `c449b6f58` and accompanying changes. Receipt digest and recapture diagnostics re-read at `3cf969c09` and accompanying changes.
Model publication verified at `3166b4a4f86c4f2182b2ae2b5aa86dad6ddc1dae` and accompanying changes.
Chat allocation and membership paths re-read at `ae8cc5a25cbb4c6aad6f2b65d8fe262377f48326` and accompanying changes.

[FACT] Box manifests, templates and feature manifests accept
`data_mounts: {folder: ro|rw}`. Folder names are single safe path
components. The resolver combines box settings with effective feature
declarations, identifies both origins if a folder is declared twice, and
asks for one entry to be removed or renamed. Show and inspect include
the resolved target, mode and origin. [1](#source-1) [2](#source-2) [3](#source-3)
[12](#source-12) [13](#source-13) [14](#source-14) [15](#source-15) [33](#source-33)

[FACT] The controller uses `DISK/box-data/BOX/FOLDER` on its verified data
disk. Controller-owned parents and UID/GID-owned leaves use mode 0700.
Storage operations check ownership and directory identity without following
symbolic links at the owned path boundaries. [4](#source-4) [5](#source-5) [16](#source-16)

[FACT] Both ordinary and privileged creation use one nonrecursive bind per
folder at `/var/lib/yoloctl/box-data/FOLDER`. The ordinary box's filesystem
policy grants the same mode as the bind. Workdirs, account state, extra
binds, and infrastructure mounts cannot overlap the data root.
[2](#source-2) [5](#source-5) [6](#source-6) [7](#source-7) [17](#source-17)

[FACT] Diff reports a change to an observed source, target or mode as
recreation drift. Retained starts check the binds and the selected leaves.
A box with the resolved `yolo.chat.skill` feature selects both chat leaves at allocation. Chat publication checks just those bind modes, sources and disk-scoped
inode identities. Ordinary edits can reconcile other data binds.
Codex inspection retains the fixed layout marker when checking its installed
instructions and data binds, including before enrollment. [34](#source-34)
File contents are outside that comparison. Disabling a mount leaves its
folder on disk. A copy uses the destination box's own leaves. Storage
damage reports restoration of verified backing storage before reuse. Recreate
restores the private mode of an existing leaf after verifying its owner.
[5](#source-5) [8](#source-8) [9](#source-9) [18](#source-18)

[FACT] Stop/start, restart, ordinary and cache-clearing recreation, and VM
replacement on the same disk keep the folders. Both destroy forms remove the
box's data root after runtime removal, even when a leaf's permissions changed.
They check the folders that hold it first, so damage there refuses while the
box still runs.
If data removal fails, the declaration
remains for retry. Data allocations contribute to the data-disk remainder.
[5](#source-5) [10](#source-10) [11](#source-11)

[FACT] Space archives include native box-data folders, including inactive
folders. The writer omits Codex requirements that it verifies as generated
for the source box. It includes a person's retained requirements and all
other files in the same leaf. The first compatible allocation in the
destination regenerates the defaults from its prepared catalog and the
imported declaration. Restore gives each leaf private mode and the
destination UID/GID. An independent import generates the destination chat
projection and empties the mounted AIRC store when the archived projection
proves its source ownership. [19](#source-19) [21](#source-21) [24](#source-24)

[FACT] Every box with the Codex adapter reserves
`data_mounts.model-resolution` and `/etc/codex/requirements.toml`.
Remove explicit entries from the box or the feature that supplies
them and move any mount masking the path before allocation.
Preview leaves the leaf unchanged. [20](#source-20) [25](#source-25)
[27](#source-27) [28](#source-28)

[FACT] Allocation publishes the image requirements and installed prompt.
A managed launch rebuilds that file after choosing its target. Only a
fresh launch adds requested model or effort fields. An unverified file in
this box's managed leaf is lost. The controller replaces only that
entry, reports the overwrite once with the box name, publishes the
new owner and then writes the receipt. A missing or verified file
earns no notice. Launch requires matching run metadata and replaces an
occupant whose publication digest is missing or unexplained. A linked interrupted
publication with a nonempty preceding receipt digest recovers silently.
Inspect still requires verification. A model or effort save
leaves the file, owner and receipt unchanged. [21](#source-21)
[22](#source-22) [23](#source-23) [35](#source-35) [36](#source-36) [37](#source-37)

[FACT] If a first trigger assigns the
declaration's identity while a box is retained, Save verifies the old
declaration, native leaf, pinned image registration and publication digest
before recording the new ID and that digest in the owner record. The
next launch or recreation finalizes ownership. An unchanged trigger list
does not assign an ID during an ordinary legacy save.
Full inspection reads the retained projection without changing ownership.
[30](#source-30) [31](#source-31) [32](#source-32)

Host-only legacy drift omits the generated leaf. Archive checks use
the verified native source even outside the controller. [21](#source-21) [22](#source-22) [23](#source-23) [24](#source-24) [26](#source-26) [29](#source-29)

## Sources

1. <a id="source-1"></a> [Box manifest](../../internal/agentbox/agentbox.go#L145-L158).
2. <a id="source-2"></a> [Resolution and collision handling](../../internal/agentbox/data_mounts.go#L30-L104).
3. <a id="source-3"></a> [Show](../../cmd/yoloctl/agentbox.go#L452-L469).
4. <a id="source-4"></a> [Relative and guest layout](../../internal/layout/boxdata.go#L1-L29).
5. <a id="source-5"></a> [Disk proof, bind construction and lifecycle checks](../../internal/agentbox/data_mounts.go#L106-L356).
6. <a id="source-6"></a> [Ordinary creation](../../internal/agentbox/openshell_create_linux.go#L59-L89).
7. <a id="source-7"></a> [Read and write policy](../../internal/agentbox/compose.go#L45-L80).
8. <a id="source-8"></a> [Observed mounts and drift](../../internal/agentbox/diff.go#L392-L412).
9. <a id="source-9"></a> [Copy carries declarations](../../cmd/yoloctl/agentbox_copy.go#L324-L352).
10. <a id="source-10"></a> [Destroy ordering](../../cmd/yoloctl/agentbox_destroy.go#L85-L189).
11. <a id="source-11"></a> [Data-disk remainder calculation](../../cmd/yoloctl/space_storage_data_linux.go#L538-L552).
12. <a id="source-12"></a> [Template settings](../../internal/boxtemplate/settings.go#L33-L48).
13. <a id="source-13"></a> [Feature manifest](../../internal/features/features.go#L44-L62).
14. <a id="source-14"></a> [Folder and mode validation](../../internal/boxdata/declaration.go#L17-L32).
15. <a id="source-15"></a> [Show JSON](../../cmd/yoloctl/agentbox.go#L686-L739).
16. <a id="source-16"></a> [Owned storage](../../internal/boxdata/storage.go#L21-L236).
17. <a id="source-17"></a> [Generic creation](../../internal/agentbox/live.go#L393-L443).
18. <a id="source-18"></a> [Retained start](../../cmd/yoloctl/agentbox.go#L2825-L2827) — `VerifyDataMountRuntime`.
19. <a id="source-19"></a> [Native box data in space archives](../../internal/spacearchive/box_data.go#L25-L72).
20. <a id="source-20"></a> [Codex reservation](../../internal/agentbox/codex_projection.go#L47-L78) — `RequiresCodexRequirements`.
21. <a id="source-21"></a> [Creation](../../internal/agentbox/codex_projection.go#L336-L371) — `prepareCodexProjection`. `PrepareCodexAllocation` (L934–936) supplies the notice writer for privileged (`internal/agentbox/live.go:L473`) and ordinary (`internal/agentbox/openshell_create_linux.go:L84`) allocation. Verified on `5898f5a36` and accompanying changes.
22. <a id="source-22"></a> [Runtime refresh](../../internal/agentbox/codex_projection.go#L472-L500) — `RefreshCodexTeam`.
23. <a id="source-23"></a> [File ownership](../../internal/agentbox/codex_projection.go#L248-L274) — `verifiedCodexRequirements`.
24. <a id="source-24"></a> [Source ownership for archive](../../internal/agentbox/codex_projection.go#L152-L164) — checks the source declaration and the retained file before omission.
25. <a id="source-25"></a> [Policy and declaration validation](../../internal/agentbox/data_mounts.go#L87-L142).
26. <a id="source-26"></a> [Native projection regression](../../internal/agentbox/data_mounts_test.go#L98-L113) — legacy resolution keeps only explicit leaves.
27. <a id="source-27"></a> [First identity assignment and manifest write](../../internal/agentbox/agentbox.go#L804-L863).
28. <a id="source-28"></a> [Prospective set validation](../../cmd/yoloctl/agentbox_reconcile.go#L810-L839).
29. <a id="source-29"></a> [Retained ownership recreate decision](../../internal/agentbox/diff.go#L406-L409).
30. <a id="source-30"></a> [First assignment proof for the retained projection](../../internal/agentbox/codex_projection.go#L275-L311).
31. <a id="source-31"></a> [First identity assignment](../../internal/agentbox/identity.go#L29-L55).
32. <a id="source-32"></a> [Receipt verification on the retained run](../../internal/agentbox/codex_projection.go#L423-L503).
33. <a id="source-33"></a> [Inspect](../../cmd/yoloctl/agentbox_inspect.go#L656-L661).
34. <a id="source-34"></a> [Reduced Codex inspection](../../cmd/yoloctl/agentbox_inspect.go#L833-L855) — `inspectCodexTeamDetails`, verified by `TestInspectCodexTeamRetainsInstalledChatLayout` on `821761474` and accompanying changes.
35. <a id="source-35"></a> [Allocation and receipt](../../internal/agentbox/codex_projection.go#L762-L844) — `writeCodexProjection`.
36. <a id="source-36"></a> [Preview](../../internal/agentbox/codex_replacement.go#L13) — `PreviewCodexReplacement`.
37. <a id="source-37"></a> [Launch publication](../../internal/agentbox/codex_projection.go#L623-L643) — `RepublishCodexProjection`.
