# Agent observation substrate

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; reader schema `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; query thread `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; test citations re-anchored on `9e0761f5f103449b59a79176c30bc3bcfbab12b0` and accompanying changes; query version `f28bf6f93e5c002fd127e67c6c671c7aadc5bad2` and accompanying changes; the Rust reporter on `859b9e0d8dfba218fc0ca63051cb69c01a251b10` and accompanying changes; the default base on `c7d4475f11e654020dc1d8795ae1f6e71b21a40a` and accompanying changes; mounted image paste on `353c7c89` and accompanying changes; re-read cited symbols when changing behavior.

[FACT] Each agent box gets a tmpfs at
`/run/yoloctl/controller/agent-observe/<box>`. It sits in the reserved
controller namespace, outside the sandbox socket directory already bound into
the box. Caps: 2 MiB and 32 inodes, `nosuid,nodev,noexec`, root-owned 0755.

An existing mount is adopted only with exactly those caps and flags. Any other
mount there is refused and never unmounted. Root operations open the directory
without following links and check its filesystem type, owner and mode. Mounting
is Linux-only; host builds compile stubs. [1](#source-1) [2](#source-2) [3](#source-3)

[FACT] Container creation mounts the root and binds it read-write at
`/run/yoloctl/agent`, for agent boxes only. A declared mount overlapping that
target is refused. Starting an existing container remounts the root first, but
only when the container already binds it from the expected read-write source;
a foreign bind is an error. Destroy unmounts and removes the root after the
container is gone. Inspect records the bind as `ObservationEnabled`
infrastructure, so neither its presence nor its absence is a recreate reason.
A container created earlier stays unobserved until its normal recreate.
[4](#source-4) [5](#source-5) [6](#source-6)

[FACT] `Prepare` creates `gen-<N>` for one launch with `mkdirat` on the root fd,
owned by the sandbox uid/gid with mode 0700. It reuses an existing directory
only if it is empty with that owner and mode. Only the controller can create
entries in the root.

Before creating, it removes obsolete canonical generations (`gen-<k>`, k < N-1)
by an fd-relative `unlinkat` walk that never follows links, bounded by the inode
cap. Future, non-canonical and unknown entries stay.

If creation then fails with ENOSPC or EDQUOT and the caller passes proof that
the previous holder is gone, `Prepare` removes `gen-<N-1>`, retries once and
returns `droppedPrevious`. A cursor into a removed generation that had consumed
reports reads as `gap`. Every failure wraps `ErrUnavailable`, which callers
report as observation health and never treat as a launch failure.
[2](#source-2) [7](#source-7)

[FACT] The writer is one static program, `agent-observe`, in the box's
read-only program set at `/opt/yoloctl/box-programs`, which every box mounts.
The `yolo.agent.observe` feature installs Claude's reporter: a managed
status line and async hooks (see the [Claude reporter](claude-reporter.md));
the Codex, agy and OpenCode features install their own entry points
([Codex](codex-observation.md), [agy](agy-observation.md),
[OpenCode](opencode-resume.md)). Each entry point under
`/usr/local/libexec/yoloctl` is a link to that program, and the name it is
called by selects the mode. A feature links only its own names; the build runs
nothing and the image needs no interpreter. [8](#source-8) [9](#source-9)

[FACT] Beside the async reporters, the Claude and Codex features register two
synchronous commands that write no observation. `agent-prompt`, a
`SessionStart` hook in the same static program, is the legacy startup route:
it reads the per-box file named by `YOLOCTL_PROMPT_FILE` and returns
`hookSpecificOutput.additionalContext`; an absent key or unreadable file yields
no context. `yolo-team facts --hook` runs on `SessionStart` and
`UserPromptSubmit` and is the [team file reminder](team-board.md).
[18](#source-18) [19](#source-19) [24](#source-24)

[FACT] Built-in launches clear `YOLOCTL_PROMPT_FILE`, so `agent-prompt`
adds nothing. A copied profile can still declare that variable for the
hook. Claude receives the installed solo or team prompt through
`--append-system-prompt-file` with `--system-prompt-snapshot off`. Codex reads
the text as `additional_developer_instructions` in its composed requirements
file, after any text the image already set. [25](#source-25) [26](#source-26)

[FACT] The observe features run without Python. Image paste uses the static
`image-paste` helper from the same program set and works on a custom base
without Python. The default base still installs Python.
[8](#source-8) [16](#source-16) [17](#source-17)

The writer:
- needs `YOLOCTL_AGENT_GEN` and an existing `gen-<N>`, and only ever opens
  directories, never creates them;
- waits at most 0.5 s for `flock` on `events.lock`, then drops the event;
  Claude's question reporter also keeps its prompt digest in that file;
- appends one line of at most 4 KiB per event to `events.<k>.jsonl`;
- starts the next file instead of exceeding 256 KiB and keeps two files;
- truncates short writes;
- stamps each line with `dur_ms`, its run time up to the write;
- always exits 0.

A subagent event's `session_id` can name a later conversation, so such lines
are only marked as subagent evidence.
[8](#source-8) [9](#source-9) [10](#source-10)

[FACT] `Read` opens `gen-<N>` without following links and requires the sandbox
owner. Any entry that is not a regular file makes the generation `invalid`;
unknown regular files are ignored and counted. Each `events.<k>.jsonl` is read
through `safepath` with `O_NONBLOCK` (a FIFO cannot block it) and must be a
single-link file owned by the sandbox, within 256 KiB.

Each line is decoded strictly against the writer's schema:
- canonical lowercase UUID session IDs in the standard reporters, with a separate
  [OpenCode native prompt envelope](opencode-resume.md) and
  [foreground runtime snapshot](opencode-observation.md); the runtime event permits
  context above 100% when the token counts reproduce it;
- `source` only on SessionStart: startup, resume, fork, clear or compact;
- an enumerated effort, including Pi’s `off`; a full read with an explicitly absent level has `effort_kind`, distinct from a missing half of the pair;
- a model of at most 128 printable bytes; on a `statusline` line also the agent's
  own name for that model (`model_name`), within the same limit;
- an RFC 3339 timestamp, and `dur_ms` within 0–60 000 (0–130 000 on a Codex
  `plan` line, whose read has a two-minute wait of its own);
- `wrapped` on `statusline` lines only, which alone may carry a `handover`
  reason (`too-large` or `unavailable`) when not wrapped; a status line is
  never subagent evidence;
- a version (32 printable bytes) on `statusline` and `query` lines only; a
  query's version is folded with its model and effort for its own thread;
- context on `statusline`, `query` and PostModelRequest lines: `ctx_size`
  (1–10⁹) with `ctx_pct` (0–100) and optional `ctx_used` (0–10⁹), or
  `ctx_used` alone;
- `query` lines carry a full selection read or a legacy complete pair, scoped to the current thread. The untracked snapshot reader accepts sanitized groups with neither session nor prompt IDs. [30](#source-30) [31](#source-31)
- an enumerated `state` on the events [agent state](agent-state.md) lists.

The optional live reads of one view share a minute and follow earlier
caller cancellation. Box list, inventory, show and inspect share that allowance with holder
build reads and keep known results. An unavailable holder build stays unknown.
A failed container list yields unavailable box rows without conversation
enrichment. [15](#source-15)
`ReadWithin` checks context between filesystem steps, so an in-progress
step can overrun the deadline. The cursor
(generation, k, offset, SHA-256 of the last line) makes rereads idempotent. A partial last line waits for the next read. A rotated-away
cursor, a missing index or a rewritten line is a `gap`. The first loses only
reports before the ones read, so such a read is still `Whole`. Health (`ok`,
`no-report`, `gap`, `invalid`) is reported beside observations; it never
decides an outcome. [3](#source-3) [11](#source-11)

[FACT] Unprivileged regressions fake the mount and mountinfo. They cover root
adoption and refusal, no-follow removal, private, reused and pruned
generations against planted links, FIFOs and deep trees, exhaustion recovery,
rotation, gaps, rewrites, tampered entries and lines, other generations, the
writer's bounds, status line fields and the Claude 2.1.311 vectors, the
links and the bind lifecycle. The real mount, a VM reboot and a live
Claude run need the isolated live check. [12](#source-12) [13](#source-13) [14](#source-14)

[FACT] Pi's managed extension writes its foreground session fingerprint,
compaction and listener evidence, and optional settled failure. Each fresh
holder prepares a private `pi-recipe` leaf on the observation tmpfs. The
controller checks the file owner, mode and holder binding. Named recipe
refreshes receive only the recipe evidence. Box inventory projects the
failure as a state and optional category for Chat. The symbolic code stays
private. A tracked Pi holder also passes saved IDs to the existing
ordered generation writer. The snapshot supplies recipes and Chat even
when the ordered reports are unreadable, with current-holder proof. Verified on
`86c1afda7764ed5ba941b126a6f65cfdf6a49f75` and accompanying changes.
[20](#source-20) [21](#source-21) [22](#source-22) [23](#source-23)

[FACT] Pi's submitted arguments and effective selection are separate
evidence. `box inspect` takes `launch` from the matching holder and
`observed` only from conversation reports. A submitted `--thinking off`
can appear in the launch even though `off` is outside the observation
reader's effort vocabulary. [27](#source-27) [28](#source-28)

[FACT] OpenCode's saved model and variant can differ from the agent report.
The launch evidence names what was submitted; the observed pair comes only
from OpenCode's picker, and the step that ran is a separate value. [29](#source-29)

[FACT] The same writer lock protects untracked group's replacement in `snapshot.json`. The separate private callback witness carries current session and pending turn IDs. Readers require matching publication revisions and private ownership. A sample keeps only the last affected groups, without the identities. [30](#source-30) [31](#source-31)

## Sources

1. <a id="source-1"></a> [Root path](../../internal/layout/observe.go#L1-L24) — `AgentObserveParent`, `AgentObserveDir`.
2. <a id="source-2"></a> [Contract constants](../../internal/agentsession/observe/observe.go#L1-L59) — `ContainerDir`, `EnvGeneration`, byte/inode caps, `ErrUnavailable`.
3. <a id="source-3"></a> [Root mount](../../internal/agentsession/observe/root.go#L19-L137) — `rootOptions`, `EnsureRoot`, `RemoveRoot`, `openRoot`, `mounted`; the Linux mount and filesystem check in root_linux.go, host stubs in root_other.go.
4. <a id="source-4"></a> [Box binding](../../internal/agentbox/observe.go#L1-L97) — `addObservationRunOptions`, `ObservationBound`, `PrepareObservationRuntime`, `RemoveObservationRuntime`.
5. <a id="source-5"></a> [Create and inspect](../../internal/agentbox/live.go#L140-L143) — `ObservationEnabled` classification; `Create` calls `addObservationRunOptions` after chat options; `ActualState.ObservationEnabled` in diff.go.
6. <a id="source-6"></a> [Start and destroy](../../cmd/yoloctl/agentbox.go#L2794-L2796) — `startExistingAgentboxContainer` prepares observation; `agentbox_destroy.go` calls `RemoveObservationRuntime` after the container's VM state.
7. <a id="source-7"></a> [Generations](../../internal/agentsession/observe/generation.go#L1-L108) — `Prepare` (discardable evidence, proof-gated retry), `parseGenName`, `createGeneration`; `removeAt` in root.go.
8. <a id="source-8"></a> [Feature](../../internal/features/agent_observe.go#L1-L171) — `AgentObserveProgram`, status line, async hooks, `agentObserveLinks` and drop-in.
9. <a id="source-9"></a> [Writer](../../helpers/agent-observe/src/lib.rs#L1-L93) — mode by name in `run`, the C `main` in src/main.rs; `record`, `statusline_record` in src/claude.rs, `record` in src/codex.rs, `locked`, `take`, `append` in src/writer.rs; only used values decoded in src/payload.rs; set member `ObserveName` in internal/browserbridge/pair.go.
10. <a id="source-10"></a> [Catalog entry](../../internal/features/features.go#L118-L122) — `yolo.agent.observe`.
11. <a id="source-11"></a> [Reader](../../internal/agentsession/observe/read.go#L1-L708) — `Health`, `Context`, `StatusLine`, `Query`, the states, `Cursor`, `Observation`, `Read`, `listEvents`, `wireEvent`, `parseLine`.
12. <a id="source-12"></a> [Substrate regressions](../../internal/agentsession/observe/observe_test.go#L1-L1169) — root, generations, exhaustion recovery, reader, status line and query validation, the Claude and Codex vectors.
13. <a id="source-13"></a> [Writer regressions](../../helpers/agent-observe/reporter_linux_test.go#L230-L962) — the reporter's test build, its lines read by the reader's own line check: fixtures, skipped values, status line, hand-over and settings lookup, the question marker, Codex mode and its daemon read, OpenCode, rotation, lock contention, a linked generation and a short write; unit tests in its src; links in internal/features/agent_observe_test.go.
14. <a id="source-14"></a> [Binding regressions](../../internal/agentbox/observe_test.go#L1-L128) — bind, overlap, runtime remount, destroy, no recreate reason.
15. <a id="source-15"></a> [session_summary.go](../../internal/boxstate/session_summary.go#L97) — optional enrichment after required box inventory.
16. <a id="source-16"></a> [Image paste in the box](../../internal/session/host_bridge.go#L206-L249) — `sandboxImages.upload` and `reuse` run the mounted `ImageCommand`.
17. <a id="source-17"></a> [Default base](../../assets/containers/agentbox/Dockerfile#L60-L67) — installs Python and links `/usr/local/bin/python3`.
18. <a id="source-18"></a> [Managed hook configuration](../../internal/features/agent_observe.go#L76-L151) — Codex `agentObserveCodexTOML` and Claude `agentObserveSettingsJSON`.
19. <a id="source-19"></a> [Prompt reader](../../helpers/agent-observe/src/prompt.rs#L10-L52).
20. <a id="source-20"></a> [Pi observation extension](../../internal/features/pi-recipe-observe.mjs#L34-L222) — saved IDs, session lifecycle, compaction and settlement.
21. <a id="source-21"></a> [Pi evidence](../../internal/agentsession/observe/pi.go#L49-L112) — `PreparePiRecipe`, `ReadPiRecipe`.
22. <a id="source-22"></a> [Pi launch binding](../../cmd/yoloctl/session_pi_observe.go#L22) — `preparePiRecipeBinding`.
23. <a id="source-23"></a> [Pi state projection](../../cmd/yoloctl/session_pi_observe.go#L71-L126) — `piRecipeView`, `piFailureView`.
24. <a id="source-24"></a> [Team file reminder](../../internal/features/agent_observe.go#L20-L30) — `teamFactsHook` and `teamFactsEvents`; verified at `1f405f25`.
25. <a id="source-25"></a> [Launch prompt selection](../../cmd/yoloctl/agent_prompt.go#L21-L44) — `sessionPromptProfile`, verified at `df91933d7` and accompanying changes.
26. <a id="source-26"></a> [Codex composition](../../internal/agentbox/codex_projection.go#L860-L896) — `composeCodexRequirements`. Verified at `821c3af0d2fa`.
27. <a id="source-27"></a> [Inspect projection](../../cmd/yoloctl/agentbox_inspect.go#L198-L233) — `buildInspectModelResolution` and `inspectModelObservation`;
    [matching live report](../../cmd/yoloctl/agentbox_inspect.go#L503-L509) and [human output](../../cmd/yoloctl/agentbox_inspect.go#L917-L987). Verified at `821c3af0d2fa`.
28. <a id="source-28"></a> [Reported effort values](../../internal/agentsession/observe/read.go#L592) — `efforts`, checked at L653-L670.
29. <a id="source-29"></a> [OpenCode runtime views regression](../../cmd/yoloctl/opencode_runtime_test.go#L22) — distinct submitted, picked and executed values.

30. <a id="source-30"></a> [Selector and snapshot reader](../../internal/agentsession/observe/launch.go#L27-L274) — `LaunchSelector`, `PrepareLaunch`, `ReadLaunchSnapshot`, `ReadLaunchQueryTarget`. Re-read on `b2a4c8191` and accompanying changes.
31. <a id="source-31"></a> [Snapshot writer](../../helpers/agent-observe/src/snapshot.rs#L112-L294) — `publish`. Re-read on `b2a4c8191` and accompanying changes.
