# Mounting a box's host folders

Verification: `be9675974f9e74b04f903c3b3d28b144f318f5ab` and accompanying changes.
Trial mode checked at `46756643c08eb659155d2325d70e7a7b4a9c5590` and accompanying changes.

[FACT] A folder's name is its path on the computer, in settings, messages and
views. In the VM a share lies at a place of yoloctl's own, `/mnt/host/ID`; `ID` is
the first 32 hexadecimal digits of the SHA-256 of the outermost share's path. A
share inside another one lies below the outer one's place. The VM can have
anything else at the computer's path. So whatever reads a shared file there asks
for its place: the opening below, a box's role file, its `devcontainer.json`,
Follow with chat links, and an operator's Tab. yoloctl runs `limactl shell` for a
space in `/`: Lima changes into the caller's folder in the VM, by its path. So
`space ssh` starts in the VM's default folder. [8](#source-8) [9](#source-9)

[FACT] A command that starts or restarts a space first looks at every saved
share on the computer. The name itself must be a real folder: a file or a symlink
there ends the command, and symlinks above it are followed. Missing folders are
made again, empty, only after one yes for all of them, at a terminal on stdin and
stderr. `--yes` and `--force` don't answer it. Without a yes nothing is made. The
folders ask for mode 0755 on Firecracker and libkrun and 0750 on Lima.
The question comes before the VM is configured, and in a running space
before it is drained or its VM removed. `space mount` asks about the
shares that stay. After that, and at every boot, the look only names what
is missing. A space that isn't restarted is not asked. [10](#source-10)

