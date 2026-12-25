# Claude status line and hook reporter

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; test citations re-anchored on `9e0761f5f103449b59a79176c30bc3bcfbab12b0` and accompanying changes; plan and session groups on `65dd264399a08fe8ba5971a9223ca3d8cc27177e` and accompanying changes; Claude question correlation and recipe placement on `9932541254f4cde3b3e82b0d5537f28cba179ce7` and accompanying changes; the Rust reporter in the box program set on `859b9e0d8dfba218fc0ca63051cb69c01a251b10` and accompanying changes; the team file reminder hooks on `d4bbc4db10e7fbaf3a8ab3edeaa9e321d360fe9d`; re-read cited symbols when changing behavior; conversation retention re-verified on `c002090ed` and accompanying changes.

[FACT] The Claude profile requires `yolo.agent.observe` and names it as
`session.observe.push`. Its `observe.identity: statusline` lets a main status
line name the active conversation even after the initial start report rotates
out. A push feature must also appear in `requires_features`.
The removed `session.observe_feature` key fails validation with a rename
message. Every Claude box composes the feature whatever its declared features.
An existing box gets it with its next recreate, because the composed image
changes. No create-time prefill or opt-in remains. [1](#source-1) [2](#source-2)

[FACT] The feature's managed drop-in, `40-yoloctl-agent.json`, sets two things:

- a `statusLine` command, `agent-statusline`, without `refreshInterval` or
  `padding`;
- SessionStart, SessionEnd, PostModelSwitch, Stop, UserPromptSubmit,
  Notification, StopFailure and PermissionRequest command hooks,
  `agent-observe`, plus PermissionDenied, PostToolUse and PostToolUseFailure
  for AskUserQuestion only. The observation hooks are `async`. The same
  `SessionStart` group includes the synchronous `agent-prompt` hook for
  the box's startup instructions. The `SessionStart` and
  `UserPromptSubmit` groups end with the synchronous team file reminder,
  `/opt/yoloctl/box-programs/yolo-team facts --hook claude`, inert without
  a manager or coordinator selector (see [team board](team-board.md)). The
  feature writes this file during image composition.

All three paths link to the reporter, `/opt/yoloctl/box-programs/agent-observe`,
a static program in the box's read-only program set. The name a link is called
by selects the mode: `agent-observe` is the Claude hook with its question
correlation, `agent-statusline` the status line and `agent-prompt` the
startup hook. The image needs no
interpreter. [3](#source-3) [13](#source-13) [15](#source-15)

[FACT] Fields each line keeps; the writer drops anything else:

- Hooks: event, session ID, start source, model, effort level, subagent flag,
  the asked name and the source of a model switch, state, parent PID, UTC time and `dur_ms`. Notification keeps only state
  and its envelope (event, session ID, PID, time and duration).
- Status lines: event `statusline`, `wrapped`, an optional `handover` reason,
  session ID, the full selection read of `model.id` and the presence and value of `effort.level`, `model.display_name` beside a kept ID, `version` and `dur_ms`. A model-only hook cannot fill the selection; a switch waits for the next full status line. Context is
  `context_window_size` with an integer `used_percentage` (kept only as a pair).
  `ctx_used` is the sum of `current_usage` input, cache-creation and cache-read
  tokens, kept only when all three are integers (the documented basis of the
  percentage).
- Values the reader would refuse are left out, not written as invalid: an
  effort outside the reader's enumeration, or a non-printable model, model
  name or version.
[4](#source-4) [5](#source-5)

[FACT] A status line also keeps two optional groups. The plan:
`rate_limits.five_hour` and `seven_day` as windows `5h` and `week`, with the
used percent rounded (no 100 cap) and `resets_at`. The session:
`cost.total_cost_usd`, always marked `cost_est` (no Claude report proves
API-key billing: a new subscription reports a cost before its first plan
windows), `total_lines_added`/`removed`, and `prompt_cache` `warm` and
`expires_at`. A reset or expiry a box record cannot store (year 10000 or
later) is left out alone. Before a line would pass 4096 bytes the session
group is left out, then the plan, so they never cost the fields above.
The status-line records omit session name, prompt ID, paths and other cache details.
[12](#source-12)

[FACT] Main hooks map UserPromptSubmit to `working`, StopFailure to `failed`,
and Stop to `idle`, or `working` if either `background_tasks` or `session_crons`
is a non-empty array. An unpaired `permission_prompt` Notification maps to
`waiting_permission`. Notification maps `agent_needs_input` to `waiting_input`, both
`elicitation_dialog` and `elicitation_url_dialog` to `waiting_dialog`, and
`idle_prompt` to `idle`. Other notification types write nothing. Subagent-tagged
hooks carry no state; their notifications are omitted. Prompts, messages, tool
input, error text, task/cron contents and paths are never recorded. The Claude
image layer carries the prompt UUID on the main submit, notifications and
final hooks when present, plus a recognized symbolic failure code. [14](#source-14)
[4](#source-4) [9](#source-9)

[FACT] An AskUserQuestion PermissionRequest saves a digest of its session and
prompt IDs in the launch's `events.lock`. A matching `permission_prompt`
Notification reports `waiting_input`. An ordinary request, question outcome
or turn end for that prompt clears the marker. The shared writer's lock
covers the comparison and append. [9](#source-9) [14](#source-14)

[FACT] Claude Code 2.1.312 D6-derived fixtures cover UserPromptSubmit, Stop
with/without background tasks and idle_prompt. A+ captures add Bash and
AskUserQuestion Notifications. Both are `permission_prompt`; only the
paired PermissionRequest names the tool. The fixture replays the captured
question pair. Cron, other wait types and failure remain synthetic.
A+ used an exec'd Claude with prompts on and session-only capture hooks;
Notifications arrived about six seconds after unanswered prompts. Separately,
the earlier reporter showed and cleared `waiting_permission` for AskUserQuestion. Neither
proves elicitation/input delivery or managed tool-permission prompting. These
are version/run observations, not timing guarantees; the reporter inherits
Claude's notification timing. [9](#source-9) [10](#source-10) [11](#source-11)

[FACT] As the status line, the writer:

1. reads stdin once (at most 1 MiB);
2. looks up `statusLine.command` of type `command` in
   `$CLAUDE_CONFIG_DIR/settings.json`, or `~/.claude/settings.json` when that
   variable is not absolute. The file must be a regular file of at most
   1 MiB, opened non-blocking, holding JSON after an optional UTF-8
   byte-order mark. Anything else means no user command;
3. stages the payload as fd 0: an unnamed `O_TMPFILE` in `/tmp` first, then a
   non-blocking pipe if the payload is under 64 KiB. Otherwise the hand-over
   is skipped with `handover` `too-large` or `unavailable`;
4. records the line, then `exec /bin/sh -c` on the user command with
   `YOLOCTL_STATUSLINE_WRAPPED=1` set. The exit status and output are that
   command's. The command gets the environment as received with only the
   marker added, and the signals, descriptors and working directory as the
   reporter received them.

Without a user command it prints nothing and exits 0. A missing generation or
a failed record still hands over. With the marker already set it does
nothing, so a user command naming the wrapper cannot recurse. Project and
local status lines are not run: Claude runs those only in trusted workspaces,
and the wrapper cannot apply that trust decision. [4](#source-4) [6](#source-6)

[FACT] devOpUs's S0 capture of Claude Code 2.1.311, in one disposable box:

- SessionStart carries `model` only on an interactive startup. Resume, clear
  and `-p` startups have none.
- Stop and status line payloads carry `effort.level`.
- `-p` sessions run no status line and recorded no async Stop.
- `memfd_create` and `/dev/shm` `O_TMPFILE` are refused in the confined box;
  `/tmp` `O_TMPFILE` works.

[FACT] opus3's capture of Claude Code 2.1.357 in a terminal, without an account
and with a stand-in for its API (one case, `sdk`, from 2.1.356):

- A new start names the full ID it runs on, also for `sonnet`, `haiku` and
  `opus`. For `sonnet[1m]` and `opusplan` it names `claude-sonnet-5-6`.
- PostModelSwitch carries `to_model`, the asked name as `requested_model` (null
  for the list's Default) and a `source`: `command` for a typed `/model`,
  `picker` for the list, `sdk` for a program. The hooks reference also has
  `auto`, Claude's own change, which was not captured. [16](#source-16)

The captured payloads are repository fixtures: the reporter's test reads
its lines for them as the reader reads `expected.jsonl`, and the Go reader
test parses that file. The Stop line carries `prompt_id`, as the Claude hook
writes it. They are
facts of that version, not a contract. [6](#source-6) [7](#source-7) [8](#source-8)

## Sources

1. <a id="source-1"></a> [Profile](../../internal/agentprofile/profile.go#L230-L300) — `ObserveSpec`, `PushFeature`, `LegacyObserveFeature`; validation at L699-L740; `requires_features` and `session.observe` in builtin/claude.yaml L53–L76.
2. <a id="source-2"></a> [Requirement regressions](../../cmd/yoloctl/session_observe_test.go#L494-L522) — `TestEveryClaudeBoxRequiresItsReporter`; profile cases in internal/agentprofile/profile_test.go (`session-observe-*`); the older container's recreate note in `TestLaunchCarriesTheGenerationOnlyWhenObservable`.
3. <a id="source-3"></a> [Feature](../../internal/features/agent_observe.go#L18-L171) — `teamFactsHook`, `agentObserveEvents`, `agentObserveQuestionEnd`, `agentObserveSettingsJSON`, `agentObserveLinks`, `agentObserveInstallDockerfile`; the finished file in agent_observe_test.go `TestAgentObserveSettingsAreTheFinishedFile`, links in `TestAgentObserveInstall`.
4. <a id="source-4"></a> [Reporter fields](../../helpers/agent-observe/src/claude.rs#L19-L150) — `EVENTS`, `EFFORTS`, `notification_state`, `record`; `statusline_record` L270, `used_tokens` L336; `write` and `locked` in src/writer.rs L83-L119, `user_command` in src/statusline.rs L68, `stage` L119, `pipe` L140, `run` L33, `hand_over` L165; the C `main` in src/main.rs.
5. <a id="source-5"></a> [Field regressions](../../helpers/agent-observe/reporter_linux_test.go#L230-L307) — `TestAgentObserveFixtures`: the reporter's lines for the fixture payloads, read by the reader's own line check, give the observations of their expected lines; unit tests in src/claude.rs.
6. <a id="source-6"></a> [Hand-over regressions](../../helpers/agent-observe/reporter_linux_test.go#L335-L451) — `TestAgentObserveStatusLine`: record then exec, same bytes, environment and directory, the command's output and status, the marker, input over 1 MiB, no generation, a line that cannot be written, input that is not JSON, pipe staging and refused staging; settings lookup in `TestAgentObserveSettingsLookup`; the short pipe in src/statusline.rs `a_short_pipe_is_unavailable_without_waiting`.
7. <a id="source-7"></a> [S0 vectors](../../internal/agentsession/observe/testdata/claude-2.1.311/expected.jsonl#L1-L6) — payloads beside it, copied from the S0 capture (`.yolo-team/tasks/feat-runtime-metadata/S0/runE-final/payloads`, devOpUs, 2026-10-27).
8. <a id="source-8"></a> [Reader vector tests](../../internal/agentsession/observe/observe_test.go#L715-L880) — `TestReadAcceptsTheClaudeVectors`, `TestReadAcceptsTheClaudeStateVectors`; context-only case `TestReadKeepsAContextWithoutUsedTokens` at L1081.
9. <a id="source-9"></a> [State fixtures](../../internal/agentsession/observe/testdata/claude-2.1.312-state/payloads.json#L1-L140) — per-case capture provenance and synthetic boundaries; helpers/agent-observe/reporter_linux_test.go `TestAgentObserveFixtures`; values the hook does not use in `TestAgentObserveSkipsUnusedValues`.
10. <a id="source-10"></a> [Official hooks reference](https://code.claude.com/docs/en/hooks#notification) — Notification timing/types, `stop-input` arrays and `stopfailure-input`, checked 2026-10-28.

11. <a id="source-11"></a> [Capture limits](../../internal/agentsession/observe/testdata/claude-2.1.312-state/SOURCE.txt#L1-L17) — raw hashes, normalization, exec scope and remaining synthetic cases.
12. <a id="source-12"></a> [Plan and session groups](../../helpers/agent-observe/src/claude.rs#L352-L391) — `plan_session`; `SESSION_KEYS`, `PLAN_KEYS` and `encode` in src/writer.rs L23-L37 and L136; `used_percent`, `epoch` in src/plan.rs; drop order in writer.rs test `long_lines_lose_the_session_group_then_the_plan_group`.
13. <a id="source-13"></a> [Program set](../../internal/browserbridge/pair.go#L38-L134) — `ObserveName`, `readPair`; `members` and `verifyPair` in install_linux.go L261-L400; built by helpers/browser-bridge/build.py.
14. <a id="source-14"></a> [Claude hook](../../helpers/agent-observe/src/claude.rs#L152-L264) — `add_prompt`, `prompt_key`, `correlate`, `hook`; helpers/agent-observe/reporter_linux_test.go `TestAgentObserveQuestion`.
15. <a id="source-15"></a> [Mode by name](../../helpers/agent-observe/src/lib.rs#L65-L87) — `run` selects the mode by the name the program was called by.
16. <a id="source-16"></a> [Model fixtures](../../internal/agentsession/observe/testdata/claude-2.1.357-model/SOURCE.txt#L1-L4) — payloads and expected lines beside it, read by `TestAgentObserveFixtures`; `model_switch` in src/claude.rs, `TestReadModelSwitch` in internal/agentsession/observe/observe_test.go.
