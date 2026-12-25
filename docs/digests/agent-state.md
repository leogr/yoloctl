# Agent state and used-only context

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; stale-read note `1d265df3cfae49026ec4202fe88e9cce83ad1ca9`; kept state across failed or missed reads at `7347d60dd0dc7af0eef615736c72e73ef3df6db8` and accompanying changes; stopped fallback verified on `525673d936ee318cbcc8f79e79215e86d10c08ef` and accompanying changes; the Rust reporter `859b9e0d8dfba218fc0ca63051cb69c01a251b10` and accompanying changes. Member display and exact action proof re-read at `2d4f3f548` and accompanying changes.

[FACT] A report may carry an enumerated `state`: `working`, `idle`,
`waiting_permission`, `waiting_input`, `waiting_dialog` or `failed` (an API
error reported for a turn, or an attempt in legacy Codex reports). The reader accepts it on SessionStart, SessionEnd,
Stop, `statusline`, `query`, UserPromptSubmit, Notification, StopFailure,
PostModelRequest, PermissionRequest and `codex_turn_final` lines, never
on subagent evidence.
Notification, PermissionRequest and final-turn lines carry state fields.
A model, effort, source or context rejects them. As with efforts, any other value rejects the
line; a writer drops values it does not know before writing. Context may come
from `statusline`, `query` and PostModelRequest lines, and `ctx_used` alone is
a context of unknown size (`Size` 0, `Percent` -1). The
[OpenCode runtime event](opencode-observation.md) carries both state and
context for the tab in front. [1](#source-1) [2](#source-2)

[FACT] The fold keeps the launch's latest accepted state with its
source (`hook`, `statusline`, `query` or `opencode`), the agent's time and the read time.
One rule resolves a wait: a `statusline` or `query` line without a state turns
`waiting_*` into `working`, since Claude's status line hides while a prompt is
open and runs on the next assistant message. Legacy Codex reports allow a
completed model attempt to clear a failure for the current conversation.
A legacy Stop reports idle. Subagent lines are skipped before any value;
a new launch starts unknown. A context of unknown size has no `size` or
`percent`. `Validate` requires a known state kind and source.
[3](#source-3) [4](#source-4) [5](#source-5)

[FACT] The Claude-only hook carries a prompt UUID when present on main
UserPromptSubmit, notifications and final hooks. StopFailure can carry an
allowlisted code. Conversation switches clear old prompt evidence. Reports
written before their submit can wait for it across reads. A current final failure survives
reminders. A fresh prompt can show a new wait. A current final with an
unknown code clears the category. Server errors require version 2.1.267
or newer. Private codes let delayed same-launch version reports classify
existing failures at their original time. The profile maps codes to the
shared registry's labels and explanations.
[12](#source-12) [13](#source-13) [14](#source-14) [15](#source-15)

[FACT] The Codex profile maps five codes on a final failure of the current
main thread and turn. The code is private. A stray turn or a model attempt
cannot replace the result. A new prompt starts a new turn; a final with an
unknown code leaves its category unset. Success and interruption give idle.
[14](#source-14) [15](#source-15) [16](#source-16) [17](#source-17)

[FACT] The OpenCode runtime snapshot carries one of OpenCode's own error
names from a failed execution in the tab in front. The profile labels
sign-in, rate limit and timeout, and the two model-not-found symbols. Quota,
no-route, invalid-request and transport each cover several causes and show
the generic stopped state. Fresh activity clears the failure. A subagent's
page leaves the last state alone. [18](#source-18) [19](#source-19)

[FACT] Pi's managed extension reports a foreground error at settlement.
The profile's `holder_failure` mapping classifies Anthropic Messages'
explicit refusal as `refused`. Unmapped settled errors show `stopped`.
Retries that succeed and aborted turns leave no failure. Fresh activity,
a conversation switch or a change of branch through `/tree` clears the
old label. The inventory accepts the snapshot only for the current holder.
Verified on `831852f0` and accompanying changes.
[20](#source-20) [21](#source-21) [22](#source-22)

[FACT] The public view adds `observed.state` (`{kind, source, at,
read_at, category?}`); `context.size` and `context.percent` are omitted when unknown, so
`box show`, `box list` and `box session` share one shape.
`box session` prints `state waiting for permission (agent-reported by hook …)`
and `context 172000 tokens used`; its summary line names the state the same
way. It has no telemetry and shows reported state only. [6](#source-6) [7](#source-7)

[FACT] The chat Details card shows failures with the report's time and
source, for example `Provider rate limit reached · reported at 14:02`. An
unclassified failure shows `stopped` and explains in Details that the agent's
last turn ended with an error it didn't explain. The Participants panel tags
a wait beside the name and shows a failure on the second row in the error
tone. At widths too narrow for the full label, the row keeps its usual role
text and the explanation remains in Details. A failed inventory read or a
report read miss for the same directly observed holder keeps the last entry
until its read is two minutes old. Older reads leave it out. The dot still shows activity. Context without a size
reads `40k used`. [8](#source-8) [9](#source-9) [10](#source-10)

[FACT] When the box has no reported state, the chat view falls back to
the box's presence activity (the shared tracker behind the pulsing dot, gated
by current telemetry and inventory): active is `working`, idle is `idle`,
unknown is no row. The card marks it as from the box's activity; it is never a
wait or a failure, so it is never tagged, and agentless boxes have no state.
[8](#source-8) [11](#source-11) [10](#source-10)

## Sources

1. <a id="source-1"></a> [Reader](../../internal/agentsession/observe/read.go#L110-L138) — `Context.Valid`, the `State*` constants, `ValidState`, `Waiting`; `stateEvents`, `contextEvents`, `stateOnlyEvents` at L580-L587, `wireEvent.context` at L549-L568, `parseLine` at L602-L708.
2. <a id="source-2"></a> [Reader regressions](../../internal/agentsession/observe/observe_test.go#L1125-L1169) — `TestReadStateAndUsedOnlyContext`: state values and events, subagent and state-only lines, used-only context.
3. <a id="source-3"></a> [Fold](../../internal/agentsession/apply.go#L464-L654) — `applyLine`, `applyReportGroups`: the conversation reset, context and state.
4. <a id="source-4"></a> [Record](../../internal/agentsession/record.go#L315-L645) — `ObservedState`, `ObservedContext` with optional size and percent, the state and context checks in `Validate`.
5. <a id="source-5"></a> [Fold regressions](../../internal/agentsession/apply_test.go#L897-L1147) — `TestApplyFoldsTheAgentState`: order cases, subagents, used-only context, line and details text; `TestApplyClearsACodexFailureOnlyOnACompletedRequest`: recovery and its negatives; state validation cases at L423-L424.
6. <a id="source-6"></a> [Public view](../../internal/agentsession/status.go#L224-L256) — `StateView` and `StateText`. Display formatting starts with `ObservedView.Lines` at L784 and uses `ContextView.text` and `Status.Line`.
7. <a id="source-7"></a> [Shape regressions](../../cmd/yoloctl/box_session_test.go#L102-L197) — `statusFixture`, `checkConversationShape` with the state keys.
8. <a id="source-8"></a> [Chat state](../../internal/chatui/runtime.go#L85-L114) — `RuntimeState`, the state constants, `SourceActivity`; `RuntimeContext.text` at L390, `runtimeRows` at L409, `stateOf`, `stateText`, `stateTag`, `failureLabels` at L564-L572.
9. <a id="source-9"></a> [Panel tag](../../internal/chatui/roster.go#L386-L567) — `memberCard`, `rosterFailure`; the adapter in cmd/yoloctl/chat_participant_runtime.go `participantRuntime`.
10. <a id="source-10"></a> [Chat regressions](../../internal/chatui/agent_state_test.go#L1-L230) — `TestReportedStateRowAndTag`, `TestStateFallsBackToActivity`, `TestParticipantsRendersUnclassifiedFailure` and `TestParticipantsRendersClassifiedFailureAtSidebarWidths`; used-only text in ui_package_test.go `TestRuntimeContextText`.
11. <a id="source-11"></a> [Activity gate](../../internal/chatui/telemetry.go#L137-L152) — `boxActivity`: `participantBox`, `spacetelemetry.ActivityCurrent` and the tracker's `State`.
12. <a id="source-12"></a> [Claude main prompt evidence](../../helpers/agent-observe/src/claude.rs#L152-L264) — `add_prompt` and `hook`.
13. <a id="source-13"></a> [Claude failure mappings](../../internal/agentprofile/builtin/claude.yaml#L75-L85) — `session.observe.errors`.
14. <a id="source-14"></a> [Category labels](../../internal/agentfailure/category.go#L7-L49) — `Category.Labels`, `ValidCode`.
15. <a id="source-15"></a> [Prompt state fold](../../internal/agentsession/prompt_state.go#L10) — `applyReportedState`, `applyCodexTurn` and `classifyPromptFailure`.
16. <a id="source-16"></a> [Codex failure mappings](../../internal/agentprofile/builtin/codex.yaml#L94) — `session.observe.errors`.
17. <a id="source-17"></a> [Codex refresh read](codex-refresh-read.md) — the exact-turn read.
18. <a id="source-18"></a> [OpenCode failure mappings](../../internal/agentprofile/builtin/opencode.yaml#L44-L58) — `opencode_root_failure` and its built-in categories; the exact set is `ValidOpenCodeCode` in internal/agentfailure/category.go.
19. <a id="source-19"></a> [OpenCode fold regression](../../internal/agentsession/opencode_failure_test.go#L11) — prompt pair, record reload, unmapped codes, stale samples and fresh activity.
20. <a id="source-20"></a> [Pi session and settlement](../../internal/features/pi-recipe-observe.mjs#L133-L221) — failure clearing and branch navigation.
21. <a id="source-21"></a> [Pi holder and label](../../cmd/yoloctl/session_pi_observe.go#L84-L126) — `readPiHolderEvidence`, `piFailureView`.
22. <a id="source-22"></a> [Pi failure mapping](../../internal/agentprofile/builtin/pi.yaml#L35-L39) — `holder_failure`.
