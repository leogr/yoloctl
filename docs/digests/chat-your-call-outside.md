# Your call: boxes outside the chat

Verification: `66f269abffe81f7a8622b5b28684b6ec76de2fe9` and accompanying changes.

[FACT] Your call also lists every agent box of the space that is not a
trusted, non-revoked member of the room (a box that left keeps its
declaration ID, one that never joined or a fresh `box copy` has none) when
its own reports, never activity, say it waits for permission, input or a
dialog on a launch the inventory proves. Its list entry has a second row,
"not in chat", and its detail header says so too. Each
box is its own row, also two on one account, keyed by the space's disk, its
name, its declaration ID, generation and holder, so another launch under the
name is another row. At equal times members come first, by account, then
these boxes by name. Its evidence ages as a member's: a missed report on
the same launch keeps the wait and its read time; a working report or
another launch clears it; a failed read greys every box row. Opening Your
call writes nothing: no ID, enrolment or declaration. [1](#source-1)
[2](#source-2) [5](#source-5)

[FACT] Every inventory read is pinned to the room's disk: when the space's
name now resolves to another disk the read fails, so no box of it is listed
or shown. [3](#source-3)

[FACT] Its screen, Act here and Full session name that exact session with
no member lookup: `box attach NAME --space S --chat-disk-id D
[--chat-declaration-id ID] --chat-generation G --chat-holder H` (hidden
flags; `termio.TabRequest.ValidateExactSession`). Full session first reads
the box again and opens only when it is the same disk, ID, generation and
holder. Under the native lock the attach requires the controller's disk,
the declaration ID when given, and the session check by name, generation
and holder; anything else is "This session changed. Select its current
wait." and nothing opens or receives a key. An empty, invalid or partial
guard, or one mixed with a membership or start consent, is refused at the
CLI and in the tab request; the recipe form (generation and holder alone)
is unchanged. A TUI tab is reused only for the identical argv and is never
kept in a saved layout. [3](#source-3) [4](#source-4) [6](#source-6)

[FACT] A member that leaves the room while the person acts on it ends Act
here; the hold says "left the chat; pick its not-in-chat row", and nothing
switches to that row by itself. [2](#source-2)

## Sources

1. <a id="source-1"></a> [Outside boxes](../../cmd/yoloctl/chat_participant_runtime.go#L52) — `chatOutsideRuntime`, `outsideLaunch` (`provenLaunch` in chat_attach.go).
2. <a id="source-2"></a> [Rows](../../internal/chatui/onyou.go#L275) — `terminalRows`, `terminalKey`; `mergeRuntime` in runtime.go; `requestOutsideAttach` in overlay.go; `peekRuntime`, `peekName`, `leftTheRoom` in peek.go; "not in chat" in onyou_layout.go.
3. <a id="source-3"></a> [Host](../../cmd/yoloctl/chat_view.go#L531) — `readInventory`, `resolveOutsideBox`, `chatAttacher`; `chatPeekAttach` in chat_peek.go and its use in chat_live.go.
4. <a id="source-4"></a> [Admission](../../cmd/yoloctl/chat_attach.go#L253) — `chatAttachOutside`, `validateChatAttachOutside`; `ValidateExactSession` and `ExactSessionArgs` in internal/termio/tabrequest.go; `handleTabRequest` (internal/tui/tab_requests.go) and the view key flags (views.go).
5. <a id="source-5"></a> [View regressions](../../internal/chatui/onyou_layout_test.go#L1172) — outside rows, a replacement, the evidence, leaving while acting, the order at equal times.
6. <a id="source-6"></a> [Host regressions](../../cmd/yoloctl/chat_outside_test.go#L1) — which boxes, the disk pin, the attacher form, the flags, admission; `TestExactSessionRequest` (termio) and `TestChatTabRequestForABoxOutsideTheRoom` (tui).
