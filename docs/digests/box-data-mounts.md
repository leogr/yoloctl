# Per-box data mounts

Verification: `8041c3aaccfb5b4fe3d36eab77b16f410effbfe1` and accompanying changes.

[FACT] Box manifests, templates and feature manifests accept
`data_mounts: {folder: ro|rw}`. Folder names are single safe path
components. The resolver combines box settings with effective feature
declarations, identifies both origins if a folder is declared twice, and
asks for one entry to be removed or renamed. Show and inspect include
the resolved target, mode and origin. [1](#source-1) [2](#source-2) [3](#source-3)
[12](#source-12) [13](#source-13) [14](#source-14) [15](#source-15) [20](#source-20)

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
The chat preflight checks its own mounted member and client paths, so an
ordinary edit can reconcile unrelated data binds on an enrolled box.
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

[FACT] Space archives include the complete native box-data tree, including
inactive folders. Restore gives each leaf private mode and the destination
UID/GID. An independent import generates the destination chat projection and
empties the mounted AIRC store when the archived projection proves its
source ownership. [19](#source-19)

## Sources

1. <a id="source-1"></a> [Box manifest](../../internal/agentbox/agentbox.go#L143-L156).
2. <a id="source-2"></a> [Resolution and collision handling](../../internal/agentbox/data_mounts.go#L28-L87).
3. <a id="source-3"></a> [Show and inspect](../../cmd/yoloctl/agentbox.go#L452-L468).
4. <a id="source-4"></a> [Relative and guest layout](../../internal/layout/boxdata.go#L1-L29).
5. <a id="source-5"></a> [Disk proof, bind construction and lifecycle checks](../../internal/agentbox/data_mounts.go#L93-L285).
6. <a id="source-6"></a> [Ordinary creation](../../internal/agentbox/openshell_create_linux.go#L56-L73).
7. <a id="source-7"></a> [Read and write policy](../../internal/agentbox/compose.go#L45-L80).
8. <a id="source-8"></a> [Observed mounts and drift](../../internal/agentbox/diff.go#L369-L388).
9. <a id="source-9"></a> [Copy carries declarations](../../cmd/yoloctl/agentbox_copy.go#L300-L328).
10. <a id="source-10"></a> [Destroy ordering](../../cmd/yoloctl/agentbox_destroy.go#L134-L180).
11. <a id="source-11"></a> [Data-disk remainder calculation](../../cmd/yoloctl/space_storage_data_linux.go#L538-L552).
12. <a id="source-12"></a> [Template settings](../../internal/boxtemplate/settings.go#L31-L46).
13. <a id="source-13"></a> [Feature manifest](../../internal/features/features.go#L42-L60).
14. <a id="source-14"></a> [Folder and mode validation](../../internal/boxdata/declaration.go#L17-L32).
15. <a id="source-15"></a> [Show JSON](../../cmd/yoloctl/agentbox.go#L664-L713).
16. <a id="source-16"></a> [Owned storage](../../internal/boxdata/storage.go#L21-L215).
17. <a id="source-17"></a> [Generic creation](../../internal/agentbox/live.go#L381-L411).
18. <a id="source-18"></a> [Retained start](../../cmd/yoloctl/agentbox.go#L2445-L2457).
19. <a id="source-19"></a> [Native box data in space archives](../../internal/spacearchive/box_data.go#L23).
20. <a id="source-20"></a> [Inspect manifest JSON](../../cmd/yoloctl/agentbox_inspect.go#L451-L457).
