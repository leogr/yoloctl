# OpenCode chat delivery

Verification: `f03e70a9ab28e56bdf5fd43f76c5a4db823c4aac` and accompanying changes.
Wake selection verified at `6c1a31b6` and accompanying changes.
Startup arming verified at `2b9b74d694ff1a2829caf312cad4f1f2aa26c771` and accompanying changes.
Listener admission sources verified at `12fbbfb1a1c00b7a924d75ca628ddcb809c9eb64` and accompanying changes.
Upstream inspected at OpenCode `v1.19.6` and AIRC `v0.4.0-rc.1`; AIRC sink and acceptance rechecked at v0.4.0-rc.10 (`2e0c7305759bd13267c2e3e51e3e0ed143e18d45`).

[FACT] The `yolo.chat.skill` recipe packages a server plugin, sink and
recipe in a root-owned image directory. Managed OpenCode launches append
the server plugin with the shared config composer, including launches
with manual session selection. Resume contributes its own server entry
when its observation launch is active. Existing owner entries and the
TUI config override are preserved. The shared recipe changes the desired
image for all boxes with the chat feature.
[1](#source-1) [2](#source-2) [8](#source-8) [9](#source-9)

[FACT] `airc_listen_here` binds the worker-supplied root and directory to
one `airc subscribe space --wake MODE --sink-timeout 0` consumer. The
managed launch supplies `messages` for manager and coordinator and
`mentions` for other roles. Its
result reports the bound conversation, saved settings and recipe path.
Picker navigation keeps delivery bound to that root. Stop and worker
disposal cancel the wait and close the subscriber. The arming result also
says that a picker change reaches delivery after one normal prompt.
[2](#source-2) [3](#source-3) [5](#source-5) [20](#source-20)

[FACT] A successful bind atomically writes the root and directory to a
private file under `/home/sandbox/.cache/yoloctl`, the box's own cache
mount. The launch names the root it resumes in `YOLOCTL_OPENCODE_RESUME_ID`,
empty on a fresh launch. At startup the plugin re-arms once only when the
saved root equals that ID and the saved directory equals its own. Restore
uses the current launch's wake setting. A failed
restore runs before the TUI connects, so its toast is shown once both the
failure and the first `session.idle` event or prompt are known, in either
order; a later bind or a matching Stop drops it. A stopped client, by AIRC's `! session space is
stopped` diagnostic or by a status starting `stopped;` after an explicit
disconnect, gives the same connect line as the tools. Every read, compare, write
and removal of the file holds one exclusive `flock` on a lock file beside it,
held by a util-linux `flock` process for all workers in the box. Stop deletes
the file only when it names the stopping conversation and directory, also with
nothing bound; another conversation's choice stays. A malformed choice is
removed; a read error is shown with the file to remove. A Stop in the resumed root also
cancels a restore that has not bound yet. Disposal keeps it. [14](#source-14) [15](#source-15)
[16](#source-16) [17](#source-17) [18](#source-18) [19](#source-19)

[FACT] An enrolled managed OpenCode start also gets the default arming
recipe. A matching restored registration can satisfy the recipe. A free
fresh root can receive one request to call `airc_listen_here`. Plugin
restore and a same-root request use the same binding.
[17](#source-17) [21](#source-21) [22](#source-22) [23](#source-23)

[FACT] Both tools return their failure as text rather than throwing. AIRC's
last `! …` diagnostic is shown when present; a stopped `space` client gives
the exact `airc connect space --config "$YOLOCTL_CHAT_CONFIG"` command and
asks for `airc_listen_here` again. An occupied consumer names the holder,
and an arming failure carries the subscriber's own output. [14](#source-14)
[16](#source-16) [17](#source-17)

[FACT] The sink sends the rendered text and subscriber identity over a
private Unix socket. The plugin checks the bound root and reads its saved
agent, provider, model and variant at dispatch, with the most recent
complete user settings as fallback. A named variant is sent to OpenCode.
The default sentinel is omitted so OpenCode can pick the agent's default.
[3](#source-3) [4](#source-4) [6](#source-6)

[FACT] The plugin submits the batch text with the worker's synchronous
`session.prompt` call. OpenCode saves the user message before starting
or joining the conversation loop. A successful SDK call lets the sink
exit zero and AIRC accept the batch. The assistant payload is ignored.
A request error or exception fails the sink and AIRC keeps the batch
pending.
[3](#source-3) [4](#source-4) [7](#source-7) [10](#source-10) [11](#source-11)

[FACT] A delivered AIRC prompt uses an OpenCode-generated message ID, so it
can update the tracked resume target when the bound root is also the verified
foreground conversation. [3](#source-3) [12](#source-12) [13](#source-13)

[FACT] The launch-local model and variant default is merged before
plugin composition. Subsequent delivery reads its bound root’s settings
through the same native saved-settings path; a later box request save
does not resubmit model or effort to that holder. [24](#source-24) [3](#source-3)

## Sources

1. <a id="source-1"></a> [OpenCode delivery files](../../internal/features/opencode_delivery.go#L13-L52) — plugin path and root-owned image install.
2. <a id="source-2"></a> [Launch profile and shared config composer](../../cmd/yoloctl/opencode_launch.go#L28-L114) — `agentLaunchArgv` and `agentLaunchProfile`.
3. <a id="source-3"></a> [Server plugin](../../internal/features/opencode-delivery-server.mjs#L265-L308) — `start` and its consumer arguments. The same file provides `savedSettings`, `dispatch`, `accept`, `listen` and disposal.
4. <a id="source-4"></a> [Local sink](../../internal/features/opencode-delivery-sink.mjs#L1-L19) — batch transport and exit status.
5. <a id="source-5"></a> [OpenCode worker plugin initialization](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/opencode/src/plugin/index.ts#L143-L168) — in-process SDK client.
6. <a id="source-6"></a> [OpenCode prompt settings](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/opencode/src/session/prompt.ts#L614-L688) — user settings.
7. <a id="source-7"></a> [AIRC rc.10 delivery contract](https://github.com/leogr/airc/blob/2e0c7305759bd13267c2e3e51e3e0ed143e18d45/src/agent_session/mod.rs#L1009-L1035) — sink and acceptance.
8. <a id="source-8"></a> [Shared AIRC image recipe](../../internal/features/airc.go#L72-L116) — install entry point.
9. <a id="source-9"></a> [Untracked agent launch](../../cmd/yoloctl/session_client.go#L873-L899).
10. <a id="source-10"></a> [Synchronous OpenCode prompt](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/opencode/src/session/prompt.ts#L1052-L1071) — save the user message before running the loop.
11. <a id="source-11"></a> [OpenCode conversation loop](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/opencode/src/session/prompt.ts#L1343-L1346) — start or join the session run.
12. <a id="source-12"></a> [OpenCode resume server hook](../../internal/features/opencode-resume-server.mjs#L6-L8) — records prompts with OpenCode-generated IDs.
13. <a id="source-13"></a> [OpenCode resume foreground reporter](../../internal/features/opencode-resume-foreground.mjs#L20-L28) — verifies the selected root.
14. <a id="source-14"></a> [Saved choice and restore](../../internal/features/opencode-delivery-server.mjs#L19-L143) — `savedChoice`, `explain`, `choiceLock`, `withChoiceLock`, `loadChoice`, `saveChoice`, `forgetChoice`.
15. <a id="source-15"></a> [Resume root for the plugin](../../cmd/yoloctl/opencode_launch.go#L18-L21) — `openCodeResumeEnv`.
16. <a id="source-16"></a> [Plugin fixture](../../internal/features/testdata/opencode-delivery.mjs#L1) — readable failures, Stop, disposal and the restore cases.
17. <a id="source-17"></a> [Restore and tools](../../internal/features/opencode-delivery-server.mjs#L318-L415) — `restore`, `airc_listen_here`, `airc_stop_listening`.
18. <a id="source-18"></a> [Tracked launch](../../cmd/yoloctl/session_identity.go#L399-L414) — the resumed root passed to the managed launcher.
19. <a id="source-19"></a> [Cache folder](../../internal/features/opencode_delivery.go#L15-L44) — `OpenCodeDeliveryChoiceDir` and the packaged placeholder.
20. <a id="source-20"></a> [Role wake mode](../../cmd/yoloctl/chat_listener_wake.go#L5-L12) — `chatWakeForRole`.
21. <a id="source-21"></a> [Launch-time starter selection](../../cmd/yoloctl/lifecycle_events.go#L166-L193) — `sessionListenerStart`.
22. <a id="source-22"></a> [OpenCode listener recipe](../../internal/recipe/builtin/arm-chat-listener.yaml#L48-L55) — free foreground, then one native request.
23. <a id="source-23"></a> [Matching registration](../../internal/recipe/arm_chat_listener.go#L80-L114) — `readArmListener`.
24. <a id="source-24"></a> [Launch model config](../../cmd/yoloctl/opencode_launch.go#L129-L244) — `openCodeModelArguments` before `agentLaunchArgv`. Verified at `311d6eb1e` and accompanying changes.
