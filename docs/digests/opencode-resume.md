# OpenCode conversation resume

Verification: `a5aee59742bfa7a3c3feb49f18c61194e5f94374` and accompanying changes; the Rust reporter `859b9e0d8dfba218fc0ca63051cb69c01a251b10` and accompanying changes; the runtime snapshot on `353c7c89b56a62abd57541c68bba4723c9011d01` and accompanying changes; the new-session retirement and the delivery plugin's resume root on `982646ba0416196f9de2dce6667e2ae5709a4664` and accompanying changes. The stock CLI smoke uses
OpenCode v1.19.6 with a local synthetic provider. [13](#source-13)

[FACT] Managed OpenCode starts the default full TUI without an ID on its
first launch. After a foreground prompt establishes the box's root, its
next tracked launch uses `opencode --session ID` with its ordinary arguments.
`--new-session` and `agent_session.resume: never` start fresh. Attaching to a
live holder keeps that terminal. An explicit selector, mini/network mode or
non-default OpenCode command uses manual policy when unset. There is no
saved-file check for OpenCode's database. If the exact ID cannot be opened,
the shared failed-resume handling retains it and offers `--new-session`.
[1](#source-1) [2](#source-2) [3](#source-3) [4](#source-4)

[FACT] The `yolo.agent.observe-opencode` feature installs the two reporters
and their default `tui.json`. The controller prepares the observation
generation for a tracked launch through the shared bind check. After a
successful preparation, a profile that names the reporter appends the server
plugin to its existing inline config and supplies the default TUI config
unless the person specified one. Both reporter paths are omitted when there
is no observation generation or the profile omits the reporter. The
reporters use no AIRC connection. [5](#source-5) [6](#source-6)
[15](#source-15) [16](#source-16) [17](#source-17)

[FACT] The feature installs one link, `agent-observe-opencode`, to the box's
reporter `/opt/yoloctl/box-programs/agent-observe`; that name runs its
OpenCode mode, which validates prompt and runtime envelopes and uses the
shared bounded append. An existing OpenCode
box with the previous composed image follows the normal image-drift rule
and requires explicit recreation before a fresh session. The image-drift
guard runs before the launch adds the reporter configuration. [5](#source-5)
[18](#source-18) [19](#source-19) [20](#source-20) [21](#source-21)

[FACT] The server hook supplies the generated user-message ID before storage.
The TUI supplies a matching live user-message event in its selected root
after an exact lookup, with a special case for Home creating the root.
The observer joins them within the same box generation, worker PID and
native message time. The fold orders matched prompts by native time. A
foreground-only compaction event leaves a typed prompt eligible to pair.
A picker selection alone leaves the saved ID. An
explicit-ID prompt can produce a foreground event. Prompts whose IDs
OpenCode allocates supply the server-side report. Neither event contains
prompt parts or provider prose.
An imported ID outside the native grammar leaves the previous target and
shows “OpenCode selection cannot be saved for managed resume.” The prompt
reports carry identity. A separate [foreground snapshot](opencode-observation.md)
supplies state, model, effort, context and version for the paired root. [7](#source-7) [8](#source-8) [9](#source-9) [10](#source-10) [11](#source-11)

[FACT] `--new-session` retires a record that has only a launch, too: a
learn launch has no assigned or current root until its first report is
folded, and that report may already be in the observation file. Retiring
the launch leaves the next start nothing of it to fold, so it starts fresh
with the declared arguments. [22](#source-22) [23](#source-23)

[FACT] The session record keeps its active ID format and each previous
entry's format. Omitted format means UUID, including records from older
builds. Only the matching current box, agent, account and format supply argv.
[3](#source-3) [12](#source-12)

[FACT] The ownership inventory decodes other boxes' records before
checking their scope, even when those boxes are stopped. Older controllers
without support for the OpenCode format or runtime evidence fail strict
decoding, so a Claude or Codex resume can
return `ownership inventory uncertain` too. Use a compatible build and
`yoloctl space start SPACE --update-controller` to read the same native
records. [4](#source-4) [12](#source-12) [14](#source-14)

[FACT] Fresh eligible launches receive the saved model flag and, for
a qualified model and eligible target, the inline default variant.
Tracked resume uses the existing native selection. Manual session options
can select either a fresh or existing root and omit both saved fields.
Reattaching does not resubmit them. [24](#source-24)

## Sources

1. <a id="source-1"></a> [Profile](../../internal/agentprofile/builtin/opencode.yaml#L41) — exact learning and resume argv.
2. <a id="source-2"></a> [Argument policy](../../internal/agentsession/policy.go#L92) — manual modes.
3. <a id="source-3"></a> [Record scope](../../internal/agentsession/launch.go#L49) — matching and retirement.
4. <a id="source-4"></a> [Launch and ownership scan](../../cmd/yoloctl/session_identity.go#L244) — inventory checks and dispatch.
5. <a id="source-5"></a> [Feature composition](../../internal/features/opencode_observe.go#L35) — installs both plugins, the default TUI config and the OpenCode reporter link.
6. <a id="source-6"></a> [Shared launch config](../../cmd/yoloctl/opencode_launch.go#L55) — preserving existing launch settings.
7. <a id="source-7"></a> [Server hook](../../internal/features/opencode-resume-server.mjs#L9-L12) — native prompt evidence.
8. <a id="source-8"></a> [TUI reporter](../../internal/features/opencode-resume-tui.mjs#L1) — live route tracking.
9. <a id="source-9"></a> [Foreground verification](../../internal/features/opencode-resume-foreground.mjs#L3) — selection and exact root check.
10. <a id="source-10"></a> [Native OpenCode worker transport](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/opencode/src/cli/cmd/tui.ts#L269-L288) — private worker.
11. <a id="source-11"></a> [Pairing](../../internal/agentsession/opencode.go#L23) — scoped record and unsupported-ID notice evidence.
12. <a id="source-12"></a> [Native record](../../internal/agentsession/record.go#L90) — strict schema, validation and format history.
13. <a id="source-13"></a> [Stock TUI smoke](../../scripts/smoke/opencode-session.py#L1) — native reporters, account sharing and exact resumes.
14. <a id="source-14"></a> [Compatible controller selection](controller-update-sessions.md) — recovery with existing records.
15. <a id="source-15"></a> [Observation admission](../../cmd/yoloctl/session_observe.go#L168-L200) — observation bind and generation.
16. <a id="source-16"></a> [Profile reporter](../../internal/agentprofile/builtin/opencode.yaml#L82) — names the feature that installs the reporters.
17. <a id="source-17"></a> [Launch regression](../../cmd/yoloctl/opencode_test.go#L242) — reporter config requires observation and the declared feature.
18. <a id="source-18"></a> [Shared link installer](../../internal/features/agent_observe.go#L153-L166) — `agentObserveLinks`: directories, one link per entry point to `AgentObserveProgram`, then the feature's files.
19. <a id="source-19"></a> [Composed image identity](../../internal/agentboximage/composed.go#L50-L83) — recipe changes select a new tag.
20. <a id="source-20"></a> [OpenCode writer mode](../../helpers/agent-observe/src/opencode.rs#L14-L160) — `opencode_id`, `hook`: prompt and runtime envelope checks and the shared `writer::write`; `TestAgentObserveOpenCode` in reporter_linux_test.go.
21. <a id="source-21"></a> [Fresh-session image guard](../../cmd/yoloctl/session_remedy.go#L298-L319) — resolves image drift before admitting a fresh managed launch.
22. <a id="source-22"></a> [New-session retirement](../../cmd/yoloctl/session_identity.go#L446-L470) — `retireForNewSession`.
23. <a id="source-23"></a> [Restart regression](../../cmd/yoloctl/opencode_test.go#L405) — an unfolded learned root after `applySessionStart` with a new session.
24. <a id="source-24"></a> [Launch and resume regression](../../cmd/yoloctl/opencode_test.go#L314) — `TestOpenCodeResumeThroughTrackedLaunch`. Verified at `311d6eb1e` and accompanying changes.
