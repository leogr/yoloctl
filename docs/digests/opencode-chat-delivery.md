# OpenCode chat delivery

Verification: `f03e70a9ab28e56bdf5fd43f76c5a4db823c4aac` and accompanying changes.
Wake selection verified at `6c1a31b6` and accompanying changes.
Startup arming verified at `2b9b74d694ff1a2829caf312cad4f1f2aa26c771` and accompanying changes.
Listener admission sources verified at `12fbbfb1a1c00b7a924d75ca628ddcb809c9eb64` and accompanying changes.
OpenCode 2 delivery verified at tree `414fa96ff820` and accompanying changes; upstream inspected at `v2.6.6` (`bd15a6c20e7fc1af357e209f5627f184e644c40c`), exercised with 2.6.7, a stand-in model and a stand-in `airc`.
Upstream inspected at AIRC `v0.4.0-rc.1`; AIRC sink and acceptance rechecked at v0.4.0-rc.10 (`2e0c7305759bd13267c2e3e51e3e0ed143e18d45`).

[FACT] The `yolo.chat.skill` recipe packages one OpenCode plugin folder with
a server part, a screen part, the sink and the recipe text, all root-owned.
Managed OpenCode launches register the folder with the shared config composer,
including launches with manual session selection. One entry loads both parts.
The shared recipe changes the desired image for all boxes with the chat
feature. [1](#source-1) [2](#source-2) [5](#source-5) [8](#source-8) [9](#source-9)

[FACT] `airc_listen_here` binds the calling conversation to one
`airc subscribe space --wake MODE --sink-timeout 0` consumer. The conversation
must be a root of the directory OpenCode runs in. The managed launch supplies
`messages` for manager and coordinator and `mentions` for other roles. The
result names the conversation and says when Chat counts a message as
delivered. Changing tabs keeps delivery bound to that root. Stop and disposal
close the subscriber. [2](#source-2) [3](#source-3) [6](#source-6) [20](#source-20)

[FACT] A successful bind atomically writes the root and directory to a
private file under `/home/sandbox/.cache/yoloctl`, the box's own cache
mount. The launch names the root it resumes in `YOLOCTL_OPENCODE_RESUME_ID`,
empty on a fresh launch. The screen part reports each opened conversation to
the server part through plugin RPC. The first report of the resumed ID re-arms
once, only when the saved root equals it, the saved directory equals the
plugin's own and OpenCode confirms the conversation. Home, a child and another
conversation restore nothing. Restore uses the current launch's wake setting.
A failed restore shows one toast; a later bind or a matching Stop drops it. A
stopped client, by AIRC's `! session space is
stopped` diagnostic or by a status starting `stopped;` after an explicit
disconnect, gives the same connect line as the tools. Until its subscriber has
registered, a bind repeats a status command that failed for another reason every
second, for example when a busy machine misses AIRC's own deadline; the
subscriber's end ends that wait. Every read, compare, write
and removal of the file holds one exclusive `flock` on a lock file beside it,
held by a util-linux `flock` process for all workers in the box. Stop deletes
the file only when it names the stopping conversation and directory, also with
nothing bound; another conversation's choice stays. A malformed choice is
removed; a read error is shown with the file to remove. A Stop in the resumed root also
cancels a restore that has not bound yet. Disposal keeps it. [13](#source-13) [14](#source-14) [15](#source-15)
[16](#source-16) [17](#source-17) [18](#source-18) [19](#source-19)

[FACT] An enrolled managed OpenCode start also gets the default arming
recipe. A matching restored registration can satisfy the recipe. A free
fresh root can receive one request to call `airc_listen_here`. Plugin
restore and a same-root request use the same binding. The plugin reports that
it is ready, then its registration, in the launch's private folder, also for an
unmanaged launch. Only recipes read it. [17](#source-17) [21](#source-21) [22](#source-22) [23](#source-23) [24](#source-24)

[FACT] Both tools return their failure as text rather than throwing. AIRC's
last `! …` diagnostic is shown when present; a stopped `space` client gives
the exact `airc connect space --config "$YOLOCTL_CHAT_CONFIG"` command and
asks for `airc_listen_here` again. An occupied consumer names the holder,
and an arming failure carries the subscriber's own output. [14](#source-14)
[16](#source-16) [17](#source-17)

[FACT] The sink sends the rendered text and subscriber identity over a
private Unix socket. Before each batch the plugin checks the bound root again.
It then makes one `session.prompt` call with a new message ID and
`delivery: "steer"`, and names no agent, model or variant. The sink exits zero
only when the returned item is that user message in that conversation. Any
other answer, an error or a cancellation fails the sink, AIRC keeps the batch
pending and the plugin submits nothing again. [3](#source-3) [4](#source-4)
[7](#source-7)

[FACT] OpenCode returns the saved item without waiting for the agent. Waiting
`steer` messages are taken together at the next step. [10](#source-10)
[11](#source-11)

[FACT] Saving a prompt also wakes its conversation. OpenCode's restart
recovery runs only for its registered service, not for a `--standalone`
server. [10](#source-10) [12](#source-12)

## Sources

1. <a id="source-1"></a> [OpenCode delivery files](../../internal/features/opencode_delivery.go#L13-L65) — plugin folder and root-owned image install.
2. <a id="source-2"></a> [Launch profile and shared config composer](../../cmd/yoloctl/opencode_launch.go#L30-L88) — `agentLaunchArgv` and `agentLaunchProfile`.
3. <a id="source-3"></a> [Server part](../../internal/features/opencode-delivery-server.mjs#L179-L322) — `verify`, `dispatch`, `accept`, `close` and `start` with its consumer arguments.
4. <a id="source-4"></a> [Local sink](../../internal/features/opencode-delivery-sink.mjs#L1-L19) — batch transport and exit status.
5. <a id="source-5"></a> [Plugin folders](https://github.com/anomalyco/opencode/blob/bd15a6c20e7fc1af357e209f5627f184e644c40c/services/site/src/docs/content/build/plugins/index.mdx#L83-L86) — one entry loads every part.
6. <a id="source-6"></a> [Registered tools](../../internal/features/opencode-delivery-server.mjs#L409-L444) — screen RPC, `airc_listen_here` and `airc_stop_listening`.
7. <a id="source-7"></a> [AIRC rc.10 delivery contract](https://github.com/leogr/airc/blob/2e0c7305759bd13267c2e3e51e3e0ed143e18d45/src/agent_session/mod.rs#L1009-L1035) — sink and acceptance.
8. <a id="source-8"></a> [Shared AIRC image recipe](../../internal/features/airc.go#L145-L193) — install entry point.
9. <a id="source-9"></a> [Untracked agent launch](../../cmd/yoloctl/session_client.go#L1035-L1069).
10. <a id="source-10"></a> [Saving a prompt](https://github.com/anomalyco/opencode/blob/bd15a6c20e7fc1af357e209f5627f184e644c40c/packages/core/src/session/session.ts#L175-L212) — admission, then the wake.
11. <a id="source-11"></a> [Taking waiting messages](https://github.com/anomalyco/opencode/blob/bd15a6c20e7fc1af357e209f5627f184e644c40c/packages/core/src/session/inbox.ts#L562-L579) — `plan`.
12. <a id="source-12"></a> [Restart recovery](https://github.com/anomalyco/opencode/blob/bd15a6c20e7fc1af357e209f5627f184e644c40c/packages/server/src/process.ts#L201-L203) — only for the registered service.
13. <a id="source-13"></a> [Screen part](../../internal/features/opencode-delivery-tui.mjs#L4-L18) — reports the open conversation and shows notices.
14. <a id="source-14"></a> [Saved choice](../../internal/features/opencode-delivery-server.mjs#L55-L170) — `savedChoice`, `explain`, `withChoiceLock`, `loadChoice`, `saveChoice`, `forgetChoice`.
15. <a id="source-15"></a> [Resume root for the plugin](../../cmd/yoloctl/opencode_launch.go#L17-L20) — `openCodeResumeEnv`.
16. <a id="source-16"></a> [Plugin fixture](../../internal/features/testdata/opencode-delivery.mjs#L1) — confirmations, changed conversations, readable failures, Stop, disposal and the restore cases.
17. <a id="source-17"></a> [Restore and Stop](../../internal/features/opencode-delivery-server.mjs#L359-L407) — `foreground` and `stop`.
18. <a id="source-18"></a> [Tracked launch](../../cmd/yoloctl/session_identity.go#L389-L398) — the resumed root passed to the managed launcher.
19. <a id="source-19"></a> [Cache folder](../../internal/features/opencode_delivery.go#L15-L53) — `OpenCodeDeliveryChoiceDir` and the packaged placeholder.
20. <a id="source-20"></a> [Role wake mode](../../cmd/yoloctl/chat_listener_wake.go#L5-L12) — `chatWakeForRole`.
21. <a id="source-21"></a> [Launch-time starter selection](../../cmd/yoloctl/lifecycle_events.go#L166-L193) — `sessionListenerStart`.
22. <a id="source-22"></a> [OpenCode listener recipe](../../internal/recipe/builtin/arm-chat-listener.yaml#L35-L42) — free foreground, then one native request.
23. <a id="source-23"></a> [Matching registration](../../internal/recipe/arm_chat_listener.go#L60-L123) — `readArmListener`.
24. <a id="source-24"></a> [Listener report](../../internal/agentsession/observe/opencode_airc.go#L20-L83) — `ReadOpenCodeAIRC` and `ReadLaunchOpenCodeAIRC`.
