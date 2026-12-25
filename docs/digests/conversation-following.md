# Following agent conversation switches

Saved identity verified on tree `121210c9f307` and accompanying changes.

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; resume-file preflight on `f5928f39223f8851c230b898d6eb2fcfab16cc2c` and accompanying changes; status line identity on `37fa8447df51ccbea03fea6ce802418e42e3f30e` and accompanying changes; re-read cited symbols when changing behavior. Member display and exact action proof re-read at `2d4f3f548` and accompanying changes; conversation retention re-verified on `c002090ed` and accompanying changes.

[FACT] A record keeps two identities. `assigned` (`id`, `at`, `source`) is
the record's conversation: `chosen` when yoloctl passed it (records without a
source read as chosen), `learned` when a learn launch's first report named it,
`switched` when a resume adopted the last observed one. `current` (`id`,
`source`, `at`, `read_at`, `generation`) is the conversation the agent last
reported starting, kept across launches. It is the last observed one, never a
claim about what the agent shows now; the TUI's present selection is not
recorded. [1](#source-1) [2](#source-2)

[FACT] A main-session `SessionStart` of the current launch generation
that names a conversation sets `current`, with source `startup`, `resume`,
`clear`, `fork` or none; `compact` never changes it. Subagent lines and other
generations' lines are ignored, as for every fold. The same ID again refreshes
`at`, `read_at` and `generation` only. Status lines set it only for a
profile declaring `observe.identity: statusline` (agy and Claude, via `FoldFor`, in
persisted, live and view folds alike): a main line naming a valid UUID learns,
sets `current` and records a divergence with source `statusline`, refreshing
only on a new ID or generation. It never verifies a resume: another ID sets
`mismatch`, the requested one stays `unverified` and is never settled
`failed`. Claude’s main status line restores the current ID after older
start reports rotate out or another process publishes a start. Its prompt
and stop reports carry activity and selection evidence only. A closed learn launch that named none says so in views. [3](#source-3) [4](#source-4)
[14](#source-14)

[FACT] The next resume requests `Target`: `current` when set, else
`assigned`. When they differ, `Allocate(resume)` first moves `assigned` to
`previous` as `switched` (with `to` and `source`) and assigns the target as
`switched`, so the ownership check, `resume.requested` and argv name one ID.
`checkOwner` checks that target and matches another box's record by its
assigned or current ID. Divergence and a `mismatch` outcome no longer refuse;
`observed.diverged` stays as evidence shown as a switch. A configured
saved-file check probes this Target before allocation: confirmed absence
selects a new UUID, unknown storage refuses
([limits](resume-file-presence.md)). Uncertain launches, other owners and
invalid records still refuse.
[2](#source-2) [5](#source-5) [6](#source-6)

[FACT] `--agent-session=new` and the `new` policy retire both identities:
`assigned`, and `current` when it differs, go to `previous` under the same
reason, and yoloctl requests a fresh conversation. [1](#source-1) [5](#source-5)

[FACT] A profile with a `session:` block but no `assign_args` plans a `learn`
launch while nothing is assigned: today's argv (command, default args, extra
args) with generation, token and `YOLOCTL_AGENT_GEN`, no ID. Its first main
`SessionStart` sets `assigned` (`learned`, agent time) and `current`; without
a report nothing is assigned and the next start learns again. Claude has
`assign_args`. Codex and Pi learn their IDs from reports. Pi reports persisted IDs. An empty
`/new` changes the foreground recipe fingerprint and leaves its last saved
target. Initial startup with the requested UUID verifies a Pi resume.
Accepting a fork at startup learns the new UUID and records a mismatch.
Declining keeps the original target. Later saved selections update the next
target independently of that initial verdict.
[2](#source-2) [3](#source-3) [7](#source-7) [15](#source-15)

[FACT] A tombstone close records the exit status (`launch.exit_code`). After a
successful read of the generation, `SettleResume` marks a closed resume launch
`failed` (detail: the exit) when it exited nonzero, its outcome is still
`unverified` and its health is `ok` or `no-report`. Gaps, unreadable or
unobservable generations decide nothing. Failure alone changes no identity.
The next start retains the ordinary saved-file check. If it retries the failed
resume, the notice gives the cause and the command `yoloctl box restart BOX
--space SPACE --agent-session=new` to request a new conversation. The notice
warns that restart stops work and clears tmpfs contents. The controller
never falls back after dispatch. Views show a read-time failure as `pending_outcome`.
[2](#source-2) [5](#source-5) [8](#source-8)

[FACT] `session.observe.selection` is `reported` or `unknown` (default).
Claude declares `reported`; Codex declares `unknown`, because an in-app pick
reports nothing until a turn. Views word the limit from it, never from the agent
name. [9](#source-9)

[FACT] `box session` prints `Conversation: ID  assigned TS (SOURCE)`, or
`none yet (learned from the agent's first report)` for a learning profile; a
`Current:` line with source and time when the observed conversation differs
from the assigned ID; `Selection: reported by the agent` or `not
reported by AGENT: an in-app switch to an already loaded conversation is not
visible to yoloctl`; `Previous` entries as `switched to ID (SOURCE)`. The
shared JSON adds `assigned_source`, `current` and `selection`;
`schema_version` stays 1. When a tracked box launches once with
`unmanaged`, the view keeps the saved conversation during and after the
launch. The unmanaged holder supplies its own report. The saved identity
also remains visible when a later reservation has no holder yet.
[10](#source-10) [11](#source-11) [16](#source-16)

[FACT] The chat member card presents the running box's reported values.
Conversation tracking remains in the session record and `box session`.
Terminal wait actions in chat use separate launch evidence.
[12](#source-12) [13](#source-13)

[FACT] Tests use fixtures only: no real Claude switch, missing-ID resume or VM
is exercised here. [7](#source-7) [8](#source-8) [13](#source-13)

## Sources

1. <a id="source-1"></a> [Record](../../internal/agentsession/record.go#L88-L139) — `Record.Current`, `Assigned`, `Current`; sources and reasons L38-L86; `Validate` L480; `CurrentSource` L647; `retire`, `addPrevious`, `Target` L761-L797.
2. <a id="source-2"></a> [Allocation](../../internal/agentsession/launch.go#L99-L214) — `Allocate` (learn, switch adoption), `CloseExit`, `SettleResume`.
3. <a id="source-3"></a> [Fold](../../internal/agentsession/apply.go#L190-L614) — `Apply` rules, `applyLine` (learned assignment, `current`).
4. <a id="source-4"></a> [Fold regressions](../../internal/agentsession/apply_test.go#L780) — `TestApplyCurrentFollowsTheLastMainStart`, `TestApplyLearnsTheFirstReportedConversation`.
5. <a id="source-5"></a> [Plan](../../cmd/yoloctl/session_identity.go#L195-L307) — `plan`, `checkOwner`, `namesConversation`; target check in `launch` L291; `CloseExit` in `noteExit` and `settle`.
6. <a id="source-6"></a> [Plan regressions](../../cmd/yoloctl/session_observe_test.go#L455) — `TestReportedMismatchResumesTheReportedConversation`, `TestTheNextStartResumesTheLastObservedConversation`; owner by `current` in session_identity_test.go `TestResumeRefusesAConversationOwnedElsewhere`.
7. <a id="source-7"></a> [Learn regressions](../../cmd/yoloctl/session_observe_test.go#L937) — `TestBoxSessionTextNamesALearnedConversation`; `TestArgvLearnsWithoutAnID` in agentsession_test.go L576 and `Argv` in policy.go L87.
8. <a id="source-8"></a> [Failed resume](../../cmd/yoloctl/session_observe.go#L281-L302) — `observeCurrentLaunch` settles after a successful read; regressions `TestAFailedResumeIsRetriedNeverReplaced` in session_observe_test.go and `TestSettleResumeDecidesOnlyAReadSilentFailure` in internal/agentsession/agentsession_test.go.
9. <a id="source-9"></a> [Selection](../../internal/agentprofile/profile.go#L236-L239) — `ObserveSpec.Selection`, `SelectionReport`; validation in `validateSession`; builtin/claude.yaml and builtin/codex.yaml `session.observe`.
10. <a id="source-10"></a> [Status](../../internal/agentsession/status.go#L506-L740) — `DescribeLaunchContext`, `describeIdentity`, `describeUntracked`. See also `Status`, `CurrentView`, `PreviousView.Text`, `LearnsID` and `Switched`.
11. <a id="source-11"></a> [box session](../../cmd/yoloctl/box_session.go#L199-L242) — `writeBoxSession`. See `checkConversationShape` in box_session_test.go.
12. <a id="source-12"></a> [Card row](../../cmd/yoloctl/chat_participant_runtime.go#L86-L213) — `participantRuntime`, `observedRuntime`; display rows and independent action evidence in internal/chatui/runtime.go.
13. <a id="source-13"></a> [Card regressions](../../cmd/yoloctl/chat_participant_runtime_test.go#L150-L216) — `TestObservedRuntimeUsesBoxReports`; the card row in internal/chatui/ui_package_test.go `TestParticipantsShowObservedModelAndEffortOnly`.
14. <a id="source-14"></a> [Status line identity](../../internal/agentsession/apply.go#L29-L62) — `Fold`, `FoldFor`, `statusLineIdentity` at L656; `recordedCurrentSource` in record.go L658; `SettleResume` in launch.go L200; tests statusline_identity_test.go (`TestClaudeMainStatusLineRecoversAfterAnotherAgentProcess`), cmd/yoloctl/agy_session_test.go and cmd/yoloctl/bughunt_sessions5_test.go.
15. <a id="source-15"></a> [Pi outcome cases](../../internal/agentsession/apply_test.go#L105) — initial ID, fork outcomes and later switches. Verified on `86c1afda7764ed5ba941b126a6f65cfdf6a49f75` and accompanying changes.
16. <a id="source-16"></a> [Saved identity](../../internal/agentsession/saved_identity_test.go#L11-L40) — `TestUnmanagedOverrideShowsOnlyMatchingSavedIdentity` covers switches, history and a replacement declaration.
