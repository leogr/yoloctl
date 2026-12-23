# VM chat service

Verification: `982646ba0416196f9de2dce6667e2ae5709a4664` and accompanying changes. Stream opt-in re-read at `dd108cb94f3e1b02c179cc1cde1d66cddd6395ab` and accompanying changes. Service-only selection, the move on both adapters and archive conversion verified at `017926b0a` and accompanying changes.

[FACT] Every managed room runs as a VM service on Firecracker and Lima. Plain
ensure, explicit Chat and private-state creation select the backend at the
first write: `vm-service` when the guest can read it, the older
`firecracker-service` spelling for an older Firecracker launcher. A room keeps
its recorded spelling, also on restart. A `vm-service` room on that older
launcher, and media without the service, get the VM replacement remedy
(`--update-vm-image` on Firecracker, a recreation that installs the chat
profile on Lima). No path creates or starts a server box. The fixed unit owns
the selected disk and room and runs the pinned guest AIRC binaries.
Status and membership reads do not start a daemon. An ordinary open observes
a failed service for inspection. Explicit chat ensure can recover it.
A layout restore checks readiness before it opens a stream. A missing or
stopped room leaves Reopen chat in the pane. Loss of readiness during
initial stream admission also offers Reopen chat. Only an explicit open can
request setup. When service media is unsupported, the opener shows the media
remedy even if the room also has a pending channel operation. [1](#source-1) [8](#source-8)

[FACT] The controller proves the daemon's executable, PID and mapped UID/GID
on the private control socket and checks its applied room generation. The
guest manager admits each human operation against that daemon's launch ID
before opening the human projection. A private mount and PID namespace gives
the fixed client read-only access to its own credential leaf and the public
Unix endpoints. A stream nickname override lives in owner-only tmpfs. Network
and syscall restrictions match the daemon's confinement. [2](#source-2)
[3](#source-3) [4](#source-4)

[FACT] Client operations cover features, JSONL stream, artifact upload,
preview download and export download. The guest adds `--system-messages` to the stream's
fixed arguments only when the request asks, which the controller does only for a
guest that accepts it ([SYSTEM records](chat-system-records.md)). The controller
checks the typed messages and artifacts itself. The guest verifies downloaded bytes before
writing a frame. Export downloads use a separate guest capability on Firecracker.
An older image needs `yoloctl space recreate SPACE --update-vm-image` for
attachment exports. Lima uses the updated companion and a compatible AIRC
profile. [12](#source-12) A client exits on controller disconnect. The unit owns the
lifetime of their shared cgroup; it is retired before another launch can use
the endpoints. The daemon is independent of client and controller restarts.
Its output is available through `space logs --unit` with its exact unit name.
[3](#source-3) [4](#source-4) [5](#source-5)

[FACT] With native admission drained, export refuses a running or uncertain
service writer, even with no running boxes. `--stop` signals the selected
unit and waits for its retirement before the export verifies an empty group.
The archive keeps the backend marker, or its absence, and durable room data.
Import prepares a `vm-service` room on Firecracker or on freshly provisioned
Lima from either kind of source, with identities and credentials recreated for
the destination disk. [6](#source-6)
[7](#source-7) [9](#source-9)

[FACT] A room still on its old server box (no backend), or one whose move is
in progress, gets only "Run yoloctl space upgrade SPACE on the host to move
this chat room to the VM service." [13](#source-13) Only host
`space upgrade` moves it, on Firecracker and Lima, through the worker decision
`upgradeManagedChat`: under the space lock it checks the installed chat pair,
moves the room, then applies the invitation-access transition. The move reads
its durable record before the service marker. Before its first record or
stop it checks the selected VM: the service unit must be inactive or failed
and, for a saved 8 MiB cap, the guest reader must support it. A resumed move
whose provisional service already runs skips that check. Native admission
pins the room and the exact old container, if any; none is created. The stop
is bound to that run through the session-aware teardown, and the cold backup
`pre-service-backup.tar` of the declaration, database and artifacts waits for
proven absence or native inactivity. The database may be missing only in a new
room where no server container is observed or recorded and whose data folder is empty; its backup is
the declaration alone. The old declaration moves to
`pre-service-box.yaml` before the service spelling is published. If the person
had deleted the old server box, neither a declaration nor a container exists:
the record says so, a resume checks it again, and box-data folders at that
name stay where they are, without proof of their owner. Schema 1
first materializes its default channel. The controller starts the service and
checks its launch, applied generation and authenticated IRC readiness. Only
then it removes the exact stopped container, moves its box-data folders to
`pre-service-box-data` in the room's private directory and clears the record.
A resumed move finishes forward from the saved identities and backup,
accepting only the exact settlement of a channel lifecycle carried across it;
an earlier build's unfinished restoration of the old declaration is completed
first. A reservation that is unprepared or has runtime disabled selects its spelling and reads its paths before
admission, creates its directory only after it, and sheds the old backend
with no backup and no start. Upgrade also retires folders left by an earlier
completed move when the withdrawn declaration proves ownership and the old
container is absent. [10](#source-10) [11](#source-11)

[FACT] Lima hosts stage the architecture-matched AIRC archive before VM
replacement. The guest verifies it against the release pin and publishes an
executable receipt on a freshly provisioned VM. A controller-only update
leaves absent profiles absent. Lima uses a transient systemd unit with a
cgroup-bound client start, and reads its journal for `space logs --unit`.
[Lima service provisioning and runtime](lima-chat-service.md)

## Sources

1. <a id="source-1"></a> [Selection and control](../../cmd/yoloctl/chat_service.go#L23-L77) — `portableChatSupported`, `requireServiceChatRoom`, `selectChatRoomBackend`; `chatServiceControlForProcess` and `ensureManagedChatService` (L131–L222); `EnsureBackend` for `chat.state.ensure` in controller_chat.go; `ChatPortable` and `chatServiceMissingMedia` in internal/vmservice/chat.go; `TestChatServiceBackendSelection` in chat_service_test.go.
2. <a id="source-2"></a> [Controller peer](../../cmd/yoloctl/chat_service_connection.go#L15) — `openChatServiceConnection`, `verifyChatServiceConnection`; typed requests in `managedChatConnection.Client` (chat_connection.go).
3. <a id="source-3"></a> [Client admission](../../internal/vmguest/chat_client_control_linux.go#L191) — `runChatClient`, `serveChatClient`; unit cgroup cleanup in units_linux.go.
4. <a id="source-4"></a> [Private client](../../internal/vmguest/chat_client_linux.go#L86) — `runChatClientChild`, `chatClientArgv`, `downloadChatArtifact`; `enterChatSandbox` in chat_sandbox_linux.go.
5. <a id="source-5"></a> [Service logs](../../internal/vmservice/service.go#L39) — `LogCommand` and `logArgv`.
6. <a id="source-6"></a> [Export handoff](../../cmd/yoloctl/space_archive_internal.go#L99) — `exportNativeSpace`; `quiesceChatForArchive`, `chatArchiveGroupEmpty` in internal/vmguest/chat_archive_linux.go.
7. <a id="source-7"></a> [Import refusal](../../internal/managedchat/model.go#L227) — `Room.Reidentify`; durable state in internal/spacearchive/chat.go.

8. <a id="source-8"></a> [Ready-only restore](../../cmd/yoloctl/chat_open.go#L18) — `inspectOrEnsureChat`, `openChatHeader`; `reopenAll` in internal/tui/layout_restore.go; `TestChatPassiveRestoreLosingReadinessOffersReopen` in cmd/yoloctl/chat_passive_restore_test.go.

9. <a id="source-9"></a> [Import backend](../../internal/controller/chat.go#L87-L110) — `ImportedChatRoom` is shared by the host seed and native restorer; `TestImportedChatRoomIsAlwaysTheVMService` in chat_import_room_test.go.
10. <a id="source-10"></a> [Upgrade move](../../cmd/yoloctl/chat_migration.go#L68-L271) — `migrateChatRoom`; `checkSelectedChatService` and `moveChatReservation` (L273–L367), `finishInheritedChatRestore` (L369–L404), `removeMigratedChatBox` and `verifyMigratedChat`; `upgradeManagedChat` and its pair check in chat_access_upgrade.go. Covered by the `TestChatUpgrade*` and `TestChatMoveRecordAcceptsOnlyTheSettledLifecycle` tests in chat_migration_test.go and chat_migration_v050_test.go and `TestRC5LegacyRoomJourney`.
11. <a id="source-11"></a> [Migration record and backup](../../cmd/yoloctl/chat_migration_state.go#L48) — `readChatMigration`, `settledMigratedRoom`, `retireMigratedChatBoxData`, `retireCompletedChatBoxData`, `backupMigrationChat` and `promoteMigratedRoom`.
12. <a id="source-12"></a> [Export capability](../../internal/vmservice/chat.go#L122-L157) — `RequireChatExportDownload` and `chatClientSupports`.
13. <a id="source-13"></a> [One remedy](../../internal/legacychat/legacychat.go#L16-L61) — `Remedy`, `Error`, `Is`, `FromStatus`, `ErrRoom`; outside `internal/managedchat` because the VM guest programs link that package. `requireServiceChatRoom` in cmd/yoloctl/chat_service.go.
