# OpenCode adapter

Verification: `bfa83927136293f6dfdbfe32ddf7eca3b235a2c8` and accompanying changes; resume verified at `a5aee59742bfa7a3c3feb49f18c61194e5f94374` and accompanying changes; AIRC client store at `7ddb897c6819654706e82ab0dac0376cfd998cee` and accompanying changes. Environment redesign source verified at `67dc587b142473accdd67f7381f12506087d69c6` and accompanying changes.
Managed launch source reference verified at `6c1a31b6` and accompanying changes.
Upstream inspected at `v2.6.6`. Package, profile and sign-in verified on tree `1665b5386a7d`; npm metadata read for 2.6.6 and 2.6.7.
Re-read cited sources when changing behavior.

[FACT] The embedded `opencode` profile requires `opencode`, `github` and `yolo.agent.observe-opencode`, launches
`opencode --standalone --auto`, and uses `@opencode/cli` for npm versions/update commands.
`--standalone` runs a private server instead of the background service.
`--auto` approves requests not explicitly denied by OpenCode configuration;
OpenShell supplies confinement. The existing tab icon is `OC`.
[1](#source-1) [2](#source-2) [3](#source-3) [4](#source-4)

[FACT] The feature installs ripgrep and `@opencode/cli@latest` at the managed npm
prefix. Upstream postinstall selects the platform/CPU package and hardlinks or
copies its native binary to `@opencode/cli/bin/opencode.exe`, including Linux.
Consequently `network.opencode` attributes egress to that executable, not Node.
The compiled Bun binary can also execute JavaScript with `BUN_BE_BUN=1`: this
is a process-path grant, not an assertion that only trusted agent code can use it.
[5](#source-5) [6](#source-6) [7](#source-7) [8](#source-8) [16](#source-16)

[FACT] The capability grants HTTPS to `registry.npmjs.org`, `opencode.ai`, `api.anthropic.com`,
`api.openai.com`, `auth.openai.com`, `chatgpt.com`,
`generativelanguage.googleapis.com` and `openrouter.ai`. This covers Zen and
common provider APIs, ChatGPT OAuth and npm plugins; it is not arbitrary
web egress. Custom registries/providers require explicit capabilities. Shell PTYs
remain opt-in. Policy goldens cover isolated, GitHub and read-only compositions.
[7](#source-7) [8](#source-8) [9](#source-9) [10](#source-10)

[FACT] Managed OpenCode keeps state paths, the CLI update switch, its plugin
configuration and loopback bypass in `required_env`. Model fetching is
disabled through an overridable profile default. [1](#source-1) [28](#source-28)

[FACT] The account's OpenCode leaf binds at
`/home/sandbox/.local/share/opencode`. XDG data retains that conventional path;
launch overrides place config, cache, state and npm's download cache beneath that leaf. Config
is `config/opencode/opencode.json` there. Sign-ins are rows of the
`credential` table in OpenCode's SQLite database, so they and the agent
settings use the account mount. The built-in profile has no `auth` block.
`account auth import` and `status` refuse it, and a copied profile that still
names an untyped root `auth.json`, with the same sentence; other
declarations keep their route.
[1](#source-1) [2](#source-2) [11](#source-11) [12](#source-12) [13](#source-13) [22](#source-22)
The enrolled box's AIRC launcher and OpenCode delivery use the store selected
by its managed chat projection. Migrated and new participant boxes use
`/var/lib/yoloctl/box-data/airc`. Existing legacy participants use their original
box-local store until the consented upgrade. [27](#source-27)

[FACT] Image composition creates OpenCode's `.local` and `.local/share`
parents with sandbox ownership. Bare exec can create `.local/state`. The smoke
runs bare `opencode --version`. [8](#source-8) [25](#source-25) [26](#source-26)

[FACT] A custom OpenCode profile that declares another file keeps the general
file route: `auth.import_home_dir` chooses the host directory relative to home;
absent it, import uses `~/<basename(state_container_path)>`. Preferred
`import_files` precede `credential_file`, with duplicates removed.
Validation rejects absolute/escaping directories. Active consumers prevent
import; status establishes native-file presence, not provider acceptance.
[2](#source-2) [13](#source-13) [14](#source-14)

[FACT] Declared account secrets are `OPENCODE_API_KEY`, `ANTHROPIC_API_KEY`,
`OPENAI_API_KEY`, `GOOGLE_GENERATIVE_AI_API_KEY` and `OPENROUTER_API_KEY`.
They use supervisor environment delivery, never launch argv. Changed secrets
need box recreation. OpenAI offers a device login inside OpenCode, labelled
`Codex device code (legacy)`.
[1](#source-1) [9](#source-9) [15](#source-15)

[FACT] Managed launch disables self-updates and model-catalog fetching,
configures sharing disabled, and exempts loopback from proxies.
OpenCode reads the inline configuration from `OPENCODE_CONFIG_CONTENT` and
discovers operator guidance through the existing `~/.agents/skills` mount.
These settings do not grant more network destinations.
[1](#source-1) [17](#source-17) [18](#source-18) [19](#source-19) [21](#source-21)

[FACT] OpenCode provides `@opencode/plugin` and `effect` to plugins from its own
binary and rejects a plugin's separate copy. It installs configured npm plugins
through bundled Arborist in the native process with `ignoreScripts: true`.
The registry grant permits encoded slashes used by scoped package URLs. Loaded
plugin hooks run within the agent's existing authority.
[1](#source-1) [20](#source-20) [23](#source-23) [24](#source-24) [30](#source-30)

[FACT] `smoke-opencode` tests installation, attributed HTTPS, secret replacement,
import refusal and native state across box/VM replacement. Its local provider
fixture runs the real CLI, checks plugin loading, a shell tool without new PTYs, operator skill
discovery and saved-session resumption. Optional OpenAI credentials enable a real
provider request. These definitions do not establish live image/VM or OAuth
validation; first login, token refresh and interactive terminal behavior require
separate checks. [8](#source-8) [20](#source-20)

[FACT] A solo or team prompt remains in OpenCode's native `instructions` list.
The launch adds yoloctl's plugin folders to `plugins` in the same inline
configuration, before the profile's own entries; a profile with a version 1
`plugin` list gets them there. Selecting a reminder registers
a private plugin folder in the same configuration as the observer and chat
delivery. Its `prompt` hook marks a conversation with a new message, including
AIRC batches. Its `context` hook reads the facts once for that message and adds
due text to the system context of every model step of the turn. OpenCode saves
neither. The first message in each conversation starts with empty memory. A
successful compaction or a `tui.session.select` event resets only that
conversation.
[28](#source-28) [29](#source-29) [31](#source-31)

For the conversation saved per box, the bundled reporters, and compatibility
when switching controller builds, see [OpenCode resume](opencode-resume.md).
The [foreground observation](opencode-observation.md) supplies known failure
categories to Chat Participants and Details.

[Chat delivery](opencode-chat-delivery.md) covers the listener. Saved model and
effort at launch and resume are in [model and effort](resume-model-effort.md).

## Sources

1. <a id="source-1"></a> [Embedded profile](../../internal/agentprofile/builtin/opencode.yaml#L1) — launch, state and secrets.
2. <a id="source-2"></a> [Adapter tests](../../cmd/yoloctl/opencode_test.go#L25) — launch, install, completion and `TestOpenCodeSignInHasNoFileRoute`.
3. <a id="source-3"></a> [Upstream CLI flags](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/cli/src/commands/commands.ts#L15-L53) — private server and auto approval.
4. <a id="source-4"></a> [Icon table](../../internal/config/tui.go#L223) — OpenCode defaults.
5. <a id="source-5"></a> [Feature recipe](../../internal/features/opencode.go#L3) — installation.
6. <a id="source-6"></a> [Upstream installer](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/cli/script/postinstall.mjs#L14-L131) — native selection and target.
7. <a id="source-7"></a> [Capabilities](../../internal/capabilities/capabilities.go#L217) — network.opencode.
8. <a id="source-8"></a> [Isolated smoke](../../scripts/smoke/opencode.sh#L1) — binary/runtime/persistence checks.
9. <a id="source-9"></a> [Upstream OpenAI sign-in](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/core/src/plugin/provider/openai.ts#L194-L218) — device flow and endpoints.
10. <a id="source-10"></a> [Policy tests](../../internal/agentbox/policy_golden_test.go#L50) — compositions and attribution.
11. <a id="source-11"></a> [Upstream directories](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/util/src/global.ts#L5-L22) — data, config, cache and state.
12. <a id="source-12"></a> [Upstream sign-in storage](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/core/src/credential/sql.ts#L5-L14) — the `credential` table.
13. <a id="source-13"></a> [Import and status target](../../cmd/yoloctl/account_auth.go#L127-L189) — `resolveAccountAuthTarget`, `openCodeSignIn` and `defaultHostAuthPaths`.
14. <a id="source-14"></a> [Profile validation](../../internal/agentprofile/profile.go#L874) — validateAuth.
15. <a id="source-15"></a> [Secret projection tests](../../internal/agentbox/secret_injection_test.go#L15) — declared keys and argv/label isolation.
16. <a id="source-16"></a> [Published package](https://registry.npmjs.org/@opencode%2Fcli) — `bin` names `bin/opencode.exe` in 2.6.6 and 2.6.7.
17. <a id="source-17"></a> [Upstream server options](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/cli/src/server-process.ts#L118-L134) — model fetch switch and inline configuration.
18. <a id="source-18"></a> [Upstream skills](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/core/src/config/plugin/skill.ts#L272-L286) — `.agents` skills.
19. <a id="source-19"></a> [Upstream config](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/core/src/config.ts#L345-L360) — `OPENCODE_CONFIG_CONTENT`.
20. <a id="source-20"></a> [Local provider fixture](../../scripts/smoke/opencode-runtime.mjs#L1) — real CLI/tool/session checks without real keys.
21. <a id="source-21"></a> [Upstream updater](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/cli/src/services/updater.ts#L608) — self-update switch.
22. <a id="source-22"></a> [Upstream database path](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/cli/src/database-path.ts#L4-L13) — SQLite under data.
23. <a id="source-23"></a> [Upstream npm service](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/util/src/npm.ts#L270-L285) — Arborist and script suppression.
24. <a id="source-24"></a> [Endpoint compiler](../../internal/agentbox/compose.go#L494) — REST configuration and encoded slash permission.
25. <a id="source-25"></a> [State parent installation](../../internal/features/agent_state_parents.go#L20-L91).
26. <a id="source-26"></a> [Image home ownership](../../internal/agentboximage/composed.go#L70-L78).
27. <a id="source-27"></a> [Managed AIRC client store](../../internal/features/airc.go#L12-L54) — `ManagedAIRCStateDir` and the launcher; cmd/yoloctl `chat_participation_airc_test.go` runs it in OpenCode's launch environment.
28. <a id="source-28"></a> [Managed OpenCode launch](../../cmd/yoloctl/opencode_launch.go#L28-L90) — `agentLaunchArgv`, `agentLaunchProfile` and `openCodeConfigPlugins`.
29. <a id="source-29"></a> [Stable launch route](../../cmd/yoloctl/agent_prompt.go#L21-L44) — the native instructions list.
30. <a id="source-30"></a> [Upstream plugin runtime](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/plugin/src/runtime.ts#L8-L38) — provided modules and the refusal of copies.
31. <a id="source-31"></a> [OpenCode reminder plugin](../../assets/instructions-v1/hooks/opencode.mjs#L20-L48) — hooks, memory and resets.
