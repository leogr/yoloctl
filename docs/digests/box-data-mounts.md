# Per-box data mounts

Verification: `8041c3aaccfb5b4fe3d36eab77b16f410effbfe1` and accompanying changes.
Codex requirements projection verified on `d4bbc4db`.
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

[FACT] Built-in Codex with the default prompt enabled reserves
`data_mounts.model-resolution` and rejects ordinary mounts covering
`/etc/codex/requirements.toml`. This includes explicit read-only or
writable entries from the box or a feature. The declaration check
runs during policy planning, save and set. Raw decoding and mount
resolution continue to read older declarations. Disabling the default prompt or the team skill allows user ownership.
Both leave the implicit read-only model bind available when no mount
conflicts. [20](#source-20) [25](#source-25) [27](#source-27) [28](#source-28)

[FACT] A supported image links the managed leaf only after publication.
The controller keeps separate receipt and file ownership records.
Giving the folder to an explicit mount retires both records. Removing
the mount preserves a retained file whose controller ownership is
unverified. Enabled v1 creation refuses that file and gives the
opt-out, writable mount and recreation sequence needed to move it
aside. A verified generated file can be reused after a lost receipt.
Retained v1 ownership changes require recreation even when the observed
bind is unchanged. Prompt opt-out with continued managed model
projection needs no ownership change. If a first trigger assigns the
declaration's identity while a box is retained, Save verifies the old
declaration, native leaf, pinned image registration and publication digest
before recording the new ID and that digest in the owner record. The
next launch, model save, maintenance or recreation finalizes ownership.
Full inspection reads the retained projection without changing ownership.
[30](#source-30) [31](#source-31) [32](#source-32)

Host-only legacy drift omits the generated leaf. Archive checks use
the verified native source even outside the controller. [21](#source-21) [22](#source-22) [23](#source-23) [24](#source-24) [26](#source-26) [29](#source-29)

## Sources

1. <a id="source-1"></a> [Box manifest](../../internal/agentbox/agentbox.go#L148-L161).
2. <a id="source-2"></a> [Resolution and collision handling](../../internal/agentbox/data_mounts.go#L30-L100).
3. <a id="source-3"></a> [Show](../../cmd/yoloctl/agentbox.go#L452-L469).
4. <a id="source-4"></a> [Relative and guest layout](../../internal/layout/boxdata.go#L1-L29).
5. <a id="source-5"></a> [Disk proof, bind construction and lifecycle checks](../../internal/agentbox/data_mounts.go#L102-L335).
6. <a id="source-6"></a> [Ordinary creation](../../internal/agentbox/openshell_create_linux.go#L59-L89).
7. <a id="source-7"></a> [Read and write policy](../../internal/agentbox/compose.go#L45-L80).
8. <a id="source-8"></a> [Observed mounts and drift](../../internal/agentbox/diff.go#L366-L388).
9. <a id="source-9"></a> [Copy carries declarations](../../cmd/yoloctl/agentbox_copy.go#L312-L340).
10. <a id="source-10"></a> [Destroy ordering](../../cmd/yoloctl/agentbox_destroy.go#L134-L183).
11. <a id="source-11"></a> [Data-disk remainder calculation](../../cmd/yoloctl/space_storage_data_linux.go#L538-L552).
12. <a id="source-12"></a> [Template settings](../../internal/boxtemplate/settings.go#L33-L48).
13. <a id="source-13"></a> [Feature manifest](../../internal/features/features.go#L44-L62).
14. <a id="source-14"></a> [Folder and mode validation](../../internal/boxdata/declaration.go#L17-L32).
15. <a id="source-15"></a> [Show JSON](../../cmd/yoloctl/agentbox.go#L669-L720).
16. <a id="source-16"></a> [Owned storage](../../internal/boxdata/storage.go#L21-L215).
17. <a id="source-17"></a> [Generic creation](../../internal/agentbox/live.go#L384-L434).
18. <a id="source-18"></a> [Retained start](../../cmd/yoloctl/agentbox.go#L2603-L2605) — `VerifyDataMountRuntime`.
19. <a id="source-19"></a> [Native box data in space archives](../../internal/spacearchive/box_data.go#L25-L72).
20. <a id="source-20"></a> [Codex mount selection](../../internal/agentbox/codex_projection.go#L41-L67).
21. <a id="source-21"></a> [Activation of the Codex requirements leaf](../../internal/agentbox/codex_projection.go#L323-L399).
22. <a id="source-22"></a> [Settings save and projection retirement](../../internal/agentbox/codex_projection.go#L580-L615).
23. <a id="source-23"></a> [Native projection file ownership](../../internal/agentbox/codex_projection.go#L157-L254) — declaration identity and digests for complete generated files.
24. <a id="source-24"></a> [Source ownership for archive](../../internal/agentbox/codex_projection.go#L141-L152) — checks the source declaration and the retained file before omission.
25. <a id="source-25"></a> [Policy and declaration validation](../../internal/agentbox/data_mounts.go#L87-L138).
26. <a id="source-26"></a> [Native projection regression](../../internal/agentbox/data_mounts_test.go#L98-L113) — legacy resolution keeps only explicit leaves.
27. <a id="source-27"></a> [Save before identity publication](../../internal/agentbox/agentbox.go#L755-L806).
28. <a id="source-28"></a> [Prospective set validation](../../cmd/yoloctl/agentbox_reconcile.go#L782-L789).
29. <a id="source-29"></a> [Retained ownership recreate decision](../../internal/agentbox/diff.go#L378-L383).
30. <a id="source-30"></a> [First assignment proof for the retained projection](../../internal/agentbox/codex_projection.go#L256-L300).
31. <a id="source-31"></a> [First identity assignment](../../internal/agentbox/identity.go#L26-L49).
32. <a id="source-32"></a> [Receipt verification on the retained run](../../internal/agentbox/codex_projection.go#L433-L479).
33. <a id="source-33"></a> [Inspect](../../cmd/yoloctl/agentbox_inspect.go#L627-L633).
34. <a id="source-34"></a> [Reduced Codex inspection](../../cmd/yoloctl/agentbox_inspect.go#L801-L824) — `inspectCodexTeamDetails`, verified by `TestInspectCodexTeamRetainsInstalledChatLayout` on `821761474` and accompanying changes.
