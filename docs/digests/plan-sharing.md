# Shared plan readings

Verification: `45b2aa3a8c2d82896992014de05923ab5b274121` and accompanying changes; re-read cited sources when changing behavior.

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
- **Key:** the space, the account label of the box's container, and the box's
  agent. The label decides, not the declaration, which a re-point changes
  before a recreate.
- **Who feeds:** any box whose container exists, running or stopped. A box
  without a container, an agentless box, or a container without an account
  label feeds nothing and gets nothing.
- **Which wins:** the newest report time; on equal times, the first box by name.
- **What it shows:** the box that observed the reading (`observed_by`) and
  that box's times, so reading it again never makes it look fresher.
- **Cost:** it reads only the reports the resolver already read; no view asks
  a provider. [3](#source-3) [4](#source-4) [8](#source-8)

[FACT] Three replies carry the fold, each over the whole space it resolved:
- `box.inventory` (the chat): each box view's `plan`, beside the box's own
  reading and session values in `state.conversation.observed`.
  [5](#source-5)
- `space.telemetry`: each box's `plan`, and for each account one `plans`
  entry per agent. These go on the inventory's own copy of the account
  list, which is reused between its 30 s reads. [6](#source-6)
- `account show --json`: `plans`, one entry per agent. It resolves the space's boxes as the
  inventory does, as an optional source with its own minute. When that read
  fails, `plans` is empty and `plans_error` says why. [7](#source-7)

## Sources

1. <a id="source-1"></a> [Observed view](../../internal/agentsession/status.go#L90-L131) — `ObservedView.Plan`, `Session`, `SessionView`; `observedView` sets them at L283 through `planReading` at L295.
2. <a id="source-2"></a> [View regressions](../../internal/agentsession/apply_test.go#L402-L425) — `TestObservedViewCarriesPlanAndSession`; the JSON keys in cmd/yoloctl/box_session_test.go `checkConversationShape`.
3. <a id="source-3"></a> [Fold](../../cmd/yoloctl/plan_share.go#L1-L61) — `sharedPlans`, `boxPlanKey`, `boxInventoryView`, `boxSharedPlan`.
4. <a id="source-4"></a> [Plan shape](../../internal/agentplan/plan.go#L1-L86) — `Reading`, `Key`, `Shared`, `Fold`, `ForAccount`.
5. <a id="source-5"></a> [Inventory reply](../../cmd/yoloctl/controller_views.go#L305-L310) — `box.inventory`; `controllerBoxView.Plan` at L35.
6. <a id="source-6"></a> [Telemetry inventory](../../cmd/yoloctl/space_telemetry.go#L186-L198) — `inventory`; `Box.Plan` and `Account.Plans` in internal/spacetelemetry/telemetry.go.
7. <a id="source-7"></a> [Account view](../../cmd/yoloctl/account.go#L271-L288) — `accountSpaceBoxes`, `accountPlans`; `writeAccountShowJSON` `plans` and `plans_error`.
8. <a id="source-8"></a> [Fold regressions](../../cmd/yoloctl/plan_share_test.go#L1-L237) — the design's three boxes and a reread, the keys, the inventory, telemetry and account show replies.
