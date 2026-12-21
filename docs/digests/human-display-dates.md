# Dates beside human clocks

Verification: `695f234c0e0609bf35cb384661c6b73438fa0716` and accompanying changes.

[FACT] The shared formatter compares civil days in the displayed timestamp's
timezone and keeps each view's clock layout. Days outside today, including
future days, get the rendering process's short date when their display is
clock-only. The first nonempty value of `LC_ALL`, `LC_TIME` and `LANG` selects
the date locale. Empty, `C`, `POSIX`, and `C.*` produce `YYYY-MM-DD` directly.
For other values the first use of a civil date requests `%x` from the system
date utility and caches it by locale and date. A failed utility call uses ISO.
A successful call uses the utility's output, including any locale fallback
the system applies. [1](#source-1)

[FACT] Host Chat dates every off-day transcript heading, including messages
below a shared day divider. Dividers read Today, Yesterday, or the weekday,
day and abbreviated month, with the year added outside the current year.
The next repaint after the display day changes refreshes cached transcript
rows and dividers. The same formatter covers
Chat's action labels, presence and Activity lines, participant reports, and
pinned or listed messages. [2](#source-2) [3](#source-3) [4](#source-4)

[FACT] Activity retains today's seconds and the earlier-day clock's minutes.
Usage uses the profile's dated layout where configured. Clock-only layouts
include a short date outside today. The disk popup, Notice history and
restored pane labels also date off-day clocks.
[5](#source-5) [6](#source-6) [7](#source-7) [8](#source-8) [9](#source-9) [10](#source-10)

[FACT] Host storage displays the measurement time using the localized clock.
Human prettylog clock prefixes and repeat endpoints display local times.
The RFC3339 log format remains available for stored records.
[11](#source-11) [12](#source-12)

## Sources

1. <a id="source-1"></a> [Shared display formatter](../../internal/timefmt/timefmt.go#L18) — `Clock`, `ClockWithToday`, `Date`, `systemDate`.
2. <a id="source-2"></a> [Chat transcript](../../internal/chatui/transcript.go#L330) — `transcript`, `dayLabel` and `header`. `Model.clock` also formats presence, pins, actions and Activity lines.
3. <a id="source-3"></a> [Chat transcript cache](../../internal/chatui/view.go#L490) — `buildTranscript`.
4. <a id="source-4"></a> [Chat participant detail](../../internal/chatui/runtime.go#L370) — `runtimeRows`, `stateText` and `RuntimeSession.text`.
5. <a id="source-5"></a> [Activity](../../internal/activityui/view.go#L533-L535) — `clock`.
6. <a id="source-6"></a> [Usage](../../internal/tui/spaceview/usage.go#L105) — `usageReset`.
7. <a id="source-7"></a> [Plan readings](../../internal/agentplan/text.go#L169) — `when` and `clock`.
8. <a id="source-8"></a> [Disk measurements](../../internal/tui/spaceview/disks.go#L311).
9. <a id="source-9"></a> [Notices](../../internal/tui/notices.go#L194).
10. <a id="source-10"></a> [Restored panes](../../internal/tui/layout_restore.go#L342).
11. <a id="source-11"></a> [Storage](../../cmd/yoloctl/space_storage.go#L529) — `writeSpaceStorage`.
12. <a id="source-12"></a> [Log clock layouts](../../pkg/prettylog/format.go#L243) — `timestamp` and `summary`.
