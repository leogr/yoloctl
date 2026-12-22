# Shared plan readings

Verification: `45b2aa3a8c2d82896992014de05923ab5b274121` and accompanying changes; views on `a7c2965abda8761d67298fed757050172d7aea6f` and accompanying changes; reset credits and usage allowed on `f7c8ce674` and accompanying changes; re-read cited sources when changing behavior. Member display and exact action proof re-read at `2d4f3f548` and accompanying changes.

[FACT] A box's own plan and session reports reach its conversation view.
- `observed.plan` holds the windows (name, used percent, reset time), the plan
  name, Codex credits, Codex `reset_credits` (only above zero) and
  `usage_allowed` (only when false), the source, the agent's report time
  `at` and the controller's `read_at`.
- `observed.session` holds the cost with its estimate label, the lines changed,
  the prompt cache, the source and the same two times.
- Neither shows the conversation the report named. The views are copies.
- `box show`, `box list` and `box session` carry only the box's own. [1](#source-1) [2](#source-2)

[FACT] One fold turns the boxes a view already resolved into shared readings.
- **Key:** the space and the account and agent labels of the box's
  container, for the box that feeds and the box that gets the reading. The
  labels decide, not the declaration, which an edit changes before a
  recreate.
- **Who feeds:** any declared box whose container exists, running or stopped,
  with its record's plan when that record was written for the container's
  account and agent. When the declaration still describes that record, the
  plan is the one its conversation view read. Otherwise, after an edit to
  another account, agent, manual tracking or no agent, `ContainerPlan` reads
  the record by the container's identity. It applies the current reports
  on a copy, under the views' read allowance. The conversation view still
  calls such a record stale or untracked. A record of another box ID, a
  box without a container, or a container without account or agent labels
  feeds and gets nothing.
- **Which wins:** the newest report time; on equal times, the first box by name.
- **What it shows:** its key's agent and account, the box that observed it
  (`observed_by`), its report time `at`, which a reread never advances, and
  `read_at`, when the controller read the report.
- **Cost:** no view asks a provider. [1](#source-1) [3](#source-3) [4](#source-4) [8](#source-8)

[FACT] Three replies carry the fold, each over the boxes it resolved:
- `box.inventory` (the chat, or one box): each box view's `plan`,
  beside its reading and session in `state.conversation.observed`.
  [5](#source-5)
- `space.telemetry`: each box's `plan`, and for each account one `plans`
  entry per agent. These go on the inventory's own copy of the account
  list, which is reused between its 30 s reads. Each inventory starts its own
  live-read allowance, so an open view keeps reading new reports.
  [6](#source-6)
- `account show --json`: `plans`, one entry per agent. It resolves the space's boxes as the
  inventory does, as an optional source with its own minute. When that read
  fails, `plans` is empty and `plans_error` says why. [7](#source-7)

[FACT] The resolver keeps an unreadable box runtime as rows without an
error. Any such row makes the readings unknown: `account show` and each
telemetry account then carry `plans_error` with the runtime's message,
never an empty list. [3](#source-3) [6](#source-6) [7](#source-7)

[FACT] Views show it in the viewer's time zone through one formatter. When
the declaration names another agent or account than the reading's
(`Shared.Owner`), the reading is labelled `claude @first:`.
- **Chat card:** a Plan row: `included usage blocked` first when the
  reading said so (it describes that moment only), plan name, windows with
  resets, credits, `2 reset credits`, then
  `observed 14:00 by archy` (an age on another day, `just now` within a
  minute), in every case, also for a declaration edited to no agent; a refresh keeps report values missed for the same directly observed holder, takes the new reading
  and renames an open card's agent. `no plan report yet` shows only beside
  other values, for Claude, Codex and agy. A Session row, from the running
  launch only: an estimated cost as `≈ $0.52 at API prices` (else
  `$0.52`), each reported line count, and the cache (its date past a day).
  [9](#source-9) [10](#source-10)
- **Space view:** every box card has a plan row (cards side by side keep
  one height): windows without resets, then when and by which box,
  dropping the observer, later windows, then shortening an owner, to fit. No reporter: `—`.
  [11](#source-11)
- **Account view:** `account show` has one Plan usage line per agent with
  state or a reading (else `not reported by this agent`); the popup puts
  each part and the observation on its own line, since it cuts lines at
  its width. Unavailable readings are said, never shown as none; the
  command's header names its zone. [12](#source-12)

## Sources

1. <a id="source-1"></a> [Observed view](../../internal/agentsession/status.go#L98-L141) — `ObservedView.Plan`, `Session`, `SessionView`; `PlanReading` at L248 (set for a record matching the declaration, L453), `ContainerPlan` at L262, `planReading` at L348.
2. <a id="source-2"></a> [View regressions](../../internal/agentsession/apply_test.go#L451-L474) — `TestObservedViewCarriesPlanAndSession`; the JSON keys in cmd/yoloctl/box_session_test.go `checkConversationShape`.
3. <a id="source-3"></a> [Fold](../../cmd/yoloctl/plan_share.go#L1-L115) — `sharedPlans`, `boxPlanKey`, `boxInventoryView`, `boxSharedPlan`, `plansUnavailable`, `telemetryBoxes`.
4. <a id="source-4"></a> [Plan shape](../../internal/agentplan/plan.go#L1-L98) — `Reading`, `Key`, `Shared`, `Fold`, `ForAccount`.
5. <a id="source-5"></a> [Inventory reply](../../cmd/yoloctl/controller_views.go#L359-L395) — `box.inventory`; `controllerBoxView.Plan` at L41.
6. <a id="source-6"></a> [Telemetry inventory](../../cmd/yoloctl/space_telemetry.go#L185-L199) — `inventory`, its `boxes` through `telemetryBoxes`; `Box.Plan` and `Account.Plans` in internal/spacetelemetry/telemetry.go.
7. <a id="source-7"></a> [Account view](../../cmd/yoloctl/account.go#L273-L293) — `accountSpaceBoxes`, `accountPlans`; `writeAccountShowJSON` `plans` and `plans_error`.
8. <a id="source-8"></a> [Fold regressions](../../cmd/yoloctl/plan_share_test.go#L1-L521) — real saved records: the three boxes and a reread, keys, declaration edits, the container's current reports, the inventory, telemetry and account replies.
9. <a id="source-9"></a> [Plan text](../../internal/agentplan/text.go#L1-L191) — `Reports`, `AgentLines`, `Reading.Line` and `Parts`, `UsageBlockedText`, `ResetCreditsText`, `Shared.Observed` and `When`; `Reading.UsageBlocked` in plan.go; regressions in text_test.go.
10. <a id="source-10"></a> [Chat card rows](../../internal/chatui/runtime.go#L363-L405) — `runtimeRows`, `planText`, `RuntimeSession.text`; filled by cmd/yoloctl/chat_participant_runtime.go; regressions in plan_rows_test.go and cmd/yoloctl/plan_share_test.go.
11. <a id="source-11"></a> [Space view plan row](../../internal/tui/spaceview/layout.go#L1239-L1284) — `planRow`; regressions in plan_test.go `TestBoxCardPlanRow` over every test size.
12. <a id="source-12"></a> [Account views](../../cmd/yoloctl/account.go#L348-L372) — `writeAccountPlans`; the popup's `accountLines` in internal/tui/spaceview/popup.go; regressions `TestAccountShowTextCarriesPlanUsage`, `TestAccountPopupPlanUsage`.
