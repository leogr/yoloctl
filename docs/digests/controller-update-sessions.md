# Sessions after a controller update

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; re-read cited sources when changing behavior. Updated lifecycle behavior verified at `7fc8530fa9815fd7f871dc7ec58d44464543e4af` and accompanying changes.
Lifecycle anchors re-checked at `ae8cc5a2` and accompanying changes.
Restart defaults verified on tree `121210c9f307` and accompanying changes.
Chat CLI, runtime and service anchors re-checked at `7fc8530f` and accompanying changes. The reserved server name's exclusion verified at `017926b0a` and accompanying changes.

[FACT] On a running space, `space start --update-controller` redeploys only the
controller. Running agent sessions keep their holder, which compares a peer's
bundle and terminal core in every handshake and refuses another build with
`session build/core mismatch`. Views of the new build therefore cannot attach to
them until their box restarts, or is recreated when it also has recreation
drift; the attach error names which ([remedies](session-remedies.md)).
[1](#source-1)

[FACT] `session.ReadStats` uses the read-only stats handshake, which admits no
viewer. Validity is checked before compatibility. `ErrBuildMismatch` matches
only an explicit, well-formed answer of another build: a one-byte HELLO with
another protocol version, the stats refusal matched byte for byte before any
display sanitizing, or a complete reply (bundle and session) naming another
bundle. Each keeps its message. A malformed HELLO, a refusal that differs in any
byte, an incomplete reply (including this bundle without a session), another
refusal, a close or silence does not match. [1](#source-1) [4](#source-4)

[FACT] Native resolver probes add `session.build` (`current`, `other` or
`unknown`, for any failure to ask) and `session.holder` to a running session.
The holder identity is the PID and start time from the marker every build's
holder writes at startup, or empty. Sessions that are not running, and probes
outside the VM, omit both. `box.inventory` carries them to the host.
[2](#source-2) [4](#source-4)

[FACT] After a successful update, the host releases its lifecycle lock and reads
that inventory and `chat.status`. Sessions it could not check or identify
(`unknown`, `other` without a holder, or a declared `session_command` when the
room cannot be read) are named as left running. Boxes that also require
recreation are set aside next with their explicit commands, also left running
([remedies](session-remedies.md)); a [pre-native box](pre-native-boxes.md) is
never set aside: its restart stops and refuses it. It lists the remaining
`other` boxes, warning that a restart ends the agent's current process.
The restart uses the saved default. A tracked launch over a saved
`unmanaged` default therefore leaves the next conversation to the agent.
With a saved `keep` default, the offer names the retained conversation
even when the current launch is unmanaged. [9](#source-9) [10](#source-10)
A box at the room's
reserved server name is neither listed nor restarted: `space upgrade` retires
an old server box. Another `session_command` box is named as a managed
workload started again. Only when stdin and
stderr are real terminals (isatty; `/dev/null` is not) does it ask once
(`[y/N]`, default No). Otherwise it restarts nothing and prints each
`yoloctl box restart NAME --space SPACE --no-attach`, followed for a
workload by `yoloctl box attach NAME --space SPACE`; a declined prompt prints
the same list.
The shared `isInteractive` gate makes the same terminal check for its other
prompts and `space ssh`. `--restart-sessions`, which requires
`--update-controller` and is checked before the lock, restarts without asking.
Every line is a log record: listings are one record's continuation lines, and an
agent box's conversation note
rides on its "Restarting box" record, or before a decision on its own.
[3](#source-3) [4](#source-4)

[FACT] Each restart is bound to its listed holder. Before each one the host
lists again and skips, leaving running, a box whose session is no longer the
same `other` holder. It then sends an ordinary `box.restart` with `--no-attach`,
its own ID and the hidden `--if-stale-session HOLDER`. Under the space operation
lock that excludes other managed mutations, box restart checks that precondition
before any other step and refuses a stopped, replaced, current or unknown
session without stopping it. Otherwise it runs the shared session-aware stop and
start. On an agent box it then tries to start the session without attaching.
A known detached session failure carries the `agent-session` result. The host
counts the box as restarted, reports its cause, continues with other approved
boxes and finishes nonzero. For each agent
action the worker emits one startup result, including under quiet. A reused
holder reports reuse. A newly settled tracked launch samples its own generation
once and reports the observed conversation or resume outcome as of return.
Unmanaged launches and profiles without conversation tracking report their effective mode. The summary
counts box restarts. [5](#source-5) [6](#source-6) [7](#source-7) [8](#source-8) For another `session_command` box the request adds the
hidden `--start-workload`, which box restart checks before teardown (the box
must declare a workload other than the chat server's `ChatServerCommand`,
which gets the old room's `space upgrade` remedy) and honours afterwards
through `ensureAgentSession`, the session start attach uses. Other failed or
uncertain actions halt the sequence, including a failed workload start. The host
reports the recovery command when it applies and names the boxes left to run.
An unknown result retains its operation receipt. A failed
listing restarts nothing: it is a warning, or an error when `--restart-sessions`
was given. [3](#source-3) [4](#source-4)

[FACT] Regressions cover holder classification (including malformed answers),
holder identity, the resolver fields, the listing, the default-No prompt,
`/dev/null`, script output, the opt-in flag, replacement during the prompt and
before a batch entry, the precondition before teardown, workload starts after
their restarts, failed workload starts, the refusal of the chat server's
command, workload listings, failure handling and the shared request. They use
fakes; no live VM update was run. [4](#source-4)

## Sources

1. <a id="source-1"></a> [stats.go](../../internal/session/stats.go#L41-L142) — `serveStats`, `ErrBuildMismatch`, `buildMismatch`, `holderMismatchReason`, `ReadStats`, `readStats`; view refusal in holder_view.go L255-L258.
2. <a id="source-2"></a> [boxstate.go](../../internal/boxstate/boxstate.go#L62-L790) — `SessionBuild`, `SessionInfo`, `NewResolver`, `ProbeHolder`, `sessionBuild`; marker `Identity` in session/tombstone.go L62 and `ReadVMMarker` in unit.go L228; `box.inventory` in controller_views.go L347.
3. <a id="source-3"></a> [controller_sessions.go](../../cmd/yoloctl/controller_sessions.go#L31-L682) — `sessionRestartOffer`, `hostSessionRestartOffer`, `sessionRestartRequest`, `chatEnsureRequest`, `chatEnsureOutcome`, `staleSessions`, `offerSessionRestarts`, `restartConversationNote`, `checkStaleSession`, `requireStaleSession`, `restartableWorkload`, `startRestartedWorkload`. See `hostControllerLifecycle` in controller_lifecycle.go L237, `newAgentboxRestartCmd` in agentbox.go L3158–3224 and `isInteractive` in agent.go L354.
4. <a id="source-4"></a> [Restart offer regressions](../../cmd/yoloctl/controller_sessions_test.go#L1) — with `TestReadStatsClassifiesOnlyExplicitBuildAnswers` and `TestMarkerIdentityNeedsPIDAndStart` in session/stats_test.go L323-L408, and `TestSessionBuildFollowsTheHolderAnswer` in boxstate_test.go L211.
5. <a id="source-5"></a> [Lifecycle session tail](../../cmd/yoloctl/agentbox.go#L336-L417) — `maybeAutoAttachOrStartSession`.
6. <a id="source-6"></a> [Startup sampling](../../cmd/yoloctl/session_observe.go#L332-L354) — launch-scoped observation. `trackedLaunch.launch` uses it before releasing the box lock.
7. <a id="source-7"></a> [Typed worker failure](../../cmd/yoloctl/controller_internal.go#L756-L779) — publishes the startup cause and remedy. `agentSessionFailureReason` in controller_sessions.go recognizes the result.
8. <a id="source-8"></a> [Relayed startup diagnostic](../../internal/controller/client.go#L470-L516) — retains the worker's diagnostic on the known failure.
9. <a id="source-9"></a> [Restart after an override](../../cmd/yoloctl/session_override_integration_test.go#L92-L154) — `TestRestartOfferUsesSavedDefaultAfterTrackedOverride` compares the notice, restart flags and resolved policy.
10. <a id="source-10"></a> [Saved target](../../cmd/yoloctl/saved_conversation_test.go#L13-L96) — `TestSavedConversationIndependentOfLastHolder` and `TestRestartNoteForImplicitKeep` check the displayed ID, restart target and default.
