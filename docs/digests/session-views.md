# Managed attachment frontends and private transport

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; standalone detach keys re-verified on `3f34df63ba6a0965fd1fcba9e13f515021c89e23` plus the tmux-style detach change; re-read cited sources when changing behavior.
Updated worker and controller anchors checked at `eb2f9469` and accompanying changes.

[FACT] Interactive managed attachment defaults to the shared TUI renderer.
Inside yoloctl it occupies a tab; standalone attachment uses the same model,
core, key encoder, mouse/selection, colors and clipboard policy without chrome.
The standalone window title uses the selected request’s space and the
current pane title.
The configured palette key (default Ctrl+Y), then Ctrl+W, Ctrl+D or plain `d`
(tmux-style) detaches standalone attachment; doubling the prefix forwards it,
also when the configured key is Ctrl+D or `d` (Ctrl+W keeps its old detach
precedence). Before the first holder view there is no session to detach
from. The window then passes the keys to its client as SIGUSR1, and only a
client in its `box attach` request listens: it interrupts that request and ends
with the controller's answer ([attach setup](attach-setup.md)). An offered
recreation and the other operations go on; Ctrl+C reaches them. The window of an
attach also gives its client a first signal and waits for the answer; a second
signal, or any signal for another command, closes it. Closed before that view,
it prints no reattach hint. Inside the TUI only the prefix
then Ctrl+W closes a pane; the prefix then Ctrl+D on an empty command line
quits the TUI. An explicit browser `ask` opens a dialog immediately;
Ctrl+O/Esc answers without a prefix. With notices present, prefix `[`/`]` and PgUp/PgDn navigate/scroll the
persistent top-right toast; ordinary keys retain it. Bare Esc dismisses it
below modal/gesture precedence. Other combinations reach the child.
Startup errors remain independent of dismissible presentation. Child exit
status reaches the invoking shell. [1](#source-1) [2](#source-2) [3](#source-3) [20](#source-20)

[FACT] The CLI owns process signals and cancels the frontend context. Both
standalone attachment and the main TUI disable Bubble Tea's independent signal
handler and translate cancellation into graceful quit with a bounded input-loop wait.
Shutdown restores terminal settings and reporting modes before returning;
the second handler must not block sending into an already stopped event loop.
[2](#source-2) [16](#source-16) [17](#source-17) [18](#source-18)

[FACT] `--passthrough` opts out on attach, run and lifecycle commands that
may auto-attach. It is an invocation flag, not persisted box state. Inside a
TUI tab, compatibility bytes still pass through the enclosing renderer.
Nonterminal attachment also uses compatibility output. `box exec` remains the
scripted-command/byte-output interface. Multiple views retain input; changing
frontend does not change the holder's canonical terminal identity or query
ownership. [1](#source-1) [4](#source-4) [5](#source-5)

[FACT] The session protocol uses a versioned HELLO/subscription handshake with exact build
identity and embedded core SHA, followed by state metadata, bounded snapshot
chunks and sequenced live events. Clipboard effects have separate bounded
chunk/end framing and never interrupt unfinished VT controls. Older holders or
mismatched builds fail explicitly; a subscription naming another expected
holder is refused (see [exact-session attachment](exact-session-attach.md)); updating the controller alone does not
replace an existing holder. End its agent session and start a fresh one.
[5](#source-5) [6](#source-6) [7](#source-7)

[FACT] A locally invalid resize closes only that attachment and preserves its
validation error in bounded synchronized state. Zero columns or rows report the
measured grid and advise setting a nonzero terminal size before attaching again.
Managed and passthrough views share this path; valid grids with unknown pixels
remain accepted. Cancellation and received exit/refusal results retain priority;
remote closure without a local validation failure still reports holder-stream
loss. Local holder/protocol tests cover initial and later invalid resizes,
reattachment, cancellation and real exit status 137. They do not prove that a
simultaneously failing holder survived. [6](#source-6) [7](#source-7) [23](#source-23)

[FACT] In the TUI one managed session can show in two panes of a tab; they
are two viewers with the shared-size rule. Closing a pane is a detach. [22](#source-22)

[FACT] Managed subscriptions advertise browser acceptance; state metadata
advertises image upload support. These live private actions use separate
bounded frames, without advancing VT event sequence or replaying side effects.
Host clipboard reads require a local paste gesture. [20](#source-20)

[FACT] Snapshots are never decoded from command stdout. The trusted CLI child
inherits a private Unix socket; the controller protocol relays this channel
separately from stdout/stderr/stdin, with independent bounded input credits.
Only registered managed-session methods can request it. The worker inherits
another private descriptor and relays the holder frames, observing final status.
Each request of the CLI child closes only its own copy of the socket, so the
session of a retried image build still reaches the window.
Descriptors are close-on-exec before starting descendants. The existing
operation registry, grant validation, release callback and receipts still
apply. No new daemon or box-mounted session socket is introduced.
[1](#source-1) [8](#source-8) [9](#source-9) [10](#source-10)

[FACT] The attaching frontend holds setup input in its existing ordered queue.
The CLI child sends input phase changes over its inherited private tab
request channel, acknowledged by the frontend: open for a cooked question or
after raw setup, held between those phases. Ctrl+C while held discards queued
keys and signals the child. Ordinary panes and exec attachments retain immediate
input. Standalone passthrough uses the person's terminal settings until the CLI
sets it raw. [25](#source-25) [26](#source-26)

[FACT] Before snapshot publication, ordinary PTY output renders setup progress.
While attached, only private events can mutate the replica. Its native
callback never sends query replies; local color reports become metadata and
local measured geometry waits for the canonical event. [19](#source-19) User input stays on the original
ordered PTY/stdin path through setup and attachment; the worker forwards it
after admission. The controller worker makes its terminal raw after selecting
the holder socket and before releasing held input in either view mode, also
when an active holder is joined directly. Terminal `box.start`,
`box.restart`, `box.create`, `box.copy` and `box.recreate --force` requests that
may attach prepare the worker PTY's input before sending the command payload or
copying stdin, retaining signal handling and setup output processing. Without
`--force`, `box.recreate` does the same right after its question is answered.
Pipes, `--no-attach` and manifest-only creation or copy retain their existing
input handling. Full raw mode still begins after selecting the holder. [10](#source-10)
Publication never switches input paths or strands typeahead.
Snapshot replacement discards setup
filters/local selection. Ordinary exec/editor commands can leave the private
channel unused and continue through their PTY. Closing a view cancels its
local client and preserves the persistent agent. [2](#source-2) [11](#source-11)

[FACT] After the private stream and PTY pumps finish, the completed view uses
its last local dimensions before appending the exit banner. Later resizes stay
local. This keeps status/hint visible in a smaller view while preserving the
final screen, replica query suppression and live shared-resize policy.
Main/alternate-screen process regressions cover this transition.
[11](#source-11) [13](#source-13)

[FACT] Real socket/RPC/worker/PTY tests cover flow control, cancellation,
separate streams, setup/results, input ordering, stdout forgery, frontend
routing, geometry, keys, notices and exit status. Signal tests cover termios,
mode cleanup and continued output draining through process exit with a 68 KiB
post-render trailer; protocol tests reject incompatible/damaged state and event
gaps. These are local tests, not disposable-Lima or graphical acceptance.
[15](#source-15)
[3](#source-3) [12](#source-12) [13](#source-13) [14](#source-14) [17](#source-17)

[FACT] `--box-use` selects a structured managed frontend with bounded plain-text
observations and explicit text/key input. It shares the private transport,
follows canonical geometry and reports advisory peer activity. Default managed
and passthrough routing remain separate. [21](#source-21)

[FACT] When a standalone managed attachment's command fails before a holder
view exists (interactive create/start/attach setup), the temporary screen that
showed the diagnostic is already gone when the attachment returns, so the
returned error carries the bounded (4 KiB) plain-text tail of that last setup
screen, without the frontend's exit banner or control characters. The child's
exit status is preserved for callers; the tail is display output only, never
session protocol or operation evidence. Success, detach and an established
holder view are unaffected. [24](#source-24)

## Sources

1. <a id="source-1"></a> [controller_client.go](../../cmd/yoloctl/controller_client.go#L453) — `callControllerTerminal`, recursive frontend guard and request routing.
2. <a id="source-2"></a> [attach.go](../../internal/tui/attach.go#L27) — `RunAttached`, `attachedOutcome`, standalone input; detach in `attachedKey` (L86), `attachSignal` (L149), `isStandaloneDetachKey`/`isStandaloneCloseKey` (L158–L180); shared model in `tui.go`; `forwardDetachRequests` in cmd/yoloctl/signals.go.
3. <a id="source-3"></a> [attach_test.go](../../internal/tui/attach_test.go#L23) — standalone PTY key/mouse and notice regressions; `TestStandaloneTmuxStyleDetachKeys` (L63), `TestStandaloneDoubledCustomPrefixStillForwards` (L135), `TestStandaloneKeysWithoutASession` (L194), `TestStandaloneCancelDetachesOnlyASession` (L248); real window and client in cmd/yoloctl/standalone_setup_test.go.
4. <a id="source-4"></a> [agentbox.go](../../cmd/yoloctl/agentbox.go#L124) — shared attach help and `addPassthroughFlag`.
5. <a id="source-5"></a> [Holder and replay](session-replay.md) — canonical state, mixed viewers and compatibility limitations.
6. <a id="source-6"></a> [view.go](../../internal/session/view.go#L21) — subscription, `Relay`, snapshot/event validation and clipboard framing.
7. <a id="source-7"></a> [protocol.go](../../internal/session/protocol.go#L40-L88) — session version, frame bounds and status.
8. <a id="source-8"></a> [channel.go](../../internal/termio/channel.go#L15-L77) — private pollable socket pair and inherited descriptor validation.
9. <a id="source-9"></a> [server.go](../../internal/controller/server.go#L403) — separate view queues, worker streams and receipt completion; client counterpart in `client.go`.
10. <a id="source-10"></a> [Worker view descriptor](../../internal/controller/worker.go#L101-L111) — `runWorker` creates the private socket pair and passes the child descriptor to the worker. Worker input preparation runs at L218–L234, with the may-attach selection in `startMayAttach`; view relay at L247–L258 and view wait and output drain at L415–L453. Request validation is in `protocol.go`. The real worker/PTY regressions are `cmd/yoloctl/bughunt_l_b1_test.go`, including `TestBughuntLEnterTypedDuringBoxRestartAndCreateReachesTheAgentAsTyped` and `TestBughuntLEnterTypedDuringBoxCopyAndForcedRecreateReachesTheAgentAsTyped`, and `TestStartWorkerInputControls` in worker_test.go. The input after the recreate question is prepared by `recreateAgentbox` in `cmd/yoloctl/agentbox.go`, with its test in `cmd/yoloctl/recreate_typed_keys_test.go`.
11. <a id="source-11"></a> [managed.go](../../internal/tui/term/managed.go#L63) — private attachment and replica publication; PTY ownership in `session.go` and `emulator.go`.
12. <a id="source-12"></a> [view_test.go](../../internal/controller/view_test.go#L17) — real RPC/worker/PTY stream, status and cancellation tests.
13. <a id="source-13"></a> [managed_process_test.go](../../internal/tui/term/managed_process_test.go#L23) — inherited-channel fixture, `TestManagedExitFitsLocalViewport`, PTY forgery and typeahead; state contracts in `managed_test.go`.
14. <a id="source-14"></a> [controller_view_test.go](../../cmd/yoloctl/controller_view_test.go#L19) — shared CLI routing, flags and exit status.
15. <a id="source-15"></a> [view_test.go](../../internal/session/view_test.go#L17) — ordered buffered stdin, EOF/status preservation and malformed state/event rejection.
16. <a id="source-16"></a> [signals.go](../../cmd/yoloctl/signals.go#L20) — `commandSignalContext` owns process signals.
17. <a id="source-17"></a> [signals_tui_test.go](../../cmd/yoloctl/signals_tui_test.go#L22) — real signal context/frontends, termios and mode cleanup; private acknowledgment precedes late output, drained concurrently with process exit.
18. <a id="source-18"></a> [tui.go](../../internal/tui/tui.go#L258) — `Run` and shared `runProgram` use graceful context-driven shutdown without a second signal handler.
19. <a id="source-19"></a> [Measured geometry](terminal-geometry.md) — native query state, snapshots, font changes and compatibility limits.
20. <a id="source-20"></a> [Host integrations](host-integrations.md) — upload/browser admission, explicit host policies and private transport tests.
21. <a id="source-21"></a> [Box-use](box-use.md) — structured interface, collaboration, bounds and tests.
22. <a id="source-22"></a> [TUI pane requests](tui-pane-requests.md) — one session in two panes, closing a pane.
23. <a id="source-23"></a> [attach_geometry_test.go](../../internal/session/attach_geometry_test.go#L98) — initial/later local geometry failures, unchanged canonical holder, valid reattachment, cancellation and remote closure/status controls in both modes.
24. <a id="source-24"></a> [Standalone setup failure](../../internal/tui/attach.go#L1) — `attachedCommandResult`, `attachedSetupOutput`; `TestStandaloneSetupFailureRetainsActualChildDiagnostic` in internal/tui/attach_setup_error_test.go (sol standalone-setup-error tree `633f37ea`).
25. <a id="source-25"></a> [session.go](../../internal/tui/term/session.go#L133) — child input phase handshake and queue admission; ordered writer in internal/tui/term/input.go:99; `holdsManagedInput` in internal/tui/tui.go.
26. <a id="source-26"></a> [resume_target.go](../../cmd/yoloctl/resume_target.go#L15) — private input phase messages; `awaitLine`, which every typed answer passes, and `callOnTerminal` in cmd/yoloctl; every question of a held tab in cmd/yoloctl/setup_question_test.go; standalone process regressions in cmd/yoloctl/standalone_setup_test.go:273.
