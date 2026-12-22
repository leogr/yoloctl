# Chat Your call view

Verification: `fba88ccbf70801091a84e0bc54fccd75dc095cb6` and accompanying changes; the label on `8ac254f240477b9ef7d19428081bcd3b18e5ba18` and accompanying changes; the list and detail on `bace9ec6bf3d8a2031dd045ad6a77d239dc270f8` and accompanying changes; kept scan and the no-action footer re-read at `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60`; reply actions re-read at `cbd356bff3994348af6b36b96c160a856aefba16` and accompanying changes. Detail Markdown was re-read at `0b134d673abc0919a49a371d2a293d261ec21198` and accompanying changes. Answered choices were checked at `6261e476b92c80c7e0adcefc968cb58925750dd5` and accompanying changes. The thread detail on `160383aaa21a85011a6cfd65433659b1c24b4096` and accompanying changes. Independent outcomes and the final question were checked at `e1a17226ff4f92ed9f763d15d89321e6ee78cc3d` and accompanying changes. Replay and question coverage were checked at `1e70704ce` and accompanying changes. Coverage across the history window and live list verified on `ef57db875d05d2ce3c782e230946cad7d4497bc5` and accompanying changes.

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

[FACT] A question stays listed after this account's confirmed reply, in
resolution, and leaves the list when an allowed outcome names it or with
the channel. One message can close earlier questions and add a final
question independently. Its stages, Close, and Status not known are in
[closing a question](chat-your-call-closing.md). [1](#source-1) [2](#source-2) [4](#source-4)

[FACT] `/waiting` (as the whole draft) and the side panel's `⏳ Your call` row
(its open count, `N?` while some are only not known; its hover hint has
the full counts) open it in the message area over the current channel, whose position, selection,
focus, filter and draft stay as they were (its layout is kept); arrivals under it stay unread until that channel is shown
again. Channel navigation, or a channel row of the panel, leaves it. While it is open it takes every key
and paste and draws no channel strip or composer; the panel stays beside it
with the row selected, and the top bar keeps the channel. The footer
names its keys. From 80 columns Ctrl+P shows or hides the panel at once;
narrower it changes the setting with a notice saying
whether the panel shows when the view closes. [1](#source-1) [3](#source-3) [4](#source-4)

[FACT] From 100 columns of screen and 91 of message area, a 36-column list and the selected request sit side
by side; below that the list is shown alone, and Enter or a click
opens the selected request at full width under "‹ All requests (N)". Esc or
that link returns to the list on the same request and withdraws a draft
conflict's offer. During Act here Esc goes to the agent and the link ends
Act here. Selecting or opening never moves the list. Under BOXES and QUESTIONS headings a box takes one row, a question two, each with its age (`now`,
`7m`, `3h`, `2d`); a name over 12 cells is cut in its middle. The
detail wraps its header and renders the question's Markdown context with
the transcript renderer, omitting a leading mention of this account. Command
cards are decided on the original fence and placed in the trimmed context. The
full prompt wraps to the detail pane width in both open and In resolution
requests. Then comes the question's thread: each loaded message in either
list of its channel whose reply chain reaches the question, oldest first,
with its transcript header and body, once even when both lists hold it; a
reply to a reply names its parent from either list. A reply's own question
wraps its full prompt and answers as text. A reply not sent or uncertain keeps
its reason line. A chain that stops at a message not
loaded is left out. A question in a paged-back window
that does not join the live list gets one line, "Earlier replies are not
loaded in #channel", before the live list's replies. The thread's links,
authors and command cards do nothing there, as in the context. The answer
buttons and `Write a reply` follow the thread. [10](#source-10) [11](#source-11) A wrapped label fills the button
width on each row and following buttons start on a fresh row. `Open message` and
`Dismiss` are links. A box shows its wait,
its report time under "reported at", its screen and its actions. The frame
shows the whole screen when it fits. It labels a screen that takes typing `LIVE`.
A read-only screen carries no mode label. Wheel over the frame moves its screen window
in both modes. Elsewhere the wheel scrolls the list or detail
under the pointer. A focus move by key brings the action into view.
A click acts on release over the same action. A list row selects or opens below
the split and leaves Act here. Enter in the list opens the request.
When the selected request leaves the list, the one at its
place (or before it) is selected with no action focused (the footer offers ←→, not Enter run),
also once opened. Below the split the list returns. An answered question
stays listed, in resolution, so its detail stays. Narrowing while acting,
during a draft conflict or with an answered detail keeps it open.
Channels whose older history is not loaded or evicted are named at the
list's end. A gap or loss of membership makes outstanding pages stale.
An older page leaves question status unknown across that gap. A completed
startup replay can resolve it through ordered overlap.
A newer-message scan can establish continuity by reaching the live range
beyond the gap. [5](#source-5) [6](#source-6) [9](#source-9) [12](#source-12)

[FACT] An answer button sends its label as a literal reply to the question
and keeps Your call open. The draft stays untouched. The question stays in its history window while
delivery is pending, rejected or uncertain. Confirmation moves it from the
open requests and count to In resolution, where it stays listed; selected, its
detail switches once to the answered actions with none focused. Its answer
buttons are inert with a matching choice highlighted.
Enter and click act only on reply buttons in the latest frame. A double-click
cannot send another answer or close another question on a redraw.
Write a reply opens the question's channel with the cursor in an empty
reply to that message. A channel that already holds a draft or another reply keeps it
and the row offers Open existing draft (shown with Enter held) or Back.
Membership is checked again before acting. [1](#source-1) [4](#source-4) [8](#source-8)

## Sources

1. <a id="source-1"></a> [Your call](../../internal/chatui/yourcall.go#L165) — `yourCallRows`, `yourCallDisplayRows`, `yourCallQuestions` and `yourCallFrame` (shared within `View`, view.go; `yourCallKept`, `yourCallInert`), `mentionsMe` (L128), `yourCallSelected`, `openExistingDraft`, `yourCallPaste`, `yourCallPress`/`yourCallRelease`, `yourCallHints`, `openYourCall`, `yourCallKey` (Ctrl+P), `runYourCall`, `replyFromYourCall`, `OpenView`.
2. <a id="source-2"></a> [Receipt close](../../internal/chatui/model.go#L2368) — `delivery`; `observeAnswer` hooks in `append`, `incoming`, `prependLive` and page merges; `PasteMsg`/`PasteStartMsg` routing; hidden-arrival unread.
3. <a id="source-3"></a> [Entry points](../../internal/chatui/roster.go#L96) — `viewRows`; `openPanelItem` in panel_focus.go; `/waiting` in `slashCommand` and suggest.go; drawing beside the panel in `View` (view.go, `yourCallState.left`); clicks and wheel in mouse.go and yourcall_layout.go.
4. <a id="source-4"></a> [Regressions](../../internal/chatui/yourcall_test.go#L1) — channels and order, non-personal messages, alias conflict across lists, witnessed and receipt answers, Dismiss, prepared replies, existing drafts, Open message and picker, empty and narrow.
5. <a id="source-5"></a> [List and detail](../../internal/chatui/yourcall_layout.go#L132) — `yourCallBody`, `yourCallSettle`, `yourCallList`, `yourCallDetail`, `appendYourCallMarkdown`, `flowParts`, `shownContext`, `requestAge`, `yourCallAt`, `yourCallWheel`. The shared `messageBody` in transcript.go.
6. <a id="source-6"></a> [Layout regressions](../../internal/chatui/yourcall_layout_test.go#L1) — the split, a still list, the channel kept, no composer, the key and mouse tables, the wheel, a selected request leaving, narrowing while busy, the whole clean text, ages, long names, Ctrl+P and the size matrix.
7. <a id="source-7"></a> [Frame regressions](../../internal/chatui/yourcall_frame_test.go#L1) — `TestYourCallSharedScanDrawsTheSame` (random events, with and without sharing), `TestYourCallSharedScanEndsWithItsView`; yourcall_click_test.go.
8. <a id="source-8"></a> [Send and history](../../internal/chatui/model.go#L2248) — `sendText`, `sendChoiceReply`, `onLive` in window.go; regressions in choice_review_test.go.
9. <a id="source-9"></a> [Markdown frame parity](../../internal/chatui/yourcall_markdown_test.go#L15) — the transcript and the detail draw the same table, code, link, posted image chip and format marks at the same text width in both layouts. Tests also cover a shown image before the choices and placing a command card after a stripped mention.
10. <a id="source-10"></a> [Thread](../../internal/chatui/yourcall_thread.go#L20) — `questionThread` (members by server ID, hole), `appendYourCallThread`, `threadChoiceRows`, `inertRuns`; `replyLabel` and `messageErrorRuns` in transcript.go; the split at Write a reply in `yourCallDetail`; regressions in yourcall_thread_test.go.

11. <a id="source-11"></a> [Question wrap regression](../../internal/chatui/choices_wrap_test.go#L72) — narrow and split detail, thread prompts, and In resolution.
12. <a id="source-12"></a> [Replay and scan coverage](../../internal/chatui/yourcall_state.go#L504-L562) — `yourCallHistoryGap`, `yourCallCompletedLatest`, `yourCallArrival` and `evidencePage`; checked by the latest history and reconnect fixtures.
