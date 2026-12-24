# Codex resume listener

Verification: `0d06ccf4238713f077c7d8cf6145d0c0beba45ab` and accompanying changes.
Wake selection verified at `5898f5a36b6527d8d8409993c1eae7e100e8b08e` and accompanying changes.
Adapter path verified at `63b6cc1b` and accompanying changes. Managed run selection verified at `7fc8530fa9815fd7f871dc7ec58d44464543e4af` and accompanying changes.
Startup ownership verified at `2b9b74d694ff1a2829caf312cad4f1f2aa26c771` and accompanying changes.
Pending-batch admission verified at `12fbbfb1a1c00b7a924d75ca628ddcb809c9eb64` and accompanying changes. AIRC sources checked against v0.4.0-rc.10 (`2e0c7305759bd13267c2e3e51e3e0ed143e18d45`).

[FACT] A new managed holder receives a listener spec only for an enrolled
OpenShell box whose profile has the Codex adapter, resuming its tracked saved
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
coordinator roles and `mentions` otherwise. The holder and the lifecycle
event use the role installed with the prompt. A pending role change takes
effect on publication. Without a prompt record the declaration supplies
the role. An unsupported wake value produces a
warning and leaves the agent usable.
[2](#source-2) [3](#source-3) [23](#source-23) [24](#source-24) [26](#source-26)

[FACT] After starting the agent, the holder opens a non-PTY channel on its
existing confined SSH connection. The packaged helper reads the named
`space` client's status once. It requires one connected identity header for
the expected enrolled account and exactly one well-formed delivery, waiter and
consumer row. A second identity or a malformed listener row is unreadable. A
stopped client, including AIRC's failed reply for one with no saved state, and
a foreign, malformed or occupied client get no subscriber. A valid pending batch ID does not block it: the pinned AIRC
subscriber skips that batch and first delivers a notice with any usable message
references under a new batch ID. When ready it starts
one stock `airc subscribe` with `/usr/local/bin/airc-codex --thread UUID` and
the selected mode. The new-session proof also accepts the bare `airc-codex`
form. The AIRC worker owns consumer registration. The helper uses the verified
store path and stops and reaps its child on holder stdin closure. A subscriber
that ends while the holder lives is a failure, with no further status read.
The helper prints nothing. When it can't read the status, for example on a
busy machine, it ends with its own exit status before any subscriber; the
holder then runs it again every second for up to two minutes. The holder
discards its output and logs one line for a skipped or failed start. AIRC saves a pending batch before delivery, so
status can show that batch alongside a live consumer. Listener exit leaves the
agent session usable.
[6](#source-6) [7](#source-7) [8](#source-8) [15](#source-15) [16](#source-16) [17](#source-17) [21](#source-21) [22](#source-22) [25](#source-25)

[FACT] The helper passes the saved thread UUID once at launch. Codex
0.177.1 tests queueing into an unloaded saved thread. Its queue command can
refuse before writing when its shared daemon becomes available after backend
selection. The pinned AIRC adapter exits on queue failure. The subscriber then
ends and the helper reports a failure.
[1](#source-1) [7](#source-7) [9](#source-9) [18](#source-18) [19](#source-19)

## Sources

1. <a id="source-1"></a> [Tracked launch](../../cmd/yoloctl/session_identity.go#L286-L402) — checks the target owner before allocating and supplies the UUID only on a resume.
2. <a id="source-2"></a> [Listener admission](../../cmd/yoloctl/session_codex_listener.go#L16-L103) — declaration settings, run and bind verification, and old or damaged set remedies.
3. <a id="source-3"></a> [Session start and holder spec](../../cmd/yoloctl/session_client.go#L802-L852).
4. <a id="source-4"></a> [Chat runtime proof and client paths](../../internal/agentbox/chat.go#L496-L601) — refreshes the projection and verifies the live binds.
5. <a id="source-5"></a> [Mounted set check](../../internal/agentbox/browser.go#L109-L119).
6. <a id="source-6"></a> [Holder listener channel](../../internal/session/codex_listener.go#L32-L86) — `runCodexResumeListener` repeats an unread status and logs by exit status; `startCodexResumeListener` discards both output streams.
7. <a id="source-7"></a> [Confined supervisor](../../helpers/agent-observe/src/codex_resume_listener.rs#L21-L251) — `parse_status`, `identity_header`, `delivery_row` and `read_status` (L21-L136) read one status; `start` (L227-L251) supervises the fixed command and reads nothing after it ends. `subscriber` (L190-L206) runs `/usr/local/bin/airc-codex`; `new_session.rs` `codex_subscriber` (L65-L78) accepts both forms on L74 (`CODEX` is L7).
8. <a id="source-8"></a> [AIRC v0.4.0-rc.10 consumer registration](https://github.com/leogr/airc/blob/2e0c7305759bd13267c2e3e51e3e0ed143e18d45/src/agent_session/mod.rs#L1706-L1732) — refuses an active consumer; a plain subscriber with a pending batch registers and saves the skip.
9. <a id="source-9"></a> [Codex 0.177.1 queue backend race](https://github.com/openai/codex/blob/rust-v0.177.1/codex-rs/tui/src/session_queue_commands.rs#L41-L59).
10. <a id="source-10"></a> [Exact recipe owner](../../cmd/yoloctl/recipe_new_session_restart.go#L343-L347) — passes the replacement box's owner context.
11. <a id="source-11"></a> [Running-holder shortcut](../../cmd/yoloctl/session_client.go#L469-L504).
12. <a id="source-12"></a> [Native projection](../../internal/managedchat/projection.go#L44-L87) — excludes revoked, reused and unrelated identities.
13. <a id="source-13"></a> [Receipt capability](../../internal/browserbridge/install_linux.go#L95-L100).
14. <a id="source-14"></a> [Packaged receipt producer](../../helpers/browser-bridge/build.py#L110-L125).
15. <a id="source-15"></a> [Unit argument](../../internal/session/unit.go#L109-L129).
16. <a id="source-16"></a> [Holder start](../../internal/session/holder.go#L293-L321).
17. <a id="source-17"></a> [Connection teardown](../../internal/session/holder.go#L394-L434).
18. <a id="source-18"></a> [Codex 0.177.1 saved queue test](https://github.com/openai/codex/blob/rust-v0.177.1/codex-rs/app-server/tests/suite/v2/thread_queue.rs#L554-L641).
19. <a id="source-19"></a> [AIRC rc.10 Codex queue adapter](https://github.com/leogr/airc/blob/2e0c7305759bd13267c2e3e51e3e0ed143e18d45/src/bin/airc-codex.rs#L158-L226) — `deliver` runs `codex queue` once and classifies its receipt.
20. <a id="source-20"></a> [Adapter selection](../../internal/agentprofile/recipe.go#L17-L35) — tables keyed by adapter; `AdapterOf` in internal/agentprofile/adapter.go.
21. <a id="source-21"></a> [AIRC rc.10 status](https://github.com/leogr/airc/blob/2e0c7305759bd13267c2e3e51e3e0ed143e18d45/src/agent_session/mod.rs#L1849) — includes saved delivery state and live consumer.
22. <a id="source-22"></a> [AIRC rc.10 pending batch publication](https://github.com/leogr/airc/blob/2e0c7305759bd13267c2e3e51e3e0ed143e18d45/src/agent_session/mod.rs#L2055-L2061) — persists the batch before delivering it to the consumer.
23. <a id="source-23"></a> [Role wake mode](../../cmd/yoloctl/chat_listener_wake.go#L5-L12) — `chatWakeForRole` uses the role name.
24. <a id="source-24"></a> [Launch-time starter selection](../../cmd/yoloctl/lifecycle_events.go#L166-L193) — `sessionListenerStart`.
25. <a id="source-25"></a> [AIRC rc.10 skip notice](https://github.com/leogr/airc/blob/2e0c7305759bd13267c2e3e51e3e0ed143e18d45/src/agent_session/mod.rs#L1734-L1755) — the subscriber's first delivery is the notice for the skipped batch.
26. <a id="source-26"></a> [Launch role](../../cmd/yoloctl/agent_prompt.go#L50-L60) — `promptLaunchConfig`.
