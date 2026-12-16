# VM chat service

Verification: `982646ba0416196f9de2dce6667e2ae5709a4664` and accompanying changes. Stream opt-in re-read at `dd108cb94f3e1b02c179cc1cde1d66cddd6395ab` and accompanying changes.

[FACT] An explicit human open selects the service backend for a fresh room on
a qualified Firecracker image. New service declarations use `vm-service` on the native disk. Existing
`firecracker-service` declarations keep their spelling. A Firecracker v2
launcher still uses its existing marker, and needs current media to open a
portable room. The fixed unit owns the selected disk and room and uses the pinned
guest AIRC binaries. The old-image capability response leaves a new room on
the box path; persisted service rooms on old media require a VM image update.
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
guest that accepts it ([SYSTEM records](chat-system-records.md)). The controller keeps the same typed message and
artifact checks used for box rooms. The guest verifies downloaded bytes before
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
The archive keeps the backend marker and durable room data. Import prepares a
service room on Firecracker or on freshly provisioned Lima, with identities
and credentials recreated for the destination disk. [6](#source-6)
[7](#source-7) [9](#source-9)

[FACT] Only `space upgrade` moves an existing box-backed room on qualified Firecracker. Native
admission pins the room and old writer, stops it, and saves a cold backup of
its declaration, database and artifacts on the native disk. The old box
declaration is withdrawn before staging the service backend. The controller
checks the service's launch, applied generation and authenticated IRC readiness
before retiring the old container. The original room, channels, credentials
and server data remain in place. The retired box's native folders move next
to its withdrawn declaration in the room's private recovery directory.
Upgrade also retires folders left by a completed move when the saved
declaration proves ownership and the old container is absent. A later
upgrade uses the durable migration record
before interpreting a provisional backend and reuses a byte-matching cold
backup. A definite pre-launch failure can restore the old route. Recovery keeps
its record until that route and the prior writer state are verified. After
service launch becomes possible, recovery preserves current data and continues
forward. An
export from before the upgrade can restore the box-backed snapshot into a
separate space through that backup time. [10](#source-10) [11](#source-11)

[FACT] Lima hosts stage the architecture-matched AIRC archive before VM
replacement. The guest verifies it against the release pin and publishes an
executable receipt on a freshly provisioned VM. A controller-only update
leaves absent profiles absent. Lima uses a transient systemd unit with a
cgroup-bound client start, and reads its journal for `space logs --unit`.
First-room setup and existing box-room routing on Lima still use the chat
box. [Lima service provisioning and runtime](lima-chat-service.md)

## Sources

1. <a id="source-1"></a> [Selection and control](../../cmd/yoloctl/chat_service.go#L29) — `selectChatRoomBackend`, `chatServiceControlForProcess`, `ensureManagedChatService`; `chatEnsurePayload` in chat_runtime.go.
2. <a id="source-2"></a> [Controller peer](../../cmd/yoloctl/chat_service_connection.go#L22) — `openChatServiceConnection`, `verifyChatServiceConnection`, `chatServiceClientOperation`.
3. <a id="source-3"></a> [Client admission](../../internal/vmguest/chat_client_control_linux.go#L191) — `runChatClient`, `serveChatClient`; unit cgroup cleanup in units_linux.go.
4. <a id="source-4"></a> [Private client](../../internal/vmguest/chat_client_linux.go#L86) — `runChatClientChild`, `chatClientArgv`, `downloadChatArtifact`; `enterChatSandbox` in chat_sandbox_linux.go.
5. <a id="source-5"></a> [Service logs](../../internal/vmservice/service.go#L39) — `LogCommand` and `logArgv`.
6. <a id="source-6"></a> [Export handoff](../../cmd/yoloctl/space_archive_internal.go#L91) — `exportNativeSpace`; `quiesceChatForArchive`, `chatArchiveGroupEmpty` in internal/vmguest/chat_archive_linux.go.
7. <a id="source-7"></a> [Import refusal](../../internal/managedchat/model.go#L208) — `Room.Reidentify`; durable state in internal/spacearchive/chat.go.

8. <a id="source-8"></a> [Ready-only restore](../../cmd/yoloctl/chat_open.go#L17) — `inspectOrEnsureChat`, `openChatHeader`; `reopenAll` in internal/tui/layout_restore.go; `TestChatPassiveRestoreLosingReadinessOffersReopen` in cmd/yoloctl/chat_passive_restore_test.go.

9. <a id="source-9"></a> [Import backend](../../internal/controller/chat.go#L61) — `ImportedChatRoom` is shared by the host seed and native restorer.
10. <a id="source-10"></a> [Upgrade cutover](../../cmd/yoloctl/chat_migration.go#L53) — `migrateChatRoom`, `verifyMigratedChat`.
11. <a id="source-11"></a> [Migration record and backup](../../cmd/yoloctl/chat_migration_state.go#L43) — `readChatMigration`, `backupMigrationChat`, `retireMigratedChatBoxData` and `retireCompletedChatBoxData`.
12. <a id="source-12"></a> [Export capability](../../internal/vmservice/chat.go#L122-L157) — `RequireChatExportDownload` and `chatClientSupports`.
