# Codex hook reporter

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; query version from initialize `f28bf6f93e5c002fd127e67c6c671c7aadc5bad2` and accompanying changes; states, tokens used and the refresh read `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; completed-request recovery `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited symbols when changing behavior. Plan read `65dd264399a08fe8ba5971a9223ca3d8cc27177e` and accompanying changes. The Rust reporter, with reset credits and usage allowed, `f8465fa051bbebe154f5fa9d3ee4cee44a29be3e` and accompanying changes. The plan read without the thread's values on `f03e70a9ab28e56bdf5fd43f76c5a4db823c4aac` and accompanying changes. Shared-daemon recovery and upgrade priorities verified at `9703eb48`. The team file reminder hooks on `d4bbc4db10e7fbaf3a8ab3edeaa9e321d360fe9d`.

[FACT] The `yolo.agent.observe-codex` feature installs three links to the
box's reporter, `/opt/yoloctl/box-programs/agent-observe`:
`/usr/local/libexec/yoloctl/agent-observe-codex`, which runs it in Codex hook
mode, `agent-observe-codex-query` for the controller's refresh read, and
`agent-prompt` for profiles that still select `YOLOCTL_PROMPT_FILE`.
The built-in Codex adapter uses the requirements file in both modes.
[15](#source-15) [19](#source-19) The
name a link is called by selects the mode. The build runs nothing and needs no
interpreter. [1](#source-1) [2](#source-2)

[FACT] It writes `/etc/codex/config.toml`, Codex's System configuration layer,
with only a hooks table: one reporter hook per kept event, `SessionStart`,
`Stop`, `SessionEnd`, `SubagentStart`, `UserPromptSubmit`, `PostModelRequest`
and `PermissionRequest`. The unfiltered `SessionStart` group also runs
`agent-prompt` synchronously. The `SessionStart` and `UserPromptSubmit`
groups end with the synchronous team file reminder,
`/opt/yoloctl/box-programs/yolo-team facts --hook codex`, which is inert
without a manager or coordinator selector (see
[team board](team-board.md)). Codex runs System hooks as managed hooks
without a per-hook trust prompt. Reporter hooks are async except
`SessionEnd`, which Codex always runs synchronously; it carries
`timeout = 2`, and the writer bounds itself to a 0.5 s lock wait. The file
sets no feature flag, model or approval key, and the account's own
`~/.codex/config.toml` and `hooks.json` are never written.
[1](#source-1) [3](#source-3)

[FACT] In `codex` mode the writer keeps the hook event, `session_id` lowered
to a canonical UUID (dropped otherwise), `source` on `SessionStart` from the
reader's list (startup, resume, fork, clear, compact) and the `model` slug.
`SubagentStart` lines are marked as subagent evidence. Main
`UserPromptSubmit` and `Stop` can carry the turn UUID as `prompt_id`.
`transcript_path`, `cwd` and `permission_mode` are discarded. Unknown events
write nothing. The older 0.164 vectors have no scoped turns. [4](#source-4) [5](#source-5) [6](#source-6)

[FACT] The hooks also report the state and the tokens used:
- `UserPromptSubmit` is `working` and a main `Stop` is `idle`.
- `PermissionRequest` is a state-only `waiting_permission` line, without the
  child's session when a child agent asked: a child's approval waits for the
  user like the main thread's. The next main line with a state replaces it,
  so a refresh read of the main thread can clear a wait a child still holds.
- `PostModelRequest` gives `ctx_used` from `token_usage.total_tokens`,
  `failed` or `working` for a failed or completed attempt. For a tracked
  turn the fold uses only its context. Older reports without a turn ID
  keep the legacy attempt state and recovery behavior. Attempt lines
  carry no error code. [11](#source-11)
- A child agent's prompt submit or model request writes nothing.
- Prompts, tool input and error text are never kept.

Codex context is therefore tokens used only: no window, no percentage.
[4](#source-4) [5](#source-5) [6](#source-6) [11](#source-11)

[FACT] On a main `SessionStart` or `Stop` the writer then queries the box's
own Codex app-server daemon:
- **Where:** the directory `/tmp/codex-daemon-<uid>` opened without following
  links, owned by the user with mode 0700; at most 16 user-owned sockets in
  it, tried in name order.
- **Bound:** 500 ms in total. The connection never waits for an accept:
  a daemon whose listen queue is full is skipped at once, like a refused or
  resetting socket.
- **Read:** SO_PEERCRED must name a process of this user whose argv is
  `codex app-server`; then one WebSocket upgrade of `/rpc`, `initialize`, and
  one `thread/read` with `includeTurns: false` for exactly the hook's thread.
  Notifications and server requests are never answered.
- **Recorded only** when the peer is the same process afterwards, the thread ID
  is exact, its status is idle or active and both `model` and an enumerated
  `reasoningEffort` are present: a `query` line with the model and effort,
  labelled with the thread's `session_id`. It also carries `version` when the
  `initialize` response's `userAgent` begins with a `CLIENT/VERSION` token
  whose version is a bounded dotted number, such as `codex-tui/0.166.0` →
  `0.166.0`. The client name is not pinned; anything else writes no version.
  After a `SessionStart` it also carries the state: `idle`, or `working`,
  `waiting_permission` or `waiting_input` from the active flags. After a
  `Stop` it carries none, since the daemon may still call a finishing turn
  active.
- **Plan, after a main `Stop` only:** the `query` line is written as soon as
  that `thread/read` succeeds with both values. Once the peer has returned the exact thread,
  idle or active, the same connection sends one
  `account/rateLimits/read`, also when the thread's model or effort is
  missing. A full thread read with `reasoningEffort: null` and a model reports a default without a concrete level. A filtered or missing field cannot fill a pair. Once it is sent, no
  other socket is asked, whatever the reply. The request carries
  `excludeResetCreditDetails: true` (Codex skips its reset-credit detail
  request) under its own two-minute wait: the
  hook is async, so no turn waits, and Codex asks OpenAI (534-602 ms
  measured). A reply with a usable window becomes a separate `plan` line,
  stamped when it arrived and carrying only the thread and its plan:
  `rateLimits` `primary`/`secondary` as windows named by length (300 min
  `5h`, 10080 `week`, else `1.5h`, `1 day`) with `usedPercent` (over 100
  too) and `resetsAt`, `planType`, `credits` `unlimited` and a decimal
  `balance`, `reset_credits` from `rateLimitResetCredits.availableCount`
  (any positive count of its i64; absent at zero) and `usage_allowed: false` when
  `ordinaryUsageAllowed` is false (absent otherwise); nothing else. yoloctl
  never spends a credit. A failed, refused, slow or windowless reply, or a
  changed peer, writes no `plan` line, so the stored plan keeps its time.
  [12](#source-12) [13](#source-13)

Nothing else is written. The socket name is not pinned: a daemon that moves
its directory makes Codex boxes report the hook's model only, silently. A
launch with `--no-daemon`, `--profile` or a `-c` override other than boolean
`features` keys, `suppress_unstable_features_warning` or
`tui.fullscreen_transcript` runs no daemon, so it also reports model only.
The `thread/read` fields used are unchanged between Codex 0.164.0 and 0.165.0.
[4](#source-4) [6](#source-6) [7](#source-7) [8](#source-8)

[FACT] A later TUI reuses a running daemon without comparing its
environment. There is no daemon reaper: a box that stops with its session
ends the daemon with its container; in one that does not (it needs recreate),
a daemon can outlive its launch and a later TUI may reuse it ([stop-box](stop-box.md)).
A stale socket file a killed daemon leaves is refused and skipped. [6](#source-6) [9](#source-9)

[FACT] A prestarted daemon uses its own launch environment for hooks, even
when a later holder supplies a new generation or `YOLOCTL_PROMPT_FILE`.
Without the current values, the reporter can miss current-generation
reports and a copied profile using the prompt hook can miss startup instructions. If a confirmed
prestarted local Codex daemon is using an old hook environment, run
`yoloctl box restart NAME --space SPACE --no-autoupdate` so the next holder and
daemon start together. The restart follows the box's normal saved-thread
policy. [4](#source-4) [14](#source-14) [15](#source-15) [16](#source-16)
[17](#source-17)

[FACT] The controller also reads each box's daemon at refresh time, through
the writer's `codex-query` mode, which can read the tracked turn's final
result [10](#source-10).

## Upgrade promise

Keep Codex's stock shared daemon for eligible managed local launches. When a
Codex update causes a regression, fix hooks and startup instructions, default
AIRC queue delivery, and saved-thread resume first. Show daemon readings and
opt-in idle-wait or active-turn delivery as unavailable when their required
evidence is missing. Keep the original time on any earlier reading.
[1](#source-1) [10](#source-10) [14](#source-14) [17](#source-17)
[18](#source-18)

## Sources

1. <a id="source-1"></a> [Codex observe feature](../../internal/features/agent_observe.go#L18-L99) — `teamFactsHook`, `agentObserveCodexTOML`, `agentObserveCodexInstallDockerfile`; `agentObserveLinks` at L155; agent_observe_codex_test.go `TestAgentObserveCodexHooksTOML`.
2. <a id="source-2"></a> [Feature tests](../../internal/features/agent_observe_codex_test.go#L1) — Claude recipe golden, TOML schema and links.
3. <a id="source-3"></a> [Feature registry](../../internal/features/features.go#L123) — `yolo.agent.observe-codex`.
4. <a id="source-4"></a> [Writer](../../helpers/agent-observe/src/codex.rs#L42-L339) — `record`, `hook`, `query_daemon`, `daemon_sockets`, `identity`, `connect` (non-blocking); the WebSocket client `Client` at L342, its peer check `peer` at L499 and `run` at L531.
5. <a id="source-5"></a> [Codex vectors](../../internal/agentsession/observe/testdata/codex-0.164-synthetic/expected.jsonl#L1-L8) — synthetic payload lines.
6. <a id="source-6"></a> [Writer regressions](../../helpers/agent-observe/reporter_linux_test.go#L451-L502) — `TestAgentObserveCodex` against a fake app-server: the thread's values, a peer that is not `codex app-server`, a slow daemon left at 500 ms; `TestAgentObserveCodexRead` at L703: which hooks ask and how many plan reads, a thread with a null effort, a refused plan read with a second socket, another or an unloaded thread, a stale socket, a shared daemon directory, a failed or slow plan read; the 0.164 payloads in `TestAgentObserveFixtures`.
7. <a id="source-7"></a> [Codex 0.165 daemon exclusion](https://github.com/openai/codex/blob/rust-v0.165.0/codex-rs/tui/src/daemon_startup.rs#L61) — overrides that run no daemon.
8. <a id="source-8"></a> [Codex 0.165 `--no-daemon`](https://github.com/openai/codex/blob/rust-v0.165.0/codex-rs/tui/src/cli.rs#L87) — the explicit switch.
9. <a id="source-9"></a> [Stop-box start modes](stop-box.md) — the reaper is gone.
10. <a id="source-10"></a> [Codex refresh read](codex-refresh-read.md) — the controller's scheduler, targets and writer mode.
11. <a id="source-11"></a> [State fold](../../internal/agentsession/apply.go#L403-L426) — legacy attempt recovery and the tracked turn dispatch; `applyCodexTurn` in prompt_state.go.
12. <a id="source-12"></a> [Plan read](../../helpers/agent-observe/src/codex.rs#L689-L771) — `window_name`, `balance`, `codex_plan`; `LIMITS_WAIT` at L38, the limits stage of `run` at L531, the plan line in `hook` at L119; the `windows` unit test; reader `PlanLine` in internal/agentsession/observe/read.go and `TestReadAcceptsAPlanLineOnlyWithItsThreadAndPlan` in its observe_test.go; testdata/codex-0.172-plan-synthetic read in helpers/agent-observe/reporter_linux_test.go `TestAgentObserveFixtures` and observe_test.go `TestReadAcceptsTheCodexPlanVectorsWithASlowAnswer`.
13. <a id="source-13"></a> [Reset credits](../../helpers/agent-observe/src/codex.rs#L760-L769) — `codex_plan`'s `reset_credits` and `usage_allowed`; the read's `excludeResetCreditDetails` at L588, unit test `reset_credits_and_usage_allowed` at L865; `PLAN_KEYS` in src/writer.rs L31 with `long_lines_lose_the_session_group_then_the_plan_group`; helpers/agent-observe/reporter_linux_test.go `TestAgentObserveFixtures` on testdata/codex-0.174-plan-synthetic with the request's parameters; reader `TestReadAcceptsTheCodexResetCreditVectors` in internal/agentsession/observe/observe_test.go; field names from app-server-protocol `v2/account.rs` `GetAccountRateLimitsParams`, `GetAccountRateLimitsResponse`, `RateLimitResetCreditsSummary` (rust-v0.174.0).
14. <a id="source-14"></a> [Codex 0.177.1 daemon](https://github.com/openai/codex/blob/rust-v0.177.1/codex-rs/app-server-daemon/README.md#L13-L26) — shared clients use the daemon's original environment.
15. <a id="source-15"></a> [Startup prompt hook](../../helpers/agent-observe/src/prompt.rs#L10-L28) — `hook` and `read_prompt` read the launch's `YOLOCTL_PROMPT_FILE`.
16. <a id="source-16"></a> [Session-aware restart](../../cmd/yoloctl/agentbox.go#L3117-L3168) — `newAgentboxRestartCmd` and `--no-autoupdate`, verified at `b2a4c8191` with these changes.
17. <a id="source-17"></a> [Saved conversations](agent-conversations.md) — regular restart keeps the box's resume policy.
18. <a id="source-18"></a> [Codex delivery modes](airc-upstream.md) — default queue, opt-in idle-wait and active-turn, and pending-delivery recovery.
19. <a id="source-19"></a> [Prompt route](../../cmd/yoloctl/agent_prompt.go#L21-L44) — `sessionPromptProfile`, verified at `df91933d7` and accompanying changes.
