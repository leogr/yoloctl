# Agent reports in conversation tracking

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; status line identity on `37fa8447df51ccbea03fea6ce802418e42e3f30e` and accompanying changes; re-read cited sources when changing behavior. Plan and session groups on `65dd264399a08fe8ba5971a9223ca3d8cc27177e` and accompanying changes; Codex reset credits, usage allowed and the ownership scan on `f7c8ce674` and accompanying changes; conversation retention re-verified on `c002090ed` and accompanying changes; the report pass and Claude's model switches on `25695bfaf95b` and accompanying changes.

[FACT] A tracked launch prepares its generation directory before dispatch. An untracked managed agent launch prepares a separate `launch-<digest>` directory derived from the holder token. Both use the same verified bind. [15](#source-15) [16](#source-16) [17](#source-17) [18](#source-18)

A container without the bind, an inspect that cannot run, or a
generation-level failure (a used directory, a full tmpfs without proof) starts
the launch without the variable. The record shows `unsupported` or
`unavailable` with the reason.

Two cases fail closed before dispatch, so no holder starts:

- an unverifiable root (`ErrRootUnverified`: missing, foreign, uncapped, or the
  wrong owner or mode);
- a bind that inspect reports foreign or read-only (`ErrObservationBind`).

An ordinary retry reuses the allocation once the root or bind verifies.

On success the command gains `YOLOCTL_AGENT_GEN=N` and the record starts N at
`no-report`. Generation N-1's directory may be dropped for space only if that
launch was `closed` (same-token tombstone or fresh-sandbox proof). A drop is
noted as a gap. [1](#source-1) [2](#source-2)

[FACT] Before planning, `ensureAgentSession` applies the current launch's new
reports under the box lock, so the next resume requests the conversation the
agent last reported and a silent nonzero resume exit is settled as `failed`
([following switches](conversation-following.md)). [1](#source-1) [3](#source-3)

[FACT] Drained space shutdown attempts the same generation fold after each
box's stop, including boxes already stopped or absent. It uses the native
space guard and each box lock; custom profiles use a private catalog snapshot.
A report or save failure leaves the stop's outcome independent. Successful
folds retain the latest evidence on the native disk before the VM tmpfs
is lost. [14](#source-14)

[FACT] A reporter keeps its two newest files. So that the saved reading position
isn't in one that is removed, the controller applies and saves the new reports of
every launched session every five minutes. It takes the space lock for each box
anew, without waiting: a busy space leaves the box to the next pass. The pass
asks the container engine nothing, so agy's listed effort waits for the next
start or join. It is maintenance: an admitted operation cancels it, a drain
waits for its end, and a refused or canceled pass is due again after five
seconds. If the reporter removes a file in the middle of a read, the read starts
over once from the same position; meeting that again, it saves nothing. No pass
starts while an operation runs. One that runs longer than a
file lasts, beside a box that works hard, can still leave a `gap`; it ends with
the box's next launch. [26](#source-26)

[FACT] `Record.Apply` takes only the current launch's generation.

- Subagent lines never touch the ID, outcome, model, effort, context or state.
- [OpenCode runtime snapshots](opencode-observation.md) set the display
  fields of the tab in front, Home included, before any prompt. The prompt
  pair alone decides the identity. Picker model and effort are one reading: a
  sparse snapshot of the same conversation keeps it, another conversation
  never inherits it, and a picker read without a model withdraws it. The step
  that ran is `last_turn`. A confirmed default shows `default`. A level that
  only OpenCode's list names is shown and never compared. [23](#source-23)
- A fresh OpenCode launch's request joins its conversation only when the first
  accepted prompt proves that this process created it, and carries the
  server's creation time. It is used while the running launch's confirmed
  route names the same ID and time. A missing time suspends it. Another time,
  a reported deletion or retirement ends it for good. [24](#source-24)
- An OpenCode compaction keeps whether the person asked for it and when it
  started, if the reporter saw the start. [25](#source-25)
- Lines at or before the applied high-water mark are skipped, so rereads and
  rewrites never re-stamp; changed content at earlier offsets only shows as a
  gap.
- The first main SessionStart naming a conversation decides the outcome once:
  `resumed` for source `resume` with the requested ID, otherwise `mismatch`.
- Every main SessionStart naming a conversation, except `compact`, sets the
  record's `current` conversation; a learn launch's first one also becomes the
  assigned conversation.
- The first main report of another conversation than the assigned one is kept
  as the launch's divergence, even after a return to the assigned ID. It is
  shown as a switch and refuses nothing; a new launch or retirement clears it.
- Claude and agy status lines, Codex thread queries and Pi's foreground extension supply one model and effort result in a complete read. Partial hooks cannot fill a pair. Switches, incomplete full reads, contradictory newer legacy status lines and conflicting equal-time pairs withdraw it. A Claude status line also gives the model's readable name: views show it, while every comparison and resume uses the ID. An absent level in a complete read has a distinct representation from a filtered value. Each group carries its source and times. [15](#source-15) [16](#source-16) [17](#source-17) [18](#source-18)
- A `statusline` or `query` line may also give the plan (usage windows and
  plan name) and the session totals (cost with its estimate label, lines
  changed, prompt cache); a Codex `plan` line gives only the plan, applied
  only while its `session_id` names the conversation folded so far, and never
  touches the model, effort or state. Each group is replaced whole, only by a line that
  carries it and was observed no earlier than the stored one (a delayed
  older report never replaces a newer reading; equal times follow the file
  order): a later line without plan fields keeps the plan and the agent time
  it was observed at. A used percent over 100 is kept; an optional time a
  record cannot store (year 10000 or later) is left out alone. [10](#source-10)
- The latest accepted state wins. A `statusline` or `query` line without one
  resolves a wait to `working` ([agent state](agent-state.md)).
  Claude reports `working` on UserPromptSubmit, `idle` on Stop unless tasks or
  crons remain, `failed` on StopFailure, and permission/input/dialog waits or
  idle from Notification. Its notifications are state-only; unknown and
  subagent-tagged notifications are omitted. A `permission_prompt` paired
  with an AskUserQuestion request reports `waiting_input`. The default
  for that notification is `waiting_permission`. The Claude adapter adds main
  prompt identity and a symbolic final failure code. The fold classifies the
  current prompt through its profile. [9](#source-9)
- Context and session totals belong to the foreground conversation. A switch
  drops them with the pair and the last turn, and a report that names another
  conversation sets neither. The plan and the version stay.
- Health is the worst read of the generation and never changes an outcome.
- Each fold notes, in memory only, whether a newly applied status line set the
  model with effort, the context or the session totals. A read with a break
  behind its start clears the notes. After a `gap` only noted groups count as current in the
  chat, and only a noted pair is compared; the record, a later resume and a
  stopped view don't use the notes. A query, a hook line and an OpenCode
  snapshot set none, because another conversation can be in front since the
  lost reports; so Codex and OpenCode show nothing until the next launch.
[4](#source-4) [5](#source-5)

[FACT] Known limit of the plan and session groups, the model name and Claude's
model switches, only after a space is
moved back to an older yoloctl build (an older CLI selecting its own
controller with `space start --update-controller` while a newer box runs):
the reader decodes lines with unknown fields refused and the stored record
with strict YAML. So the older reader refuses each **whole line** that
carries one of them, that line's model, effort and context included (the
previous values stay; of the hook lines only a model switch is affected). And it cannot read **the
record** once it holds them: `box session` still prints its view (JSON too),
says "record unavailable" and exits nonzero; starting a tracked session can
fail before launch; the record stays on disk, also across a recreate. The
way out is the newer build again. On an upgrade it cannot happen: the writer is
part of the box program set embedded in the controller build, which the
controller verifies, installs and mounts read-only into each box it creates;
the image only links to that program, so a box gets the new writer with its
next recreate. [13](#source-13) Codex's `reset_credits` and
`usage_allowed` are saved in the plan only when they say something (above
zero; false). While one Codex box's record holds one, an older controller
also refuses a **managed resume** in every other box of the space, whatever
its agent or account, with `ownership inventory uncertain: box …`: the
ownership scan decodes every other record first, stopped boxes included.
A fresh conversation still starts. The way out is the same. A Claude box's
saved `request_meaning` or `switched_to` has the same effect, and the first
can be there from its first start with a model set. No conversation is lost:
the newer build continues them all. [10](#source-10) [11](#source-11) [12](#source-12)

[FACT] `box show`, `box list`, `box session`, inspect and Chat use the same status, reading current reports on a copy. Effective mode and tracking are bound by the holder marker, run and stats. An explicit other-build answer preserves the token of a legacy marker and preserves the association of a new marker when its run still matches. Launch input evidence still requires matching stats. A last-launch slot retains the latest proven association, including the verified container identity when available and a sanitized sample for untracked use. Locked folds preserve a list-derived effort with its list source, version and report times, and save before replacing the root and VM shutdown. The drained shutdown helper can read the existing agy account catalog once for these folds. [21](#source-21) A damaged optional last-launch slot leaves the independent stopped conversation readable. Human inspect shows the last-report read error in Model resolution. [22](#source-22) [19](#source-19) [20](#source-20) [15](#source-15) [16](#source-16) [17](#source-17) [18](#source-18) They follow the same rules
and high-water mark, and never write or lock.

- `read_at` is the sampling time, so a reread is never a new event.
- `live` is `current`, or `unavailable: …`. That covers a failed read, and the
  command's one-minute budget, which holds because each command runs in its
  own worker process; the space view's telemetry stream starts a new one for
  each inventory. The budget is cooperative: `observe.ReadWithin` checks its
  context between steps, so a read can overrun it by one step on the local
  tmpfs, and a hung kernel call is not bounded. Nothing cancels a syscall, and
  no reader outlives the call.
- A view-only outcome or divergence appears as `pending_outcome` or
  `diverged.pending`. It is agent-reported and lives only on the discarded
  copy until the next start's fold decides it.
- Live-holder joins that hold the space operation, including
  `ensureAgentSession`'s earliest return, fold and save under the box lock. A
  fast-path attach writes nothing.
[3](#source-3) [4](#source-4) [7](#source-7) [8](#source-8)

[FACT] The shared public view projects `observed` as `id`, `at`, `read_at`,
`source`, `generation`, `health`, `detail`, `live`, `pending_outcome`, `model`,
`effort` and `version` (`{value, source, at, read_at}`), `context`
(`{size, used, percent, source, at, read_at}`, each count only when reported),
`state` (`{kind, source, at, read_at}`) and `diverged`
(`{id, source, at, read_at, pending}`). Records written before
sources existed stay valid without one. The cursor and applied position never
appear. The summary line and the `box session` text share the notes, label
values as agent-reported (with their source), add the context and state, and
show the bound launch or the last proven launch if stopped. Comparison reasons are appended at view output and do not enter reconciliation. [15](#source-15) [16](#source-16) [17](#source-17) [18](#source-18) [8](#source-8)

[FACT] The profile requires its reporter (`session.observe.push`, also in
`requires_features`; see the [Claude reporter](claude-reporter.md)), so no
create-time default or opt-in remains. A container created before the
observation bind records `unsupported` with the note that observation starts
with the box's next `yoloctl box recreate NAME`. [1](#source-1) [6](#source-6) [7](#source-7)

## Sources

1. <a id="source-1"></a> [Launch wiring](../../cmd/yoloctl/session_observe.go#L1-L332) — `observationViewBudget` and the view reader (restarted per space-view inventory by `telemetryBoxes` in cmd/yoloctl/plan_share.go), `foldLiveLaunch`, `unsupportedObservation`, `observationEnv`, `observeCurrentLaunch`.
2. <a id="source-2"></a> [Allocation order](../../cmd/yoloctl/session_identity.go#L295-L444) — `launch` computes the closed previous launch before `Allocate` and calls `observationEnv` (failing closed on an unverified root) before `Dispatch`; the saved and one-shot new conversation retirements in `plan` at L196-L222. Verified at `821c3af0d2fa`.
3. <a id="source-3"></a> [Fold before plan](../../cmd/yoloctl/session_client.go#L824-L828) — `observeCurrentLaunch` precedes `plan`; `foldLiveLaunch` follows both `bindLiveLaunch` calls (L452–L453 and L559–L560).
4. <a id="source-4"></a> [Apply](../../internal/agentsession/apply.go#L1-L614) — `ReadCurrentReports`, `foldForView`, `BeginObservation`, `ObservationCursor`, `Observable`, `Apply`, `Divergence`, `currentConversation`, `applyLine`; `Observed`, `Divergence`, `ObservedValue`, `ObservedContext`, `ObservedState` and the source checks in `Validate` in record.go.
5. <a id="source-5"></a> [Apply regressions](../../internal/agentsession/apply_test.go#L1-L933) — resumed, mismatch, generations, rereads and rewrites, subagents, preparation states, summary line, divergence, status line values, stored bounds, the Codex fold, the state fold.
6. <a id="source-6"></a> [Profile requirement](../../internal/agentprofile/profile.go#L229-L300) — `ObserveSpec`, `SelectionReport`, `PushFeature`; builtin/claude.yaml `requires_features` and `session.observe`.
7. <a id="source-7"></a> [Wiring regressions](../../cmd/yoloctl/session_observe_test.go#L1-L1037) — bound and unobservable launches, previousGone, folded mismatch, the required reporter, resuming the reported conversation, failed resumes, never's fresh start, fail-closed root and bind, views without writes, other generations, live joins and the held ensure entry, box session text, slow live reads.
8. <a id="source-8"></a> [Public view](../../internal/agentsession/status.go#L91-L453) — `ObservedView`, `DivergenceView`, `ObservedValueView`, `ContextView`, `StateView`, `observedView`; the view fold in `Describe`, `notes`/`Lines` (box session text), `ContextView.text` and `Line`; key set in cmd/yoloctl/box_session_test.go `checkConversationShape`.
9. <a id="source-9"></a> [Claude state reporter](claude-reporter.md) — hook state mapping, Notification allowlist and subagent exclusion.
10. <a id="source-10"></a> [Plan and session groups](../../internal/agentsession/observe/plan.go#L1-L179) — `Plan`, `Session`, `wireEvent.plan`/`session`, `planEvents`, `epoch`, `StorableTime`; `ObservedPlan`, `ObservedSession` and their checks in internal/agentsession/record.go L315-L414, the group fold in apply.go `applyLine`; `TestApplyKeepsEachGroupUntilAReportCarriesIt`, `TestApplyAPlanLineChangesOnlyThePlan`, `TestApplyCarriesResetCreditsAndUsageBlockedOnlyWhenPresent`, `TestReadKeepsPlanReadingsAndPartialGroups`, `TestReadChecksTheResetCreditsAndUsageAllowed`; the writer `write` in helpers/agent-observe/src/writer.rs L82–L119.
11. <a id="source-11"></a> [Strict decoding](../../internal/agentsession/observe/read.go#L602-L708) — `parseLine` with `DisallowUnknownFields`; record `strictyaml.Decode` in internal/agentsession/record.go; the Rust writer in helpers/agent-observe/src/writer.rs and the recreate rule in docs/digests/claude-reporter.md.
12. <a id="source-12"></a> [Ownership scan](../../cmd/yoloctl/session_identity.go#L228-L265) — `checkOwner` loads every other box's record with `agentsession.Load` before comparing account, agent and format.
13. <a id="source-13"></a> [Program set delivery](../../internal/browserbridge/pair.go#L95-L102) — the reporter checked against its build receipt; the set embedded per architecture in embed_linux_amd64.go and embed_linux_arm64.go (L5-L10), installed by `Install` in install_linux.go (L19-L35) and mounted read-only by `addBrowserMount` in internal/agentbox/browser.go (L87-L93); the links in `agentObserveLinks` (internal/features/agent_observe.go L153-L166) to `AgentObserveProgram` (L12-L16); verified at `1f405f25`.
14. <a id="source-14"></a> [Space stop report fold](../../cmd/yoloctl/session_observe.go#L151-L236) — `foldLaunchReports`, `foldableLaunch`; `stopSpaceBoxes` and `saveLastReports` in cmd/yoloctl/space_lifecycle.go L137-L181, `stop-workloads` guard and catalog in cmd/yoloctl/controller_internal.go L275–309, its second try in cmd/yoloctl/stop_workloads.go `run`; cmd/yoloctl/bughunt_sessions4_test.go L16–135 (shutdown regressions).

15. <a id="source-15"></a> [Launch sample](../../internal/agentsession/last_launch.go#L121-L294) — `PublishLastLaunch`, `FreezeLastLaunch`, `sampleLaunch`. Re-read on `b2a4c8191` and accompanying changes.
16. <a id="source-16"></a> [Paired fold](../../internal/agentsession/apply.go#L401-L614) — `applySelection` and `applyLine` withdraw both the current pair and its saved copy on a model switch. Re-read on tree `c963d21bda6d` with these changes.
17. <a id="source-17"></a> [Shared view](../../internal/agentsession/status.go#L506-L740) — `DescribeLaunchContext`, `describeUntracked`. Re-read on `b2a4c8191` and accompanying changes.
18. <a id="source-18"></a> [Comparison](../../internal/agentsession/comparison.go#L203-L253) — `finishComparison`. Re-read on `b2a4c8191` and accompanying changes.

19. <a id="source-19"></a> [Holder binding](../../internal/boxstate/boxstate.go#L736-L765) — `acceptHolderStats` preserves a verified other-build holder association without claiming its stats or launch inputs. Checked on tree `010bab544c0e` and accompanying changes.
20. <a id="source-20"></a> [Frozen list evidence](../../internal/agentsession/last_launch.go#L243-L351) — `ResolveListEffort`, `resolveListEffort`, `retainListEffort`, locked sample publication. Checked on tree `010bab544c0e` and accompanying changes.

21. <a id="source-21"></a> [Shutdown catalog](../../cmd/yoloctl/stop_workloads.go#L58-L103) — `stopWorkloadsRequest.run` and `stop`, `withShutdownCatalog`; `readAgySelection` in cmd/yoloctl/agy_models.go L24–41. Verified on `cf93a9f69e97` with these changes.

22. <a id="source-22"></a> [Inspect absence](../../cmd/yoloctl/agentbox_inspect.go#L502-L510) — `buildInspectReport`, `TestInspectNamesDamagedStoppedLastReport` in cmd/yoloctl/agentbox_inspect_test.go. Verified on `cf93a9f69e97` with these changes.

23. <a id="source-23"></a> [OpenCode snapshot](../../internal/agentsession/opencode_runtime.go#L76-L156) — `foldOpenCodeRuntime`, `publishOpenCodeRuntime`; regression in internal/agentsession/opencode_selection_test.go — `TestOpenCodePickerIsOnePair`, `TestOpenCodeComparesOnlyWhatIsKnown`, `TestOpenCodeStoppedReportIsSaved`.
24. <a id="source-24"></a> [OpenCode request and conversation](../../internal/agentsession/opencode_runtime.go#L164-L201) — `learnOpenCodeOrigin`, `dropReplacedOrigin`, `confirmedOrigin`; regression in internal/agentsession/opencode_selection_test.go.
25. <a id="source-25"></a> [Compaction fold](../../internal/agentsession/apply.go#L354-L372) — `applyCompaction`; `TestOpenCodeCompactionKeepsItsStart`.
26. <a id="source-26"></a> [Report pass](../../cmd/yoloctl/controller_report_fold.go#L19-L111) — `scheduleReportFold`, `foldSpaceReports`; `foldPass` in cmd/yoloctl/session_observe.go; `RunMaintenance` in internal/controller/maintenance.go; `ReadWithin` in internal/agentsession/observe/read.go; `append` in helpers/agent-observe/src/writer.rs. Regressions in cmd/yoloctl/controller_report_fold_test.go, and saved_position_test.go and rotation_test.go in internal/agentsession/observe.
