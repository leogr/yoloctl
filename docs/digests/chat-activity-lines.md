# Chat Activity lines

Verification: `fbc3d6e074403d96f6412250babd12637303298e` and accompanying changes.

[FACT] A message whose `Activity` is set is one of yoloctl's activity records:
an outcome, a one-line sentence and an operation ID. Nothing sets it yet; only
the verified stream may, from the room server's own records, so no Activity
line shows in a room today and the drawing below is covered on a fixture.
[1](#source-1) [5](#source-5)

[FACT] Such a message is drawn as one event row at the message text's column,
with no header, sender, glyph or "System": the audit view's mark in its
outcome's color (`✓` done, `✗` failed, `◓` running, `!` interrupted), the
sentence dim and cut to fit, and the time. Consecutive Activity lines have no
blank row between them. Like the room's own notices, a click or the pointer
never selects one, and Alt+↑/Alt+↓ step over them. [1](#source-1)
[2](#source-2) [4](#source-4)

[FACT] A failed line ends with an `Activity` chip at the right edge. It is the
host's card for the line `yoloctl activity SPACE --operation ID`, asked through
the same `Commands` hook as a ```` ```yoloctl ```` fence, so the TUI's own rule
decides whether a click runs it or asks first; without a host TUI (no Run chip)
the line has no chip. It is one of its message's chips: a ⚠ Confirm popup is
withdrawn when that chip changes, and its target is read while the line is on
screen. [1](#source-1) [4](#source-4)

[FACT] While the channel holds an Activity line, the divider shows an
`Activity` chip beside For me. A click shows only the Activity lines (not
replies to them) with the usual scope rows; arrivals it hides count as `+N`,
`✕` or the chip again shows every message, and For me, people or a thread
replace it. Without Activity lines the chip is not drawn. [3](#source-3)
[5](#source-5)

## Sources

1. <a id="source-1"></a> [Activity line](../../internal/chatui/activity_line.go#L1-L108) — `Activity`, `ActivityOutcome`, `activityRow`, `activityChip`, `hasActivity`; `Message.Activity` in model.go.
2. <a id="source-2"></a> [Transcript](../../internal/chatui/transcript.go#L377-L394) — no spacer between Activity lines; the one row instead of a header and body.
3. <a id="source-3"></a> [Activity filter](../../internal/chatui/filter.go#L552-L600) — `filterChip`, `toggleActivity`; `messageFilter.activity` in `matches` (L170) and `shown` (L209–L215); scope label (L505); view.go `withChip` gap; mouse.go and hover.go `hitFilter` "activity".
4. <a id="source-4"></a> [Selection and chips](../../internal/chatui/model.go#L1771-L1775) — `messageChips` gives a failed line its one chip; `reportShown` (L694) reads its watch; `selectMessage` (L2579) skips Activity lines.
5. <a id="source-5"></a> [Fixture regressions](../../internal/chatui/activity_line_test.go#L1) — `TestActivityLinesAreOneDimLineEach` (120 and 80 columns), `TestAFailedActivityLinePresentsTheAuditCommand`, `TestActivityLinesAreNotSelected`, `TestTheActivityChipFiltersLikeForMe`.
