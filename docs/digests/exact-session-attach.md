# Exact-session chat attachment

Verification: `fba88ccbf70801091a84e0bc54fccd75dc095cb6` and accompanying changes.

[FACT] The host proves a box's running launch from the inventory alone
(`verifiedLaunch`): runtime and session running, the recorded launch
launched, no holder note, and the launch bound to the holder whose marker the
running session carries. The chat keeps it as `AgentRuntime.Launch` (box ID,
generation, holder marker identity), also when that read missed the agent's
reports. A missed read keeps earlier values, with their age, only for the
same launch; a replacement drops them at once. [1](#source-1) [2](#source-2)

[FACT] The On you view lists a box whose report is a permission, input or
dialog wait (never activity) for a proven launch, keyed by account and
launch. A stale report or a failed latest read keeps the row as "status
unavailable" with no action. Otherwise its one action, Attach to this
session, resolves the member again and opens it only if the host still names
the same running box and the view still offers that wait for that launch;
anything else says "This session changed. Select its current wait." and
opens nothing. [2](#source-2) [3](#source-3)

[FACT] The typed tab request carries the launch generation and holder (both
or neither, never with start consent) as hidden `--chat-generation` and
`--chat-holder` guard flags. Under the native lock the guard reads that box
with its session marker and launch (the lifecycle inventory has neither) and
requires the recorded launch to be that generation bound to that holder and
the running marker to name it. The command then takes the no-image effect
checkpoint and dials that holder directly: no ensure, start, restart or
recreate. Only a holder gone before the dial gives the same refusal; a guard
refusal, a checkpoint error or cancellation stay what they are. A pane is reused only for the identical argv. [4](#source-4)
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
and no resize. It shows the rows around the cursor at the session's own
width, only as many as the pane leaves room for, cleaned as message text
is (tabs become spaces; CR, C1 controls and image placeholder cells never
reach the host terminal); an empty screen says so. One preview runs, for
the selected, proven row while the view is open; a new selection, launch
or closing stops it and cancels its member lookup. Each run has its own
key, so a late frame of an earlier run, also of the same launch, is
dropped. At most one frame waits for the view, the newest replacing it.
The one-minute allowance starts at selection. On failure it says "Preview
unavailable" with that failure's own reason (the child's structured error,
exit or detach when it reports one; otherwise its last diagnostic line,
also when it ends before reading a request), cleaned to one line, and
keeps Attach.
[9](#source-9) [10](#source-10)

## Sources

1. <a id="source-1"></a> [Launch proof](../../cmd/yoloctl/chat_participant_runtime.go#L171) — `verifiedLaunch`, `participantRuntime`; `TestVerifiedLaunchIsIndependentOfTheReportRead` in chat_attach_exact_test.go.
2. <a id="source-2"></a> [Chat runtime](../../internal/chatui/runtime.go#L49) — `LaunchIdentity`, `agents`; onyou_terminal_test.go.
3. <a id="source-3"></a> [Terminal rows](../../internal/chatui/onyou.go#L221) — `terminalRows`, `terminalKey`; `requestExactAttach`, `exactAttachResolved` in overlay.go (L994).
4. <a id="source-4"></a> [Tab request](../../internal/termio/tabrequest.go#L50) — `ChatGeneration`, `ChatHolder`, `ValidateChat`, `ChatAttachArgs`; `chatAttacher` in chat_view.go; `TestTabRequestCarriesTheExactSession`.
5. <a id="source-5"></a> [Guard](../../cmd/yoloctl/chat_attach.go#L176) — `validateChatAttachSession`, `resolveChatSessionBox`, `chatAttachExpected`, `errChatSessionChanged`; `TestChatAttachSessionMustBeTheObservedRun`.
6. <a id="source-6"></a> [Direct dial](../../cmd/yoloctl/agentbox.go#L230) — the exact branch of `box attach`; `attachToSession` and `withExpectedHolder` in session_client.go (L111); `TestExactChatAttachNeverStartsASession`, `TestExactChatAttachCheckpointAndErrors`.
7. <a id="source-7"></a> [Admission](../../internal/session/holder_view.go#L255) — `admitView`; holder identity at marker write in holder.go (L269).
8. <a id="source-8"></a> [Relay](../../internal/session/view.go#L109) — `RelayExpect`, `expectSubscription`, `subscription.Expect`, `AttachIO.Expect`; expect_test.go.
9. <a id="source-9"></a> [Preview host](../../cmd/yoloctl/chat_peek.go#L50) — `chatPeeker`, `peekPump`, `runChatPeek`, `peekLoop`; chat_peek_test.go.
10. <a id="source-10"></a> [Preview view](../../internal/chatui/peek.go#L41) — `syncPeek`, `peekFrame`, `peekView`; peek_test.go.
