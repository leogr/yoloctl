# Chat status line

Verification: `b0aab37934d95a8e21ebecb4c9e8dc3d54a8afeb` and accompanying changes. Older-history wait and browser cancellation re-read at `01e0ad3e5c7020b0a153eaf1948795ce19925441` and accompanying changes.

[FACT] The chat's status message sits in the composer's separator line, in
the byte counter's place, and has priority over it: the counter returns when
the message goes. It grows left from the right edge to at most two thirds of
the line, never over the channel name, as icon, text and a ✕ button that ends
the line. On a narrow line the channel name shortens so the message keeps a
legible minimum; a line too narrow even for that draws no message and has no
✕ target. Ordinary chat notices leave the footer available for hints and
selected-message actions. Your call keeps its existing notice next to its
footer controls. Stopped-space recovery keeps the wrapped reason and start
command above Reopen. Hovering a format-character marker in a disconnected
notice uses the Reopen footer’s hint area while the button stays available.
The filter chip and scope rows show the current filter. Applying or clearing
a filter leaves any unrelated notice in place. See [message
filters](chat-filter.md). [1](#source-1) [2](#source-2) [5](#source-5)

[FACT] Icons and colours are the logs': info `›` in normal text, notice `•` in
the label colour, done `✓` green, warning `!` amber bold, error `✗` red bold,
and a dim spinner for work in progress. Notice and waiting clear like info, at
the next ordinary key; when any message appears or goes is otherwise unchanged.
Canceling browser confirmation closes the prompt and keeps the existing status. [6](#source-6)
Heads-ups that something asked for did not happen (for example `@nick is not
connected`, a reference the chat cannot open) are notice; joining (also by a
typed `/join`), opening, checking a box before attaching (also from Your
call), looking up a posted image, reading newer messages for Your call,
going back, loading older history, sending, preparing and reading the clipboard are waiting. When
such work ends without a message of its own (a page for a question that
left, an image lookup retired when its channel is left, a check with no answer),
its waiting message goes, unless a newer one replaced it (`endWait`).
Typed `/join` shows Waiting only after the join starts. Joined membership
ends that wait even when the channel is already on screen.
Another attach action while a check runs replaces its Waiting notice and
leaves the original lookup in flight. If the check ends without a result,
it clears the latest notice it owns.
[1](#source-1) [3](#source-3) [7](#source-7)

[FACT] Composer text too long for its room scrolls on its own tick chain with the
participant cards' pauses and steps (pause, one grapheme per step, pause at
the end, back to the start), for as long as it is shown, also with NoMotion;
a waiting message's spinner advances on the same chain. Your call's footer
animates the spinner with fixed text. The chain runs while clipped composer
text or a waiting message is shown and restarts for a new message, width or
channel. A new message starts at
the beginning even when its text matches the previous message. The room it scrolls in is
the one it is drawn in, after the (possibly shortened) channel name
(`statusRoom`), so a clipped message's end always shows. ✕ and Esc remove the message; Esc
still takes its step back first. Each message has its own ✕ identity, so a
click pressed on one message and released after another replaced it removes
nothing. The quit confirmation is armed only while its warning is the shown
message: dismissing or replacing it means the next Ctrl+C warns again. [1](#source-1)

[FACT] Regressions cover the counter's place and return, the footer, ✕ and Esc,
the width bounds, scrolling and its return to the start, the spinner, a
dismissed quit warning, a click across a replacement, the minimum width, a
long channel name, scrolling in the room left after a long channel name
and stopping once a wider pane fits it, a fitting message going idle, the six
levels, heads-up and waiting assignments, each progress text's spinner
and its end when the work ends, hidden format-character marks,
Your call's footer, the stopped-space recovery command, browser cancellation
and Reopen beside the format-character explanation. Tests stop the tick chain
by default (`TestMain`). [4](#source-4)

## Sources

1. <a id="source-1"></a> [Status line](../../internal/chatui/status_line.go#L15-L253) — `noticeLook`, `statusTarget`, `statusMinWidth`, `statusSteps`, `statusRoom`, `dismissID`, `statusRuns`, `settleStatus`, `statusAdvance`; model.go `say` and refresh.go `clearNotice` (quit disarm, `noticeSeq`); marquee.go `marqueeSteps`, `marqueeWindow`.
2. <a id="source-2"></a> [Separator line](../../internal/chatui/view.go#L667-L803) — `composerDivider`; `View` and `footer` retain the Your call and stopped-space recovery placements. mouse.go `hitStatus` click; hover.go its hint.
3. <a id="source-3"></a> [Levels](../../internal/chatui/model.go#L379-L389) — `levelWait`, `levelNotice`; channels.go `membershipLevel`; attachments.go `imageLevel`; the heads-up and waiting `say` calls.
4. <a id="source-4"></a> [Regressions](../../internal/chatui/status_line_test.go#L1) — status_line_test.go, level_glyph_test.go, status_progress_test.go, main_test.go.

5. <a id="source-5"></a> [Reopen footer](../../internal/chatui/reopen.go#L67-L88) — `reopenFooter` draws the existing button and the format hint.
6. <a id="source-6"></a> [Browser prompt keys](../../internal/chatui/link_prompt.go#L18-L27) — `linkPromptKey` dismisses the prompt without changing the status.
7. <a id="source-7"></a> [Ending a wait](../../internal/chatui/model.go#L788-L802) — `sayWait`, `endWait`; their callers in channels.go (`channelCommand`, `showJoined`), window.go (`windowEdge`, `cancelWindowEdge`), overlay.go (`requestAttachWith`, `attachDone`, `requestOutsideAttach`), posted_pictures.go (`cancelStalePostedLookup`, `postedPictureResult`) and yourcall_state.go (`loadNewer`, `loadAllNewer`, `evidencePage`). The exact attach uses Waiting in overlay.go (`exactAttachResolved`).
