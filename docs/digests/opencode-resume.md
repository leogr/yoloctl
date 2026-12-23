# OpenCode conversation resume

Verification: `20012a22035f2d59e9a2ef5f3a59785b12a56c26` and accompanying changes. OpenCode's own behavior was read in v2.6.6. The session smoke is the runtime check. [13](#source-13)

[FACT] A managed launch starts OpenCode's full screen as
`opencode --standalone --auto`. Once a prompt has established the box's
root, the next tracked launch is `opencode --session ID --standalone --auto`.
The person's arguments follow once, unread and unchanged, including empty
ones. OpenCode handles any conflict, such as a second `--session`.
`--agent-session=new` and a saved default of `new` start without an ID.
An unmanaged launch has no ID and writes no record. Attaching to a live
holder keeps that terminal. [1](#source-1) [2](#source-2) [3](#source-3)
[4](#source-4) [17](#source-17)

[FACT] yoloctl does not look an ID up in OpenCode's database first. OpenCode
does so itself. If it has no such session, it opens Home and gives the ID
to the session that the first prompt creates. [7](#source-7) [8](#source-8)
Home alone reports no root, so the record keeps its target until a prompt
does. [5](#source-5) [11](#source-11)

[FACT] The launch registers yoloctl's plugin folders in the inline
configuration: the team reminder when it is selected, the observer when the
controller prepared an observation generation and the profile names the
reporter, and Chat delivery when Chat is installed. They come before the
profile's own entries, because OpenCode reads the list in order and an entry
such as `-ID` switches off only what precedes it. A copied profile can still
have a version 1 `plugin` list. OpenCode reads that one first, so the folders
go there. A folder that either list already loads is not added again, and
its options stay. [6](#source-6) [9](#source-9) [10](#source-10)
[15](#source-15) [16](#source-16) [18](#source-18)

[FACT] The observer reports a root after a prompt was accepted in the
foreground conversation. Selecting another conversation without a prompt
leaves the saved ID. The fold orders prompts by OpenCode's time and pairs
the two reports of one prompt within a generation. An ID outside
OpenCode's grammar leaves the previous target and shows “OpenCode selection
cannot be saved for managed resume.” See
[foreground observation](opencode-observation.md). [5](#source-5) [11](#source-11)

[FACT] An OpenCode box with an older composed image follows the normal
image-drift rule. A fresh session needs an explicit recreation first, and
the guard runs before the launch assembles any configuration.
[19](#source-19) [20](#source-20)

[FACT] `--agent-session=new` retires a record that has only a launch, too: a
learn launch has no assigned or current root until its first report is
folded, and that report may already be in the observation file. Retiring
the launch leaves the next start nothing of it to fold, so it starts fresh
with the declared arguments. [21](#source-21) [22](#source-22)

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

[FACT] A new tracked conversation receives the saved model and effort as
OpenCode's default model. A resume and an unmanaged launch receive neither,
and attaching does not submit them again. See
[model and effort](resume-model-effort.md). [23](#source-23)

## Sources

1. <a id="source-1"></a> [Profile](../../internal/agentprofile/builtin/opencode.yaml#L8-L43) — default arguments, learning and resume argv.
2. <a id="source-2"></a> [Argument order](../../internal/agentsession/policy.go#L78-L117) — `Argv`; `TestOpenCodeLearnsAndResumesByExactID` in opencode_test.go beside it.
3. <a id="source-3"></a> [Record scope](../../internal/agentsession/launch.go#L49) — matching and retirement.
4. <a id="source-4"></a> [Launch and ownership scan](../../cmd/yoloctl/session_identity.go#L195-L415) — `plan`, `checkOwner` and `launch`.
5. <a id="source-5"></a> [Foreground admission](../../internal/features/opencode-resume-foreground.mjs#L1) — accepted prompt, exact root and selection.
6. <a id="source-6"></a> [Shared launch config](../../cmd/yoloctl/opencode_launch.go#L30-L155) — `agentLaunchArgv`, `agentLaunchProfile` and `openCodeConfigPlugins`.
7. <a id="source-7"></a> [OpenCode session lookup](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/cli/src/commands/handlers/default.ts#L67-L75) — a missing `--session` ID becomes the next new session's; the branch is at L132–135.
8. <a id="source-8"></a> [OpenCode first prompt](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/tui/src/component/prompt/index.tsx#L1411-L1423) — creates the session with that ID.
9. <a id="source-9"></a> [OpenCode plugin order](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/core/src/plugin/supervisor.ts#L25-L92) — additions and removals in list order.
10. <a id="source-10"></a> [OpenCode plugin lists](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/core/src/config/normalize.ts#L207-L212) — `plugin` before `plugins`.
11. <a id="source-11"></a> [Pairing](../../internal/agentsession/opencode.go#L23) — scoped record and unsupported-ID notice evidence.
12. <a id="source-12"></a> [Native record](../../internal/agentsession/record.go#L91) — strict schema, validation and format history.
13. <a id="source-13"></a> [Session smoke](../../scripts/smoke/opencode-session.py#L1) — native reporters, account sharing and exact resumes.
14. <a id="source-14"></a> [Compatible controller selection](controller-update-sessions.md) — recovery with existing records.
15. <a id="source-15"></a> [Observation admission](../../cmd/yoloctl/session_observe.go#L234-L266) — observation bind and generation.
16. <a id="source-16"></a> [Profile reporter](../../internal/agentprofile/builtin/opencode.yaml#L41-L43) — names the feature that installs the reporters.
17. <a id="source-17"></a> [Launch and resume regression](../../cmd/yoloctl/opencode_test.go#L346-L438) — `TestOpenCodeResumeThroughTrackedLaunch`; unmanaged launches in `TestOpenCodeManualLaunchComposesChatDelivery` at L316.
18. <a id="source-18"></a> [Plugin order regression](../../cmd/yoloctl/opencode_test.go#L199-L270) — `TestOpenCodeLaunchPreservesConfigAndInheritsTUI`; observation and Chat in the two tests after it.
19. <a id="source-19"></a> [Composed image identity](../../internal/agentboximage/composed.go#L50-L83) — recipe changes select a new tag.
20. <a id="source-20"></a> [Fresh-session image guard](../../cmd/yoloctl/session_remedy.go#L298-L319) — resolves image drift before admitting a fresh managed launch.
21. <a id="source-21"></a> [session_identity.go](../../cmd/yoloctl/session_identity.go#L275-L335) — retirement before fresh allocation.
22. <a id="source-22"></a> [Restart regression](../../cmd/yoloctl/opencode_test.go#L440-L475) — an unfolded learned root after `applySessionStart` with a new session.
23. <a id="source-23"></a> [Request in the configuration](../../cmd/yoloctl/opencode_test.go#L506-L558) — `TestOpenCodeRequestIsOnlyInTheConfiguration`.
