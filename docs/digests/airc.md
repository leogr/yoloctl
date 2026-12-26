# AIRC packaging and agentless sessions

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; client store at `7ddb897c6819654706e82ab0dac0376cfd998cee` and accompanying changes; dialog note checked at yoloctl `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; upstream delivery source checked at AIRC `b76ba355863cc3eb51900a313d7647d9190eedfa` and `84ea507836e82ea0581180e794d289523788c373`. Release selection and the managed channel access schema checked at yoloctl `df13be007c760446b7cc75ef979cb83cb04fd0ea` and accompanying changes. The v0.4.0-rc.10 selection (source `2e0c7305759bd13267c2e3e51e3e0ed143e18d45`, schema 12) and both archive hashes checked against its published `SHA256SUMS` at yoloctl `12fbbfb1a1c00b7a924d75ca628ddcb809c9eb64` and accompanying changes.
Chat allocation and membership paths re-read at `ae8cc5a25cbb4c6aad6f2b65d8fe262377f48326` and accompanying changes. Service-only upload route re-read at `017926b0a` and accompanying changes.

Direct-route smoke source verification: yoloctl `ee88de4d528a26a107e3f38384423565b8d773fe`
and accompanying changes.
Managed listener launch selection verified at `6c1a31b6` and accompanying changes.

[FACT] `yolo.chat.skill` installs the named/JSONL client, server, Codex delivery
adapter, Claude delivery plugin and upstream skill. It requires no capabilities
and creates no credentials. Skills use Codex/Claude system paths and shared
`.agents/skills`. [1](#source-1) [2](#source-2)

[FACT] Repartee, `airc-box`, `yolo.chat.server` and `yolo.chat.repartee` are
removed. After custom-feature lookup, either feature name fails with managed-room/
`yolo.chat.skill` guidance, not an alias; custom features may reuse those names.
[2](#source-2) [13](#source-13)

[FACT] Recipes fetch the AIRC v0.4.0-rc.10 archive selected by the release
manifest for the build architecture (`uname -m`), verified by its pinned SHA-256
before extraction, not embedded source. A shebang heredoc bounds installer
Dockerfile lines and shell arguments.
[1](#source-1) [13](#source-13) [17](#source-17) [18](#source-18) [32](#source-32)
The archive's static binaries, skill, Claude plugin and license are installed;
nothing is compiled and the temporary release tree is removed. Pin/installer enter the composed-image recipe hash. Selected release
source includes scoped delivery receipts, the mentions-only/long-task away rule,
shared `m:` references (named client/native view; local `@N` arguments refused)
and same-account nick regain.
[1](#source-1) [3](#source-3) [4](#source-4) [23](#source-23)

For the holder-owned use of the packaged adapter, see
[Codex resume listener](codex-resume-listener.md).

[AIRC upstream contracts](airc-upstream.md) cover saved state, channel controls,
recovery, artifacts and monitoring. The manifest selects packaged code;
upstream support does not prove deployment. [3](#source-3)

[FACT] Recursive skill installation includes upstream support files. Codex's
`subscribe`/`airc-codex` queues batches without per-wake reads, rearming or
Python. Optional `--wait-for-idle` with `subscribe --sink-timeout 0` holds each
batch until thread idle; nothing selects it automatically. The separate opt-in
app-server route starts idle input or steers the identified active turn, with
durable protection against uncertain replay; approval routing is untested. See
[26](#source-26) Claude loads copied
`integrations/claude-plugin` through
`/etc/claude-code/managed-settings.d/50-airc-delivery.json`; its only `env`
entries are `CLAUDE_CODE_PLUGIN_DIRS` and `AIRC_DELIVERY_SESSION=space`.
The packaged monitor command passes the Claude session ID as its only argument.
Clear reads that binding from the monitor's argv. The account leaf and base
`managed-settings.json` stay untouched. The legacy helper
records waiter handles, launches nothing. Registration does not prove model wake. [1](#source-1) [13](#source-13) [20](#source-20) [21](#source-21) [23](#source-23)

[FACT] For built-in Claude, OpenCode and Pi with `yolo.chat.skill`, the
tracked or untracked managed launch adds a per-launch `AIRC_DELIVERY_WAKE`
assignment. It selects `messages` for an installed `manager` or `coordinator` role and
`mentions` otherwise. The launch resolves the selected membership store before wiring the listener. The Claude monitor reads the wake setting from its environment. Precedence with an explicit Claude settings override requires
interactive verification. [34](#source-34) [35](#source-35) [36](#source-36) [37](#source-37) [38](#source-38) [39](#source-39)

[FACT] AIRC accepts Claude-monitor delivery on write, without a Claude receipt.
devOpUs’s live check (Claude Code 2.1.312, 2026-10-28) found `/usage` and `/resume`
held turns: batches were accepted ~2 s after a mention, but no turn began until
Esc closed the dialog; the first poll ~1.3 s later showed the monitor event,
with neither tested batch lost. Keep local dialogs closed while awaiting work.
These two single-batch checks held dialogs ~10 s; they establish no longer-hold
or queue guarantee. The checked hooks reference exposes no local-dialog
open/close event. [24](#source-24) [25](#source-25)

[FACT] Finite artifact commands use the configured HTTP endpoint without
opening another IRC connection. Upload requires the account's existing joined
speaking session. EOF completes `--stdin`; a short pipe can publish a partial
or empty file. `--expect-bytes` and `--expect-sha256` check the input before
sending it. When an upload result remains uncertain and the client prints a
resolve command, `airc artifact resolve ID` queries that saved upload.
[19](#source-19) [33](#source-33) [39](#source-39)

[FACT] The built-in chat recipe provides the writable
`/var/lib/yoloctl/box-data/airc` mount and a separate read-only credential
leaf. A read-only selector chooses one store for the current membership.
The launcher, controller, Pi and OpenCode use that selection. A delivery
keeps it for the subscriber's lifetime. Explicit `--state-dir` before the first `--` selects
independent CLI state. When the managed config can't be read, a call that starts
with an option runs as called, so a box that is not enrolled can use
`airc --config FILE`. [28](#source-28) [29](#source-29) [30](#source-30)
[31](#source-31) [43](#source-43)

[FACT] A fixed participant receives the stable `YOLOCTL_CHAT_CONFIG` path at
creation. Enrollment and room publication write the current upload route
beside that config on its read-only mount. The launcher supplies
`AIRC_UPLOAD_BACKEND=vm-service` and `AIRC_UPLOAD_SPACE` at each invocation;
the route's second line stays blank for installed clients, and no server box
is named. Earlier projections get this route at creation. AIRC uses it for recovery advice only for the matching
managed config. [41](#source-41) [42](#source-42)

[FACT] Agentless `session_command` keeps ordered argv, no shell expansion;
real agents, empty executables and NUL bytes are refused. Inspect/copy/set/reuse
preserve/validate it. Set affects future launches; default is a login shell,
positional run argv overrides once.
[5](#source-5) [6](#source-6) [7](#source-7) [8](#source-8)

[FACT] The server advertises `CHANMODES=b,,,mnt`; joined members get 367/368
for `MODE #channel b`, only operators change masks. Masks match
`nick!account@airc` and block joins, unprivileged speaking and uploads. Configured
reads stay available. Limits are 100 masks/channel and 200 ASCII bytes per
expanded mask. [16](#source-16)

[FACT] The server upgrades its database in a transaction. Schema 3 marks
multiline text, schema 4 adds staged attachments, schema 5 adds shared
pins, schema 6 adds channel lifecycle state, schema 7 adds system messages and
schema 8 adds account departure boundaries for catch-up. Schema 9 adds
provisional input checkpoints and schema 10 adds shared SYSTEM IDs while
preserving existing per-channel IDs. Schema 11 adds an upload store identity,
intents and receipts while retaining existing files. Schema 12 stores managed
channel access in the AIRC database.
Older servers refuse newer schemas. [16](#source-16) [22](#source-22)
[27](#source-27) [40](#source-40) [44](#source-44) [45](#source-45)

[FACT] Tests cover declarations, pins, recipes and removed names. The in-box
`aircd` driver uses agent/human clients for steering, readiness/read replay,
confirmed sends, reconnect history and shutdown. Isolated `smoke-airc` adds
image/home identity, skills, absent removed tools, managed `aircd`, detach/rejoin
and restart. Cross-box fixtures use an unconfined room (listeners on container
interfaces, local human on loopback) and
separately authenticated network-confined participants using ordinary direct
AIRC endpoints. After both clients deliver messages, an ungranted Python
executable must receive a permission denial connecting to the same live endpoint;
timeout or connection refusal fails the control. Steering, artifacts and
persistence checks remain. Reruns update only the disposable
controller. Test existence proves no live pass; bridge plaintext proves no remote TLS.
[15](#source-15) [9](#source-9) [10](#source-10) [11](#source-11)
[12](#source-12) [13](#source-13) [14](#source-14)

## Sources

1. <a id="source-1"></a> [AIRC installer](../../internal/features/airc.go#L141-L191) — `aircInstallDockerfile` and archive selection, verification and extraction.
2. <a id="source-2"></a> [internal/features/features.go](../../internal/features/features.go#L101) — feature registry; `Lookup` and `removedFeatures` at L313–L348.
3. <a id="source-3"></a> [Source pin](../../internal/aircrelease/manifest.json#L1) — repository, release tag, source commit and archive SHA-256s.
4. <a id="source-4"></a> [internal/agentboximage/composed.go](../../internal/agentboximage/composed.go#L45) — recipe identity.
5. <a id="source-5"></a> [internal/agentbox/agentbox.go](../../internal/agentbox/agentbox.go#L125) — `SessionCommand`; `Config.Validate` at L632.
6. <a id="source-6"></a> [cmd/yoloctl/session_client.go](../../cmd/yoloctl/session_client.go#L468) — `ensureAgentSession`; `resolveSessionArgv` at L1027.
7. <a id="source-7"></a> [cmd/yoloctl/session_client.go](../../cmd/yoloctl/session_client.go#L1035-L1073) — `resolveSessionArgvWithPiBinding` for agentless commands and login-shell fallback.
8. <a id="source-8"></a> [cmd/yoloctl/agentbox_reconcile.go](../../cmd/yoloctl/agentbox_reconcile.go#L1356-L1365) — `applySetOptions` command replacement for the next session.
9. <a id="source-9"></a> [cmd/yoloctl/airc_test.go](../../cmd/yoloctl/airc_test.go#L13) — persistence, copy, set/clear and inspect regressions.
10. <a id="source-10"></a> [scripts/smoke/airc-runtime.py](../../scripts/smoke/airc-runtime.py#L74) — direct `aircd` and real-client driver; `shared_msgid`/`confirmed` at L51–L65 check named-client references.
11. <a id="source-11"></a> [scripts/smoke/airc.sh](../../scripts/smoke/airc.sh#L1) — isolated deployment.
12. <a id="source-12"></a> [internal/agentbox/session_command_test.go](../../internal/agentbox/session_command_test.go#L10) — argv validation boundaries.
13. <a id="source-13"></a> [internal/features/airc_test.go](../../internal/features/airc_test.go#L18) — source pin, installation contract, removed names and multiline recipe regressions.
14. <a id="source-14"></a> [scripts/smoke/airc-attach.py](../../scripts/smoke/airc-attach.py#L14) — managed `aircd` session driver.

15. <a id="source-15"></a> [scripts/smoke/airc-cross-box.py](../../scripts/smoke/airc-cross-box.py#L37) — bounded event waits, membership readiness and isolated cross-box collaboration driver.
16. <a id="source-16"></a> [AIRC a9d1d9b](https://github.com/leogr/airc/blob/a9d1d9bbf24858c64e1ce2c398ee7a2ec1e0c5a9/src/server/core.rs#L806-L812) — `mode` L1589–1739; `src/server/ban.rs:1–60` masks/limits; `src/store.rs:37–125` schema/upgrades/bans.
17. <a id="source-17"></a> [BuildKit v0.35.2 parser](https://github.com/moby/buildkit/blob/v0.35.2/frontend/dockerfile/parser/parser.go#L305) — physical-line scanner limit.
18. <a id="source-18"></a> [BuildKit v0.31.2 RUN conversion](https://github.com/moby/buildkit/blob/v0.31.2/frontend/dockerfile/dockerfile2llb/convert.go#L1358) — shebang heredoc execution from a mounted script.
19. <a id="source-19"></a> [AIRC finite CLI](https://github.com/leogr/airc/blob/a9d1d9bbf24858c64e1ce2c398ee7a2ec1e0c5a9/src/bin/airc.rs#L101-L195) — artifact dispatch; `src/client.rs:1157–1327`, `src/server/core.rs:2116–2187`, `src/agent_session/state.rs:785–816` file/metadata contracts.
20. <a id="source-20"></a> [AIRC monitor helper](https://github.com/leogr/airc/blob/a9d1d9bbf24858c64e1ce2c398ee7a2ec1e0c5a9/skills/airc/scripts/airc-monitor.py#L28-L157) — bounded retained-handle state; `src/agent_session/mod.rs:192–218,411–468,625–637` waiter observation/renewal.
21. <a id="source-21"></a> [AIRC Codex adapter](https://github.com/leogr/airc/blob/b1e88a82d83554b94ff53a04cb2fa8563bf6e37b/src/bin/airc-codex.rs#L1-L132) — stdin bounds, parent/header checks, literal queue argv and receipt classification.
22. <a id="source-22"></a> [AIRC 7da4150 store](https://github.com/leogr/airc/blob/7da41509514601ec60d4b7a97ec3dedf5ad090db/src/store.rs#L75-L98) — schema 4 migration and newer-schema refusal.

23. <a id="source-23"></a> [Selected AIRC skill](https://github.com/leogr/airc/blob/8a03beadfa18dfcc958711652547e1acdc3569c8/skills/airc/SKILL.md#L57-L73) — away/back rule; receipt notice L126–147 and shared reference contract L188–196; Codex wait-for-idle section in `references/codex.md` L120–165.

24. <a id="source-24"></a> [Claude delivery recipe](https://github.com/leogr/airc/blob/8a03beadfa18dfcc958711652547e1acdc3569c8/skills/airc/references/claude.md#L40-L71) — monitor notification/acceptance contract; timings above are live observations, not source-derived bounds.
25. <a id="source-25"></a> [Claude hooks reference](https://code.claude.com/docs/en/hooks#hook-lifecycle) — event catalog checked 2026-10-28; no local-dialog lifecycle hook.

26. <a id="source-26"></a> [Upstream delivery contracts](airc-upstream.md) — optional app-server start/steer, durable replay protection and approval-routing limit.

27. <a id="source-27"></a> [AIRC schema 11 store](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/src/store.rs#L125-L187) — transactional schema upgrades through 11 and newer-schema refusal.
28. <a id="source-28"></a> [Managed client launcher installation](../../internal/features/airc.go#L141-L191) — installer L136–172, unconditional launcher and PATH setup L175–186.
29. <a id="source-29"></a> [Store regressions](../../internal/features/airc_test.go#L220-L306) — launcher arguments and environments, installation and PATH order; cmd/yoloctl `chat_participation_airc_test.go` with the pinned client: one worker for the controller and OpenCode, receiver argv and environment, unchanged probe, JSONL and artifact calls. `TestAIRCLauncherRunsManualClientsOnlyWithoutAMembership`.
30. <a id="source-30"></a> [Fresh-session image guard](../../cmd/yoloctl/session_remedy.go#L298-L321) — `guardFreshSessionImage` refuses a new agent session when the image needs recreation; live-holder attach never calls it.

31. <a id="source-31"></a> [Mounted rc.3 reconnect fixture](../../cmd/yoloctl/chat_participation_airc_test.go#L479) — real AIRC client, server and image wrapper with box paths mapped to temporary directories.

32. <a id="source-32"></a> [AIRC release manifest](../../internal/aircrelease/manifest.json#L1-L14) — release selection and per-architecture archive digests.
33. <a id="source-33"></a> [AIRC rc.6 skill](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/skills/airc/SKILL.md#L263-L269) — existing joined session and stdin EOF.
34. <a id="source-34"></a> [Managed launch environment](../../cmd/yoloctl/opencode_launch.go#L51-L88) — `agentLaunchProfile` supplies the per-launch setting.
35. <a id="source-35"></a> [Role wake mode](../../cmd/yoloctl/chat_listener_wake.go#L5-L12) — `chatWakeForRole` matches the role name. `promptLaunchConfig` in cmd/yoloctl/agent_prompt.go selects the installed role when present, verified at `5898f5a36` and accompanying changes.
36. <a id="source-36"></a> [AIRC rc.6 Claude monitor](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/integrations/claude-plugin/scripts/airc-delivery#L16-L18) — reads session and wake settings.
37. <a id="source-37"></a> [Tracked launch argv](../../cmd/yoloctl/session_identity.go#L393-L408).
38. <a id="source-38"></a> [Untracked launch argv](../../cmd/yoloctl/session_client.go#L987-L1012).
39. <a id="source-39"></a> [AIRC upload CLI](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/src/bin/airc.rs#L200-L224) — input checks and resolve dispatch (L252–297); `src/client/uploads.rs` validates expectations (L296–320) and loads the saved upload for resolve (L687–722).
40. <a id="source-40"></a> [AIRC schema and upload upgrade](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/docs/operations.md#L43-L60) — schema 11, legacy files, and upload compatibility.
41. <a id="source-41"></a> [Box upload environment](../../internal/agentbox/chat.go#L356-L406) — `addChatEnvironment`. Current route comes from `internal/managedchat/render.go` (`clientUploadRoute`) and `member_storage.go` (`prepareNewMember`), read by `internal/features/airc.go:59–116`.
42. <a id="source-42"></a> [AIRC upload recovery selection](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/src/client/uploads.rs#L747-L802) — `no_answer`, `operator_action` and `command_name`.
43. <a id="source-43"></a> [Membership store](../../internal/managedchat/client_store.go#L16) — selector encoding and exact readback.
44. <a id="source-44"></a> [Channel access schema](../../internal/managedchat/control_access.go#L11-L19) — schema 12 and invitation feature admission.
45. <a id="source-45"></a> [Channel access upgrade](../../internal/managedchat/access_upgrade.go#L5-L9) — the AIRC database owns access after the verified migration.
