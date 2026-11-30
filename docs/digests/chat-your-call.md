# Chat Your call view

Verification: `fba88ccbf70801091a84e0bc54fccd75dc095cb6` and accompanying changes; the label on `8ac254f240477b9ef7d19428081bcd3b18e5ba18` and accompanying changes; the list and detail on `bace9ec6bf3d8a2031dd045ad6a77d239dc270f8` and accompanying changes; kept scan, prepared-reply clicks and the no-action footer re-read at `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes.

[FACT] The view lists the boxes (also [outside the room](chat-your-call-outside.md))
and questions waiting on the local account
(boxes first, each group oldest first) across the loaded history of every
channel with confirmed membership (or the legacy single channel), both lists
of each (the shown and the live one behind a history window). A question is a
confirmed message from another authenticated account (an empty account never
counts) whose text is a quick-reply question with an explicit `@name`
anywhere, as For me counts them (in code and quotes), that the shared
name resolver binds uniquely to the local account. `@all` and `@here` mention
no one; an unbound or conflicting name or an FYI without choices makes no row. Its label is "Your
call", as in the code; the ID `on-you`, `/waiting` and `OpenView` stay for
later references. [1](#source-1) [4](#source-4)

[FACT] One View collects the questions once and shares them among the
header, list and footer, and keeps them while only pointer motion or
screen frames follow; waits are read at each request, and any other
Update, opening or closing collects afresh. Drawing must not change what
the collection reads.
[1](#source-1) [7](#source-7)

[FACT] A row leaves the list when this account's confirmed reply to it is
loaded in the same channel (either list, either order), when a confirmed
delivery of a reply to it arrives (a receipt alone suffices; pending,
rejected and uncertain sends keep it), on Dismiss, or with the channel. An
answer is remembered as it enters loaded history, open view or not, while
the question stays loaded. Dismiss
sends nothing and is remembered on this computer per person and room
([remembered Dismiss](chat-your-call-dismiss.md)). [1](#source-1) [2](#source-2) [4](#source-4)

[FACT] `/waiting` (as the whole draft) and a last row `Your call (N)` in the
Ctrl+G picker open it over the current channel, whose position, selection,
focus, filter and draft stay as they were (its layout is kept); arrivals under it stay unread until that channel is shown
again. Channel navigation leaves it. While it is open it takes every key
and paste and draws no side panel, channel strip or composer: the footer
names its keys, and Ctrl+P changes the panel setting with a notice saying
whether the panel shows when the view closes. The top band shows the
view's name and count. [1](#source-1) [3](#source-3) [4](#source-4)

[FACT] From 100 columns a 36-column list and the selected request sit side
by side; below that the list is shown alone, and Enter or a click
opens the selected request at full width under "‹ All requests (N)". Esc or
that link returns to the list on the same request, withdrawing a draft
conflict's offer (the link also lets go of a reply prepared here, which
stays in its channel); during Act here Esc goes to the agent and the link ends
Act here. Selecting or opening never moves the list. Under BOXES and QUESTIONS headings a box takes one row, a question two, each with its age (`now`,
`7m`, `3h`, `2d`); a name over 12 cells is cut in its middle. The
detail wraps its header and shows a question's whole cleaned text without a leading
mention of this account, its question, the answers as buttons and
the other actions as links; a box shows its wait, "reported at" its report's
time, its screen and its actions. The wheel scrolls the pane under the
pointer; a key that moves the focus brings it
back into view. A click acts on release over the same action: a list row
selects (opens below the split), also beside a prepared reply, leaving Act
here only then; no text is selected. Enter in the list alone only opens; Esc discards a reply prepared
here first. When the selected request leaves the list, the one at its
place (or before it) is selected with no action focused (the footer offers ←→, not Enter run),
also once opened; below the split the list returns. Narrowing while
acting, with a prepared reply or a draft conflict keeps the request open.
Channels whose older history is not loaded or evicted are named at the
list's end. [5](#source-5) [6](#source-6)

[FACT] A choice prepares the reply in the question's channel without showing
it, with the quick-reply rules (literal, Enter inert). Typing, a paste or
Tab then shows that channel with the text, Esc discards, and Enter does
nothing. A channel that already has a draft or another reply keeps it: the
row offers Open existing draft (shown with Enter held) or Back. Membership
is checked again before each step; a channel left meanwhile is never
joined. Selecting another row, or the row's disappearing, withdraws the
view's pending action; the prepared reply stays, inert, in its channel. [1](#source-1) [4](#source-4)

## Sources

1. <a id="source-1"></a> [Your call](../../internal/chatui/yourcall.go#L178) — `yourCallRows`, `yourCallQuestions` and `yourCallFrame` (shared within `View`, view.go; `yourCallKept`, `yourCallInert`), `mentionsMe` (L139), `observeAnswer`, `yourCallSelected`, `openExistingDraft`, `yourCallPaste`, `yourCallPress`/`yourCallRelease`, `yourCallHints`, `openYourCall`, `yourCallKey` (Ctrl+P), `runYourCall`, `prepareFromYourCall`, `OpenView`.
2. <a id="source-2"></a> [Receipt close](../../internal/chatui/model.go#L1847) — `delivery`; `observeAnswer` hooks in `append`, `incoming`, `prependLive` and page merges; `PasteMsg`/`PasteStartMsg` routing; hidden-arrival unread.
3. <a id="source-3"></a> [Entry points](../../internal/chatui/overlay.go#L281) — `overlayActivate`, `channelPickerRows`; `/waiting` in `slashCommand` and suggest.go; drawing in `View` and `topBar` (view.go); clicks and wheel in mouse.go.
4. <a id="source-4"></a> [Regressions](../../internal/chatui/yourcall_test.go#L1) — channels and order, non-personal messages, alias conflict across lists, witnessed and receipt answers, Dismiss, prepared replies, existing drafts, Open message and picker, empty and narrow.
5. <a id="source-5"></a> [List and detail](../../internal/chatui/yourcall_layout.go#L131) — `yourCallBody`, `yourCallSettle`, `yourCallList`, `yourCallDetail`, `flowParts`, `shownContext`, `requestAge`, `yourCallAt`, `yourCallWheel`; `openYourCallRequest` and `yourCallBackToList` in yourcall.go; the body in `View` (view.go) and the wheel and clicks in mouse.go.
6. <a id="source-6"></a> [Layout regressions](../../internal/chatui/yourcall_layout_test.go#L1) — the split, a still list, the channel kept, no composer, the key and mouse tables, the wheel, a selected request leaving, narrowing while busy, the whole clean text, ages, long names, Ctrl+P and the size matrix.
7. <a id="source-7"></a> [Frame regressions](../../internal/chatui/yourcall_frame_test.go#L1) — `TestYourCallSharedScanDrawsTheSame` (random events, with and without sharing), `TestYourCallSharedScanEndsWithItsView`; yourcall_click_test.go.
