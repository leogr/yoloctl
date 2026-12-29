# Pi CLI adapter

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; profile copy at `df91933d7` and accompanying changes; install prefix `8a5e840af94251837f9ad6e9bded0b026b458070` and accompanying changes; upstream Pi `v1.0.3` (`d78dc83d633229d12f8b79631384c4c2717c399f`). Re-read cited sources when changing behavior. Environment redesign source verified at `67dc587b142473accdd67f7381f12506087d69c6` and accompanying changes.
Listener selection verified at `6c1a31b6` and accompanying changes.
Listener admission verified at `12fbbfb1a1c00b7a924d75ca628ddcb809c9eb64` and accompanying changes. AIRC subscriber skip checked against v0.4.0-rc.10 (`2e0c7305759bd13267c2e3e51e3e0ed143e18d45`).
Startup prompt verified at `df91933d7` and accompanying changes.
Attach recovery after a failed dial verified at `63b6cc1b` and accompanying changes.

[FACT] The embedded `pi` profile uses the Ubuntu base, requires `pi` and
`github`, and launches the Node CLI `pi`. The existing TUI icon is `π`.
Pi provides no per-tool approval sandbox; OpenShell confines its process and
children. Project trust remains Pi's own resource-loading decision.
[1](#source-1) [2](#source-2) [9](#source-9) [17](#source-17)

[FACT] The feature installs `@earendil-works/pi-coding-agent@latest` into the
managed `/opt/yoloctl/npm` prefix when Pi is the box's agent, otherwise into
`/home/sandbox/.npm-global` ([agent maintenance](agent-maintenance.md)), with Ubuntu's `ripgrep` and `fd-find`. Pi accepts
`fdfind` as its system fd executable. An image check rejects Node older than
22.19 with a base-rebuild hint. Installation writes no native account settings;
the user prefix is owned by sandbox, the managed one by `yoloctl-maint`. Existing npm
metadata/version/update paths handle Pi without an agent-name branch.
[3](#source-3) [4](#source-4) [10](#source-10) [15](#source-15)

[FACT] Managed launches require `PI_CODING_AGENT_DIR={{state_dir}}/agent`.
`PI_OFFLINE=1` and `PI_TELEMETRY=0` are workload defaults that a box can
override. Upstream offline mode
suppresses automatic catalog refresh, missing-tool downloads, package fetching
and version checks; it does not disable explicit model requests. Telemetry is
disabled independently. Bundled/cached models and installed resources remain
available. Use an explicit `env PI_CODING_AGENT_DIR=...` prefix to select
that path on a direct invocation. [1](#source-1) [4](#source-4)
[11](#source-11) [18](#source-18) [19](#source-19)

[FACT] `network.pi` permits `/usr/bin/node` on port 443 to seven literal hosts:
`api.anthropic.com`, `platform.claude.com`, `api.openai.com`, `auth.openai.com`,
`chatgpt.com`, `generativelanguage.googleapis.com` and `openrouter.ai`.
They cover Anthropic API/OAuth exchange, OpenAI API/ChatGPT login and the legacy
`openai-codex` backend, Gemini API, and OpenRouter. Browser navigation occurs
outside the box. Other providers, arbitrary endpoints, catalog/telemetry hosts
and npm downloads receive no Pi grant. Attribution is to Node, including other
Node programs, not to one JavaScript package. [5](#source-5) [12](#source-12) [20](#source-20)

[FACT] The account's `pi` leaf binds at `/home/sandbox/.pi`, persisting
`agent/auth.json`, settings, trust decisions, installed resources and sessions.
Import defaults to `~/.pi/agent/auth.json` and copies the entire credential file
once, including every stored provider, but no settings/history. It refuses active
consumers. Native status establishes presence, not provider acceptance.
[1](#source-1) [4](#source-4) [13](#source-13)

[FACT] The profile projects declared account secrets `ANTHROPIC_API_KEY`,
`OPENAI_API_KEY`, `GEMINI_API_KEY` and `OPENROUTER_API_KEY` at container creation.
Pi prefers stored credentials over environment keys. Switching a provider to
environment auth can therefore require `/logout`; changed account secrets need
box recreation. Interactive `/login` stores credentials; remote OAuth flows
offer a pasted redirect URL/code. Source support does not establish subscription
eligibility or a successful live login. [1](#source-1) [6](#source-6)
[12](#source-12) [13](#source-13) [20](#source-20) [21](#source-21)

[FACT] Pi discovers the existing operator mount under `~/.agents/skills` as a
user resource. No additional mount or launcher is needed. Its bash tool spawns
children with pipe stdio; the adapter adds no PTY capability.
[9](#source-9) [14](#source-14)

[FACT] Tests cover launch/state/import, declared secret isolation, latest installs,
completion and exact policy goldens. The isolated smoke checks installation,
endpoint policy, secret replacement, active-import refusal and persistence
through box/VM replacement. Its local model fixture drives the actual CLI's
bash tool, checks operator skill discovery, the requested model on the wire,
and the saved model and thinking entries. The managed smoke checks the
holder's launch fields before and after clearing the saved request.
That fixture proves no real-provider acceptance. Optional OpenAI credentials
enable a real API/tool request; OAuth, token refresh and terminal interactions
require separate live validation. [4](#source-4) [6](#source-6) [7](#source-7)
[8](#source-8) [16](#source-16)

[FACT] Provider-root probes report HTTP status and require an attributed Node
allowance for every host. Unauthenticated HTTP 2xx–4xx (except proxy-auth 407)
establishes reachability, not API/auth success; 5xx and transport errors fail.
Unauthorized curl still requires an attributed denial. [7](#source-7)
[22](#source-22) [23](#source-23)

[FACT] On a fresh tracked launch a qualified request such as
`gateway/one/model-a` with effort `high` gives Pi
`--provider gateway --model one/model-a --thinking high`.
Effort can be supplied independently. A resume restores Pi's own settings.
The launch uses the installed provider table when available. Pi makes
its own final model choice. [43](#source-43) [44](#source-44)

[FACT] Personal options and commands follow the managed arguments unchanged.
Pi parses them, including `--agent-dir`, help, version, export and model listing.
A command that needs to be first can instead become prompt input.
Pi's `--no-session` selects an in-memory conversation even with
`--session-id`. [45](#source-45) [46](#source-46)
[47](#source-47) [48](#source-48) [49](#source-49)

[FACT] Built-in Pi learns its saved UUID and starts the next holder with
`--session UUID`. Use `unmanaged` to select a conversation by hand. Pi stores
timestamped JSONL under its agent directory, partitioned by workdir unless
a session directory is set. Its extension reports an ID when the transcript
exists. Pi owns the transcript and cross-project fork prompt. A managed
resume accepts the requested UUID or a fork from that UUID. It refuses a
longer ID picked by Pi’s native prefix search. The managed launch requires
a flag registered by the validator for that launch. On exit 1, the holder
records a matching validator-load diagnostic or Pi's rejection of the saved
conversation. Validator failure names `box recreate BOX --space SPACE`.
An unverified conversation names `box restart BOX --space SPACE --agent-session=new`.
Attach uses the matching launch's exit record before readiness or after a
failed dial. The holder closes its socket before it records the exit, so after
a failed dial attach reads again while the socket is gone and the holder still
runs; an owned attach setup ends that wait after two minutes. The holder writes the saved-conversation refusal and its remedy
to the managed view after Pi's final output and before delivering exit 1.
Passthrough shows Pi's own message.
The only Pi invocation uses the actual launch arguments, including any native
agent-directory flag.
[1](#source-1) [26](#source-26) [27](#source-27) [28](#source-28)
[30](#source-30) [31](#source-31) [32](#source-32) [33](#source-33)
[34](#source-34) [35](#source-35)

[FACT] The extension reports the current model, provider and thinking level together, including memory-only sessions. The fold preserves the pair and its original times when a save later identifies that same foreground. [52](#source-52) It reports the last assistant of a settled run separately and supplies Chat's [current-holder failure labels](agent-state.md#source-20) and the recipe snapshot. Reporting selects the managed launch independently of recipe support. [50](#source-50) [51](#source-51) An old image keeps its live holder attachable.
A fresh launch uses the existing consented recreate remedy. `agent copy pi NAME`
keeps the whole profile under its own name, including `adapter: pi`, tracking
and `holder_failure`, so the copy keeps the holder extension. A profile without
`adapter: pi` is refused while it has `holder_failure`. [24](#source-24) [25](#source-25) [29](#source-29)

[FACT] The `pi` feature includes the AIRC listener extension even without
the chat feature. With a holder binding and an enrolled client,
`/airc-listen` reads the launch wake setting. An explicit `mentions` or
`messages` argument selects that registration's mode, and replaces an idle
listener that has the other one.
[24](#source-24) [36](#source-36)

[FACT] Pi loads a new extension instance for `/new`, `/resume`, `/fork` and
`/reload`. On `session_shutdown` the old instance leaves its listener's mode and
subscriber PID in the process, and the next `session_start` starts a listener in
that mode through the same path as `/airc-listen`. It first waits until the
client no longer lists the old subscriber. Another switch during that wait
passes the same PID on. After a switch, an unreadable status before or after
the new subscriber starts is read again every second, without a notice, until
the answer is readable, the conversation ends or the box no longer has the
membership, and so the store, that this listener started with. Without a switch,
the listener does so only once its subscriber runs, and only when the status
command itself failed. A conversation that did not listen
starts nothing. [40](#source-40)

[FACT] Pi refuses an extension's prompt during a manual compaction, during a
branch summary and without a model, and reports that only in its own window.
The listener therefore holds a batch until Pi has a model and is idle or runs a
turn, which queues the batch. Ending the conversation ends the wait and leaves
the batch pending, so the next subscriber skips it and delivers a notice.
[40](#source-40) [42](#source-42)

[FACT] Before spawning, the listener reads `airc status space`. It
starts only for one connected identity header and exactly one well-formed
delivery, waiter and consumer row with no waiter or consumer. A valid pending
ID does not block it: the pinned AIRC subscriber skips that batch and first
delivers a notice under a new ID. A stopped client, including AIRC's failed reply for one
with no saved state, an occupied or, for `/airc-listen`, an unreadable client gets a fixed reason
without status or child output. While the subscriber starts, the same reader
accepts only the same account and a subscriber with its PID, requested wake
and an RFC 3339 registration time. A batch can reach Pi before that
registration is seen. The installed variant resolves the selected store once
and passes it to both verbs; a failed selection gets the unreadable-client
reason. [40](#source-40) [41](#source-41) [42](#source-42)

[FACT] Personal Pi arguments follow the managed prefix, even when they
start with a subcommand. Pi can interpret a displaced command as a prompt.
For a solo or team conversation, yoloctl supplies the private Pi extension
alongside any resume validator. It reads the stable file once, when Pi loads the
extension, and each run appends that captured text to Pi's resolved
`appendSystemPrompt`, after any existing text. For an eligible user prompt
the extension can also return a separate `team-facts` message; start and
compaction clear that session's reminder memory. The fixture checks the
append and returned message. The installed-agent trial checks continued
discovery of personal and project prompt sources. [37](#source-37)
[38](#source-38) [39](#source-39)

## Sources

1. <a id="source-1"></a> [Pi profile](../../internal/agentprofile/builtin/pi.yaml#L1) — adapter declarations.
2. <a id="source-2"></a> [TUI icon](../../internal/config/tui.go#L216) — `DefaultAgentIcons`.
3. <a id="source-3"></a> [Installer](../../internal/features/pi.go#L20) — latest npm and search-tool recipe.
4. <a id="source-4"></a> [CLI regressions](../../cmd/yoloctl/pi_test.go#L23) — launch, maintenance, import, completion.
5. <a id="source-5"></a> [Capability](../../internal/capabilities/capabilities.go#L238-L254).
6. <a id="source-6"></a> [Secret projection tests](../../internal/agentbox/secret_injection_test.go#L15).
7. <a id="source-7"></a> [Pi smoke](../../scripts/smoke/pi.sh#L1) — `check_pi_launch` at L56–69, verified on `3d866bc4` and accompanying changes.
8. <a id="source-8"></a> [Local runtime fixture](../../scripts/smoke/pi-runtime.mjs#L25-L106) — loopback request and history checks.
9. <a id="source-9"></a> [Pi v1.0.3 bash](https://github.com/earendil-works/pi/blob/v1.0.3/packages/coding-agent/src/core/tools/bash.ts#L105).
10. <a id="source-10"></a> [Pi v1.0.3 tool discovery](https://github.com/earendil-works/pi/blob/v1.0.3/packages/coding-agent/src/utils/tools-manager.ts#L30).
11. <a id="source-11"></a> [Pi v1.0.3 environment](https://github.com/earendil-works/pi/blob/v1.0.3/packages/coding-agent/docs/environment-variables.md#L79).
12. <a id="source-12"></a> [Pi v1.0.3 providers](https://github.com/earendil-works/pi/tree/v1.0.3/packages/ai/src/providers) — Anthropic, OpenAI, legacy Codex, Google and OpenRouter modules.
13. <a id="source-13"></a> [Pi v1.0.3 state paths](https://github.com/earendil-works/pi/blob/v1.0.3/packages/coding-agent/src/config.ts#L605).
14. <a id="source-14"></a> [Pi v1.0.3 skill discovery](https://github.com/earendil-works/pi/blob/v1.0.3/packages/coding-agent/src/core/package-manager.ts#L2549).
15. <a id="source-15"></a> [Composed builder](../../internal/agentboximage/composed.go#L44-L75) — identity and npm ownership (base preparation at L82–L88).
16. <a id="source-16"></a> [Pi golden](../../internal/agentbox/testdata/policy_golden/pi.yaml#L1).
17. <a id="source-17"></a> [Pi v1.0.3 CLI options](https://github.com/earendil-works/pi/blob/v1.0.3/packages/coding-agent/src/cli/args.ts#L290).
18. <a id="source-18"></a> [Pi v1.0.3 startup](https://github.com/earendil-works/pi/blob/v1.0.3/packages/coding-agent/src/main.ts#L573).
19. <a id="source-19"></a> [Pi v1.0.3 telemetry](https://github.com/earendil-works/pi/blob/v1.0.3/packages/coding-agent/src/core/telemetry.ts#L8).
20. <a id="source-20"></a> [Pi v1.0.3 OAuth](https://github.com/earendil-works/pi/tree/v1.0.3/packages/ai/src/auth/oauth) — provider exchange/refresh endpoints.
21. <a id="source-21"></a> [Pi v1.0.3 credential precedence](https://github.com/earendil-works/pi/blob/v1.0.3/packages/coding-agent/docs/models.md#L25).
22. <a id="source-22"></a> [HTTPS checks](../../scripts/smoke/common.sh#L48) — `smoke_check_https_status`, `smoke_require_allowed_egress`.
23. <a id="source-23"></a> [Probe regressions](../../scripts/test_vm_smoke.py#L383-L425) — status handling and attributed allowances.
24. <a id="source-24"></a> [Extension packaging](../../internal/features/pi.go#L8-L37) — `PiRecipeExtension` and the Pi feature's image recipe.
25. <a id="source-25"></a> [Profile copy](../../cmd/yoloctl/agent_catalog.go#L84-L94) — `copyAgent`; `holder_failure` rule in `Profile.Validate` (internal/agentprofile/profile.go); `TestAgentCopyKeepsTheWholeProfile` in cmd/yoloctl/catalog_test.go.
26. <a id="source-26"></a> [Pi v1.9.1 selector](https://github.com/earendil-works/pi/blob/v1.9.1/packages/coding-agent/src/main.ts#L433-L461) — local ID, cross-project fork and absent session.
27. <a id="source-27"></a> [Pi v1.9.1 storage](https://github.com/earendil-works/pi/blob/v1.9.1/packages/coding-agent/src/core/session-manager.ts#L549-L564) — default path and header.
28. <a id="source-28"></a> [Saved ID report](../../internal/features/pi-recipe-observe.mjs#L88-L104) — `reportSaved`. Verified on `86c1afda7764ed5ba941b126a6f65cfdf6a49f75` and accompanying changes.
29. <a id="source-29"></a> [Image-drift check](../../cmd/yoloctl/session_client.go#L468-L605) — live holder before the fresh-launch guard.
30. <a id="source-30"></a> [Pi startup verification](../../internal/features/pi-recipe-observe.mjs#L15-L52) — exact UUID or fork from the requested transcript.
31. <a id="source-31"></a> [Pi launch wrapper](../../cmd/yoloctl/session_pi_observe.go#L46-L69) — required validator for managed resume.
32. <a id="source-32"></a> [Tracked startup result](../../cmd/yoloctl/session_identity.go#L392-L420) — launch scope and host-visible Pi recovery.
33. <a id="source-33"></a> [Holder exit](../../internal/session/holder.go#L424-L470) — display and exit record.
34. <a id="source-34"></a> [Pi diagnostic](../../internal/session/pi_resume.go#L10-L60) — launch flag, matching and scoped remedy.
35. <a id="source-35"></a> [Attach handoff](../../cmd/yoloctl/session_client.go#L363-L405) — same-launch refusal after a failed dial; `awaitRecordedExitAfterDial` (L1318-L1343) rereads while the socket is gone and the holder runs, with the owned attach setup's two-minute fail-safe; `TestAwaitRecordedExitAfterDialEnds`; `TestPiResumeRefusalAfterAttachSocketWasReady`.
36. <a id="source-36"></a> [Pi listener command](../../internal/features/pi-airc-listener.mjs#L294-L337) — `listen` and `registerCommand` use the launch default or the exact requested mode.
37. <a id="source-37"></a> [Pi extension flag](../../cmd/yoloctl/agent_prompt.go#L21-L44) — `sessionPromptProfile`; validation wrapper in session_pi_observe.go L49-L69, `trackedLaunch.launch` (cmd/yoloctl/session_identity.go L364-L412) and `resolveSessionArgvWithPiBinding` (cmd/yoloctl/session_client.go L1031-L1074). Verified at `821c3af0d2fa`.
38. <a id="source-38"></a> [Pi instruction extension](../../assets/instructions-v1/hooks/pi.mjs#L21-L42) — stable append and prompt reminder.
39. <a id="source-39"></a> [Pi v1.10.0 extension runner](https://github.com/earendil-works/pi/blob/v1.10.0/packages/coding-agent/src/core/extensions/runner.ts#L1357-L1403) — per-run append options.
40. <a id="source-40"></a> [Pi listener admission](../../internal/features/pi-airc-listener.mjs#L15-L106) — `parseAIRCStatus`, `deliveryPending`, `consumerRow`, `registrationTime`; `start` (L218-L290) checks before spawn and polls for the registration; `promptable` and `accept` (L138-L185) hold a batch; `session_start` and `session_shutdown` (L195-L216) carry the listener over.
41. <a id="source-41"></a> [Installed listener](../../internal/features/airc_runtime.go#L47-L81) — `selectedPiListener` literal substitutions.
42. <a id="source-42"></a> [AIRC rc.10 subscriber skip](https://github.com/leogr/airc/blob/2e0c7305759bd13267c2e3e51e3e0ed143e18d45/src/agent_session/mod.rs#L1706-L1755) — a plain subscriber registers with a pending batch and first delivers its skip notice.
43. <a id="source-43"></a> [Pi launch selection](../../cmd/yoloctl/session_model.go#L27-L171) — `resolveLaunchModel` and `piModelArguments`, verified at `b2a4c8191` with these changes.
44. <a id="source-44"></a> [Pi 1.10.0 model resolution](https://github.com/earendil-works/pi/blob/v1.10.0/packages/coding-agent/src/core/model-resolver.ts#L460-L505) — provider match and ambiguity, model comparison at L242–251.
45. <a id="source-45"></a> [Pi 1.10.0 agent directory](https://github.com/earendil-works/pi/blob/v1.10.0/packages/coding-agent/src/cli/agent-dir-arg.ts#L24-L42) — `takeAgentDirArg`.
46. <a id="source-46"></a> [Pi 1.10.0 options](https://github.com/earendil-works/pi/blob/v1.10.0/packages/coding-agent/src/cli/args.ts#L119-L305) — `parseArgs`.
47. <a id="source-47"></a> [Pi 1.10.0 session selection](https://github.com/earendil-works/pi/blob/v1.10.0/packages/coding-agent/src/main.ts#L357-L410) — `validateSessionIdFlags` and `createSessionManager`.
48. <a id="source-48"></a> [Pi 1.10.0 command exits](https://github.com/earendil-works/pi/blob/v1.10.0/packages/coding-agent/src/main.ts#L678-L707) — diagnostics, version and export. Help and model listing exit at L975–987.
49. <a id="source-49"></a> [Manual Pi arguments](../../cmd/yoloctl/session_pi_attach_test.go#L255-L280) — `TestPiManualCommandLeavesArgumentsAlone`, verified at `6c31be062` and accompanying changes.

50. <a id="source-50"></a> [Pi extension](../../internal/features/pi-recipe-observe.mjs#L68-L222) — Foreground selection and settled-turn evidence. Re-read on `b2a4c8191` and accompanying changes.
51. <a id="source-51"></a> [Pi reporter](../../helpers/agent-observe/src/pi.rs#L9-L72) — `record`, `hook`. Re-read on `b2a4c8191` and accompanying changes.

52. <a id="source-52"></a> [Pi saved-foreground fold](../../internal/agentsession/apply.go#L536-L552) — `applyLine` keeps the complete pair for the already reported foreground when the saved ID is learned. `TestPiSavingTheSelectedConversationKeepsTheSelection` in internal/agentsession/selection_test.go. Checked on tree `010bab544c0e` and accompanying changes.
