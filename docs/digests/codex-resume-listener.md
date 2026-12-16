# Codex resume listener

Verification: `0d06ccf4238713f077c7d8cf6145d0c0beba45ab` and accompanying changes.
Wake selection verified at `6c1a31b6` and accompanying changes.
Adapter path verified at `63b6cc1b` and accompanying changes. Managed run selection verified at `7fc8530fa9815fd7f871dc7ec58d44464543e4af` and accompanying changes.
Startup ownership verified at `2b9b74d694ff1a2829caf312cad4f1f2aa26c771` and accompanying changes.

[FACT] A new managed holder receives a listener spec only for an enrolled
OpenShell box using the built-in Codex profile and resuming its tracked saved
UUID. The ownership check and launch settlement stay with the agent launch.
A fresh, manual or privileged launch receives no spec. The `new-session`
recipe keeps its own listener handoff. Reattaching to a live holder or starting
only the container opens no listener channel.
[1](#source-1) [2](#source-2) [3](#source-3) [10](#source-10) [11](#source-11) [20](#source-20)

[FACT] The native tracked-resume route chooses the holder as its sole
starter before registration. A reported setup failure does not fall
back to the startup recipe. The opt-out leaves explicit saved actions
available. Other eligible starts use the ordinary startup recipe.
[24](#source-24)

[FACT] The controller uses the native room projection of the exact box
declaration and uses the managed launcher’s inspected run to verify chat binds
and its read-only program set. Failed run identification stops the launch. A
listener-only verification failure reports the concrete cause and skips setup. The set's own receipt marks support for the listener
mode. An older set produces an explicit box recreate remedy and names the loss
of files stored only in the container. A damaged current set uses the space
recreate remedy.
[2](#source-2) [4](#source-4) [5](#source-5) [12](#source-12) [13](#source-13) [14](#source-14)

[FACT] The declaration's literal `YOLOCTL_CODEX_AIRC_AUTOSTART: "0"`
opts out. The saved `AIRC_DELIVERY_WAKE` accepts `mentions`, `messages`
and `all`. Omission selects `messages` for the built-in manager and
coordinator roles and `mentions` otherwise. An unsupported value produces a
warning and leaves the agent usable.
[2](#source-2) [23](#source-23)

[FACT] After starting the agent, the holder opens a non-PTY channel on its
existing confined SSH connection. The packaged helper checks the named
`space` client's status for the expected enrolled account, existing waiter or
delivery consumer, and pending batch. When ready it starts one stock
`airc subscribe` with `/usr/local/bin/airc-codex --thread UUID` and the selected
mode. The new-session proof also accepts the bare `airc-codex` form. The
AIRC worker owns consumer registration and refusal of pending batches.
The helper uses the verified store path and stops and reaps its child on
holder stdin closure. Diagnostics go to the holder log. A validated pending
batch ID appears with the status check and the command that inspects it after
the consumer ends. AIRC saves a pending batch before delivery, so status can
show that batch alongside a live consumer. Listener exit leaves the agent
session usable.
[6](#source-6) [7](#source-7) [8](#source-8) [15](#source-15) [16](#source-16) [17](#source-17) [21](#source-21) [22](#source-22)

[FACT] The helper passes the saved thread UUID once at launch. Codex
0.177.1 tests queueing into an unloaded saved thread. Its queue command can
refuse before writing when its shared daemon becomes available after backend
selection. The pinned AIRC adapter exits on queue failure, leaving delivery
recovery to the named client's pending-batch procedure.
[1](#source-1) [7](#source-7) [9](#source-9) [18](#source-18) [19](#source-19)

## Sources

1. <a id="source-1"></a> [Tracked launch](../../cmd/yoloctl/session_identity.go#L290-L412) — checks the target owner before allocating and supplies the UUID only on a resume.
2. <a id="source-2"></a> [Listener admission](../../cmd/yoloctl/session_codex_listener.go#L16-L95) — declaration settings, run and bind verification, and old or damaged set remedies.
3. <a id="source-3"></a> [Session start and holder spec](../../cmd/yoloctl/session_client.go#L746-L868).
4. <a id="source-4"></a> [Chat runtime proof and client paths](../../internal/agentbox/chat.go#L380-L423) — refreshes the projection and verifies the live binds.
5. <a id="source-5"></a> [Mounted set check](../../internal/agentbox/browser.go#L154-L164).
6. <a id="source-6"></a> [Holder listener channel](../../internal/session/codex_listener.go#L22-L76).
7. <a id="source-7"></a> [Confined supervisor](../../helpers/agent-observe/src/codex_resume_listener.rs#L23-L200) — reads status, supervises the fixed command and sends a pending UUID on skip or failure. `subscriber` (L137-L153) runs `/usr/local/bin/airc-codex`; `new_session.rs` `CODEX` (L7) and its matcher (L55) accept both forms.
8. <a id="source-8"></a> [AIRC v0.4.0-rc.6 registration and pending refusal](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/src/agent_session/mod.rs#L1604-L1623).
9. <a id="source-9"></a> [Codex 0.177.1 queue backend race](https://github.com/openai/codex/blob/rust-v0.177.1/codex-rs/tui/src/session_queue_commands.rs#L41-L59).
10. <a id="source-10"></a> [Exact recipe owner](../../cmd/yoloctl/recipe_new_session_restart.go#L228-L246) — passes the replacement box's owner context.
11. <a id="source-11"></a> [Running-holder shortcut](../../cmd/yoloctl/session_client.go#L449-L468).
12. <a id="source-12"></a> [Native projection](../../internal/managedchat/projection.go#L45-L91) — excludes revoked, reused and unrelated identities.
13. <a id="source-13"></a> [Receipt capability](../../internal/browserbridge/install_linux.go#L117-L122).
14. <a id="source-14"></a> [Packaged receipt producer](../../helpers/browser-bridge/build.py#L117-L133).
15. <a id="source-15"></a> [Unit argument](../../internal/session/unit.go#L107-L121).
16. <a id="source-16"></a> [Holder start](../../internal/session/holder.go#L292-L320).
17. <a id="source-17"></a> [Connection teardown](../../internal/session/holder.go#L393-L433).
18. <a id="source-18"></a> [Codex 0.177.1 saved queue test](https://github.com/openai/codex/blob/rust-v0.177.1/codex-rs/app-server/tests/suite/v2/thread_queue.rs#L554-L641).
19. <a id="source-19"></a> [Pinned AIRC Codex queue adapter](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/src/bin/airc-codex.rs#L186-L224).
20. <a id="source-20"></a> [Built-in adapter selection](../../internal/agentprofile/recipe.go#L17-L34).
21. <a id="source-21"></a> [AIRC status](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/src/agent_session/mod.rs#L1724) — includes saved delivery state and live consumer.
22. <a id="source-22"></a> [AIRC pending batch publication](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/src/agent_session/mod.rs#L1924-L1932) — persists the batch before delivering it to the consumer.
23. <a id="source-23"></a> [Role wake mode](../../cmd/yoloctl/chat_listener_wake.go#L7-L14) — `chatWakeForRole` uses the resolved built-in folder.
24. <a id="source-24"></a> [Launch-time starter selection](../../cmd/yoloctl/lifecycle_events.go#L164-L191) — `sessionListenerStart`.
