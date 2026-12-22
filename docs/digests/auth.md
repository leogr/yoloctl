# Account authentication and mutation safety

Verification: `cae7f0d106ee85c3193168becc12a3ee8fdc25c6` and accompanying changes; re-read cited sources when changing behavior. Per-box mapping and launch paths verified on `7ebfb55569107f56773798c76f68c515e0cf609d` and accompanying changes. Source symbols re-read at `eddfb42a14f31c9f8d85069f2a861931367da86d`. Native auth and account-view waits re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. Environment redesign source verified at `67dc587b142473accdd67f7381f12506087d69c6` and accompanying changes.

[FACT] At creation, `userEnvironmentJSON` loads the selected account and
projects nonempty values from the profile and the box's extra
`secret_injection` references. The native confined path uses its private
bootstrap. The privileged endpoint receives the map via a VM-local engine
environment entry. An unreadable or invalid account fails creation, even
with no rules. [1](#source-1) [17](#source-17) [18](#source-18)

[FACT] Extra rules require a real agent and account. Exact pairs coalesce.
Validation refuses two sources for one target and reserved OpenShell or
managed chat names. A present account value overrides any delivered literal
for its target. A missing or empty value leaves the lower environment in
place. [1](#source-1)
[17](#source-17) [19](#source-19)

[FACT] The built-in Claude adapter declares `ANTHROPIC_API_KEY`, a native
`.credentials.json`, and `CLAUDE_CONFIG_DIR` pointing into its mounted leaf.
The Codex adapter declares native `auth.json` for OpenAI credentials and only
the four optional AWS secret-injection rules described in [Bedrock setup](bedrock.md).
Storing `OPENAI_API_KEY` in an account alone therefore does not configure the
shipped Codex adapter. Native credentials are written by the agent or imported
once. [2](#source-2) [3](#source-3)

[FACT] `required_env` supplies the managed agent's nonsecret command prefix
after account injection. Its assignments appear in process argv. Custom
profiles using the old `launch_env` key must rename it in the host catalog
YAML before using the profile. Codex launches with `CODEX_HOME` pointing
at its bound leaf. [4](#source-4) [15](#source-15) [20](#source-20)

[FACT] Native import reads an explicit `--file` or the profile's preferred
host filenames followed by its credential filename. It requires an existing
account and a running controller. The caller reads the file; the worker
compares the adapter digest, refuses active account consumers, and writes via
the native helper while holding the account lock. Claude also has
a declared API-key extraction fallback stored as an account secret. The
operation copies once; it does not synchronize later host edits or own the
agent's subsequent credential updates. [2](#source-2) [5](#source-5) [9](#source-9)

[FACT] Secret set captures the first line of stdin, or every line of a
`--from-env` value, in the caller, then sends a private request payload. On a terminal it turns echo off, then prompts on
stderr and reads one line; Ctrl+C ends the read with the terminal restored and
sends nothing. It never reads the controller root environment for a host
variable. Secret edit files are private and local; optimistic revision
checks protect their save. Both operations require the controller.
[9](#source-9) [10](#source-10) [16](#source-16)

[FACT] Active-consumer checks inspect running containers using authoritative
runtime inventory. They match either the desired account or actual account
label. Explicit generic-shell labels establish that a missing account label
is expected; an unknown running identity fails closed. Native import refuses
consumers; forced account destruction stops them. It continues after a stop
error that says "not found" only when a new lookup shows the box stopped or
gone. Without `--force`, a box
declaration of the space blocks destruction when it selects the account,
running or not, or cannot be read and names neither an account nor
`agent: none`. Destruction removes native
state before the account manifest, retaining the declaration when native
cleanup fails. [6](#source-6) [7](#source-7)

[FACT] Auth status recognizes local Claude/Codex credential material with bounded
VM-native reads. Empty/malformed or tokenless objects do not count as credentials;
unknown formats remain unverified. Codex recognizes a nonempty API key or access
token; other adapters retain file-presence status. Stored declared AWS keys
receive only a presence summary. The output leaves
provider validity, process environment and external auth unverified. Storage/access errors
remain unavailable. AWS setup and the optional CLI feature are documented in
[Bedrock setup](bedrock.md). Codex file-store guidance does not force a store/provider
or add a mount; use --file for a host CODEX_HOME override. Claude's managed in-leaf
relocation and selected-profile import are detailed separately. List/show never reveal
secret values. [5](#source-5) [7](#source-7) [14](#source-14) [15](#source-15)

[FACT] Reconcile compares the account name and a digest of the extra
reference pairs recorded at creation. Absence of the digest means no extras.
Order, duplicate pairs and account contents do not affect it. Saving changed
mappings preserves the container and names the explicit recreate remedy.
Start and restart can reuse the recorded values. [1](#source-1) [8](#source-8)

[FACT] Antigravity (`agy`) declares a separate native leaf and nested token file,
plus optional `GEMINI_API_KEY` injection. API-key mode additionally requires
its provider setting; native import does not export a host keyring. [11](#source-11)

[FACT] Pi declares nested native `agent/auth.json` and four provider API-key
secrets. Import copies every credential in the file, not settings or history.
Stored Pi credentials precede environment keys. [12](#source-12)

[FACT] OpenCode imports the whole native auth.json, uses five declared provider
secrets and persists XDG state in one leaf. Its optional auth.import_home_dir
selects a home-relative host import directory; custom XDG roots use --file. [13](#source-13)

[FACT] `account auth status` follows the caller context through its native
read. `account show` gives optional state-leaf discovery one minute, and its plan readings a minute of their own ([shared plan readings](plan-sharing.md)). An
unavailable leaf inventory differs from a successful empty list. Caller
cancellation ends either request. [5](#source-5) [7](#source-7)

## Sources

1. <a id="source-1"></a> [internal/agentbox/secret_injection.go](../../internal/agentbox/secret_injection.go#L23-L156) — validation, snapshot and `userEnvironmentJSON`.
2. <a id="source-2"></a> [internal/agentprofile/builtin/claude.yaml](../../internal/agentprofile/builtin/claude.yaml#L111-L177) — native state and managed environment.
3. <a id="source-3"></a> [internal/agentprofile/builtin/codex.yaml](../../internal/agentprofile/builtin/codex.yaml#L124-L133) — native `auth` and the four optional AWS secret rules.
4. <a id="source-4"></a> [cmd/yoloctl/launchenv.go](../../cmd/yoloctl/launchenv.go#L26-L52) — `applyRequiredEnv`.
5. <a id="source-5"></a> [cmd/yoloctl/account_auth.go](../../cmd/yoloctl/account_auth.go#L129-L422) — `resolveAccountAuthTarget`, `defaultHostAuthPaths`, `newAccountAuthImportCmd`, `importSecretIntoAccount`, `accountAuthStatus`.
6. <a id="source-6"></a> [cmd/yoloctl/space_lifecycle.go](../../cmd/yoloctl/space_lifecycle.go#L211-L262) — `stopAccountUsers`: authoritative consumer matching; `consumerStopped`.
7. <a id="source-7"></a> [cmd/yoloctl/account.go](../../cmd/yoloctl/account.go#L224) — show, edit, deletion, secret commands.
8. <a id="source-8"></a> [internal/agentbox/diff.go](../../internal/agentbox/diff.go#L401-L425) — account name and reference-pair drift; `reconcile.go` implements the replacement refusal.
9. <a id="source-9"></a> [cmd/yoloctl/controller_documents.go](../../cmd/yoloctl/controller_documents.go#L358-L430) — native import and profile digest validation.
10. <a id="source-10"></a> [cmd/yoloctl/controller_client.go](../../cmd/yoloctl/controller_client.go#L192-L227) — caller secret capture and local editor.

11. <a id="source-11"></a> [Antigravity adapter](agy.md) — native installation, auth and runtime contracts.

12. <a id="source-12"></a> [Pi adapter](pi.md) — install, state, provider and runtime contracts.

13. <a id="source-13"></a> [OpenCode adapter](opencode.md) — native runtime, account and validation contracts.

14. <a id="source-14"></a> [Claude profile storage](claude-auth.md) — managed relocation, supported local formats, import and preservation order.
15. <a id="source-15"></a> [Codex profile](../../internal/agentprofile/builtin/codex.yaml#L45-L48) — native state path and required environment.
16. <a id="source-16"></a> [cmd/yoloctl/secret_prompt_unix.go](../../cmd/yoloctl/secret_prompt_unix.go#L22) — `readHiddenLine`: echo off before the prompt, a polled read with nothing left reading after cancellation, settings restored on every return.
17. <a id="source-17"></a> [Native launch plan](../../internal/agentbox/openshell_container_plan_linux.go#L151) — private bootstrap and literal precedence in `bootstrapForCreated`.
18. <a id="source-18"></a> [Privileged engine launch](../../internal/container/container.go#L129) — private entry inheritance with only its key in argv.
19. <a id="source-19"></a> [Privileged child environment](../../internal/boxendpoint/boxendpoint.go#L148-L201) — workload literals and account-map precedence.
20. <a id="source-20"></a> [Profile decode](../../internal/agentprofile/profile.go#L917-L933) — strict load and rename diagnostic.
