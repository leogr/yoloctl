# Chat jumps to messages

Verification: `0398f1f6638de276139c93675958ecade7782073` and accompanying changes; edge-page row carry re-read at `cf438cae7e03d2ab30246241b487dfb4dfba0a23` and accompanying changes. Missing-message status re-read at `01e0ad3e5c7020b0a153eaf1948795ce19925441` and accompanying changes. The continuous live range was checked at `1e70704ce` and accompanying changes. Ordinary edge paging verified on `ef57db875d05d2ce3c782e230946cad7d4497bc5` and accompanying changes.

[FACT] A click on a message reference or a reply label goes to that message
in its channel and selects it (top of the view, message focus, follow off),
clearing a filter that hides it. It looks in the list the channel shows, the
live list behind a window (which ends), then either list of the other open
channels (selected as a person does, a join carrying the target). Only then
does it use the [exact search](chat-references.md) of the joined channels.
[1](#source-1)

[FACT] A search hit requests one page (`AROUND msgid=… 50`) in that channel.
The stream collects its rows by batch tag and emits one `history-window` event
at batch close; interleaved live rows keep their path, and page rows convert
like live ones. The jump completes only with a page holding the exact ID;
anything else, or Esc meanwhile, leaves the source view and back list as
they were, and Alt+End or a send cancels it. A fetch shows "Opening that message…" or "Going
back…"; another unloaded click says "Still opening the previous message";
absence reads “Message not found in your joined channels.” There is no quote panel. [2](#source-2) [6](#source-6)

[FACT] A page that meets the live list at its first row, with older rows that
fit the per-view bounds, goes in front of it. Otherwise it becomes the
channel's window and the live list is set aside, off its tail, so arrivals
count as unread. Each list owns its messages, selection, reading position,
highlight, older-page cursor and layout; the channel keeps draft, reply,
unread, members, filter and topic. Live messages, receipts (also a
disconnect's uncertain outcome) and live notices go to the live list.
Ordinary scroll and reference opens use one history window. The whole-view
trim counts ordered rows and rejected sends from both lists against the
greater of 1024 and the configured per-list count. It trims hidden channels
first and applies before the first scroll request leaves the window.
[3](#source-3) [5](#source-5)

[FACT] A window's bottom is not the live tail: it keeps unread and asks for
one `AFTER` page; its top asks for `BEFORE`. A reply applies only for the
pending request ID; its rows (which exclude the anchor) are used minus held
ones. An empty `BEFORE` marks the window's start. An empty `AFTER` ends
that edge until a live arrival. A live arrival while the request was pending
also keeps the edge open. A lost anchor leaves the reader in place and names
Jump to latest when another live cursor is held, otherwise Reopen Chat.
An oversized page keeps the contiguous part nearest its requested edge.
New rows trim the opposite edge. The anchor stays if it fits, or moves
to the nearest new row; a pending read from an evicted edge is void. A
replaced, closed or merged window releases the rendered bodies and table rows
neither list then holds; opened rows carry between a message's live and
history copies, also when an edge page first brings the history copy in. After a newer page, and when
scrolling down, the window merges when it can, else switches to the live list
once the top row is in the run both share, in place. Jump to latest, sending
and Esc back end it; a channel switch keeps it; a reconnect drops its pending
page; a left or deleted channel stops its paging. Sending a draft also reads the
channel, but only while its latest messages are on screen: not behind another
channel or Your call, when a prepared image sends the draft later.
[3](#source-3) [6](#source-6)

[FACT] Each jump records the view it left: channel, filter, focus, position
and selection by message key and ID, and whether it was a window. Esc cancels
a fetch, then clears a text highlight (in message focus only when Back is
available), then goes back one entry, then does its earlier steps. Going back
restores the filter, then position, selection and focus; for a replaced window
it fetches the page around its anchor, and the entry stays until that page
applies. The back list is dropped when the visible channel is at its latest
by any means, on a manual channel choice and on a reconnect. [4](#source-4)

[FACT] Regressions drive `Update` with recorded history requests: jumps and
back (tail, scrolled, filtered), chains, the old-message case, per-list state,
held targets, the dropped back list, fetch lines, cancels and failed returns,
channel events, full and whole-view bounds, sliding, merging and switching,
a hole after a gap, edge pages and failures, notices and receipts behind a
window. Stream tests cover page shapes and failures; a pinned-server test
checks that `AFTER` and `BEFORE` exclude their anchor. [7](#source-7)

## Sources

1. <a id="source-1"></a> [Click search](../../internal/chatui/mouse.go#L601-L676) — `showMessage`, `selectHeld`, `selectLoaded`, `channelHolding`; channels.go `showJoined` and `joinSwitch.back` (L658–L676).
2. <a id="source-2"></a> [Jump fetch](../../internal/chatui/reference_lookup.go#L22-L284) — `referenceLookup`, `lookupReference`, `nextReference`, `referenceResult`, `requestPage`, `windowPage`, `openPage`; the cancels in model.go `jumpToLatest` and `sendDraft`, staging.go `sendStaged`.
3. <a id="source-3"></a> [Window](../../internal/chatui/window.go#L25-L728) — `window`, `onLive`, `lists`, `holds`, `showWindow`, `endWindow`, `liveJoin`, `mergeable`, `mergeWindow`, `switchAtShared`, `scrollDown`, `windowEdge`, `edgePage`, `windowEvictOne`, `seedHistoryWindow`, `release`, `closeWindow`, `heldBeside`, `carryRows`; `showsList` in model.go `evict`; `moveScroll` in render.go L316; `addPresence` and `presenceRows` in presence.go L152–L292; live routing, the disconnect outcome and `scrollUp` in model.go.
4. <a id="source-4"></a> [Back list](../../internal/chatui/back.go#L13-L200) — `backEntry`, `snapshot`, `pushBack`, `dropBack`, `goBack`, `restore`; Esc in model.go `escape` (L1666–L1694) and message focus (L1725–L1772); the drop at the latest in `Update` (L878–L882); `chooseChannel` in channels.go L300.
5. <a id="source-5"></a> [Lists](../../internal/chatui/channels.go#L18-L116) — `messageList` embedded in `channelView`; `trimAggregate` and `trimOne` L941–L1007.
6. <a id="source-6"></a> [Window pages](../../internal/chatstream/channel_history.go#L35-L339) — `requestHistory`, `wireRequest`, `failHistory`, `finishHistory`, `historyRecord` (a lost edge anchor fails); batch collection in channels_client.go L206-L210; cmd/yoloctl/chat_view.go `history-window` (L1299) and `chatViewMessage` (L1365).
7. <a id="source-7"></a> [Regressions](../../internal/chatui/window_test.go#L1) — chatui window_test.go and reference_lookup_test.go; chatstream channel_window_test.go and `TestRealAIRCWindowPages`; cmd/yoloctl chat_view_test.go `TestWindowPageRequestAndConversion`.
