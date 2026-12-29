# Lima chat service profile

Verification: `db7ddbed92a2a365c1dff7837c4f9db47fda4a7b` and accompanying changes. Service-only routing re-read at `017926b0a` and accompanying changes.
Upgrade comparison, host provisioning and guest selection checked at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.

[FACT] A fresh Lima VM declares this build's AIRC provisioning revision in
its template. On the host, creation and replacement first verify the native
architecture's pinned archive in the cache or download and verify it. A
verified download replaces a cached copy with a wrong digest. An
existing VM stays intact when the host cannot prepare that archive.
`vm.ProvisionChat` transfers it only when the new guest reports a pending
profile. The guest verifies the archive for its runtime architecture, installs
the fixed static binaries and license, then publishes a root-owned receipt.
A controller-only update leaves an old guest without the profile. Host
`space upgrade` can offer VM replacement when the selected template declares
an older profile or none. A deployment that finds the profile pending saves
its build as the space's selection before it fetches the archive. An upgrade
that boots this VM again finishes the pending profile before it deploys the
controller and checks the room. [1](#source-1) [2](#source-2) [3](#source-3)
[11](#source-11)

[FACT] Read-only capability checks require the receipt, the installed file
hashes and the guest facilities used by the launcher. A missing profile or an
intact profile for an older pin is unsupported for opening. Incomplete
provisioning, mismatched files and failed queries give
an unconfirmed result. Chat open performs no network downloads. Every Lima
room, new or restored, uses the service; a VM without the profile gets the
recreation that installs it. Upgrade inspects a Lima VM it records as
provisioned before the profile as predecessor media and routes it to the VM
replacement offer, without a service probe. [2](#source-2) [4](#source-4)

[FACT] The root-only controller companion launches a fixed transient systemd
unit for the verified native disk and room. It shares the Firecracker sandbox
and supplies the selected daemon PID as systemd's `MainPID`. The trusted
supervisor alone holds the journal socket and pipes the daemon's output to it.
When the unit ends before it is ready, the error carries the supervisor's own
reason. The daemon's output can quote the room's configuration and stays in the
journal.
The controller verifies the daemon PID, executable and user on the private
control socket. For each human client, the companion captures the active
`InvocationID`, PID and cgroup, starts the private child in that cgroup
behind an admission pipe, and repeats the identity check before releasing it.
[5](#source-5) [6](#source-6) [7](#source-7)

[FACT] The Lima controller supplies `UMask=0077` to the human client launch.
The one-shot sandbox child creates its empty projection directories with
traversable modes before dropping to the human UID. It restores the inherited
umask after directory creation. The mounted credential leaf keeps its private
owner and mode, and the confined client checks the published file's mode and
owner on read. [12](#source-12) [13](#source-13) [14](#source-14)

[FACT] The unit owns both daemon and admitted clients. Export checks the
verified writer and refuses a live unit unless `--stop` was specified. It
requires the unit to be inactive and its cgroup empty or gone. For explicit
Lima replacement, a VM reported as Running with the chat profile drains
admission and verifies the old writer before teardown. For other reported
states, the existing teardown checks shutdown and verifies VM process exit
before removing stale runtime metadata.
Export and replacement verify the installed profile against its protected
receipt, including after a controller-only AIRC pin update. Launch still
requires the current pin. An unsettled channel operation can block retirement.
If retirement fails on a Running VM, the old VM
stays intact and the error gives `yoloctl space stop SPACE` followed by
`yoloctl space recreate SPACE`. A persistent provisioning failure during start,
such as a pending profile for an older pin, has the same remedy. `space logs
--unit` reads the exact unit's journal. [5](#source-5) [8](#source-8)
[9](#source-9) [10](#source-10) [11](#source-11)

## Sources

1. <a id="source-1"></a> [Host media and delivery](../../internal/lima/chat_profile.go#L26) — `PrepareChatMedia`, `ProvisionChat` and `cachedChatArchive`, called by VM creation and controller deployment.
2. <a id="source-2"></a> [Guest profile](../../internal/vmguest/chat_lima_profile_linux.go#L57) — `LimaChatProvisionState`, `limaChatServiceAvailable`, `InstallLimaChatProfile`.
3. <a id="source-3"></a> [Upgrade comparison](../../internal/vm/image_comparison.go#L73-L106) — `UpgradeDifference` checks `CheckChatVMProfile` after comparing pins.
   [The command](../../cmd/yoloctl/space_upgrade_vm.go#L54-L65) uses `compareSpaceVM`. The pre-teardown media check is in `hostControllerLifecycle`.
4. <a id="source-4"></a> [Room routing](../../cmd/yoloctl/chat_service.go#L60) — `selectChatRoomBackend`; `chatServiceMissingMedia` in internal/vmservice/chat.go; `ImportedChatRoom` in internal/controller/chat.go; `inspectRetainedChatWriter` in cmd/yoloctl/space_upgrade_chat_inventory.go.
   [Guest media and writer selection](../../internal/vm/guest/chat.go#L28-L60) handles older profiles.
5. <a id="source-5"></a> [Systemd and admission](../../internal/vmguest/chat_lima_linux.go#L50) — `LimaChatUnit`, `LimaChatServer`, `LimaChatClient` and `quiesceLimaChat`.
6. <a id="source-6"></a> [Verified VM entry](../../internal/vm/guest/chat_linux.go#L21-L95) — `RunChat` and `OfflineChatImport`.
7. <a id="source-7"></a> [Controller peer proof](../../cmd/yoloctl/chat_service_peer_linux.go#L16) — `verifyChatServicePeer`.
8. <a id="source-8"></a> [Journal argv](../../internal/vmservice/service.go#L37) — `LogCommand`.
9. <a id="source-9"></a> [Replacement preflight](../../internal/vm/chat.go#L41-L120) — `ChatReplacement.BeforeRemoval` and `quiesce`.
   [Order test](../../internal/vm/chat_test.go#L12-L33) covers both saved profile spellings and the image path.
10. <a id="source-10"></a> [Teardown](../../cmd/yoloctl/space_lifecycle.go#L321-L331) — `deleteSpaceRuntime` uses
    [Removal.Remove](../../internal/vm/shutdown.go#L58-L86) to prove process exit before removing non-stopped stale runtime metadata.
11. <a id="source-11"></a> [Provisioning failure](../../internal/vm/chat.go#L18-L26) — `ProvisionChat` reports the stop and recreate remedy; callers `startControllerSpaceImpl` and, in space_upgrade_retained.go, `deployRetainedUpgradeController`; lima_interrupted_upgrade_test.go.
12. <a id="source-12"></a> [Controller launch](../../internal/controller/service.go#L10-L17) — `ServiceUnit` supplies the private umask.
13. <a id="source-13"></a> [Projection scaffold](../../internal/vmguest/chat_sandbox_linux.go#L129-L186) — `mountChatSandbox` and `makeChatSandboxMountDirectory`.
14. <a id="source-14"></a> [Published file read](../../internal/vmguest/chat_client_linux.go#L187-L204) — `readChatClientFile`.
