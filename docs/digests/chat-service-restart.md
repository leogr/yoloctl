# Chat service restart

Verification: `7fc8530fa9815fd7f871dc7ec58d44464543e4af` and accompanying changes. Old-room refusal and anchors re-read at `017926b0a` and accompanying changes.

[FACT] `yoloctl chat ensure --restart --space SPACE` is the one supported
repair of a VM chat service that is active but does not answer. Plain
`chat ensure` waits for an active unit's control reply and never stops it.
Only a true `--restart` opts in. The CLI sends `{"restart":true}` alone,
before the interactive server lookup. It refuses `--box`, `--human` and
`--file-limit`, and refuses from a box or an operator endpoint with the host
remedy. The controller refuses the field from a non-host principal and beside
any other ensure field. A command card never runs it. A room still on its old
server box, or one whose move is in progress, gets only "Run yoloctl space
upgrade SPACE on the host to move this chat room to the VM service." and
nothing is stopped. [1](#source-1) [2](#source-2) [3](#source-3)

[FACT] Under the native space lock and the migration fence, the restart binds
an existing prepared, enabled service room. It verifies the room's owner and
credentials, the selected disk, the backend and guest support, the 8 MiB
reader when configured, the box inventory, desired roles and render inputs.
A start or stop in progress is waited out. Before effect admission, the
active unit must report a PID and a valid launch ID. After admission, the
room and the unit observation must be unchanged, or it refuses with
`No stop was requested`. [4](#source-4)

[FACT] An active unit is retired through the archive stop check, which marks
the exact supervised object on Firecracker and pins the cgroup on Lima. Both
then prove an empty group. An inactive or failed unit gets the no-writer check
only. An uncertain stop starts nothing. The shared check's export advice is
dropped. [4](#source-4) [5](#source-5)

[FACT] After retirement, the restart requires an unchanged room and a stopped
unit, then saves the current roles, so no reload targets the retired writer.
It calls the cold start path once. A failure before the start request reports
that the service stopped but did not start. Channel settlement, projection
cleanup and the final role refresh run as in ensure. The finish requires a
different launch ID when an active unit was replaced, the authenticated
readiness check of a migration (retained human or ready probe), a ready status
and the same launch afterwards. History, memberships, credentials and the
file limit are kept; live connections break. [4](#source-4) [6](#source-6)
[7](#source-7)

[FACT] A plain `chat ensure` whose service does not answer within the
two-minute wait, silent or exited, names this restart for its space, and what it disconnects. An
operator box is told to ask the person on the host. The caller's own
cancellation or deadline, and `--restart` itself, get no such advice.
[8](#source-8)

## Sources

1. <a id="source-1"></a> [CLI](../../cmd/yoloctl/chat.go#L129) — `runChatRestart`, `chatRestartInBox`; the `restart` branch of `ensure.RunE` (L40).
2. <a id="source-2"></a> [Admission](../../cmd/yoloctl/chat_runtime.go#L101-L108) — the `restart` checks of `runControllerChatRuntime` and its branch after `requireServiceChatRoom` (L177-L183); `chatEnsurePayload.Restart`.
3. <a id="source-3"></a> [Approved words](../../cmd/yoloctl/chat_restart.go#L27) — the `chatRestart*` constants, `chatRestartMessage` and `chatRestartHostError` (L46); presenter_run.go `runLines` has no `chat.ensure`.
4. <a id="source-4"></a> [Restart](../../cmd/yoloctl/chat_restart.go#L105) — `restartManagedChatService` with the old-room refusal through `requireServiceChatRoom` (L129), its retire (L203), start (L245) and finish (L276) steps; `settledChatService` (L299), `withoutExportAdvice` (L317).
5. <a id="source-5"></a> [Stop check](../../internal/vmservice/chat.go#L82) — `QuiesceChatForArchive`; vmguest chat_archive_linux.go `quiesceChatForArchive`, chat_lima_linux.go `quiesceLimaChat`.
6. <a id="source-6"></a> [Cold start](../../cmd/yoloctl/chat_service.go#L219) — `startManagedChatService`, shared with `ensureManagedChatService`.
7. <a id="source-7"></a> [Tests](../../cmd/yoloctl/chat_restart_test.go#L25) — `TestChatRestartWordsAreTheApprovedOnes` through `TestChatRestartLineIsNeverOneClick` (L407); the restart case of `TestLegacyRoomGetsTheOneRemedyAtEveryBoundary` in chat_legacy_boundary_test.go.
8. <a id="source-8"></a> [Silent service](../../cmd/yoloctl/chat_restart.go#L325-L341) — `chatEnsureSilentRemedy`; `chatServiceSilent` and `waitManagedServer` in chat_runtime.go; chat_silent_service_test.go.
