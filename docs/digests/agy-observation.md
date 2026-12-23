# Antigravity CLI status line reporter

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; live observation and disable outcomes `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; Antigravity CLI status line, settings and hooks documentation read 2026-10-28; shared-code anchors checked at `1d265df3cfae49026ec4202fe88e9cce83ad1ca9`; test citations re-anchored on `9e0761f5f103449b59a79176c30bc3bcfbab12b0` and accompanying changes; statusline identity and resume on `37fa8447df51ccbea03fea6ce802418e42e3f30e` and accompanying changes; re-read cited sources when changing behavior. Plan and cost on `65dd264399a08fe8ba5971a9223ca3d8cc27177e` and accompanying changes. The Rust reporter `859b9e0d8dfba218fc0ca63051cb69c01a251b10` and accompanying changes. Quota pools on `44ce0a3c77b7618acf0d7f9df2878f14f1a12c66` and accompanying changes; the 1.5.25 capture is a team member's, not re-executed. The Go account-state action re-read at `6833ceb7d1d75e0cf136d598f0cbbb32eb8e3679` and accompanying changes. Settings size and repair verified on `f9c9257f4b354b160240a78c79908c8b40fccfcf` and accompanying changes.

[FACT] agy documents no system settings layer: user settings live in
`~/.gemini/antigravity-cli/settings.json`, and its hooks are synchronous and
carry no state or context. The status line, configured as `statusLine` in that
user file, is the only documented source of model, effort, context and agent
state. agy runs it through `sh -c` with the JSON on stdin whenever the agent
state changes, at most every 300 ms, and stops a run after 5 s.
[1](#source-1) [2](#source-2)

[FACT] The `yolo.agent.observe-agy` feature, required by the `agy` profile,
installs one link, `/usr/local/libexec/yoloctl/agent-statusline-agy`, to the
box's reporter `/opt/yoloctl/box-programs/agent-observe`; that name runs it in
`agy` mode. It writes no image or account settings. [3](#source-3) [4](#source-4)

[FACT] In `agy` mode the writer appends one `statusline` line per run:
- `conversation_id` as `session_id` when it is a canonical UUID (lowered);
- `model.id` and the presence and value of `model.effort` as one selection read (`model` may be null). A null model gives no pair; an absent level is explicit.
- `version`;
- `context_window`: `context_window_size` with `used_percentage` (a float,
  rounded) as size and percent, `current_usage` input, cache-creation and
  cache-read tokens as used; a size of 0 is unknown and keeps the used tokens
  alone;
- `state`: `tool_confirmation_pending: true` is `waiting_permission`; else
  `agent_state` `working`, `tool_use` and `reviewing` are `working`, `idle`
  is `idle`, `error` is `failed`. `initializing`, `authenticating` and any
  other value write no state.

It also keeps agy's plan and cost. `quota` maps bucket IDs to buckets; the
writer keeps, in this order, `gemini-5h`, `gemini-weekly`, `3p-5h` and
`3p-weekly` as windows `gemini 5h`, `gemini week`, `3p 5h` and `3p week`
(`3p` is the third-party, Claude/GPT, pool, separate from Gemini's), then the
older `five_hour` and `weekly` as `5h` and `week`. Used = 100 ×
(1 − `remaining_fraction`), whole or fractional, with `reset_time` when it is
UTC ending in `Z` (another spelling drops only the reset); a bucket with
`disabled: true` gives no window. `plan_tier` is the plan name;
`cost.total_usd` keeps agy's own `estimated`. A narrow space card shows only
the first window. Queued input (`pending_input_count`), email, paths, titles,
subagents and everything else are dropped. [1](#source-1) [5](#source-5) [18](#source-18)

[FACT — attributed] A sanitized agy 1.5.25 capture (keys and types only,
2026-12-06) showed the four bucket IDs on status-line stdin from startup,
`quota` before `plan_tier`, both absent from the first runs. It had no
`disabled` and gave `reset_time` only as a string: live resets, the disabled
flag and cost are unverified. Synthetic vectors in the documented and the
captured shapes pin the lines; the reader accepts them. [6](#source-6)
[7](#source-7) [19](#source-19)

[FACT] Recording comes first; the writer then runs the status line command
that `account observe` replaced, if one was saved in
`~/.gemini/antigravity-cli/yoloctl-statusline.json`, with the same stdin and
the Claude hand-over rules. It runs only a saved line of type `command`
(the default) that is not disabled. Without one
it prints nothing. [5](#source-5) [6](#source-6)

[FACT] Route A: the agy launcher seeds `statusLine: {type: command, command:
<launcher>, stack_with_default: true}` only when it creates a new account's
settings file and the launcher is installed; existing settings are never
rewritten. [8](#source-8) [9](#source-9)

[FACT] Route B: `yoloctl account observe NAME AGENT --enable|--disable`, for a
profile declaring `session.observe.account_status_line` (agy:
`antigravity-cli/settings.json` and the launcher). Like native import it takes
the account lock, requires the account and a running controller, and refuses
while a running box uses the account. A privileged guest action edits the file
inside the VM; its contents never leave it:
- reads settings and older saved lines without following links, up to 10 MiB
  each. Both files require strict JSON objects. Settings are written compactly
  with retained values verbatim, member order preserved and one final LF;
- `--enable` saves the current `statusLine` verbatim, then sets the reporter,
  keeping every other key and the previous line's `padding` and
  `stack_with_default`, or `stack_with_default: true` when nothing would run;
- checks both finished files before the first enable write: settings may be
  up to 10 MiB including the LF, and the saved line up to 1 MiB including
  its envelope, so the installed reporter can read it. If the saved file
  would exceed 1 MiB, shorten the existing `statusLine` before retrying;
- `--enable` refuses an account with no settings file and creates nothing:
  the launcher seeds a new account, with its defaults, at the first start;
- `--disable` checks the same 10 MiB settings write limit before restoring
  the saved line or removing the reporter's. It removes the saved file after
  replacing settings. A `statusLine` changed since enabling is left alone;
- a file refusal names the native path and the repair to make with consumers
  stopped using `yoloctl space ssh SPACE --root`. If a damaged or oversized
  backup requires editing settings, the error also names the settings file.
  Replace a socket with a readable regular file or move a directory blocking
  replacement aside before retrying;
- writes are atomic with file and directory fsync, mode 0600.
[10](#source-10) [11](#source-11) [12](#source-12) [13](#source-13)

[FACT] The profile learns its conversation from this status line
(`session.observe.identity: statusline`), resumes with `agy --conversation
<id>` and defaults to `keep`. A resume carries a verified label as one `--model`
value before the complete personal argument list. See
[model and effort on resume](resume-model-effort.md) for the argument
boundaries and fallback. The requested ID
leaves a resume `unverified`; another is a `mismatch`
([following switches](conversation-following.md)). A retry can carry the last complete pair
for the same conversation after a silent launch.
Without reports each start learns again, and `box session` names `account
observe … --enable` and its conditions. Pinning a conversation and model by
hand is a deliberate `--agent-session-default=unmanaged` with `--conversation`
and `--model` in `--agent-extra-args`; it deletes nothing. [14](#source-14)
[15](#source-15) [16](#source-16)

[FACT — attributed] Installed 1.5.3 `--help` lists `--conversation` (no short
alias), `--continue`/`-c` and `--model`; a live report named a UUID and model
`Gemini 3.8 Flash (High)`. Conversations live under `antigravity-cli/` in the
bound leaf. The 1.5.3 observation leaves that label as `--model` and history
restoration across restart or recreate unverified. A later agy 1.5.25
headless probe used the last `--model` and rejected separate effort with the
tested display label. See [model and effort on resume](resume-model-effort.md).
[17](#source-17)

[FACT] Observed live 2026-10-28, agy 1.4.9, a pre-release candidate (nested
Firecracker space): agy rewrites its settings about 1 s after launch, dropping
`enableTelemetry` and `enableTerminalSandbox`, and keeps the seeded
`statusLine` through that rewrite, a stop/start and a second session.

[FACT] Not yet observed (D-d, leogr's trial): whether an empty stacked line
costs a row, and whether `current_usage` is the basis of `used_percentage`, as
it is for Claude. [1](#source-1) [7](#source-7)

## Sources

1. <a id="source-1"></a> [Official status line docs](https://www.antigravity.google/docs/cli/statusline) — payload fields, `statusLine` keys, triggers, rate limit and timeout, read 2026-10-28; `quota` buckets and their optional `disabled` reread 2026-12-06.
2. <a id="source-2"></a> [Official settings docs](https://www.antigravity.google/docs/cli/settings) — user settings path, hooks files; no system layer, read 2026-10-28.
3. <a id="source-3"></a> [Feature](../../internal/features/agent_observe.go#L62-L66) — `AgentObserveAgyStatusLine`, `agentObserveAgyInstallDockerfile`; catalog entry in features.go L133–L137.
4. <a id="source-4"></a> [Feature regression](../../internal/features/agent_observe_test.go#L121-L127) — `TestAgentObserveAgyInstall`.
5. <a id="source-5"></a> [Writer](../../helpers/agent-observe/src/agy.rs#L15-L149) — `state`, `record`, `plan_session`, `saved_command`; `read_settings`, `command` and `run` in src/statusline.rs L33-L113.
6. <a id="source-6"></a> [Writer regressions](../../helpers/agent-observe/reporter_linux_test.go#L230-L304) — `TestAgentObserveFixtures` on the agy-docs-synthetic and agy-1.5.25-synthetic payloads; the saved command in `TestAgentObserveStatusLine` (`agy runs the saved command`).
7. <a id="source-7"></a> [Vectors](../../internal/agentsession/observe/testdata/agy-docs-synthetic/SOURCE.txt#L1) — payloads, order and expected lines; read in observe_test.go `TestReadAcceptsTheAgyVectors`.
8. <a id="source-8"></a> [Launcher seed](../../helpers/agy-launch/src/main.rs#L36-L63) — `seed_settings`, the seeded `statusLine`.
9. <a id="source-9"></a> [Seed regression](../../helpers/agy-launch/src/main.rs#L168) — new and existing accounts; the installed check in scripts/smoke/agy.sh L93.
10. <a id="source-10"></a> [Command](../../cmd/yoloctl/account_observe.go#L1-L130) — `newAccountObserveCmd`; `account.observe` in controller_internal.go L127.
11. <a id="source-11"></a> [Guest action](../../internal/accountstate/guest_linux.go#L535-L819) — `parseStrictObject`, `strictValue`, `loadSettings`, `prepareSettings`, `runsCommand`, `statusLine`; dispatch in `accountOperation`; `StatusLine`, `StatusLineFileError` in state.go.
12. <a id="source-12"></a> [Guest regressions](../../internal/accountstate/guest_linux_test.go#L1) — set and restore, raw bytes and member order, both size limits, the legacy stash, refusals and links.
13. <a id="source-13"></a> [Command regressions](../../cmd/yoloctl/account_observe_test.go#L1-L163) — request, outcomes, native repair paths, refusals, registry class, launcher match.
14. <a id="source-14"></a> [Profile](../../internal/agentprofile/builtin/agy.yaml#L40-L55) — `session`; `StatusLineIdentity`, `CarryArgs.Format`, `CarryArgs.OmitValueArgs` in profile.go.
15. <a id="source-15"></a> [Fold](../../internal/agentsession/apply.go#L592-L631) — `statusLineIdentity`; `modelLabel` in policy.go; `unlearnedNote` in status.go; cmd/yoloctl/agy_session_test.go.
16. <a id="source-16"></a> [Quoting](../../internal/session/shell_join_test.go#L13) — the label stays one argument.
17. <a id="source-17"></a> [CLI reference](https://antigravity.google/docs/cli/reference), read 2026-11-09; installed 1.5.3 help, report and layout read by a team researcher, not re-executed.
18. <a id="source-18"></a> [Plan and cost](../../helpers/agent-observe/src/agy.rs#L81-L131) — `BUCKETS`, `plan_session`; unit test `quota_pools`; the first-window fallback in internal/tui/spaceview/layout.go `planRow` L1257-L1281.
19. <a id="source-19"></a> [1.5.25 vectors](../../internal/agentsession/observe/testdata/agy-1.5.25-synthetic/SOURCE.txt#L1) — startup, quota, tier and disabled payloads; read in observe_test.go `TestReadAcceptsTheAgyQuotaPools`.
