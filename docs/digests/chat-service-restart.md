# Chat service restart

Verification: `7fc8530fa9815fd7f871dc7ec58d44464543e4af` and accompanying changes. Server-box advice and anchors re-read at `e1b039dc` and accompanying changes.

[FACT] `yoloctl chat ensure --restart --space SPACE` is the one supported
repair of a VM chat service that is active but does not answer. Plain
`chat ensure` waits for an active unit's control reply and never stops it.
Only a true `--restart` opts in. The CLI sends `{"restart":true}` alone,
before the interactive server lookup. It refuses `--box`, `--human` and
`--file-limit`, and refuses from a box or an operator endpoint with the host
remedy. The controller refuses the field from a non-host principal and beside
any other ensure field. A command card never runs it. In a room with a server
box, it names the box to stop only after ensure's own declaration and runtime
checks verify it and both the inventory and its inspection show it running; a
missing or stopped box gets the plain ensure
line, and a changed one its specific refusal. [1](#source-1)
[2](#source-2) [3](#source-3)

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

## Sources

1. <a id="source-1"></a> [CLI](../../cmd/yoloctl/chat.go#L126) — `runChatRestart`, `chatRestartInBox`; the `restart` branch of `ensure.RunE` (L40).
2. <a id="source-2"></a> [Admission](../../cmd/yoloctl/chat_runtime.go#L97-L104) — the `restart` checks of `runControllerChatRuntime` and its branch after `checkOperatorChatRuntime` (L182-L187); `chatEnsurePayload.Restart`.
3. <a id="source-3"></a> [Approved words](../../cmd/yoloctl/chat_restart.go#L28) — the `chatRestart*` constants, `chatRestartMessage` and `chatRestartHostError` (L48); presenter_run.go `runLines` has no `chat.ensure`.
4. <a id="source-4"></a> [Restart](../../cmd/yoloctl/chat_restart.go#L109) — `restartManagedChatService` with its retire (L197), start (L220) and finish (L272) steps; `settledChatService` (L309), `withoutExportAdvice` (L327); chat_runtime.go `verifyChatServerBox` (L556), shared with `ensureManagedServer`.
5. <a id="source-5"></a> [Stop check](../../internal/vmservice/chat.go#L82) — `QuiesceChatForArchive`; vmguest chat_archive_linux.go `quiesceChatForArchive`, chat_lima_linux.go `quiesceLimaChat`.
6. <a id="source-6"></a> [Cold start](../../cmd/yoloctl/chat_service.go#L156) — `startManagedChatService`, shared with `ensureManagedChatService`.
7. <a id="source-7"></a> [Tests](../../cmd/yoloctl/chat_restart_test.go#L25) — `TestChatRestartWordsAreTheApprovedOnes` through `TestChatRestartLineIsNeverOneClick` (L450); chat_restart_box_test.go `TestChatRestartTrustsTheInspectedServerBoxState`, through the real checks.
