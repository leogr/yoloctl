# Antigravity CLI adapter

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; reporter `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes;
official Linux amd64 release `1.2.17`, inspected 2026-10-05. Re-read cited
sources when changing behavior. PTY policy verified at `34c0176b` and accompanying changes.
Team instructions launch wiring verified at `63b6cc1b77b96939169c7c0fd0bdf39006ebf723` and accompanying changes.

[FACT] The `agy` profile requires `agy`, `github` and its status line
reporter `yolo.agent.observe-agy` ([agy reporter](agy-observation.md)) plus
`yolo.agent.pty-agy`. It uses the Ubuntu base and launches `agy --dangerously-skip-permissions --sandbox=false` with
`AGY_CLI_DISABLE_AUTO_UPDATE=true`. OpenShell supplies confinement. The native
CLI's help accepts those flags; a confined startup logged that `true` disables
updates, while `1` still spawned an updater. The icon is `⋏` (U+22CF).
[1](#source-1) [2](#source-2) [8](#source-8)

[FACT] `native_release: antigravity` selects a reviewed distribution, mutually
exclusive with `npm_package`. Copied profiles retain it without agent-name
dispatch. Image builds and runtime updates use the same installer, querying
the official Linux amd64/arm64 manifest. It validates the artifact location
and SHA512, copies only the regular `antigravity` archive member, and atomically
replaces `/home/sandbox/.local/share/yoloctl/agy/agy`. Metadata records the
installed version; status never executes an agent through outer `nerdctl exec`.
Failed downloads/checks preserve the previous installation. Versions, status,
explicit updates and lifecycle autoupdate support both npm and native sources.
The native executable itself never runs during outer maintenance.
The installer completed in a disposable Linux amd64 box; its binary was
sandbox-owned and reported the recorded 1.2.17 version. That download used
explicit unconfined networking and does not validate the agent allow-list.
[3](#source-3) [4](#source-4) [9](#source-9) [14](#source-14) [15](#source-15)

[FACT] The account's `agy` leaf mounts at `/home/sandbox/.gemini` and includes
`antigravity-cli/` and shared `config/` state.
Native import copies `antigravity-cli/antigravity-oauth-token` once, refuses
active consumers, and does not copy settings or export host keyrings. A
confined 1.2.17 startup selected file storage without D-Bus; another process
read a synthetic saved consumer token and attempted Code Assist eligibility.
A disposable PTY probe reached the authorization-code prompt without SSH
environment overrides. These probes do not establish a real Google login.
[1](#source-1) [5](#source-5) [8](#source-8)

[FACT] Upstream documents remote URL/code OAuth. Optional API-key mode needs
both the injected account secret `GEMINI_API_KEY` and `modelProvider: "gemini"`
in `~/.gemini/antigravity-cli/settings.json`. A key alone does not select it.
Google documents configuration migration from Gemini CLI to Antigravity.
[1](#source-1) [10](#source-10) [11](#source-11)

[FACT] The pinned Linux Rust installer is a member of the read-only box
program set. A recipe naming its build-context file, under any feature name,
records the selected installer's digest; the root controller adds its own
verified bytes, which the image binds only while the installer runs. Custom
native-release profiles can use the updater from their mounted set without the
agy feature. An older box whose inspect lists no such member, or another mount
there, keeps its installed agent on automatic update and gets a recreation
remedy on explicit update; an inspect without a mount list gets the inspection
diagnostic. [3](#source-3) [14](#source-14) [19](#source-19) [20](#source-20)

[FACT] The agy image links its public `agy` to a static Rust launcher in the
mounted box program set. It skips first-use setup for leading help, version,
and update arguments, then replaces itself with the native agy with auto-update
disabled. Existing containers retain their image launcher and mounted set
until recreation. [6](#source-6) [17](#source-17) [18](#source-18)

[FACT] The image's `agy` launcher atomically seeds a missing settings file with
`enableTelemetry: false` and `enableTerminalSandbox: false`, plus the
reporter's `statusLine` when its launcher is installed; existing settings
are preserved. With the operator helper mounted, it links read-only guidance
into the documented global skills directory. The parent remains sandbox-owned;
the launcher does not create root-owned directories inside account state.
A stale link after operator revocation supplies neither the helper nor authority.
[6](#source-6) [12](#source-12) [16](#source-16)

[FACT] In isolated-home synthetic-auth probes, native 1.2.17 rewrote these
defaults to `{}`. It removed `enableTelemetry` for both true and false inputs,
retained a true `enableTerminalSandbox`, and omitted a false one. Its startup
log reported consulting server telemetry settings and defaulting to disabled
after authentication failed. Seeding the JSON is not proof of a persistent or
effective telemetry opt-out. The smoke checks the installed launcher's defaults
before native execution, without requiring those keys to survive an agent save.
[8](#source-8) [13](#source-13)

[FACT] `network.agy` attributes port-443 grants only to the native executable:
daily/standard Code Assist, Gemini API, OAuth token exchange, Google userinfo
and `antigravity-unleash.goog` feature configuration. It grants no Node/curl,
package-download or Google-wide wildcard access. Confined 1.2.17 probes observed
the same executable running its language server and requesting daily Code Assist,
userinfo and feature configuration. Its language server also attempted
`play.googleapis.com/log` with the seeded false preference; that host remains
denied. [7](#source-7) [8](#source-8)

[FACT] The profile's policy-only `yolo.agent.pty-agy` feature requires
`fs.pty.allocate` for nested terminal allocation, including agy's daemon tasks.
It makes `/dev/pts` and `/dev/tty` writable in the confined policy. The composed
image reference stays the same. [1](#source-1) [21](#source-21) [22](#source-22)
[23](#source-23) [24](#source-24)

[FACT] Regressions cover launch/state, nested import, secret isolation,
distribution validation, rejected archive preservation, settings preservation,
policy goldens and icon width. The isolated smoke adds image/update/policy,
operator guidance and persistence checks; `SMOKE_AGY_AUTH_FILE` enables real
OAuth and shell tools across two processes. The default synthetic smoke does
not establish completed personal login, token refresh, model/tool compatibility
or interactive terminal behavior; those require separate live validation. [5](#source-5)
[9](#source-9) [13](#source-13)

[FACT] The v1 stable route passes the prompt directory through `--add-dir`.
The private hook registration runs the native facts reader at
`SessionStart` and `PreInvocation` when the selected role gets a reminder.
The stable route applies independently of the reminder. Hook discovery and
injected text on the installed agent are live trial checks. [25](#source-25)
[26](#source-26) [27](#source-27)

See [Antigravity model resolution](agy-model-resolution.md) for managed model and effort requests.

## Sources

1. <a id="source-1"></a> [agy profile](../../internal/agentprofile/builtin/agy.yaml#L1) — launch/auth/state declarations.
2. <a id="source-2"></a> [TUI defaults](../../internal/config/tui.go#L216) — `DefaultAgentIcons` and YAML template.
3. <a id="source-3"></a> [Native distribution](../../internal/nativerelease/release.go#L1) — reviewed source, verification and replacement.
4. <a id="source-4"></a> [Distribution dispatch](../../cmd/yoloctl/agent_distribution.go#L1) — latest, installed version and maintenance.
5. <a id="source-5"></a> [Adapter regressions](../../cmd/yoloctl/agy_test.go#L16) — launch, account leaf, nested import and completion.
6. <a id="source-6"></a> [Launcher](../../helpers/agy-launch/src/main.rs#L36-L125) — defaults and operator link.
7. <a id="source-7"></a> [Policy golden](../../internal/agentbox/testdata/policy_golden/agy.yaml#L1) — complete compiled grants.
8. <a id="source-8"></a> [Official amd64 manifest](https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/linux_amd64.json) — release 1.2.17 archive SHA512 beginning `d0ebe612f7cfc21c`; confined help/startup and synthetic-token probes against that artifact.
9. <a id="source-9"></a> [Installer regressions](../../helpers/native-release-install/test-install.py#L1) — corrupt hash, symlink member and foreign URL preservation.
10. <a id="source-10"></a> [Official installation/auth guide](https://www.antigravity.google/docs/cli/install/) — remote login and API-key selection, accessed 2026-10-05.
11. <a id="source-11"></a> [Official Gemini migration guide](https://www.antigravity.google/docs/cli/gcli-migration/) — configuration migration, accessed 2026-10-05.
12. <a id="source-12"></a> [Official skills guide](https://www.antigravity.google/docs/skills/) — global `~/.gemini/antigravity-cli/skills`, accessed 2026-10-05.
13. <a id="source-13"></a> [Isolated smoke](../../scripts/smoke/agy.sh#L1) — default synthetic checks and optional real personal OAuth/tool gate.

14. <a id="source-14"></a> [Native installer](../../helpers/native-release-install/src/main.rs#L102-L219) — verified download and atomic replacement.
15. <a id="source-15"></a> [Lifecycle autoupdate](../../cmd/yoloctl/autoupdate.go#L18) — distribution dispatch.
16. <a id="source-16"></a> [Launcher regression](../../helpers/agy-launch/src/main.rs#L168) — atomic first-use seed and preservation of existing settings.
17. <a id="source-17"></a> [Image recipe](../../internal/features/agy.go#L5-L13) — the public symlink.
18. <a id="source-18"></a> [Program set](../../internal/browserbridge/pair.go#L73-L191) — `readPair`, `readReceipt` and receipt identity. Launcher evidence verified at 982646ba and accompanying changes.
19. <a id="source-19"></a> [Native maintenance admission](../../cmd/yoloctl/agent_distribution.go#L116-L195) — verifies the bound set and gives the recreate remedy. Installer evidence verified at e206607e and accompanying changes.
20. <a id="source-20"></a> [Installer context](../../internal/agentboximage/feature_context.go#L13-L48) — `FeatureBuildFiles`, `WithNativeReleaseInstaller`; `writeBuildContext` in internal/controller/image_backend.go and the digest line in `renderDockerfile`, internal/features/features.go. Verified at 77b9f2cd and accompanying changes.

21. <a id="source-21"></a> [PTY feature](../../internal/features/features.go#L134-L138) — policy-only capability requirement.
22. <a id="source-22"></a> [PTY paths](../../internal/capabilities/capabilities.go#L121-L124) — writable terminal devices.
23. <a id="source-23"></a> [Managed box regression](../../cmd/yoloctl/agy_test.go#L46-L64) — effective feature and image identity.
24. <a id="source-24"></a> [Profile policy golden](../../internal/agentbox/testdata/policy_golden/agy_github.yaml#L20-L28) — compiled device grants.
25. <a id="source-25"></a> [Stable launch route](../../cmd/yoloctl/agent_prompt.go#L37-L61) — agy uses the profile's directory argument.
26. <a id="source-26"></a> [Private agy hook registration](../../assets/team/instructions-v1/hooks/agy-hooks.json#L1-L16) — the native reader runs directly.
27. <a id="source-27"></a> [Antigravity hook handlers](https://antigravity.google/docs/hooks/#hook-handler-configuration) — shell command registration and event contract, accessed 2026-12-14.
