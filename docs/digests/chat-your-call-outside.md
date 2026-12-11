# Your call: boxes outside the chat

Verification: `96d66d644889b56e7aa7a1921696679677f5692e` and accompanying changes (S3 r3); tab reuse re-read at `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes.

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
another launch clears it; a failed read greys every box row, and so does a
reply whose engine could not list the boxes (their runtime unavailable). Opening Your
call writes nothing: no ID, enrolment or declaration. [1](#source-1)
[2](#source-2) [5](#source-5)

[FACT] Every inventory read is pinned to the room's disk: when the space's
name now resolves to another disk the read fails, so no box of it is listed
or shown. Each read names the chat session (room, disk, account, generation)
it was made for, and the view drops one, success or failure, that arrives
after a reconnect to another session; a catalog the view accepts (a box
joined or left) makes its generation the current one, and after a reconnect
to another room that room's catalogs count from its own start. [3](#source-3) [7](#source-7)

[FACT] Its screen, Act here and Full session name that exact session with
no member lookup: `box attach NAME --space S --chat-disk-id D
[--chat-declaration-id ID] --chat-generation G --chat-holder H` (hidden
flags; `termio.TabRequest.ValidateExactSession`). Full session first reads
that box alone again (`box.inventory` with its name), from the disk its row
was read from, and opens only when it is the same disk, ID, generation and
holder; a read that fails says "Could not check NAME:" with the reason [7](#source-7).
Under the native lock the attach requires the controller's disk, the
declaration ID when given, and the session check by name, generation and
holder; anything else is "This session changed. Select its current wait."
and nothing opens or receives a key. An invalid or partial guard, or one
mixed with a membership or start consent, is refused at the CLI and in the
tab request; the CLI also refuses an explicitly empty ID flag, while on the
tab wire an empty declaration ID is no ID (the field is omitted). The
recipe form (generation and holder alone) is unchanged. A TUI tab is reused
only when it shows the same view (the same space, box and every flag value,
the guards included; see [pane requests](tui-pane-requests.md)) and is never
kept in a saved layout.
[3](#source-3) [4](#source-4) [6](#source-6)

[FACT] A member that leaves the room while the person acts on it ends Act
here with no key sent; the hold says "left the chat; pick its not-in-chat
row" whether the roster or the next read says so first. The selection then
moves to the next row, as for any vacated row; that row is never focused
and receives no key. [2](#source-2)

## Sources

1. <a id="source-1"></a> [Outside boxes](../../cmd/yoloctl/chat_participant_runtime.go#L52) — `chatOutsideRuntime`, `outsideLaunch` (`provenLaunch` in chat_attach.go).
2. <a id="source-2"></a> [Rows](../../internal/chatui/yourcall.go#L342) — `terminalRows`, `terminalKey`; `mergeRuntime` in runtime.go; `requestOutsideAttach`, `exactAttachResolved`, `attachName` in overlay.go; `peekRuntime`, `peekName`, `leftTheRoom` in peek.go; `AgentsMsg.Session` and `agents` in model.go and runtime.go; `CatalogMsg.Session` in `catalog` (channels.go) and the room's catalog generation in `setYourCall`; "not in chat" in yourcall_layout.go.
3. <a id="source-3"></a> [Host](../../cmd/yoloctl/chat_view.go#L660) — `readInventory`, `readBox`, `inventoryUnavailable` (`plansUnavailable` in plan_share.go), `loadAgents`, `chatSessionKey`, `resolveOutsideBox`, `chatAttacher`; `chatPeekAttach` in chat_peek.go and its use in chat_live.go.
4. <a id="source-4"></a> [Admission](../../cmd/yoloctl/chat_attach.go#L308-L341) — `chatAttachOutside`, `validateChatAttachOutside`; `ValidateExactSession` and `ExactSessionArgs` in internal/termio/tabrequest.go; `handleTabRequest` (internal/tui/tab_requests.go) and the view key flags (views.go).
5. <a id="source-5"></a> [View regressions](../../internal/chatui/yourcall_layout_test.go#L1157) — outside rows, a replacement, the evidence, leaving while acting (both orders), a failed lookup, the order at equal times; archyFable's: only a report with a proven session lists a box, an answer for another box, a new session forgets them.
6. <a id="source-6"></a> [Host regressions](../../cmd/yoloctl/chat_outside_test.go#L1) — which boxes, the disk pin, an engine failure, an earlier session's read, a catalog accepted after a box joined and after a reconnect to a replacement room (archyAstra's), a reconnect's first read (archyFable's), the one-box Full session read, the one-box view, the attacher form, the flags, admission (also through the command's own validation); `TestExactSessionRequest` (termio tabrequest_test.go) and `TestChatTabRequestForABoxOutsideTheRoom` (tui tab_requests_test.go).
7. <a id="source-7"></a> [Inventory view](../../cmd/yoloctl/controller_views.go#L320-L356) — `runControllerView` `box.inventory`: one named box (`ResolveOneView`) or the whole space (`ResolveSpaceSummary`).
