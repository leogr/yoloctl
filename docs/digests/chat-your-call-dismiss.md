# Your call: remembered Dismiss

Verification: `98deb416420b41fd2ff7fae675406c9cf674c7bd` and accompanying changes.

[FACT] A Dismiss in Your call sends nothing and is remembered on this
computer, in one file per chat room at
`<config root>/chat/dismissed/<room>.json` (`layout.ChatDismissedPath`, which
accepts only a native room identity). Each entry is the account that
dismissed, the channel and the server message ID, so another person on the
same room, or a recreated room with a new identity, starts with nothing
dismissed. Nothing is removed from the file. [1](#source-1) [2](#source-2)

[FACT] The chat reads the list for its room and account when it starts, and
again when a reconnect names another room or account (the view's list is
then replaced). A write takes an exclusive lock on a sibling `.lock` file,
reads the file, adds the entry once and replaces the file atomically
(owner-only), so two windows never lose each other's dismissals; its answer
is the whole list, so another window's earlier dismissals hide in this one
too. The file and the lock are opened without following a link; a link, a
file of another room, another version or unknown fields is refused, never
read as an empty list. The reading and writing run off the view's loop.
[1](#source-1) [3](#source-3)

[FACT] A write that fails leaves the request hidden for this run and says
"Dismissed here; not remembered:" with the reason. A list that cannot be
read at start says "Earlier dismissals are not remembered:" once, when Your
call opens. Without a host store, Dismiss lasts for the run. [4](#source-4)
[5](#source-5)

## Sources

1. <a id="source-1"></a> [Store](../../cmd/yoloctl/chat_dismissed.go#L31) — `chatYourCall`, `reloadChatDismissed`, `loadChatDismissed`, `addChatDismissed`, `readChatDismissed`, `lockChatDismissed`; wired in `runChatView` and `reconnect` (chat_view.go).
2. <a id="source-2"></a> [Path](../../internal/layout/layout.go#L191) — `ChatDismissedPath`.
3. <a id="source-3"></a> [Store regressions](../../cmd/yoloctl/chat_dismissed_test.go#L1) — restart, per account and room, two windows, concurrent writes, a link, another room, unknown fields, an unwritable directory.
4. <a id="source-4"></a> [View](../../internal/chatui/onyou.go#L31) — `YourCallOptions`, `DismissSavedMsg`, `DismissedLoadedMsg`, `seedDismissed`, `onYouRemembered`, `openOnYou`, `runOnYou` (Dismiss).
5. <a id="source-5"></a> [View regressions](../../internal/chatui/onyou_layout_test.go#L972) — `TestYourCallRemembersDismiss`.
