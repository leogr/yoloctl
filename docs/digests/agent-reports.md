# Agent reports in conversation tracking

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; status line identity on `37fa8447df51ccbea03fea6ce802418e42e3f30e` and accompanying changes; re-read cited sources when changing behavior. Plan and session groups on `65dd264399a08fe8ba5971a9223ca3d8cc27177e` and accompanying changes; Codex reset credits, usage allowed and the ownership scan on `f7c8ce674` and accompanying changes; conversation retention re-verified on `c002090ed` and accompanying changes.

[FACT] Each tracked launch prepares its generation directory after
allocation and before the dispatching write.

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

[FACT] `Record.Apply` takes only the current launch's generation.

- Subagent lines never touch the ID, outcome, model, effort, context or state.
- [OpenCode runtime snapshots](opencode-observation.md) replace the paired
  root's display fields and leave identity decisions to the prompt pair.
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
- Hooks give the model on SessionStart, PostModelSwitch or Stop (Codex) and
  the effort on Stop (Claude). Every `statusline` line gives model, effort,
  version and context, the last two only from there; a Codex `query` line
  gives model, effort and state only while its `session_id` names the
  conversation folded so far (current, else assigned), and is dropped
  otherwise or when unlabelled. Context comes from any line carrying it. None
  touches the ID, outcome or divergence, except a status line's ID under a
  profile's opt-in `observe.identity: statusline` (agy and Claude; see
  [following switches](conversation-following.md)), which decides only a
  `mismatch`. Each value carries its source
  (`hook`, `statusline` or `query`), the agent's time and the read time.
  Absent fields keep the last value, unknown ones stay unknown, and a new
  launch starts empty.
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
- Health is the worst read of the generation and never changes an outcome.
[4](#source-4) [5](#source-5)

[FACT] Known limit of the plan and session groups, only after a space is
moved back to an older yoloctl build (an older CLI selecting its own
controller with `space start --update-controller` while a newer box runs):
the reader decodes lines with unknown fields refused and the stored record
with strict YAML. So the older reader refuses each **whole line** that
carries the new groups, that line's model, effort and context included (the
previous values stay; hook lines are unaffected). And it cannot read **the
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
A fresh conversation still starts. The way out is the same. [10](#source-10) [11](#source-11) [12](#source-12)

[FACT] `box show`, `box list` and `box session` apply the current generation's
unread reports to their loaded copy at read time. They follow the same rules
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
show only the current launch. [8](#source-8)

[FACT] The profile requires its reporter (`session.observe.push`, also in
`requires_features`; see the [Claude reporter](claude-reporter.md)), so no
create-time default or opt-in remains. A container created before the
observation bind records `unsupported` with the note that observation starts
with the box's next `yoloctl box recreate NAME`. [1](#source-1) [6](#source-6) [7](#source-7)

## Sources

1. <a id="source-1"></a> [Launch wiring](../../cmd/yoloctl/session_observe.go#L1-L259) — `observationViewBudget` and the view reader (restarted per space-view inventory by `telemetryBoxes` in cmd/yoloctl/plan_share.go), `foldLiveLaunch`, `unsupportedObservation`, `observationEnv`, `observeCurrentLaunch`.
2. <a id="source-2"></a> [Allocation order](../../cmd/yoloctl/session_identity.go#L295-L450) — `launch` computes the closed previous launch before `Allocate` and calls `observationEnv` (failing closed on an unverified root) before `Dispatch`; the never retirement and the never and --new-session retirement in `plan` at L177-L226. Verified at `821c3af0d2fa`.
3. <a id="source-3"></a> [Fold before plan](../../cmd/yoloctl/session_client.go#L813-L817) — `observeCurrentLaunch` precedes `plan`; `foldLiveLaunch` follows both `bindLiveLaunch` calls (L452–L453 and L559–L560).
4. <a id="source-4"></a> [Apply](../../internal/agentsession/apply.go#L1-L406) — `ReadCurrentReports`, `foldForView`, `BeginObservation`, `ObservationCursor`, `Observable`, `Apply`, `Divergence`, `currentConversation`, `applyLine`; `Observed`, `Divergence`, `ObservedValue`, `ObservedContext`, `ObservedState` and the source checks in `Validate` in record.go.
5. <a id="source-5"></a> [Apply regressions](../../internal/agentsession/apply_test.go#L1-L854) — resumed, mismatch, generations, rereads and rewrites, subagents, preparation states, summary line, divergence, status line values, stored bounds, the Codex fold, the state fold.
6. <a id="source-6"></a> [Profile requirement](../../internal/agentprofile/profile.go#L235-L306) — `ObserveSpec`, `SelectionReport`, `PushFeature`; builtin/claude.yaml `requires_features` and `session.observe`.
7. <a id="source-7"></a> [Wiring regressions](../../cmd/yoloctl/session_observe_test.go#L1-L1006) — bound and unobservable launches, previousGone, folded mismatch, the required reporter, resuming the reported conversation, failed resumes, never's fresh start, fail-closed root and bind, views without writes, other generations, live joins and the held ensure entry, box session text, slow live reads.
8. <a id="source-8"></a> [Public view](../../internal/agentsession/status.go#L92-L334) — `ObservedView`, `DivergenceView`, `ObservedValueView`, `ContextView`, `StateView`, `observedView`; the view fold in `Describe`, `notes`/`Lines` (box session text), `ContextView.text` and `Line`; key set in cmd/yoloctl/box_session_test.go `checkConversationShape`.
9. <a id="source-9"></a> [Claude state reporter](claude-reporter.md) — hook state mapping, Notification allowlist and subagent exclusion.
10. <a id="source-10"></a> [Plan and session groups](../../internal/agentsession/observe/plan.go#L1-L179) — `Plan`, `Session`, `wireEvent.plan`/`session`, `planEvents`, `epoch`, `StorableTime`; `ObservedPlan`, `ObservedSession` and their checks in internal/agentsession/record.go L252-L351, the group fold in apply.go `applyLine`; `TestApplyKeepsEachGroupUntilAReportCarriesIt`, `TestApplyAPlanLineChangesOnlyThePlan`, `TestApplyCarriesResetCreditsAndUsageBlockedOnlyWhenPresent`, `TestReadKeepsPlanReadingsAndPartialGroups`, `TestReadChecksTheResetCreditsAndUsageAllowed`; the writer `write` in helpers/agent-observe/src/writer.rs L72–L96.
11. <a id="source-11"></a> [Strict decoding](../../internal/agentsession/observe/read.go#L514-L526) — `parseLine` with `DisallowUnknownFields`; record `strictyaml.Decode` in internal/agentsession/record.go; the Rust writer in helpers/agent-observe/src/writer.rs and the recreate rule in docs/digests/claude-reporter.md.
12. <a id="source-12"></a> [Ownership scan](../../cmd/yoloctl/session_identity.go#L247-L284) — `checkOwner` loads every other box's record with `agentsession.Load` before comparing account, agent and format.
13. <a id="source-13"></a> [Program set delivery](../../internal/browserbridge/pair.go#L95-L102) — the reporter checked against its build receipt; the set embedded per architecture in embed_linux_amd64.go and embed_linux_arm64.go (L5-L10), installed by `Install` in install_linux.go (L19-L35) and mounted read-only by `addBrowserMount` in internal/agentbox/browser.go (L87-L93); the links in `agentObserveLinks` (internal/features/agent_observe.go L153-L166) to `AgentObserveProgram` (L12-L16); verified at `1f405f25`.
14. <a id="source-14"></a> [Space stop report fold](../../cmd/yoloctl/session_observe.go#L126-L171) — `foldLaunchReports`, `foldableLaunch`; `stopSpaceBoxes` in cmd/yoloctl/space_lifecycle.go L128–173, `stop-workloads` guard and catalog in cmd/yoloctl/controller_internal.go L275–309; cmd/yoloctl/bughunt_sessions4_test.go L16–135 (shutdown regressions).
