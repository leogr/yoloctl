# OpenCode adapter

Verification: `bfa83927136293f6dfdbfe32ddf7eca3b235a2c8` and accompanying changes; resume verified at `a5aee59742bfa7a3c3feb49f18c61194e5f94374` and accompanying changes; AIRC client store at `7ddb897c6819654706e82ab0dac0376cfd998cee` and accompanying changes. Environment redesign source verified at `67dc587b142473accdd67f7381f12506087d69c6` and accompanying changes.
Managed launch source reference verified at `6c1a31b6` and accompanying changes.
Upstream inspected at `v1.18.34` (`aec0b9a6d8898f68f923aaf08b7306d931fd9d76`).
Re-read cited sources when changing behavior.
Startup prompt verified at `df91933d7` and accompanying changes.

[FACT] The embedded `opencode` profile requires `opencode`, `github` and `yolo.agent.observe-opencode`, launches
`opencode --auto`, and uses `opencode-ai` for npm versions/update commands.
`--auto` approves requests not explicitly denied by OpenCode configuration;
OpenShell supplies confinement. The existing tab icon is `OC`.
[1](#source-1) [2](#source-2) [3](#source-3) [4](#source-4)

[FACT] The feature installs ripgrep and `opencode-ai@latest` at the managed npm
prefix. Upstream postinstall selects the platform/CPU package and copies or
hardlinks its native binary to `opencode-ai/bin/opencode.exe`, including Linux.
Consequently `network.opencode` attributes egress to that executable, not Node.
The compiled Bun binary can also execute JavaScript with `BUN_BE_BUN=1`: this
is a process-path grant, not an assertion that only trusted agent code can use it.
[5](#source-5) [6](#source-6) [7](#source-7) [8](#source-8)

[FACT] The capability grants HTTPS to `registry.npmjs.org`, `opencode.ai`, `api.anthropic.com`,
`api.openai.com`, `auth.openai.com`, `chatgpt.com`,
`generativelanguage.googleapis.com` and `openrouter.ai`. This covers Zen and
common provider APIs, ChatGPT OAuth and npm plugins; it is not arbitrary
web egress. Custom registries/providers require explicit capabilities. Shell PTYs
remain opt-in. Policy goldens cover isolated, GitHub and read-only compositions.
[7](#source-7) [8](#source-8) [9](#source-9) [10](#source-10)

[FACT] Managed OpenCode keeps state paths, the CLI update switch, its plugin
configuration and loopback bypass in `required_env`. Model fetching and LSP
downloads are disabled through overridable profile defaults. Observed
launches supply the packaged TUI config when `OPENCODE_TUI_CONFIG` is unset.
[1](#source-1) [31](#source-31)

[FACT] The account's OpenCode leaf binds at
`/home/sandbox/.local/share/opencode`. XDG data retains that conventional path;
launch overrides place config, cache, state and npm's download cache beneath that leaf. Config
is `config/opencode/opencode.json` there. Credentials (`auth.json`), SQLite
sessions and agent settings therefore use the account mount. Temporary files
under `/tmp/opencode` are disposable. Import copies only the entire credential
file, including all stored providers; it does not copy host configuration.
[1](#source-1) [11](#source-11) [12](#source-12) [13](#source-13) [23](#source-23)
The enrolled box's AIRC launcher and OpenCode delivery use the store selected
by its managed chat projection. Migrated and new participant boxes use
`/var/lib/yoloctl/box-data/airc`. Existing legacy participants use their original
box-local store until the consented upgrade. [30](#source-30)

[FACT] Image composition creates OpenCode's `.local` and `.local/share`
parents with sandbox ownership. Bare exec can create `.local/state`. The smoke
runs bare `opencode --version`. [8](#source-8) [28](#source-28) [29](#source-29)

[FACT] Optional `auth.import_home_dir` chooses the host directory relative to
home; absent it, import retains `~/<basename(state_container_path)>`. Preferred
`import_files` still precede `credential_file`, with duplicates removed.
OpenCode selects `.local/share/opencode`; custom host XDG roots require `--file`.
Validation rejects absolute/escaping directories. Active consumers prevent
import; status establishes native-file presence, not provider acceptance.
[2](#source-2) [13](#source-13) [14](#source-14)

[FACT] Declared account secrets are `OPENCODE_API_KEY`, `ANTHROPIC_API_KEY`,
`OPENAI_API_KEY`, `GOOGLE_GENERATIVE_AI_API_KEY` and `OPENROUTER_API_KEY`.
They use supervisor environment delivery, never launch argv. Changed secrets
need box recreation. ChatGPT offers a headless device method through
`opencode auth login --provider openai --method 'ChatGPT Pro/Plus (headless)'`;
`yoloctl box create opencode-login --agent opencode --account NAME --no-attach`
prepares a named box and also tries to start its agent session before any
login; `box exec opencode-login -- opencode auth login ...` runs
that explicit login and writes native state. Exec forwards the supplied argv;
managed-session profile environment is not implicitly added.
[1](#source-1) [9](#source-9) [15](#source-15) [16](#source-16) [35](#source-35)

[FACT] Managed launch disables self-updates, model-catalog fetching and automatic
LSP downloads, configures sharing disabled, and exempts loopback from proxies.
The bundled model catalog remains available and updates with the CLI. Embedded
auth plugins stay enabled. Operator guidance is discovered through the existing
`~/.agents/skills` mount. These settings do not grant more network destinations.
[1](#source-1) [17](#source-17) [18](#source-18) [19](#source-19) [21](#source-21) [22](#source-22)

[FACT] Upstream installs `@opencode-ai/plugin` in configuration directories and
resolves configured npm plugins through bundled Arborist in the native process.
The registry grant permits encoded slashes used by scoped package URLs. npm
lifecycle scripts remain disabled by upstream's `ignoreScripts: true`; loaded
plugin hooks run within the agent's existing authority. `NPM_CONFIG_CACHE` keeps
downloads in the account leaf. The fixture requires SDK installation and a local
plugin hook. [1](#source-1) [20](#source-20) [24](#source-24) [25](#source-25) [26](#source-26) [27](#source-27)

[FACT] `smoke-opencode` tests installation, attributed HTTPS, secret replacement,
import refusal and native state across box/VM replacement. Its local provider
fixture runs the real CLI, checks plugin loading, a shell tool without new PTYs, operator skill
discovery and saved-session resumption. Optional OpenAI credentials enable a real
provider request. These definitions do not establish live image/VM or OAuth
validation; first login, token refresh and interactive terminal behavior require
separate checks. [8](#source-8) [20](#source-20)

[FACT] A solo or team prompt remains in OpenCode's native
`instructions` list. Selecting a reminder adds the private plugin to the
same configuration as the observer and chat delivery. Its `chat.message`
callback appends due text to the user's message `system` field, including
for AIRC prompts, while leaving message IDs and parts intact. The first
prompt in each session starts with empty memory. A compaction or explicit
`tui.session.select` event resets only the affected session. Fixtures cover
interleaved prompts, both reset events and failed helper output. Event
emission on real resume, saved messages and model uptake require the
installed-agent trial. [31](#source-31)
[32](#source-32) [33](#source-33) [34](#source-34)

For the conversation saved per box, the bundled reporters, and compatibility
when switching controller builds, see [OpenCode resume](opencode-resume.md).
The [foreground observation](opencode-observation.md) supplies known failure
categories to Chat Participants and Details.

[FACT] On a fresh eligible launch `--model opus` passes the bare value
unchanged. A full key and saved effort add model and variant to the
selected `build` or `plan` entry in a launch-local inline config. The
source names that target. An explicit native model or variant takes both
fields; a profile model or selected agent model/variant does likewise.
The selected inline singular `agent` entry takes precedence over a
plural `agents` entry, and deprecated `mode` settings overlay it.
If generating a singular pair would hide the active plural entry’s
settings, the profile keeps control. The managed resume and manual
session selectors omit the saved pair. Command matching uses whole
positional words (for example `run=notes` stays a project argument),
including trailing positional help and the help/version aliases.
The merged config preserves other entries and encodes braces in generated
strings so profile and OpenCode substitutions leave them literal.
[36](#source-36) [37](#source-37) [41](#source-41) [42](#source-42)

[FACT — OpenCode v1.19.6 source] A listed remembered variant is sent
by the TUI and wins over the V1 agent default. Without a submitted
variant, the default requires matching model IDs and a supported variant.
Recent models and variants are saved in the account's state.
[38](#source-38) [39](#source-39) [40](#source-40)

## Sources

1. <a id="source-1"></a> [Embedded profile](../../internal/agentprofile/builtin/opencode.yaml#L1) — launch, state and secrets.
2. <a id="source-2"></a> [Adapter tests](../../cmd/yoloctl/opencode_test.go#L25) — launch, install, import and completion.
3. <a id="source-3"></a> [Upstream TUI CLI](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/opencode/src/cli/cmd/tui.ts#L108) — auto approval.
4. <a id="source-4"></a> [Icon table](../../internal/config/tui.go#L223) — OpenCode defaults.
5. <a id="source-5"></a> [Feature recipe](../../internal/features/opencode.go#L3) — installation.
6. <a id="source-6"></a> [Upstream installer](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/opencode/script/postinstall.mjs#L23) — native selection and target.
7. <a id="source-7"></a> [Capabilities](../../internal/capabilities/capabilities.go#L217) — network.opencode.
8. <a id="source-8"></a> [Isolated smoke](../../scripts/smoke/opencode.sh#L1) — binary/runtime/persistence checks.
9. <a id="source-9"></a> [Upstream ChatGPT auth](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/opencode/src/plugin/openai/codex.ts#L471) — headless device flow and endpoints.
10. <a id="source-10"></a> [Policy tests](../../internal/agentbox/policy_golden_test.go#L50) — compositions and attribution.
11. <a id="source-11"></a> [Upstream XDG paths](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/core/src/global.ts#L10) — persistent and temporary directories.
12. <a id="source-12"></a> [Upstream auth storage](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/opencode/src/auth/index.ts#L10) — credential file.
13. <a id="source-13"></a> [Import implementation](../../cmd/yoloctl/account_auth.go#L157) — defaultHostAuthPaths and import.
14. <a id="source-14"></a> [Profile validation](../../internal/agentprofile/profile.go#L874) — validateAuth.
15. <a id="source-15"></a> [Secret projection tests](../../internal/agentbox/secret_injection_test.go#L15) — declared keys and argv/label isolation.
16. <a id="source-16"></a> [Confined exec](../../cmd/yoloctl/run.go#L110) — explicit argv through OpenShell SSH.
17. <a id="source-17"></a> [Upstream catalog](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/core/src/models-dev.ts#L217) — snapshot and fetch control.
18. <a id="source-18"></a> [Upstream skills](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/opencode/src/skill/index.ts#L21) — external skills.
19. <a id="source-19"></a> [Upstream config](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/opencode/src/config/config.ts#L482) — inline config merge.
20. <a id="source-20"></a> [Local provider fixture](../../scripts/smoke/opencode-runtime.mjs#L1) — real CLI/tool/session checks without real keys.
21. <a id="source-21"></a> [Upstream runtime flags](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/opencode/src/effect/runtime-flags.ts#L16) — default plugins and LSP control.
22. <a id="source-22"></a> [Upstream flag parsing](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/core/src/flag/flag.ts#L15) — update and model-fetch flags.
23. <a id="source-23"></a> [Upstream database path](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/core/src/database/database.ts#L53) — SQLite under data.
24. <a id="source-24"></a> [Upstream dependency bootstrap](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/opencode/src/config/config.ts#L452) — background plugin-SDK installation.
25. <a id="source-25"></a> [Upstream npm service](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/core/src/npm.ts#L80) — Arborist, script suppression, package resolution and dependency installation.
26. <a id="source-26"></a> [Endpoint compiler](../../internal/agentbox/compose.go#L494) — REST configuration and encoded slash permission.
27. <a id="source-27"></a> [Upstream npm configuration](https://github.com/anomalyco/opencode/blob/v1.18.34/packages/core/src/npm-config.ts#L13) — environment and npm settings.
28. <a id="source-28"></a> [State parent installation](../../internal/features/agent_state_parents.go#L20-L91).
29. <a id="source-29"></a> [Image home ownership](../../internal/agentboximage/composed.go#L70-L78).
30. <a id="source-30"></a> [Managed AIRC client store](../../internal/features/airc.go#L12-L54) — `ManagedAIRCStateDir` and the launcher; cmd/yoloctl `chat_participation_airc_test.go` runs it in OpenCode's launch environment.
31. <a id="source-31"></a> [Managed OpenCode launch](../../cmd/yoloctl/opencode_launch.go#L28-L90) — `agentLaunchArgv` and `agentLaunchProfile` compose the required OpenCode config.
32. <a id="source-32"></a> [Stable launch route](../../cmd/yoloctl/agent_prompt.go#L21-L44) — the native instructions list.
33. <a id="source-33"></a> [OpenCode reminder plugin](../../assets/instructions-v1/hooks/opencode.mjs#L1-L43) — session baseline and output assignment.
34. <a id="source-34"></a> [OpenCode prompt storage](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/opencode/src/session/prompt.ts#L949-L997) — the plugin receives the message before storage.
35. <a id="source-35"></a> [Box create](../../cmd/yoloctl/agentbox.go#L1315-L1333) — prepares the session binary for a real agent and ends with `maybeAutoAttachOrStartSession`, which starts a detached agent session with `--no-attach` or without a terminal.
36. <a id="source-36"></a> [Launch model selection](../../cmd/yoloctl/session_model.go#L19-L73) — `selectManagedModel`; `readOpenCodeModelOptions` at L260–322. Verified at `2f2f3c8c6` and accompanying changes.
37. <a id="source-37"></a> [Launch model and variant config](../../cmd/yoloctl/opencode_launch.go#L129-L244) — `openCodeModelArguments`; final wrapping tested by `TestOpenCodeModelConfigSurvivesWrapping`.
38. <a id="source-38"></a> [Native selected variant](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/tui/src/context/local.tsx#L362-L388) — the model’s listed variants.
39. <a id="source-39"></a> [Native V1 user message](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/opencode/src/session/prompt.ts#L635-L689) — default and submitted variant.
40. <a id="source-40"></a> [Native account model state](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/tui/src/context/local.tsx#L164-L189) — recent models and variants.
41. <a id="source-41"></a> [Native plural agent lowering](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/opencode/src/config/v2-compat.ts#L207-L226) — singular entries take precedence; `lowerAgent` at L396–405.
42. <a id="source-42"></a> [Native mode merge](https://github.com/anomalyco/opencode/blob/v1.19.6/packages/opencode/src/config/config.ts#L550-L557) — deprecated settings overlay the agent.