[FACT] yoloctl opens a host workdir and every further bind itself, in the VM,
once and with `openat2` below the opened root of its share. A relative symlink
that stays inside the share is followed. An absolute symlink and one that leads
out of the share are refused. A single file works the same way. An ephemeral
workdir, account state and yoloctl's own binds lie in the VM below folders that
only root changes; they keep their paths. [1](#source-1) [2](#source-2)

[FACT] The share is the deepest grant that holds the path. Its root, and the root
of every share inside it, must be the root of a mount in the VM. One that is not
refuses with "isn't in the VM", which names a restart of the space.
[2](#source-2)

[FACT] What was opened, with the shares nested in it, is mounted at
`/run/yoloctl/controller/mounts/BOX/NUMBER`, which only root reaches, and the
engine gets that place as the bind's source. The labels `yoloctl.mount.NUMBER.a`
and `.b` hold the folder's path in two halves, base64url encoded: a label holds
4096 bytes, and the engine's list joins the labels with commas. Read-only shares stay read-only
inside it. The places of one start lie on a memory disk of their own. It and
every place are private: below a shared mount such as `/run` in Lima's VM,
clearing them would otherwise also take a nested share away. [2](#source-2)

[FACT] The places exist only while the engine creates or starts the container; a
running box has its own copy of the mount. `Client.Create`, `Client.Run` and
`Client.Start` mount, call the engine and then detach the memory disk with
everything on it, also after a failure. What a killed yoloctl leaves is cleared by
the box's next start, and a clearing that fails is a warning. The box's lock keeps
two starts of one box apart.
[1](#source-1) [3](#source-3)

[FACT] A missing workdir is made, below its opened share, when a new box or a
`box edit` names it; the preview, which comes before that, lets it be missing.
One that a box already had is never made again. Every other missing folder or
file refuses, and so does a file as the workdir. A refusal is a `FolderError`:
one message for every command, with the folder or the symlink, and `box edit` for
a project that was moved. The VM keeps the folder that a share had at the space's
start. So the message for a missing folder also names the restart of the space,
for a shared folder that was replaced or restored since then.
[1](#source-1) [4](#source-4)

[FACT] Every folder is opened once before anything is saved, built or stopped,
and again for the mount. What the first opening refuses leaves the container as
it is. When a folder goes between the two, a replaced container is already gone.
Each opening also looks at what it opened, as a folder that is gone can still
open. An opening that a signal or a rename disturbs is repeated until the
command is cancelled, or for two minutes where no client can cancel it, as in an
attach once it has its permission. [2](#source-2) [4](#source-4)

[FACT] `space upgrade` goes on past a box that is refused for a folder, in the
move of its chat data and in the box actions, and lists its message at the end.
After the move of its chat data the message also names the box's start.
[7](#source-7)

[FACT] The container's record names the place. `Inspect` returns the folder from
the labels, so drift, `box show`, `box inspect` and an operator's paths see no
difference. A container of an older build binds the computer's paths; it goes with
its VM, which `space upgrade` replaces. [3](#source-3)

[FACT] `nerdctl cp` reads a bind at its recorded source. `CopyArchive` therefore
mounts the box's folders in a mount namespace of its own and runs the engine
there, on a thread that ends with it. A folder that cannot be opened is left
out, and refuses the copy only when the requested path is in it. [5](#source-5)

[FACT] The test with real mounts needs root and `CAP_SYS_ADMIN`; elsewhere it
skips.
[6](#source-6)

[FACT] The Linux trial uses VirtioFS. Its grant limit includes catalogs,
and its file mapping policy affects databases in the project directory.
[11](#source-11)

## Sources

1. <a id="source-1"></a> [Places and messages](../../internal/container/places.go#L1) — `Place`, `recordedPlace`, `withPlaces`, `OutlivesClient`, `FolderError`, `RefuseFolder`.
2. <a id="source-2"></a> [Opening, mounting, clearing](../../internal/container/places_linux.go#L1) — `openShare`, `isMounted`, `openFolder`, `mountPlaces`, `mountOpened`, `clearPlaces`; `GrantFor` in internal/spaceconfig/spaceconfig.go.
3. <a id="source-3"></a> [Container client](../../internal/container/container.go#L1) — `createOrRun`, `Start`, `inspectEntry.details`; `Mount.Opened` is set by `buildMounts` in internal/agentbox/live.go.
4. <a id="source-4"></a> [Asked first](../../cmd/yoloctl/space.go#L895-L915) — `requireBoxFolders`; `resolveHostWorkdir` in agentbox.go calls `makeFolder`, for an edit from `runControllerDocument` in controller_documents.go; `IsUserError` in errors.go.
5. <a id="source-5"></a> [Copy](../../internal/container/copy.go#L1) — `CopyArchive`; `MountAt` in places.go, `withOwnMounts` and `onOwnThread` in places_linux.go.
6. <a id="source-6"></a> [Real mounts](../../internal/container/places_mount_linux_test.go#L1) — `TestPlacesWithRealMounts`; the rest in places_test.go, places_linux_test.go and cmd/yoloctl/box_folders_test.go.
7. <a id="source-7"></a> [Upgrade](../../cmd/yoloctl/space_upgrade.go#L624-L633) — `runSpaceUpgrade`, with `FolderRemedy` in internal/controller/client.go, `outcomeRemedy` in legacy_runtime.go and `finishMissingBoxWorker` in controller_internal.go; `migrateChatData` and `applyChatDataUpgrade` in controller_chat_data_upgrade.go.
8. <a id="source-8"></a> [A share's place](../../internal/vmapi/place.go#L1) — `SharePlace`, `GuestPath`; `placeShares` in cmd/yoloctl/space.go gives it to both VM drivers; `CommandForSpace` in internal/lima/home.go.
9. <a id="source-9"></a> [Readers](../../cmd/yoloctl/share_place_test.go#L1) — `workdirDevcontainer` in agentbox.go, `operatorPaths` in controller_completion.go, `SelectRole` in internal/agentbox/role.go, `guestOpen` and `ReadSharedDir` in internal/followview/guest.go.
10. <a id="source-10"></a> [Shares before a start](../../cmd/yoloctl/shared_folders.go#L1) and
    [requested mode](../../internal/vm/storage.go#L90-L96) — `checkSharedFolders`, `askAboutFolders`, `onlyLookAtFolders`; called in controller_deploy.go, controller_lifecycle.go, controller_mounts.go, space_archive.go, space_image_update.go and space_upgrade_retained.go; shared_folders_test.go.
11. <a id="source-11"></a> [Trial mounts and limits](libkrun.md#shared-folders).
