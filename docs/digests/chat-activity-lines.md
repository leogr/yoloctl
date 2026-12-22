# Chat Activity lines

Verification: `dd108cb94f3e1b02c179cc1cde1d66cddd6395ab` and accompanying changes. Producer integration checked at `06bf98fe` and accompanying changes.

[FACT] A message whose `Activity` is set is one of yoloctl's activity records:
an outcome, a one-line sentence and an operation ID. Only the chat view's
trust check sets it, for a SYSTEM record that the room server took from its
private socket under yoloctl's source name and kind, with valid data
([SYSTEM records](chat-system-records.md)). Any other SYSTEM record sets
`System` instead, a plain row with its severity. The controller publishes known failures from live operation receipts.
See [Chat posts for failed Activity operations](chat-activity-posts.md) for
selection and routing. [1](#source-1) [5](#source-5) [6](#source-6)

[FACT] Such a message is drawn as one event row at the message text's column,
with no header, sender, glyph or "System": the audit view's mark in its
outcome's color (`✓` done, `✗` failed, `◓` running, `!` interrupted), the
sentence dim and cut to fit, and the time. Consecutive Activity lines have no
blank row between them. Like the room's own notices, a click or the pointer
never selects one, and Alt+↑/Alt+↓ step over them. Neither kind is ever an
action's target: while following, Reply, Copy and Open act on the newest
ordinary message, and a channel holding only event rows offers none. A plain SYSTEM row is
drawn the same way with its severity's mark (`·` info, `!` warning, `✗`
error) and its text; it has no chip, link, mention highlight, reply or pin.
[1](#source-1) [2](#source-2) [4](#source-4) [6](#source-6)

[FACT] Neither kind of event row raises the unread count, a mention, the
"N new" jump, another channel's panel count or a filter's hidden `+N`; For me
and an account filter never keep one, and Your call never lists one.
[3](#source-3) [4](#source-4) [6](#source-6)

[FACT] A failed line ends with an `Activity` chip at the right edge. It is the
host's card for the line `yoloctl activity SPACE --operation ID`, asked through
the same `Commands` hook as a ```` ```yoloctl ```` fence, so the TUI's own rule
decides whether a click runs it or asks first; without a host TUI (no Run chip)
the line has no chip. It is one of its message's chips: a ⚠ Confirm popup is
withdrawn when that chip changes, and its target is read while the line is on
screen. The host presenter makes that line one click for the displayed space
only, with exactly one `--operation` ID of the controller's request-ID shape
and no other flag or word; it opens the audit view in a tab as the palette
does. Another space asks first. Started from a chip, `activity` opens only the
space and disk the chip showed. [1](#source-1) [4](#source-4) [7](#source-7)

[FACT] While the channel holds an Activity line, the divider shows an
`Activity` chip beside For me. A click shows only the Activity lines (not
replies to them) with the usual scope rows; arrivals it hides count as `+N`,
`✕` or the chip again shows every message, and For me, people or a thread
replace it. Without Activity lines the chip is not drawn. [3](#source-3)
[5](#source-5)

## Sources

1. <a id="source-1"></a> [Activity line](../../internal/chatui/activity_line.go#L1-L141) — `Activity`, `ActivityOutcome`, `SystemSeverity`, `SystemLine`, `eventLine`, `activityRow`, `activityChip`, `hasActivity`; `Message.Activity` and `Message.System` in model.go.
2. <a id="source-2"></a> [Transcript](../../internal/chatui/transcript.go#L386-L404) — no spacer between event lines; the one row instead of a header and body.
3. <a id="source-3"></a> [Activity filter](../../internal/chatui/filter.go#L555-L603) — `filterChip`, `toggleActivity`; `messageFilter.activity` and the event-row refusal in `matches` (L170–L175) and `shown` (L212–L218); scope label (L508); view.go `withChip` gap; mouse.go and hover.go `hitFilter` "activity".
4. <a id="source-4"></a> [Selection and chips](../../internal/chatui/model.go#L1813-L1817) — `messageChips` gives a failed line its one chip; `reportShown` (L741–L746) reads its watch; `incoming` returns before the unread and hidden counts (L2475–L2481); `selectedMessage` (L2679–L2681) never returns an event line and `selectMessage` (L2688–L2692) skips them; yourcall.go `yourCallQuestions` (L288–L289) skips them.
5. <a id="source-5"></a> [Fixture regressions](../../internal/chatui/activity_line_test.go#L1) — `TestActivityLinesAreOneDimLineEach` (120 and 80 columns), `TestAFailedActivityLinePresentsTheAuditCommand`, `TestActivityLinesAreNotSelected`, `TestTheActivityChipFiltersLikeForMe`.
6. <a id="source-6"></a> [Event row regressions](../../internal/chatui/system_line_test.go#L16) — `TestPlainSystemRowsAreOneDimEventRowEach`, `TestEventRowsAreNeverUnreadNewOrForMe` (L58), `TestEventRowsElsewhereLeaveThePanelCount` (L86), `TestEventRowsAreNotInYourCall` (L102), `TestEventRowsAreNeverActionTargets` (L115); `TestChatViewMapsSystemRecordsToEventRows` in cmd/yoloctl/chat_activity_test.go.
7. <a id="source-7"></a> [Presenter line](../../cmd/yoloctl/presenter_run.go#L167-L170) — `runLines["activity"]`, `liveLines` (L207), the `--operation` check in `checkRunLine` (L399–L403) and its space in `presentArgv` (L479); activity.go chip check (L75–L84); presenter_activity_test.go `TestActivityLineCards`, `TestTheActivityChipThroughTheHostPresenter` (L54), `TestPresentedActivityChecksSpaceAndDisk` (L92).
