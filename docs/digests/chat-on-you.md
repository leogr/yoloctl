# Chat On you view

Verification: `fba88ccbf70801091a84e0bc54fccd75dc095cb6` and accompanying changes; the label on `8ac254f240477b9ef7d19428081bcd3b18e5ba18` and accompanying changes.

[FACT] The view lists the questions waiting on the local account across the
loaded history of every channel with confirmed membership (or the legacy
single channel), both lists of each (the shown one and the live list behind
a history window), oldest first. A question is a
confirmed message from another authenticated account (an empty account never
counts) whose text is a quick-reply question and whose first token is
`@name` alone, resolved by the shared name resolver uniquely to the local
account. `@all`, `@here`, a later or second mention (after spaces, tabs or
punctuation), an unbound or
conflicting name, and an FYI without choices make no row. Its label, "Your
call", is one constant; its stable ID `on-you`, the `/waiting` command and
`OpenView` serve later references, and the code still names the view On you. [1](#source-1) [4](#source-4)

[FACT] A row leaves the list when this account's confirmed reply to it is
loaded in the same channel (either list, either order), when a confirmed
delivery of a reply to it arrives (a receipt alone suffices; pending,
rejected and uncertain sends keep it), on Dismiss, or with the channel. An
answer is remembered as it enters loaded history, open view or not, while
the question stays loaded. Dismiss is
local to the running view: it sends nothing and is forgotten when chat
closes. [1](#source-1) [2](#source-2) [4](#source-4)

[FACT] `/waiting` (as the whole draft) and a last row `Your call (N)` in the
Ctrl+G picker open it over the current channel, whose position, selection,
focus, filter and draft stay as they were; arrivals under it stay unread
until that channel is shown again. Esc closes it and channel navigation leaves it. While it is open it
takes every key and paste: the composer and footer describe its keys, no
draft is shown or edited under it, and a click acts on release over the
same action. The selected row shows its context, prompt
and actions: each label, Write a reply, Open message and Dismiss (arrows,
Tab, Enter or a click), keeping the focused action on screen. The top band
shows the view's name and count; an empty list says so, and channels whose
older history is not loaded (or whose start was evicted) are named on their
own line. [1](#source-1) [3](#source-3) [4](#source-4)

[FACT] A choice prepares the reply in the question's channel without showing
it, with the quick-reply rules (literal, Enter inert). Typing, a paste or
Tab then shows that channel with the text, Esc discards, and Enter does
nothing. A channel that already has a draft or another reply keeps it: the
row offers Open existing draft (shown with Enter held) or Back. Membership
is checked again before each step; a channel left meanwhile is never
joined. Selecting another row, or the row's disappearing, withdraws the
view's pending action; the prepared reply stays, inert, in its channel. [1](#source-1) [4](#source-4)

## Sources

1. <a id="source-1"></a> [On you](../../internal/chatui/onyou.go#L135) — `onYouRows`, `leadingRecipient` (L88), `observeAnswer`, `openExistingDraft`, `onYouPaste`, `onYouPress`/`onYouRelease`, `onYouHints`, `openOnYou`, `onYouTranscript`, `onYouKey`, `runOnYou`, `prepareFromOnYou`, `onYouClick`, `OpenView`.
2. <a id="source-2"></a> [Receipt close](../../internal/chatui/model.go#L1756) — `delivery`; `observeAnswer` hooks in `append`, `incoming`, `prependLive` and page merges; `PasteMsg`/`PasteStartMsg` routing; hidden-arrival unread.
3. <a id="source-3"></a> [Entry points](../../internal/chatui/overlay.go#L281) — `overlayActivate`, `channelPickerRows`; `/waiting` in `slashCommand` and suggest.go; drawing in `View` and `topBar` (view.go); clicks and wheel in mouse.go.
4. <a id="source-4"></a> [Regressions](../../internal/chatui/onyou_test.go#L1) — channels and order, non-personal messages, alias conflict across lists, witnessed and receipt answers, Dismiss, prepared replies, existing drafts, Open message and picker, empty and narrow.
