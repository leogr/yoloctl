# Chat back and forward

Verification: `5776f3de089a8ddb65368b367e7a7c05cf085508` and accompanying changes; the panel on the left re-read at `24f04843b394d1a07f00780c44ad08f8292f0773` and accompanying changes. Missing-message status re-read at `01e0ad3e5c7020b0a153eaf1948795ce19925441` and accompanying changes.

[FACT] Going back from a jump keeps the place it leaves as a forward entry,
the same record as a back entry. Forward goes to the newest one and keeps the
place it leaves as a back entry. A move applies only when its place is shown:
one that must fetch a page changes neither list until that page applies, and a
failed or cancelled fetch keeps the entry. Forward to a place the chat no
longer holds fetches it by its saved message ID; a page without that message
drops the entry with the usual “Message not found in your joined channels.” notice. A back
or forward move cancels a jump still being fetched or waiting for its
channel's join, so its late page or join confirmation cannot take the reader
away; the join and its membership go on. [1](#source-1) [2](#source-2)

[FACT] A jump that shows its target drops the forward entries. Being at the
latest messages drops only the back list, as before, so the way forward
survives a return to the latest messages and new arrivals there. Jump to
latest, a channel chosen by hand, a reconnect and a new session drop both.
[1](#source-1)

[FACT] Chips appear only while their list has an entry: "‹ back to where you
were" on the header of the message a jump landed on, "› again" after the
clicked link token (named by which of the message's references to that
message it is, counted in its logical lines, so wrapping, an earlier
reference turning into a preview and a drawing finishing above never change
it), also after a fetched jump (or on its message's header when that row is full; a header
carrying both shortens them to "‹ back" and "›"), and "‹" just before Jump to
latest. Each needs a free cell beside it and never covers text. A click,
Esc / Ctrl+[ (back; Ctrl+[ is read as Esc for every Esc path) and the mouse's
side buttons do the same. There is no forward key: Ctrl+] means back in Your
call. The chips' hover hints name the ways. [3](#source-3) [4](#source-4)

[FACT] Regressions cover the trip from the latest messages and back with a
new arrival, a new path, cancelled and failed jumps, forward fetch failure and
a missing target, the drops, keys and side buttons (Ctrl+] does not move), chips, hover, the
narrow header with both chips, a real mouse click on a reply link (fails
without the recorded link), the second of two links to one message through
a resize, a wrapped link after widening, two bare references on successive
lines or one space apart, an earlier reference loading its preview and an
earlier drawing finishing, a fetched jump, a pending page and a
pending join superseded by forward, and Ctrl+[
closing a panel and leaving the side panel's keyboard focus (Ctrl+G) as Esc
does.
[5](#source-5)

## Sources

1. <a id="source-1"></a> [History lists](../../internal/chatui/back.go#L39-L182) — `pushBack`, `dropBack`, `dropHistory`, `goBack`, `goForward`, `cancelJump`, `move`; callers of `dropHistory` in channels.go `chooseChannel` and model.go (`SessionMsg`, `connection`, `jumpToLatest`); `dropBack` at the latest in model.go `Update`.
2. <a id="source-2"></a> [Fetched moves](../../internal/chatui/reference_lookup.go#L215-L276) — `openPage` with `referenceLookup.back` and `forward`.
3. <a id="source-3"></a> [Chips](../../internal/chatui/nav.go#L37-L214) — `navPlan`, `linkToken`, `linkTokenAt`, `linkEnd`, `navRuns` (chip targets in screen columns, after the panel at `transcriptX`; a header's fit counts an operator's blue `⊡` under the pointer, `hoverMarkWidth` in pins.go), `navBackChip`; view.go `composerDivider` ‹ before the jump; hover.go `hitNav` hint.
4. <a id="source-4"></a> [Keys and buttons](../../internal/chatui/model.go#L1380) — `key` reads Ctrl+[ as Esc first; mouse.go side buttons (L197) and `hitNav` clicks; overlay.go help rows.
5. <a id="source-5"></a> [Regressions](../../internal/chatui/nav_test.go#L1) — chatui nav_test.go.
