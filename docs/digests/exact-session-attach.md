# Exact-session chat attachment

Verification: `fba88ccbf70801091a84e0bc54fccd75dc095cb6` and accompanying changes; the live view's controller refusal and the order of waits at the same time on `02bc8eb92737785f679257bff9aa85ff01692ea5` and accompanying changes; pane reuse re-read at `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes. Member display and exact action proof re-read at `2d4f3f548` and accompanying changes.

[FACT] The host proves a box's running launch from the inventory alone
(`verifiedLaunch`): runtime and session running, the recorded launch
launched, no holder note, and the launch bound to the holder whose marker the
running session carries. The chat keeps it as `AgentRuntime.Launch` (box ID,
generation, holder marker identity), also when that read missed the agent's
reports. A transient report miss retains display evidence and its age for
the same directly observed holder. A retained terminal wait also requires
the same recorded-launch identity in the new read. A replacement drops
prior evidence. [1](#source-1) [2](#source-2)

[FACT] The Your call view lists a box whose report is a permission, input or
dialog wait (never activity) for a proven launch, keyed by account and
launch, listed before the questions by the wait's report time; waits with
the same time are listed by account, the same at every draw. A stale report or a failed latest read keeps the row as "status
unavailable" with no action. Otherwise its one action, Attach to this
session, resolves the member again and opens it only if the host still names
the same running box with that same launch (this action's lookup alone
reads that box's session summary, for the same declaration, and carries the
generation and holder it proves, with the room checked again after that
read; an ordinary attach keeps the quick lookup, with no holder probe and no
exact-session guards) and the view still offers that
wait for that launch, so a wait of an earlier session opens and focuses
nothing even before the view's next runtime read; a lookup that fails says
"Could not check NAME:" with its reason;
anything else says "This session changed. Select its current wait." (once:
the worker renders that refusal as its outcome, as for a missing box, and
box use returns that shown exit when the view closed empty before the
holder; a partial first frame stays its own error) and
opens nothing. [2](#source-2) [3](#source-3)

[FACT] Without any chat identity, the same pair (and no start consent)
admits only that exact session, for a recipe run (recipe screen steps).
The recipe inventory and its guarded box-use attachment both accept the
first-prompt note on a tracked, fresh OpenCode learn launch. Both use the
same running generation and holder proof. [5](#source-5) [13](#source-13)
A Your call row for a box outside the room adds the space's disk and the
box's declaration ID ([boxes outside the chat](chat-your-call-outside.md)).

[FACT] The typed tab request carries the launch generation and holder (both
or neither, never with start consent) as hidden `--chat-generation` and
`--chat-holder` guard flags. Under the native lock the guard reads that box
with its session marker and launch (the lifecycle inventory has neither) and
requires the recorded launch to be that generation bound to that holder and
the running marker to name it. The command then takes the no-image effect
checkpoint and dials that holder directly: no ensure, start, restart or
recreate. Only a holder gone before the dial gives the same refusal; a guard
refusal, a checkpoint error or cancellation stay what they are. A pane is reused only when it shows the same view: the same space, box and
every flag value, the guards included ([pane requests](tui-pane-requests.md)). [4](#source-4)
[5](#source-5) [6](#source-6)

[FACT] A subscription may name an expected holder: the holder admits it only
if that is its own marker identity, set when it writes its marker, and
refuses otherwise or before then, with the same sentence. The controller worker adds the expectation
to the first subscription it relays from a private view, forwarding every
other frame byte for byte; a direct attach sends it itself. [7](#source-7)
[8](#source-8)

[FACT] The selected terminal row shows a read-only screen of that exact
session: the host resolves the member again, refuses another or a stopped
box, and runs a `box attach --box-use` child with the same exact-session
guard flags. The preview sends only screen and wait requests, so no input
and no resize. It shows the whole screen when the detail has room, or a
window around the cursor at the session's own width. The mouse wheel over
the frame moves that window one row at a time, including during Act here.
Screen text is cleaned as message text
is (tabs become spaces; CR, C1 controls and image placeholder cells never
reach the host terminal); an empty screen says so. The window is drawn in
a rounded frame, as the space view draws its boxes. The frame says
`LIVE` while keys go to the session and has no mode label while read-only.
The border turns orange for live input. The rows and columns are
shown in the top border or, when they do not fit, in the bottom
border with the pan hint, in a short form ("2–11/12 · 1–27/120") when the
long one does not fit. Each line is fitted to the host's display width: a
grapheme the host draws wider than the session counted is trimmed around
an anchor, the cursor's cell (else the window's first), never past it, from
the side with more cells, so the cursor's option stays whole. While a line
is fitted, a Shift+arrow the window cannot take moves the anchor and trims
the opposite side, so the trimmed columns can still be shown; the columns
reported are the cursor line's. Each line is filled to the frame's width
with the chat's own background; inverse cells use the theme's text colour as their bar. One preview runs, for
the selected, proven row while the view shows its detail (side by side, or
opened below 100 columns); a new selection, launch, the list shown alone or
closing stops it and cancels its member lookup. Each run has its own
key, so a late frame of an earlier run, also of the same launch, is
dropped. At most one frame waits for the view, the newest replacing it.
The one-minute allowance starts at selection. On failure it says "Screen
unavailable" with that failure's own reason (the child's structured error,
exit or detach when it reports one; otherwise its last diagnostic line,
also when it ends before reading a request), cleaned to one line, and
keeps Attach.
[9](#source-9) [10](#source-10)

[FACT] With `chat.terminal_peek: live` (the default; `readonly` keeps the
box-use read-only screen and Attach) the chat runs its own live view in
process: the hidden `--chat-view` frontend of `box attach`, with the same
exact-session guard flags, keeps a private copy of the session's terminal,
draws its styled grid (inverse video shown as swapped colours) around the
cursor, and pans locally with Shift+arrows; it sends no resize and no
colours. Act here, once chosen (its Enter and repeats are consumed), sends
each later key and each paste as the terminal's own encoding, in order,
through one writer apart from the frames, and the release of a key the
session got goes to it when its keyboard mode asks for releases. A paste
holding an escape, input before the screen exists, or a full queue is
refused whole; from then on nothing is taken, not even a following Enter,
until the person chooses Act here again; the refusal is never replaced by a
newer screen, and the screen stays. The call's receipt is awaited as long
as the caller does; leaving the view cancels and joins the call (a receipt
already received (success, exit, detach with its request or an uncertain
receipt) is kept, also over a later cancel; two-minute fail-safe
for that join); the end shows an uncertain receipt with its
operation ID, the controller's reason, the refusal it rendered as its
outcome (a session that changed before the holder was reached says "This
session changed. Select its current wait.", not its exit status), the exit
status or the holder's refusal, "the session ended" for a clean exit, and a diagnostic line only
for an end nothing explains. The activating Enter stays consumed through its
repeats until released, and only an admitted press has its release sent. Ctrl+] or Back returns to the list; Full session
opens the exact Attach. When Act here ends by itself the view holds:
one line says why ("NAME went on" when the same launch's wait ended, in
warning colour "session replaced", "status unavailable", a refusal or a
failed screen; a screen that ended becomes "session replaced" once the box
lists another launch), and every key, Ctrl+C and Reconnect's included, does
nothing until Ctrl+] or a click, so keys typed for that session reach it or
nothing. While acting, a click on another row leaves Act here without
holding, Back and Full session run on their release, and a click on the
live screen keeps the keyboard there. Mouse input is not forwarded. [10](#source-10)
[11](#source-11) [12](#source-12)

## Sources

1. <a id="source-1"></a> [Launch proof](../../cmd/yoloctl/chat_participant_runtime.go#L209-L219) — `verifiedLaunch`, `participantRuntime`; `TestVerifiedLaunchIsIndependentOfTheReportRead` in chat_attach_exact_test.go.
2. <a id="source-2"></a> [Chat runtime](../../internal/chatui/runtime.go#L66-L76) — `LaunchIdentity`; `agents` and `mergeRuntime` at L230–282; yourcall_terminal_test.go.
3. <a id="source-3"></a> [Terminal rows](../../internal/chatui/yourcall.go#L345) — `terminalRows`, `terminalKey`; `requestExactAttach`, `exactAttachResolved` in overlay.go (L1098–L1136).
4. <a id="source-4"></a> [Tab request](../../internal/termio/tabrequest.go#L60) — `ChatGeneration`, `ChatHolder`, `ValidateChat`, `ChatAttachArgs`; `chatAttacher` in chat_view.go; `TestTabRequestCarriesTheExactSession`.
5. <a id="source-5"></a> [Guard](../../cmd/yoloctl/chat_attach.go#L349) — `validateChatAttachSession`, `resolveChatSessionBox`, `chatAttachExpected`, `errChatSessionChanged`; `TestChatAttachSessionMustBeTheObservedRun`.
6. <a id="source-6"></a> [Direct dial](../../cmd/yoloctl/agentbox.go#L246) — the exact branch of `box attach`; `attachToSession` and `withExpectedHolder` in session_client.go (L114); `TestExactChatAttachNeverStartsASession`, `TestExactChatAttachCheckpointAndErrors`.
7. <a id="source-7"></a> [Admission](../../internal/session/holder_view.go#L259) — `admitView`; holder identity at marker write in holder.go (L283-L286).
8. <a id="source-8"></a> [Relay](../../internal/session/view.go#L116) — `RelayExpect`, `expectSubscription`, `subscription.Expect`, `AttachIO.Expect`; expect_test.go.
9. <a id="source-9"></a> [Preview host](../../cmd/yoloctl/chat_peek.go#L50) — `chatPeeker`, `peekPump`, `runChatPeek`, `peekLoop`; chat_peek_test.go.
10. <a id="source-10"></a> [Preview view](../../internal/chatui/peek.go#L63) — `syncPeek`, `peekFrame`, `peekView`; `yourCallWheel` in yourcall_layout.go; rendered checks in peek_frame_test.go.
11. <a id="source-11"></a> [Live view](../../cmd/yoloctl/chat_live.go#L142) — `callControllerChatView`, `liveReplica`, `chatLiveViewer`, `liveHandle.Send`, `runChatLive`; `ChildKeyBytes`/`PasteBytes` in internal/tui/terminal_keys.go; `actingKey`, `panPeek`, `endActing`, `peekView` in chatui/peek.go and `styledRuns` in peek_style.go; chat_live_test.go, peek_test.go.
12. <a id="source-12"></a> [Setting](../../internal/config/tui.go#L89) — `TUIChat.TerminalPeek`, `TerminalPeekMode`, the default tui.yaml; `TestTerminalPeekMode`.
13. <a id="source-13"></a> [Recipe attach guard](../../cmd/yoloctl/chat_attach.go#L185-L193) — applies the same first-prompt rule as the recipe inventory.
