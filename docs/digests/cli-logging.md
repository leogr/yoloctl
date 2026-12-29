# CLI log routing and outcomes

Verification: `dc857939b14bace057ca9c009367a0672facbaa3` and accompanying changes, with interrupted outcomes re-read at `eddfb42a14f31c9f8d85069f2a861931367da86d`. Step summaries re-read at `0a1e47d47001eab39274faf83f3af36419b04f2b` and accompanying changes. Updated source anchors checked at `eb2f9469` and accompanying changes.
Launcher and bridge diagnostics checked at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.
Lifecycle anchors re-checked at `ae8cc5a2` and accompanying changes.

Lock-wait steps, child stderr and restart diagnostics under the steps block
are in [CLI output under the steps block](cli-step-output.md).

[FACT] CLI warnings, notices and mutation-result prose use the process
`internal/logging` Logger; worker processes send records and the host renders
them. Lower-level box/OpenShell/sandbox warnings use the installed slog
default without importing the UI or renderer into the native helper closure.
Human account, copy, reconcile, mount and storage-result prose therefore goes
to stderr. List/show tables, JSON, dry-run plans and generated instructions
retain their data writers. Dry-run policy/image warnings are separate log
records, including their continuation text. [1](#source-1) [2](#source-2)

[FACT] Create emits the ephemeral-workdir notice after image warming and
operation admission, including manifest-only admission. Preparation re-entry
does not repeat it. [10](#source-10)

[FACT] A routed mutation first names its space once (`using space: NAME`,
see [place labels](log-labels.md)) and reports its final outcome only after its controller
call returns, including receipt finalization. Intermediate worker prose is not
an OK outcome. Known failures retain their text and status; typed lost replies,
interrupted image jobs and remote `interrupted`/`uncertain`/`command-uncertain`
states end as a failed outcome, "Operation interrupted" (`cliUncertain`). The
latter keeps its existing query guidance without adding a hold or
acknowledgment instruction. A remote error's own successful rendered-outcome
receipt can suppress a duplicate; an unrelated earlier `LastOutcome` cannot.
Error reasons use the reserved `err` attribute, independently of the progress
message cap. At `--log-level error`, failed/unknown outcomes remain visible
while successful outcomes are hidden. Sink failure changes neither operation status nor exit classification.
[1](#source-1) [3](#source-3) [4](#source-4)

[FACT] Host create/start/stop/recreate/destroy and archive commands report
existing phases as steps and end with an outcome after cleanup; under the
interactive steps block a successful operation ends with the root's grouped
summary, while failures keep their outcome. Nested phases inherit the enclosing
step as their parent. Nested lifecycle calls do not emit another command
outcome. VM image preparation, disk allocation, boot and controller deployment
use the existing functions and guards, without new effect permission or retry.
Lima lifecycle launcher stdout/stderr feed the current phase’s detail; explicit stdout
consumers retain their writers. Owned pipes retain bounded private host-log
tails without waiting for descendant-held FDs. [9](#source-9)
[1](#source-1) [5](#source-5)

[FACT] The host controller bridge renders complete Lima text log records for
user-facing attach as yoloctl VM diagnostics, including warnings from saved
provisioning. Private captures, debug stderr and unrecognized lines keep the
existing stderr route. Controller stdout and stderr frames stay on their own
protocol stream. [14](#source-14)
[15](#source-15)

[FACT] A command report or notice aimed at the process stderr is a log record:
`cliReportTo` (chat export failures and its per-channel report, which goes to
stderr for file and stdout targets alike) writes a record there and a plain
line to any other caller writer; the post-autoupdate hint is one notice whose commands are
continuation lines. `cliLogLines` splits a lead and its listing lines over as
many records as the message limit needs, never cutting a line. [13](#source-13)

[FACT] Prompts, editors, host SSH and standalone attachments suspend the shared
inline step view and resume after returning terminal ownership. They add no
input reader. Exec/attach/chat-stream output and dry-run data bypass added
command outcomes; their stream bytes are not parsed as logs. A signalled attach
client retains its separate notice and status 75, never a mutation-uncertainty
label. A yes/no question ends with its command: Ctrl+C or a signal returns the
cancellation there. [1](#source-1) [3](#source-3) [6](#source-6)

[FACT] Installer warning/result records use the shared logger; generated shell
instructions stay on their data writer without embedded palette escapes.
Privileged/operator authority explanations use a visible warning's `err`
attribute so truncating a progress message cannot hide that explanation.
[7](#source-7) [8](#source-8)

[FACT] Focused tests exercise outcome-after-response, cleanup failure after
successful nested steps, typed uncertainty, sink failure, remote display
receipts, raw/JSON bytes through the real command router and real dry-run
warning separation. These simulated fixtures do not qualify a live VM,
BuildKit run or native terminal. [4](#source-4)

[FACT] Image refresh/remedy prose and verified stale-VM metadata cleanup use
builder/host records. Clipboard-policy notices during direct attachments and
controller terminal calls are session warnings. Only diagnostics pass through
the raw-terminal line adapter; session/clipboard stdout retains its byte path.
Suppressed warnings add no blank line. A caller-selected error writer receives
plain notices instead of the process renderer. The OSC 52 policy and disabled
notice's existing once-per-attachment rule are unchanged.
[11](#source-11) [12](#source-12)

## Sources

1. <a id="source-1"></a> [CLI logging helpers](../../cmd/yoloctl/cli_logging.go#L24) — `cliLog`, `renderLoggedCLIError`, `cliOperation`, `cliFinishOutcome`, `cliRoutedOutcome`, `wrapHostLogCommand`, `suspendCLISteps`.
2. <a id="source-2"></a> [Reconcile output](../../cmd/yoloctl/agentbox_reconcile.go#L287) — `printDryRun`; `printReconcileResult` at L1613 for applied output; account.go command results; internal/openshell/helper_pins.go `existingHelperNotice`.
3. <a id="source-3"></a> [Controller routing](../../cmd/yoloctl/controller_client.go#L135) — `routeControllerCommands`, `reportClientDetached`; internal/controller/client.go `ExitError.State`, `OutcomeRendered`.
4. <a id="source-4"></a> [CLI regressions](../../cmd/yoloctl/cli_logging_test.go#L47) — finalization, error identity/status, uncertainty, sink rejection, JSON/raw command routing and warning separation.
5. <a id="source-5"></a> [Host lifecycle](../../cmd/yoloctl/controller_lifecycle.go#L77) — `hostControllerLifecycle`, `createControllerSpace`; controller_deploy.go `startControllerSpaceImpl`, `stopControllerSpace`; space_archive.go export/import wrappers.
6. <a id="source-6"></a> [Input boundary](../../cmd/yoloctl/agent.go#L331) — `promptYesNo`, `awaitLine`, `readAnswer`; agentbox_reconcile.go `runEditor`, session_client.go `attachToSession`, controller_mounts.go `controllerSpaceShell`, install_migration.go `confirmInstall`.
7. <a id="source-7"></a> [Installer output](../../cmd/yoloctl/install_output.go#L34) — `paint`, `ok`, `warn`, `bad`; install.go command outcome wrapper.
8. <a id="source-8"></a> [Authority warnings](../../cmd/yoloctl/privileged_operator.go#L72) — `guardPrivilegedLaunch`, `warnBoxAuthority`; controller_operator.go `warnBoxOperator`; CLI regression `TestCLIPrivilegedAuthoritySurvivesMessageCap`.

9. <a id="source-9"></a> [Operation detail](../../internal/vmapi/progress.go#L10-L20) — `WithProgress`, `Progress`.
   [Launcher capture](../../internal/lima/diagnostics.go#L169-L202) — `runWithSpaceProgress`. [Lifecycle calls](../../internal/lima/lima.go#L109-L121).

10. <a id="source-10"></a> [Ephemeral notice](../../cmd/yoloctl/agentbox.go#L2273-L2286) — `noticeEphemeralWorkdir`, called by `createAgentbox` at L2308 and L2364; ephemeral_notice_test.go two-pass warm/admission regression.

11. <a id="source-11"></a> [Remaining CLI notices](../../cmd/yoloctl/image.go#L116) — `newImageRefreshCmd`; space_lifecycle.go `deleteSpaceRuntime`, session_client.go `attachToSession`, controller_client.go `callControllerTerminal`.
12. <a id="source-12"></a> [Terminal diagnostic boundary](../../cmd/yoloctl/controller_stderr.go#L16) — `attachLogWriter`, `rawTerminalStderr`; owned_notice_test.go raw PTY, wire and caller-writer/stream controls.

13. <a id="source-13"></a> [Report routing](../../cmd/yoloctl/cli_logging.go#L31-L64) — `cliLogLines`, `cliReportTo`; chat_export.go `exportChat`, `finishChatExportChannel`, `writeChatExport`; controller_sessions.go and space.go listings; agentbox.go `warnPostAutoupdateFailure`; cli_report_test.go.

14. <a id="source-14"></a> [Bridge destination](../../cmd/yoloctl/controller_deploy.go#L91-L97) — `attachControllerBridgeStderr`.
    [Interactive bridge](../../internal/vm/controller_stderr.go#L18-L40) — `AttachInteractive`.
15. <a id="source-15"></a> [Controller attach fixture](../../cmd/yoloctl/controller_stderr_test.go#L28) — Lima warning formatting, identical guest stderr frames, malformed text and private capture.
