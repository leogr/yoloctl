# Account plan comparison in space view

Verification: `8ac254f240477b9ef7d19428081bcd3b18e5ba18` and accompanying changes.

[FACT] The account-count chip and the data disk open `data disk & accounts`.
The popup renders disk usage and the current telemetry inventory on each
draw. Opening it issues no command or provider request. [1](#source-1)
[2](#source-2) [3](#source-3)

[FACT] The scrollable Accounts section groups plans by account and agent.
Each reading uses the shared formatter for plan name, usage, reset times
and credits. At 72 or more content columns the plan fields share a row if
they fit. Otherwise, each field starts on its own row. The observation time
and reporting box get a separate row at both widths. Long names wrap, and
the default marker gets its own row when it needs one. [3](#source-3)
[4](#source-4) [5](#source-5)

[FACT] An account-list error remains visible. A failed box inventory makes
plan usage unavailable for the whole popup. A per-account plan error
applies to that account. Available account names remain visible.
[3](#source-3)

## Sources

1. <a id="source-1"></a> [Account chip](../../internal/tui/spaceview/layout.go#L637-L668) — `summaryChips` routes to `tDisk`.
2. <a id="source-2"></a> [Popup setup](../../internal/tui/spaceview/popup.go#L353-L356) — `openDisk`, reached through `tDisk` at L176–L177. `builder.popup` redraws the local content at L1022–L1023.
3. <a id="source-3"></a> [Disk and account rows](../../internal/tui/spaceview/disk_accounts.go#L11-L125) — width, layout, attribution and errors.
4. <a id="source-4"></a> [Shared plan readings](plan-sharing.md) — telemetry fold and formatting.
5. <a id="source-5"></a> [Width regressions](../../internal/tui/spaceview/disk_plan_test.go#L45-L215) — narrow and wide renders, scroll, redraw, inventory errors and wrapped names.
