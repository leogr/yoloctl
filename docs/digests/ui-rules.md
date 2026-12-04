# UI wording, colour and marks

Verification: `ae41ad8629327dc2ad26654ea8fcad3f80589fcd` and accompanying changes.

## Rules for new UI

A message is shown only if it tells the person something they can act on now, or a change in what they see or can do. Internal bookkeeping (slots, generations, retries, "no action needed") is never shown. A message that points to a command appears only when that command would show a real problem, and says what the problem is.

| Use | Mark and words |
|---|---|
| Result | ✗ failed, ! warning, ? unknown, • notice, › info, ✓ done |
| State | ● running, ◌ stopped, ◇ exited, ✖ lost, ⏳ waiting for the person |
| Close | ✕ at the top right of a dismissible frame |
| Action | ▶ Run, ⚠ Confirm, ↩ Reply, ‹ back, › forward, ▾ disclosure, ⊡ pin |

Keep the result text beside an uncertain or failed outcome. Name the affected
room, box or operation wherever the scope would otherwise be unclear. Red
signals failure, amber warning, green completion or connection, blue labels
and links, orange yoloctl and selection, and grey secondary information. A
person's or agent's colour identifies them. Give states a word or a mark even
when they also have a colour. Give keyboard selection a visible position or
▸. [1](#source-1) [2](#source-2) [3](#source-3)

Place routine feedback by the action. Keep a condition beside the object it
affects while it holds. The outer TUI keeps its own notices in the window's
history. [4](#source-4) [5](#source-5)

## In the current UI

[FACT] The chat header says `◉ LIVE` when connected and `OFFLINE` when
disconnected. When space is tight, unread counts, mentions and the active
source-mode label take precedence over the topic. [6](#source-6)

[FACT] A box screen says `LIVE` while it takes the person's typing,
including an empty screen. A read-only screen carries no mode label.
Space view uses `⌁ live` when a box has a running session. [7](#source-7) [9](#source-9)

[FACT] An empty away reason reads `away`. When the participant detail row
holds a failure, the name row also spells out `away`. [8](#source-8)

[FACT] Activity uses the shared dark and light palettes when colour is
enabled. The heading and selection mark are orange. Running and preparing
are blue, completion is green, failures are red, and uncertain results are
amber. [10](#source-10)

[FACT] Primary button faces use dark xterm ink 232 on steel blue 67 in both
themes. The reference xterm palette gives 5.31:1 contrast. Focus cues also
appear in monochrome. [2](#source-2) [3](#source-3)

[FACT] The window badge counts unread warnings, errors and uncertain results.
A browser reply counts while its Cancel is available, even after the person
reads the entry. Successful delivery replaces the wait with a receipt.
Neutral `Notices` opens retained history when the count reaches zero. [5](#source-5)

## Sources

1. <a id="source-1"></a> [Result and notice vocabulary](../../pkg/prettylog/level.go#L100).
2. <a id="source-2"></a> [Shared palette](../../internal/tui/spaceview/theme.go#L33).
3. <a id="source-3"></a> [Primary face and focus mark](../../internal/tui/spaceview/dialog.go#L82-L105).
4. <a id="source-4"></a> [Chat-local status line](../../internal/chatui/status_line.go#L15-L253).
5. <a id="source-5"></a> [Window history and attention](../../internal/tui/notice_popup.go#L146).
6. <a id="source-6"></a> [Room header and topic layout](../../internal/chatui/view.go#L591).
7. <a id="source-7"></a> [Preview and input frame](../../internal/chatui/peek.go#L297-L463).
8. <a id="source-8"></a> [Participant card](../../internal/chatui/roster.go#L385).
9. <a id="source-9"></a> [Space view session label](../../internal/tui/spaceview/layout.go#L1217).
10. <a id="source-10"></a> [Activity palette](../../internal/activityui/view.go#L331) — `state`, `paint`, `row`, `View`.
