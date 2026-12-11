# Account plan comparison in space view

Verification: `525673d936ee318cbcc8f79e79215e86d10c08ef` and accompanying changes. Data disk popup command re-read at `e6d57fc8a32e3af8e4393963960c35be223994d8` and accompanying changes.

[FACT] The account-count chip and the data disk open `data disk & accounts`.
The popup renders disk usage and the current telemetry inventory on each
draw. Opening it runs one `space storage SPACE --disk data --json` for
[what fills the disk](data-disk-usage.md) and no provider request; redraws
run nothing, and accounts never wait for that report. [1](#source-1)
[2](#source-2) [3](#source-3)

[FACT] The scrollable Accounts section groups plans by account and agent.
Each reading uses the shared formatter for plan name, usage, reset times,
credits and Codex's earned reset credits, after `included usage blocked`
when the reading said so. At 72 or more content columns the plan fields share a row if
they fit. Otherwise, each field starts on its own row. The observation time
and reporting box get a separate row at both widths. Long names wrap, and
the default marker gets its own row when it needs one. [3](#source-3)
[4](#source-4) [5](#source-5)

[FACT] An account-list error remains visible. A failed box inventory makes
plan usage unavailable for the whole popup. A per-account plan error
applies to that account. Available account names remain visible.
[3](#source-3)

[FACT] The `Usage` chip beside the account count and the `u` key open
`Usage · SPACE`. The popup shares scroll, width and attribution rules with
the accounts section. In compact panes, the chip stays in the body if the
summary cannot fit in the header. The popup keeps the title, space name and
close control together when they fit, including while the rows scroll.
It draws from the existing inventory without starting a command or another
stream. [1](#source-1) [3](#source-3) [6](#source-6) [7](#source-7)
[10](#source-10) [11](#source-11)

[FACT] The popup loads the local agent profiles' optional `usage` presentation
when it opens and uses that snapshot for redraws. Every quota window shows
the observation's percent used. The embedded profiles share the `5h` and
`Weekly` labels for equivalent windows. Custom window labels still apply,
and existing profiles with `remaining` or `percent_label` still load.
The popup shows observed reset times or the Antigravity countdown,
preserves past-reset annotations and displays a reported Codex balance,
including zero or unlimited. A healthy inventory
with a missing reading shows the provider's eligibility condition as general
information. Account-list, box and per-account failures show their own
reasons. After a disconnect, a new inventory restores the readings. A
metrics sample alone leaves them unavailable. [3](#source-3)
[6](#source-6) [8](#source-8) [9](#source-9)
[12](#source-12) [13](#source-13) [14](#source-14) [15](#source-15)

## Sources

1. <a id="source-1"></a> [Account chip](../../internal/tui/spaceview/layout.go#L640-L672) — `summaryChips` routes to `tDisk`.
2. <a id="source-2"></a> [Popup setup](../../internal/tui/spaceview/popup.go#L357-L370) — `openDisk`, reached through `tDisk` at L178–L179. `builder.popup` redraws the local content at L1050–L1051.
3. <a id="source-3"></a> [Disk and account rows](../../internal/tui/spaceview/disk_accounts.go#L11-L162) — width, layout, attribution and errors.
4. <a id="source-4"></a> [Shared plan readings](plan-sharing.md) — telemetry fold and formatting.
5. <a id="source-5"></a> [Width regressions](../../internal/tui/spaceview/disk_plan_test.go#L46-L230) — narrow and wide renders, scroll, redraw, inventory errors and wrapped names.
6. <a id="source-6"></a> [Usage popup](../../internal/tui/spaceview/usage.go#L12) — local popup, missing readings and `usageParts` format quota and resets.
7. <a id="source-7"></a> [Usage key](../../internal/tui/spaceview/model.go#L532-L533) — `u` opens the comparison.
8. <a id="source-8"></a> [Inventory freshness](../../internal/tui/spaceview/model.go#L428-L454) — connection changes and inventory admission.
9. <a id="source-9"></a> [Usage tests](../../internal/tui/spaceview/usage_test.go#L1) — routing, rendered layouts, provider units and labels, missing and unavailable readings, and reconnect.
10. <a id="source-10"></a> [Compact body](../../internal/tui/spaceview/layout.go#L1513) — clickable Usage fallback.
11. <a id="source-11"></a> [Popup header](../../internal/tui/spaceview/popup.go#L1078-L1097) — title, remaining width and close target.
12. <a id="source-12"></a> [Profile presentation](../../internal/agentprofile/usage.go#L5-L46) — optional wording and local catalog snapshot.
13. <a id="source-13"></a> [Claude wording](../../internal/agentprofile/builtin/claude.yaml#L177) — reset timestamps and eligibility.
14. <a id="source-14"></a> [Codex wording](../../internal/agentprofile/builtin/codex.yaml#L130) — inline resets, credits and eligibility.
15. <a id="source-15"></a> [Antigravity wording](../../internal/agentprofile/builtin/agy.yaml#L62-L72) — quota, countdown and eligibility.
