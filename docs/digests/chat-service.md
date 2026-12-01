# Firecracker chat service

Verification: `f03dde9af84af53112fea0d9d82616ee73c53c2e` and accompanying changes.

[FACT] An explicit human open selects the service backend for a fresh room on
a qualified Firecracker image. The room records the backend on its native
disk. The fixed unit owns the selected disk and room and uses the pinned
guest AIRC binaries. The old-image capability response leaves a new room on
the box path; persisted service rooms on old media require a VM image update.
Status and membership reads do not start a daemon. An ordinary open observes
a failed service for inspection. Explicit chat ensure can recover it.
A layout restore checks readiness before it opens a stream. A missing or
stopped room leaves Reopen chat in the pane. Loss of readiness during
initial stream admission also offers Reopen chat. Only an explicit open can
request setup. [1](#source-1) [8](#source-8)

[FACT] The controller proves the daemon's executable, PID and mapped UID/GID
on the private control socket and checks its applied room generation. The
guest manager admits each human operation against that daemon's launch ID
before opening the human projection. A private mount and PID namespace gives
the fixed client read-only access to its own credential leaf and the public
Unix endpoints. A stream nickname override lives in owner-only tmpfs. Network
and syscall restrictions match the daemon's confinement. [2](#source-2)
[3](#source-3) [4](#source-4)

[FACT] Features, JSONL stream, artifact upload and artifact download are the
four client operations. The controller keeps the same typed message and
artifact checks used for box rooms. The guest verifies downloaded bytes before
writing a frame. A client exits on controller disconnect. The daemon owns the
lifetime of their shared cgroup; it is retired before another launch can use
the endpoints. The daemon is independent of client and controller restarts.
Its output is available through `space logs --unit` with its exact unit name.
[3](#source-3) [4](#source-4) [5](#source-5)

[FACT] With native admission drained, export refuses a running or uncertain
service writer, even with no running boxes. `--stop` signals the selected
unit and waits for its retirement before the export verifies an empty group.
The archive keeps the backend marker and durable room data. Import prepares a
service room on Firecracker and a box-backed room on Lima, with identities
and credentials recreated for the destination disk. [6](#source-6)
[7](#source-7) [9](#source-9)

[FACT] Only `space upgrade` moves an existing box-backed room. Native
admission pins the room and old writer, stops it, and saves a cold backup of
its declaration, database and artifacts on the native disk. The old box
declaration is withdrawn before staging the service backend. The controller
checks the service's launch, applied generation and authenticated IRC readiness
before retiring the old container. The original room, channels, credentials
and data remain in place. A later upgrade uses the durable migration record
before interpreting a provisional backend and reuses a byte-matching cold
backup. A definite pre-launch failure can restore the old route. Recovery keeps
its record until that route and the prior writer state are verified. After
service launch becomes possible, recovery preserves current data and continues
forward. An
export from before the upgrade can restore the box-backed snapshot into a
separate space through that backup time. [10](#source-10) [11](#source-11)

## Sources

1. <a id="source-1"></a> [Selection and control](../../cmd/yoloctl/chat_service.go#L28) — `selectChatRoomBackend`, `chatServiceControlForProcess`, `ensureManagedChatService`; `chatEnsurePayload` in chat_runtime.go.
2. <a id="source-2"></a> [Controller peer](../../cmd/yoloctl/chat_service_connection.go#L21) — `openChatServiceConnection`, `verifyChatServiceConnection`, `chatServiceClientOperation`.
3. <a id="source-3"></a> [Client admission](../../internal/vmguest/chat_client_control_linux_amd64.go#L189) — `runChatClient`, `serveChatClient`; unit cgroup cleanup in units_linux.go.
4. <a id="source-4"></a> [Private client](../../internal/vmguest/chat_client_linux_amd64.go#L84) — `runChatClientChild`, `chatClientArgv`, `downloadChatArtifact`; `enterChatSandbox` in chat_sandbox_linux_amd64.go.
5. <a id="source-5"></a> [Service logs](../../internal/vmservice/service.go#L39) — `LogCommand` and `logArgv`.
6. <a id="source-6"></a> [Export handoff](../../cmd/yoloctl/space_archive_internal.go#L91) — `exportNativeSpace`; `quiesceChatForArchive`, `chatArchiveGroupEmpty` in internal/vmguest/chat_archive_linux.go.
7. <a id="source-7"></a> [Import refusal](../../internal/managedchat/model.go#L197) — `Room.Reidentify`; durable state in internal/spacearchive/chat.go.

8. <a id="source-8"></a> [Ready-only restore](../../cmd/yoloctl/chat_open.go#L17) — `inspectOrEnsureChat`, `openChatHeader`; `reopenAll` in internal/tui/layout_restore.go; `TestChatPassiveRestoreLosingReadinessOffersReopen` in cmd/yoloctl/chat_passive_restore_test.go.

9. <a id="source-9"></a> [Import backend](../../internal/controller/chat.go#L62) — `ImportedChatRoom` is shared by the host seed and native restorer.
10. <a id="source-10"></a> [Upgrade cutover](../../cmd/yoloctl/chat_migration.go#L51) — `migrateChatRoom`, `verifyMigratedChat`.
11. <a id="source-11"></a> [Migration record and backup](../../cmd/yoloctl/chat_migration_state.go#L40) — `readChatMigration`, `backupMigrationChat`.
