# OpenCode chat delivery

Verification: `5f601cdc06a553ec87fae0e1494360e78903407b` and accompanying changes.
Upstream inspected at OpenCode `v1.19.6` and AIRC `v0.4.0-rc.1`.

[FACT] The `yolo.chat.skill` recipe packages a server plugin, sink and
recipe in a root-owned image directory. Managed OpenCode launches append
the server plugin with the shared config composer, including launches
with manual session selection. Resume contributes its own server entry
when its observation launch is active. Existing owner entries and the
TUI config override are preserved. The shared recipe changes the desired
image for all boxes with the chat feature.
[1](#source-1) [2](#source-2) [8](#source-8) [9](#source-9)

[FACT] `airc_listen_here` binds the worker-supplied root and directory to
one `airc subscribe space --wake mentions --sink-timeout 0` consumer. Its
result reports the bound conversation, saved settings and recipe path.
Picker navigation keeps delivery bound to that root. Stop and worker
disposal cancel the wait and close the subscriber. After restart, call
the tool from a turn in the restored conversation.
[3](#source-3) [5](#source-5)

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
pending for a person to resolve.
[3](#source-3) [4](#source-4) [7](#source-7) [10](#source-10) [11](#source-11)

[FACT] A delivered AIRC prompt uses an OpenCode-generated message ID, so it
can update the tracked resume target when the bound root is also the verified
foreground conversation. [3](#source-3) [12](#source-12) [13](#source-13)

## Sources

1. <a id="source-1"></a> [OpenCode delivery files](../../internal/features/opencode_delivery.go#L9-L39) — plugin path and root-owned image install.
2. <a id="source-2"></a> [Launch profile and shared config composer](../../cmd/yoloctl/opencode_launch.go#L13-L80).
3. <a id="source-3"></a> [Server plugin](../../internal/features/opencode-delivery-server.mjs#L39) — `savedSettings`, `dispatch`, `accept`, `start`, `listen` and disposal.
4. <a id="source-4"></a> [Local sink](../../internal/features/opencode-delivery-sink.mjs#L1-L19) — batch transport and exit status.
5. <a id="source-5"></a> [OpenCode worker plugin initialization](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/opencode/src/plugin/index.ts#L143-L168) — in-process SDK client.
6. <a id="source-6"></a> [OpenCode prompt settings](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/opencode/src/session/prompt.ts#L614-L688) — user settings.
7. <a id="source-7"></a> [AIRC delivery contract](https://github.com/leogr/airc/blob/a85ae6e12e9b12d61176f4493979ad9d7e23d3ba/src/agent_session/mod.rs#L881-L906) — sink and acceptance.
8. <a id="source-8"></a> [Shared AIRC image recipe](../../internal/features/airc.go#L69-L115) — install entry point.
9. <a id="source-9"></a> [Untracked agent launch](../../cmd/yoloctl/session_client.go#L793-L811).
10. <a id="source-10"></a> [Synchronous OpenCode prompt](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/opencode/src/session/prompt.ts#L1052-L1071) — save the user message before running the loop.
11. <a id="source-11"></a> [OpenCode conversation loop](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/opencode/src/session/prompt.ts#L1343-L1346) — start or join the session run.
12. <a id="source-12"></a> [OpenCode resume server hook](../../internal/features/opencode-resume-server.mjs#L6-L8) — records prompts with OpenCode-generated IDs.
13. <a id="source-13"></a> [OpenCode resume foreground reporter](../../internal/features/opencode-resume-foreground.mjs#L20-L28) — verifies the selected root.
