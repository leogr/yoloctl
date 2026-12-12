# Start a new conversation and restore chat delivery

Verification: `9703eb48b0d5cf2d44733d88ee0709fedf169526` and accompanying changes.
The missing-declaration precheck verified on `129dbf7a0104b60457e517f6a36b4a32376b0ba4` and accompanying changes.

[FACT] `yoloctl recipe run new-session BOX` starts with an exact attachment to a
running, enrolled box. When an otherwise eligible running box has no
declaration ID, the precheck gives host attach and the agent's native
new-conversation action. [16](#source-16) The run checks the idle composer, the current
conversation and the named AIRC client's authenticated account. A pending
delivery gets an inspection remedy before replacement. The built-in
`recipe check new-session` lists terminal submissions for each agent.
It lists the runtime restart and its interruption of processes and forwards
for Claude, Codex, OpenCode and agy. [1](#source-1) [2](#source-2) [3](#source-3)

[FACT] Claude, Codex, OpenCode and agy use the scoped
`box restart --new-session --no-autoupdate` path. The guarded worker checks
tracking, the exact old holder and enrollment, and the AIRC status before
stopping the selected run. Immediately before stopping the holder, the worker
reads a fresh screen from that same holder and compares its last non-focus
input sequence with the recipe's idle observation. New input, a busy or
unproven composer, or a missing holder prevents the stop. [9](#source-9) [10](#source-10)
The ordinary restart preserves the box
declaration, container files, the mounted AIRC store and the prior
conversation record. The same operation launches the managed holder on the
verified new run. The CLI attaches only to the holder returned for that run.
The restart inventory and the following exact box-use attach both verify
a fresh OpenCode holder while it awaits its first accepted prompt. `new-session`
then checks the home screen and binds the listener to the root that the
kickoff creates. [12](#source-12) [14](#source-14)
An uncertain result carries its request ID for inspection. Pi uses native
`/new` in the same holder. Both tracked and manual Pi verify the handoff
with the holder's foreground fingerprint and listener snapshot.
[1](#source-1) [2](#source-2) [4](#source-4) [5](#source-5)

[FACT] The runner checks a fresh foreground and a live AIRC registration
for that conversation. Claude's installed monitor keeps its configured wake
mode. `new-session` matches B's Claude session ID against the installed monitor's
argv. The verifier checks the named client's live peer PID, exact arguments
and process start. If access to the executable link is denied, it uses the
remaining evidence. When pidfds are unavailable, it uses a signal-zero probe
and rereads the start ticks and argv. The subscriber's environment is never
read. [6](#source-6) [11](#source-11)
Codex and agy keep the observed listener's mode, falling back to
`mentions`, and can take a caller-selected `wake` for the one kickoff.
OpenCode and Pi use `mentions`. Codex reads its native status panel and
matches the subscriber's adapter argument. When its bordered composer moves
during typing, `new-session` recognizes the new row through the same two borders.
Enter still requires the exact draft and unchanged peer input.
[1](#source-1) [13](#source-13)
OpenCode reads the TUI root and
matches its plugin's acknowledged subscriber. agy's kickoff asks for one
native daemon task running `airc wait space --deliver --wake MODE`. `new-session`
checks the matching process in the new run. The Pi extension retires its old
subscriber on session shutdown and acknowledges only a matched Pi user
message event. If Pi restores a queued batch to the editor, the sink fails
and AIRC keeps that batch pending.
[2](#source-2) [5](#source-5) [6](#source-6) [7](#source-7) [8](#source-8)

[FACT] When the new conversation is known but arming remains unconfirmed,
the result keeps `cleared=true` and the conversation ID. Follow its remedy
in the new session. For an unsettled batch, use `airc status space` and
the installed AIRC skill's recovery from that session. For Pi, resolve any
conflicting wait and use `/airc-listen`. The recipe leaves the new holder
open and sends the switch and kickoff at most once.
[1](#source-1) [5](#source-5) [8](#source-8)

[FACT] The built-in profile table selects each foreground proof and the
available wake and fresh-home options. Custom profiles do not select
these native recipe adapters. [15](#source-15)

## Sources

1. <a id="source-1"></a> [new-session](../../internal/recipe/builtin/new-session.yaml#L1) — built-in screen, switch and arming sequence.
2. <a id="source-2"></a> [Admission and evidence](../../cmd/yoloctl/recipe_new_session.go#L37) — `readRecipeNewSession`, `parseNewSessionStatus`.
3. <a id="source-3"></a> [Recipe bounds](../../internal/recipe/validate.go#L844) — `agentStep` includes the explicit restart command.
4. <a id="source-4"></a> [Exact restart](../../cmd/yoloctl/recipe_new_session_restart.go#L58) — old holder, tracking, live account, new run and new holder in `finishNewSessionRestart` at L191.
5. <a id="source-5"></a> [Runner](../../internal/recipe/new_session.go#L19) — guarded restart and arming, proof and partial results.
6. <a id="source-6"></a> [Confined process proof](../../helpers/agent-observe/src/new_session.rs#L102-L168) — managed Claude, Codex and agy AIRC process checks.
7. <a id="source-7"></a> [OpenCode subscriber](../../internal/features/opencode-delivery-server.mjs#L265) — registration evidence after Listen.
8. <a id="source-8"></a> [Pi listener](../../internal/features/pi-airc-listener.mjs#L18) — explicit native command, delivery and session shutdown.
9. <a id="source-9"></a> [Native holder withdrawal](../../cmd/yoloctl/agentbox_destroy_holder.go#L41) — `new-session` rechecks the selected holder between inventory and the stop acknowledgement.
10. <a id="source-10"></a> [Idle proof](../../cmd/yoloctl/recipe_new_session_restart.go#L140) — `buildNewSessionStopCheck` compares the latest input and classifies the fresh screen.
11. <a id="source-11"></a> [Claude monitor declaration](../../internal/features/airc.go#L74) — passes the session ID into the packaged monitor's argv.
12. <a id="source-12"></a> [OpenCode launch lookup](../../cmd/yoloctl/recipe_run.go#L356) — verifies the holder independently of the fresh root's first prompt.
13. <a id="source-13"></a> [Draft proof](../../internal/recipe/terminal.go#L239-L258) — recognizes the composer by its qualified borders and checks the exact draft and peer input.
14. <a id="source-14"></a> [Exact recipe attach](../../cmd/yoloctl/chat_attach.go#L185-L193) — applies the fresh OpenCode note rule while matching the running generation and holder.
15. <a id="source-15"></a> [Built-in recipe adapters](../../internal/agentprofile/recipe.go#L3-L36) — evidence adapter table, `CanArmFromHome`, `CanSelectWake`.
16. <a id="source-16"></a> [Pre-attach declaration check](../../cmd/yoloctl/recipe_run.go#L211-L223).
