# Your call: remembered Dismiss

Verification: `98deb416420b41fd2ff7fae675406c9cf674c7bd` and accompanying changes.

[FACT] A Dismiss in Your call sends nothing and is remembered on this
computer, in one file per chat room at
`<config root>/chat/dismissed/<room>.json` (`layout.ChatDismissedPath`, which
accepts only a native room identity). Each entry is the account that
dismissed, the channel and the server message ID, so another person on the
same room, or a recreated room with a new identity, starts with nothing
dismissed. Nothing is removed from the file. [1](#source-1) [2](#source-2)

[FACT] The chat reads the list for its room and account when it starts. Each
list and its Dismiss are bound to that room and account (a scope): a click
on a request shown before a reconnect is written for the room and person
it was shown for, and a write's answer for another scope is not applied. A
reconnect sends the new authenticated account and that room and account's
list in one session message, so mentions and dismissals change together;
another scope starts from its own list alone, empty when it cannot be read.
After a change of room, questions loaded under the earlier room leave Your
call (they stay in their channel); the same room under another account keeps
them. [1](#source-1) [4](#source-4)

[FACT] A write takes an exclusive lock on a sibling `.lock` file, reads the
file, adds the entry once and replaces the file atomically (owner-only), so
two windows never lose each other's dismissals; its answer is the whole
list, so another window's earlier dismissals hide in this one too. The file
must be one JSON document of this room and version with no unknown fields
and nothing after it, read without following a link; anything else is
refused, never read as an empty list, and left as it is. The write starts at
once, off the view's loop, and when the chat closes it waits for writes
still running, then names on stderr each write that failed (also one that
ended after the view closed); Ctrl+C or a two-minute fail-safe ends that
wait, and the fail-safe says the dismissal was not saved. [1](#source-1) [3](#source-3)

[FACT] A write that fails leaves the request hidden for this run and says
"Dismissed here; not remembered:" with the reason. A list that cannot be
read says "Earlier dismissals are not remembered:" once, when Your call
opens or, after a reconnect, at once. Without a host store, Dismiss lasts
for the run. [4](#source-4) [5](#source-5)

## Sources

1. <a id="source-1"></a> [Store](../../cmd/yoloctl/chat_dismissed.go#L36) — `chatYourCall`, `run`, `finishDismissWrites`, `loadChatDismissed`, `addChatDismissed`, `readChatDismissed`, `lockChatDismissed`; `runChatView`, `reconnect` and `sessionUpdate` in chat_view.go.
2. <a id="source-2"></a> [Path](../../internal/layout/layout.go#L191) — `ChatDismissedPath`.
3. <a id="source-3"></a> [Store regressions](../../cmd/yoloctl/chat_dismissed_test.go#L1) — restart, per account and room, two windows, concurrent writes, a link, another room, unknown fields, an unwritable directory; chat_dismissed_session_test.go: the shown scope, a late answer, an account switch, a failed load, one document, a write finishing on close, an earlier room's question, a failure after close.
4. <a id="source-4"></a> [View](../../internal/chatui/yourcall.go#L31) — `YourCallOptions`, `DismissSavedMsg`, `seedDismissed`, `yourCallRemembered`, `setYourCall`, `openYourCall`, `runYourCall` (Dismiss); `SessionMsg` in model.go.
5. <a id="source-5"></a> [View regressions](../../internal/chatui/yourcall_layout_test.go#L973) — `TestYourCallRemembersDismiss`, `TestYourCallSessionSwitchesTheAccount`, `TestYourCallEarlierRoomQuestionsLeave`.
