# Remembered unsent chat drafts

Verification: `973e24563088a3636d1ea51df8af5f0ce8702e0c` and accompanying changes.
Joined-channel storage checked with the P2 change based on `8041c3aa`.

[FACT] Native chat stores unsent drafts privately on this computer, one
`0600` file per room in the `0700` directory at
`<config root>/chat/drafts/<room>.json`. The host path uses the common config
root and room-identity validator. Entries are keyed by account and canonical
channel, plus the native identity for a non-default channel. Restoring a
channel keeps its draft. A new channel with the same name starts empty.
The protected default keeps its room-scoped key. Older name-only drafts in
other channels restore when the ledger records no deletion for that name.
On a different account or replacement room, the view clears the old
composers and restores the new scope's own drafts. Reconnecting to the same
scope keeps the current editors. On returning to a scope, pending local edits
and clears take precedence over the file until their writes finish.
[1](#source-1) [2](#source-2) [5](#source-5) [8](#source-8) [9](#source-9)

[FACT] A remembered draft includes the text, its reply target and literal
reply mode. Write a reply can therefore reopen on the original question and
send text such as `/help` as a reply when Enter is pressed. Opening never
sends the draft. The writer coalesces edits off the UI loop and strips
in-memory image placeholders. Clearing the composer or confirming its send
removes the entry. A submitted `/quit` clears its composer like the other
whole-draft commands, so the same update removes that channel's entry
before chat exits and drains; it sends nothing. An unsubmitted `/quit` stays
a draft. Removing the last draft removes the file when it holds no joined
channel preference.
The writer syncs the parent directory after removal.
[1](#source-1) [2](#source-2) [3](#source-3) [4](#source-4) [16](#source-16)

[FACT] The host removes a native chat pane at once and asks the child to exit
with `SIGUSR1`. The child cancels startup reads, including an unanswered
chat-server recreation prompt, or quits its open view and
drains accepted draft writes under the caller's context. The host retains
the PTY during the drain and can terminate an unresponsive child after two
minutes. The host closes the private startup socket on pane close, so the
child observes a close even if it arrived before signal registration. Normal TUI
quit also allows those panes to finish. A replacement chat in the same TUI and
space waits on its private view channel before loading drafts, and shows a
waiting message while the previous child drains. The TUI uses the parsed chat
route and its effective space, including when flags are repeated. Writes take
an exclusive sibling lock, refuse symlinks and decode a single strict JSON
document for the expected room before atomic replacement. Draft text stays
out of logs.
[1](#source-1) [3](#source-3) [6](#source-6) [7](#source-7) [10](#source-10) [11](#source-11) [12](#source-12) [13](#source-13) [14](#source-14) [15](#source-15)

[FACT] The same file holds joined IDs scoped to the disk and account.
Missing uses the room default. Known empty stays empty. The host writer queues
confirmed edits in order, merges them under the sibling lock and drains after
stream shutdown. Reconnect applies pending and failed edits without waiting
for the lock. A save failure appears in the open view. A later confirmed
change for the same channel supersedes it. First-use seeding preserves a
choice another view saved.
[1](#source-1) [7](#source-7) [17](#source-17) [18](#source-18)

## Sources

1. <a id="source-1"></a> [Draft store and writer](../../cmd/yoloctl/chat_drafts.go#L37-L408) — `chatCloseRequests`, `chatDraftWriter`, `chatDrafts`, `loadChatDrafts`, `setChatDraft` and `readChatDrafts`.
2. <a id="source-2"></a> [Draft model](../../internal/chatui/drafts.go#L10-L178) — `Draft`, `seedDrafts`, `setDrafts`, `restoreDraft`, `rememberedDraft` and `syncDrafts`.
3. <a id="source-3"></a> [Store and pane-close regressions](../../cmd/yoloctl/chat_drafts_test.go#L26-L385) — private permissions, metadata, scope, channel reuse, clearing, safe reads, writer, real tab close and reopen with the file locked, and `TestChatSubmittedQuitLeavesNoDraft` through the production writer.
4. <a id="source-4"></a> [View regressions](../../internal/chatui/drafts_test.go#L76-L342) — rendered reopen, clearing, channel separation, image stripping, scope switch, literal reply and `TestChatDraftSubmittedQuitIsConsumed`.
5. <a id="source-5"></a> [Draft path](../../internal/chatdrafts/path.go#L11-L20) — host-local config path, using `layout.ConfigRoot` and `layout.ValidateIdentity`.
6. <a id="source-6"></a> [PTY close](../../internal/tui/term/session.go#L606-L627) — normal native chat signal and fail-safe, selected by `startPane` in `internal/tui/tui.go`.
7. <a id="source-7"></a> [Chat view](../../cmd/yoloctl/chat_view.go#L35-L316) — `runChatView` waits for the host, observes the startup socket's EOF and stops the stream before draining edits with the caller's context.
8. <a id="source-8"></a> [Session update](../../cmd/yoloctl/chat_view.go#L602-L606) — `sessionUpdate` switches scope and carries the remembered drafts.
9. <a id="source-9"></a> [Return to a draft scope under lock](../../cmd/yoloctl/chat_draft_return_test.go#L15-L102) — `TestDraftReturnsBeforeItsWriteFinishes` covers a room or account switch while an edit or clear is pending.
10. <a id="source-10"></a> [In-process chat pane tracking](../../internal/tui/chat_panes.go#L9-L37) — tracks closing children from the same space.
11. <a id="source-11"></a> [Normal tab close and open regression](../../internal/tui/chat_panes_test.go#L19-L123) — the replacement uses the effective space; a different space and a still-open pane proceed independently; restored catalog chat starts.
12. <a id="source-12"></a> [Child startup](../../internal/tui/term/chat_start.go#L19-L43) — a new pane waits for closing children before receiving permission to start and keeps the socket until close or exit.
13. <a id="source-13"></a> [Host pane launch](../../internal/tui/tui.go#L947-L1021) — `startPaneWith` uses the parsed route and effective target for the draft drain.
14. <a id="source-14"></a> [Close during startup](../../cmd/yoloctl/chat_draft_start_test.go#L25-L169) — PTY regressions cover close before command entry, during the status read and at an unanswered recreation prompt.
15. <a id="source-15"></a> [Chat repair prompt](../../cmd/yoloctl/recreate_offer.go#L150-L180) — `promptRecreate` cancels a chat-server prompt's terminal read, and joins cancellation before releasing the reader.
16. <a id="source-16"></a> [Submitted quit](../../internal/chatui/model.go#L2313-L2317) — `slashCommand` clears the composer before `tea.Quit`; `syncDrafts` runs later in the same `Update`. Verified on `591ea6089` and accompanying changes.
17. <a id="source-17"></a> [Joined preferences](../../cmd/yoloctl/chat_joined.go#L12-L132) — scoped queue, pending and failed edits, and per-channel merge.
18. <a id="source-18"></a> [Joined preferences tests](../../cmd/yoloctl/chat_joined_test.go#L25) — scope, drafts, concurrent writes, held-lock and failed-write reconnects, and a later explicit JOIN.
