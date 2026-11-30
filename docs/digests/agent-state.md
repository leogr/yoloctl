# Agent state and used-only context

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; stale-read note `1d265df3cfae49026ec4202fe88e9cce83ad1ca9`; kept state across failed or missed reads at `7347d60dd0dc7af0eef615736c72e73ef3df6db8` and accompanying changes; re-read cited symbols when changing behavior.

[FACT] A report may carry an enumerated `state`: `working`, `idle`,
`waiting_permission`, `waiting_input`, `waiting_dialog` or `failed` (an API
error the agent reported: a Claude turn ended on one, or one Codex model
request failed). The reader accepts it on SessionStart, SessionEnd,
Stop, `statusline`, `query`, UserPromptSubmit, Notification, StopFailure,
PostModelRequest and PermissionRequest lines, never on subagent evidence.
Notification and PermissionRequest lines carry only a state: a model, effort,
source or context rejects them. As with efforts, any other value rejects the
line; a writer drops values it does not know before writing. Context may come
from `statusline`, `query` and PostModelRequest lines, and `ctx_used` alone is
a context of unknown size (`Size` 0, `Percent` -1). [1](#source-1) [2](#source-2)

[FACT] The fold keeps the launch's latest accepted state with its
source (`hook`, `statusline` or `query`), the agent's time and the read time.
One rule resolves a wait: a `statusline` or `query` line without a state turns
`waiting_*` into `working`, since Claude's status line hides while a prompt is
open and runs on the next assistant message. A completed Codex model request
(a PostModelRequest line reporting `working`) only clears `failed`, and only
when its session is the folded conversation (current, else assigned):
otherwise it changes no state, so a completion recorded after a Stop or a
wait leaves it. Only the Codex writer emits model requests. This is a writer contract.
A Codex Stop still reports `idle` over an unrecovered attempt failure. Nothing else changes a state
without reporting one; subagent lines are skipped before any value; a new
launch starts unknown. A stored context of unknown size has no `size` or
`percent`, and `Validate` requires a known state kind and source.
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

[FACT] The public view adds `observed.state` (`{kind, source, at,
read_at, category?}`); `context.size` and `context.percent` are omitted when unknown, so
`box show`, `box list` and `box session` share one shape.
`box session` prints `state waiting for permission (agent-reported by hook …)`
and `context 172000 tokens used`; its summary line names the state the same
way. It has no telemetry and shows reported state only. [6](#source-6) [7](#source-7)

[FACT] The chat Details card shows known failures with the report's time and
source, for example `Provider rate limit reached · reported at 14:02`. The
Participants panel tags a wait beside the name, and a known failure fits on
the second row in the error tone. At widths too narrow for the full label,
the row keeps its usual role text and the full cause remains in Details.
An unknown cause leaves the label blank. A failed or partial inventory read
keeps the last entry until its read is two minutes old. Older reads leave it out. The dot still shows activity. Context without a size
reads `40k used`. [8](#source-8) [9](#source-9) [10](#source-10)

[FACT] Only when the launch reported no state, the chat view falls back to
the box's presence activity (the shared tracker behind the pulsing dot, gated
by current telemetry and inventory): active is `working`, idle is `idle`,
unknown is no row. The card marks it as from the box's activity; it is never a
wait or a failure, so it is never tagged, and agentless boxes have no state.
[8](#source-8) [11](#source-11) [10](#source-10)

## Sources

1. <a id="source-1"></a> [Reader](../../internal/agentsession/observe/read.go#L86-L113) — `Context.Valid`, the `State*` constants, `ValidState`, `Waiting`; `stateEvents`, `contextEvents`, `stateOnlyEvents` at L478-L486, `wireEvent.context` at L451-L470, `parseLine` at L494-L555.
2. <a id="source-2"></a> [Reader regressions](../../internal/agentsession/observe/observe_test.go#L985-L1029) — `TestReadStateAndUsedOnlyContext`: state values and events, subagent and state-only lines, used-only context.
3. <a id="source-3"></a> [Fold](../../internal/agentsession/apply.go#L230-L369) — `applyLine`: the conversation reset, context and state.
4. <a id="source-4"></a> [Record](../../internal/agentsession/record.go#L1-L631) — `ObservedState`, `ObservedContext` with optional size and percent, the state and context checks in `Validate`.
5. <a id="source-5"></a> [Fold regressions](../../internal/agentsession/apply_test.go#L708-L958) — `TestApplyFoldsTheAgentState`: order cases, subagents, used-only context, line and details text; `TestApplyClearsACodexFailureOnlyOnACompletedRequest`: recovery and its negatives; state validation cases at L297-L298.
6. <a id="source-6"></a> [Public view](../../internal/agentsession/status.go#L170-L202) — `StateView`, `StateText`; `ContextView.text` at L546, `Lines` at L507, `Line` at L559.
7. <a id="source-7"></a> [Shape regressions](../../cmd/yoloctl/box_session_test.go#L101-L190) — `statusFixture`, `checkConversationShape` with the state keys.
8. <a id="source-8"></a> [Chat state](../../internal/chatui/runtime.go#L35-L93) — `RuntimeState`, the state constants, `SourceActivity`; `RuntimeContext.text` at L353, `runtimeRows` at L372, `stateOf`, `stateText`, `stateTag` at L449-L512.
9. <a id="source-9"></a> [Panel tag](../../internal/chatui/roster.go#L267-L346) — `memberCard`, `rosterFailure`; the adapter in cmd/yoloctl/chat_participant_runtime.go `participantRuntime`.
10. <a id="source-10"></a> [Chat regressions](../../internal/chatui/agent_state_test.go#L1-L197) — `TestReportedStateRowAndTag`, `TestStateFallsBackToActivity`, rendered failure/unknown cases; used-only text in ui_package_test.go `TestRuntimeContextText`.
11. <a id="source-11"></a> [Activity gate](../../internal/chatui/telemetry.go#L124-L139) — `boxActivity`: `participantBox`, `spacetelemetry.ActivityCurrent` and the tracker's `State`.
12. <a id="source-12"></a> [Claude main prompt evidence](../../internal/agentboximage/claude-observe.py#L100-L131) — `record_prompt` and `hook`.
13. <a id="source-13"></a> [Claude failure mappings](../../internal/agentprofile/builtin/claude.yaml#L77-L87) — `session.observe.errors`.
14. <a id="source-14"></a> [Category labels](../../internal/agentfailure/category.go#L7-L36) — `Category.Labels`, `ValidCode`.
15. <a id="source-15"></a> [Prompt state fold](../../internal/agentsession/prompt_state.go#L10-L173) — `applyReportedState`, `startPrompt`, `foldPromptReport`, `deferPromptReport` and `classifyPromptFailure`.
