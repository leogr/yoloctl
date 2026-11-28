# Shared plan readings

Verification: `45b2aa3a8c2d82896992014de05923ab5b274121` and accompanying changes; views on `a7c2965abda8761d67298fed757050172d7aea6f` and accompanying changes; re-read cited sources when changing behavior.

[FACT] A box's own plan and session reports reach its conversation view.
- `observed.plan` holds the windows (name, used percent, reset time), the plan
  name, Codex credits, the source, the agent's report time `at` and the
  controller's `read_at`.
- `observed.session` holds the cost with its estimate label, the lines changed,
  the prompt cache, the source and the same two times.
- Neither shows the conversation the report named. The views are copies.
- `box show`, `box list` and `box session` JSON carry only each box's own
  reading. [1](#source-1) [2](#source-2)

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
  calls such a record stale or untracked. A record of another box ID feeds
  nothing. A box without a container, or a container without an account or
  agent label, feeds nothing and gets nothing.
- **Which wins:** the newest report time; on equal times, the first box by name.
- **What it shows:** the box that observed the reading (`observed_by`), its
  report time `at`, which a reread never advances, and `read_at`, when the
  controller read the report.
- **Cost:** it reads only the reports the resolver already read; no view asks
  a provider. [1](#source-1) [3](#source-3) [4](#source-4) [8](#source-8)

[FACT] Three replies carry the fold, each over the whole space it resolved:
- `box.inventory` (the chat): each box view's `plan`, beside the box's own
  reading and session values in `state.conversation.observed`.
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

[FACT] Views show it in the viewer's time zone through one formatter.
- **Chat card:** a Plan row: the plan name, each window with its reset,
  the credits, then `observed 14:00 by archy`, or the age after a day
  change. It comes in every case, since it carries its own time; `no plan
  report yet` shows only beside other values, for Claude, Codex and agy.
  A Session row, from the running launch only, shows an estimated cost as
  `≈ $0.52 at API prices` (else `$0.52`), lines changed and the cache. [9](#source-9) [10](#source-10)
- **Space view:** every box card has a plan row, so cards side by side
  keep one height: the windows without resets, then when and by which box.
  To fit, it drops the observer, then later windows. No plan reporter: `—`.
  [11](#source-11)
- **Account view:** `account show` and the space view's account popup have
  one Plan usage line per agent with state on the account or a reading;
  others say `not reported by this agent`. Unavailable readings are said,
  never shown as none. The command runs in the controller; its header
  names its time zone. [12](#source-12)

## Sources

1. <a id="source-1"></a> [Observed view](../../internal/agentsession/status.go#L94-L134) — `ObservedView.Plan`, `Session`, `SessionView`; `PlanReading` at L231, set by `DescribeContext` only for a record matching the declaration at L437; `ContainerPlan` at L245; `observedView` sets plan and session at L321 through `planReading` at L333.
2. <a id="source-2"></a> [View regressions](../../internal/agentsession/apply_test.go#L402-L425) — `TestObservedViewCarriesPlanAndSession`; the JSON keys in cmd/yoloctl/box_session_test.go `checkConversationShape`.
3. <a id="source-3"></a> [Fold](../../cmd/yoloctl/plan_share.go#L1-L111) — `sharedPlans`, `boxPlanKey`, `boxInventoryView`, `boxSharedPlan`, `plansUnavailable`, `telemetryBoxes`.
4. <a id="source-4"></a> [Plan shape](../../internal/agentplan/plan.go#L1-L87) — `Reading`, `Key`, `Shared`, `Fold`, `ForAccount`.
5. <a id="source-5"></a> [Inventory reply](../../cmd/yoloctl/controller_views.go#L305-L310) — `box.inventory`; `controllerBoxView.Plan` at L35.
6. <a id="source-6"></a> [Telemetry inventory](../../cmd/yoloctl/space_telemetry.go#L185-L199) — `inventory`, its `boxes` through `telemetryBoxes`; `Box.Plan` and `Account.Plans` in internal/spacetelemetry/telemetry.go.
7. <a id="source-7"></a> [Account view](../../cmd/yoloctl/account.go#L271-L291) — `accountSpaceBoxes`, `accountPlans`; `writeAccountShowJSON` `plans` and `plans_error`.
8. <a id="source-8"></a> [Fold regressions](../../cmd/yoloctl/plan_share_test.go#L1-L489) — real saved records: three boxes and a reread, keys, declaration edits before a recreate (`TestSharedPlanFollowsTheExistingContainer`, `TestSharedPlanSurvivesAnyDeclarationEdit`), the container's current reports (`TestSharedPlanReadsTheContainersCurrentReports`), the inventory, telemetry (a live read per inventory, an unreadable runtime) and account show replies.
9. <a id="source-9"></a> [Plan text](../../internal/agentplan/text.go#L1-L123) — `Reports`, `AgentLines`, `Reading.Line`, `Shared.Observed` and `When`; regressions in text_test.go.
10. <a id="source-10"></a> [Chat card rows](../../internal/chatui/runtime.go#L312-L343) — `runtimeRows` Plan and Session; `RuntimeSession.text` at L121; filled by cmd/yoloctl/chat_participant_runtime.go `participantRuntime`; regressions in plan_rows_test.go and cmd/yoloctl/plan_share_test.go `TestParticipantRuntimeCarriesPlanAndSession`.
11. <a id="source-11"></a> [Space view plan row](../../internal/tui/spaceview/layout.go#L1234-L1265) — `planRow`; regressions in plan_test.go `TestBoxCardPlanRow` over every test size.
12. <a id="source-12"></a> [Account views](../../cmd/yoloctl/account.go#L346-L370) — `writeAccountPlans`; the popup in internal/tui/spaceview/popup.go `accountLines` at L659; regressions `TestAccountShowTextCarriesPlanUsage` and `TestAccountPopupPlanUsage`.
