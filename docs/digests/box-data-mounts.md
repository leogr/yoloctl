# Per-box data mounts

Verification: `8041c3aaccfb5b4fe3d36eab77b16f410effbfe1` and accompanying changes.

[FACT] Box manifests, templates and feature manifests accept
`data_mounts: {folder: ro|rw}`. Folder names are single safe path
components. The resolver combines box settings with effective feature
declarations, identifies both origins if a folder is declared twice, and
asks for one entry to be removed or renamed. Show and inspect include
the resolved target, mode and origin. [1](#source-1) [2](#source-2) [3](#source-3)
[12](#source-12) [13](#source-13) [14](#source-14) [15](#source-15) [25](#source-25)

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

[FACT] Space archives include native box-data folders, including inactive
folders. The writer omits Codex requirements that it verifies as generated
for the source box. It includes a person's retained requirements and all
other files in the same leaf. The first compatible allocation in the
destination regenerates the defaults from its prepared catalog and the
imported declaration. Restore gives each leaf private mode and the
destination UID/GID. An independent import generates the destination chat
projection and empties the mounted AIRC store when the archived projection
proves its source ownership. [19](#source-19) [21](#source-21) [24](#source-24)

[FACT] Managed Codex selects the ordinary read-only `model-resolution`
leaf when its mount targets leave that path available. Existing mount
declarations take precedence over the implicit Codex leaf. A supported
image and a completed projection link the leaf's requirements file into
Codex's system configuration. The projection record lives in controller
state outside the bind and the native box-data archive. Giving the folder
to an explicit mount retires both the receipt and the file ownership record.
Removing that mount later preserves any retained `requirements.toml` whose
controller ownership cannot be verified. Codex uses the image requirements
until the person moves the retained file aside and recreates the box.
The separate ownership record lets recreation recover an unchanged generated
file when only the active projection receipt is missing.
Host-only legacy drift resolution omits the generated leaf. Archive checks
use the verified native source even when the examining process is outside
the controller. [26](#source-26)
[20](#source-20) [21](#source-21) [22](#source-22) [23](#source-23)

## Sources

1. <a id="source-1"></a> [Box manifest](../../internal/agentbox/agentbox.go#L148-L161).
2. <a id="source-2"></a> [Resolution and collision handling](../../internal/agentbox/data_mounts.go#L29-L96).
3. <a id="source-3"></a> [Show and inspect](../../cmd/yoloctl/agentbox.go#L452-L468).
4. <a id="source-4"></a> [Relative and guest layout](../../internal/layout/boxdata.go#L1-L29).
5. <a id="source-5"></a> [Disk proof, bind construction and lifecycle checks](../../internal/agentbox/data_mounts.go#L102-L294).
6. <a id="source-6"></a> [Ordinary creation](../../internal/agentbox/openshell_create_linux.go#L57-L77).
7. <a id="source-7"></a> [Read and write policy](../../internal/agentbox/compose.go#L45-L80).
8. <a id="source-8"></a> [Observed mounts and drift](../../internal/agentbox/diff.go#L369-L388).
9. <a id="source-9"></a> [Copy carries declarations](../../cmd/yoloctl/agentbox_copy.go#L310-L338).
10. <a id="source-10"></a> [Destroy ordering](../../cmd/yoloctl/agentbox_destroy.go#L134-L180).
11. <a id="source-11"></a> [Data-disk remainder calculation](../../cmd/yoloctl/space_storage_data_linux.go#L538-L552).
12. <a id="source-12"></a> [Template settings](../../internal/boxtemplate/settings.go#L33-L48).
13. <a id="source-13"></a> [Feature manifest](../../internal/features/features.go#L43-L61).
14. <a id="source-14"></a> [Folder and mode validation](../../internal/boxdata/declaration.go#L17-L32).
15. <a id="source-15"></a> [Show JSON](../../cmd/yoloctl/agentbox.go#L664-L713).
16. <a id="source-16"></a> [Owned storage](../../internal/boxdata/storage.go#L21-L215).
17. <a id="source-17"></a> [Generic creation](../../internal/agentbox/live.go#L381-L417).
18. <a id="source-18"></a> [Retained start](../../cmd/yoloctl/agentbox.go#L2454-L2466).
19. <a id="source-19"></a> [Native box data in space archives](../../internal/spacearchive/box_data.go#L24-L71).
20. <a id="source-20"></a> [Codex mount compatibility and paths](../../internal/agentbox/codex_projection.go#L28-L50).
21. <a id="source-21"></a> [Activation of the Codex requirements leaf](../../internal/agentbox/codex_projection.go#L187-L231).
22. <a id="source-22"></a> [Settings save and stale projection retirement](../../internal/agentbox/codex_projection.go#L282-L302).
23. <a id="source-23"></a> [Native projection file ownership](../../internal/agentbox/codex_projection.go#L125-L178) — declaration identity and digests for complete generated files.
24. <a id="source-24"></a> [Source ownership for archive](../../internal/agentbox/codex_projection.go#L98-L111) — checks the source declaration and the retained file before omission.
25. <a id="source-25"></a> [Inspect manifest JSON](../../cmd/yoloctl/agentbox_inspect.go#L566-L572).
26. <a id="source-26"></a> [Native projection regression](../../internal/agentbox/data_mounts_test.go#L96-L111) — legacy resolution keeps only explicit leaves.
