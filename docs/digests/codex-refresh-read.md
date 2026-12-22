# Codex refresh read

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes.
Attempt budgets re-read at `c6eca54e3cbaaba438bc3cd130a6d19e115ff5c5` and accompanying changes.
The Rust reporter's refresh mode at `859b9e0d8dfba218fc0ca63051cb69c01a251b10` and accompanying changes.

[FACT] The controller also reads each Codex box's daemon while someone looks.
- **Trigger:** a finished `box.inventory` or `box.list` read wakes a
  controller-daemon scheduler, which runs at most once per minute however many
  viewers read; reads never wait for it.
- **Admission:** each run goes through the storage-maintenance admission, so
  it skips a draining or uncertain controller and yields to every admitted
  mutation.
- **Targets:** a short-lived `controller-internal observe-codex` worker takes
  every box whose profile reports through `yolo.agent.observe-codex`, whose holder runs with
  the tracked launch's token and whose launch is `launched`. Its thread is the
  conversation `box session` shows after folding this launch's live reports:
  the current one, else the assigned one, so a learn launch's first report and
  a switch are followed. Each box's probe and fold share one 3 s budget: the
  fold's read gets a `box session` command's live-read budget, ended by the
  box's deadline when that comes first and by the worker's cancellation. [1](#source-1) [4](#source-4)
  [5](#source-5)
- **Read:** one box at a time, it runs `agent-observe-codex-query GEN THREAD [TURN]`
  as the sandbox user through the confined SSH endpoint `box exec` uses.
  Each 10 s attempt covers the connection and reply. A silent box is skipped.
  The pass continues to later boxes and yields to mutations. There is no
  overall time limit. The read creates no receipt and holds no box lock.
- **Writer:** the generation, thread and optional turn come as validated
  argv (a decimal generation and lowercase UUIDs); invalid arguments write nothing
  and exit 0, like every other failure (the controller ignores the status). The read keeps the peer
  binding and the CURRENT-only rule and appends a `query` line with the state,
  labelled with the thread, to the existing generation directory; with no
  daemon it writes nothing. The fold applies it only while that thread is
  still the box's conversation, so a switch during a run drops it.
  It never asks for the plan limits; only a main Stop hook does.
[1](#source-1) [2](#source-2) [3](#source-3)

[FACT] The profile's `codex_failed_turn` source adds the turn ID only if
the current live launch has a tracked prompt with no settled outcome. If
`thread/read` reports that thread idle, the verified peer gets one
`thread/turns/list` under the existing optional daemon-read budget, for the
latest turn with `limit: 1` and `itemsView: notLoaded`. The ID must match
exactly. Completion and interruption yield idle. Failure can carry a
symbolic `codexErrorInfo` string, without provider text or message items.
An unsupported method, missing or different turn, unreadable reply or
active thread leaves the final unconfirmed. Existing state and metadata
reads still work. Model attempts and retry notifications have no final code.
The next eligible inventory refresh can check an unresolved turn again.
The exact idle thread can supply a final even when model or effort is
unset. A refresh scoped to a turn updates state only for that turn. Its
metadata carries the refresh's start time. A query replaces each model,
effort or version reading for the thread only if it was observed at least
as recently. A synthetic App Server round trip exercises the request and
its refusals. [3](#source-3) [5](#source-5) [6](#source-6) [7](#source-7) [8](#source-8) [9](#source-9)

## Sources

1. <a id="source-1"></a> [Codex daemon read](../../cmd/yoloctl/controller_codex_observe.go#L1) — `scheduleCodexObserve`, `collectCodexObservation`, `codexObserveTargets`, `readCodexTargets`, `codexObserveExec`; `Server.ReadFinished` in internal/controller/server.go.
2. <a id="source-2"></a> [Daemon read regressions](../../cmd/yoloctl/controller_codex_observe_test.go#L1) — coalesced inventory storm, uncertain controller, non-blocking read, live folded targets (first report, switch, exited holder), per-box fold budget and read budget.
3. <a id="source-3"></a> [Writer refresh mode](../../helpers/agent-observe/src/codex.rs#L166-L213) — `query`; peer binding in `Client::peer` and `run`, `turn_result` at L599; the link `AgentObserveCodexQuery` in internal/features/agent_observe.go.
4. <a id="source-4"></a> [Holder probe](../../cmd/yoloctl/box_session.go#L164-L181) — `probeBoxSession`; `resetObservationViewBudget` in cmd/yoloctl/session_observe.go.
5. <a id="source-5"></a> [Conversation view](../../internal/agentsession/status.go#L469-L664) — `Describe`: the read-time fold and `LiveLaunch`.
6. <a id="source-6"></a> [App Server turn history and state](https://learn.chatgpt.com/docs/app-server#list-thread-turns) — `thread/turns/list` request and item-free view. The v0.172.0 schema exposes the typed result.
7. <a id="source-7"></a> [Writer regressions](../../helpers/agent-observe/reporter_linux_test.go#L451-L502) — `TestAgentObserveCodex`: the controller's read with an exact failed turn and its code, and invalid arguments writing nothing.
8. <a id="source-8"></a> [Metadata fold](../../internal/agentsession/apply.go#L399-L460) — `applyLine` query branch.
9. <a id="source-9"></a> [Metadata regression](../../internal/agentsession/apply_test.go#L1213) — `TestApplyKeepsNewerMetadataWhenOlderQueryAppendsLast`.
