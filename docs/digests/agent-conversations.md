# Agent conversation identity

Verification: `7fc8530fa9815fd7f871dc7ec58d44464543e4af` and accompanying changes. Saved-file preflight and agy were verified at `f5928f39223f8851c230b898d6eb2fcfab16cc2c` and `37fa8447df51ccbea03fea6ce802418e42e3f30e` with accompanying changes; the Codex profile field at `c6e67053e4fd40a8987dc6be1c3f34bb4d6b1380` and accompanying changes; set and edit allocation at `821761474ff95a82204d8b18228a241663788f0d` and accompanying changes; launch-only Codex changes verified at `c449b6f58` and accompanying changes; conversation retention re-verified on `c002090ed` and accompanying changes.

Launch locking, tokens and settlement are detailed in
[tracked agent launches](agent-launches.md). Model and effort on a
resume are in [model and effort on resume](resume-model-effort.md).

[FACT] A profile's optional `session:` block declares conversation identity:
an ID format (`uuid` or `opencode_session`), `assign_args` (fresh ID; without them the agent's first
report names it), `resume_argv`, optional `resume_omit_value_args` for box
options with values and optional native `resume_file` presence check,
identity-taking `reserved_args` and `observe.selection`. Claude declares it
(`--session-id`, `--resume`, and `observe.identity: statusline` for
continued identification) and Codex too: no assign arguments, so a launch learns the thread from the first
main `SessionStart` it reports, `codex resume <id>` ahead of the ordinary
options, `resume` reserved and selection unknown. agy also learns, but from
its status line (`observe.identity: statusline`), and resumes with
`agy --conversation <id>` ([agy reporter](agy-observation.md)). A block with
a reporter but no `resume_argv` is observe-only: unset means `never` and
`last` is refused. OpenCode learns from an accepted prompt and resumes by
exact ID. Pi learns a saved UUID and resumes with `pi --session UUID`.
Native session selectors keep Pi's manifest manual. [OpenCode resume](opencode-resume.md)
[1](#source-1) [2](#source-2) [3](#source-3) [19](#source-19) [22](#source-22)

[FACT] A manifest's `agent_session.resume` is `last`, `never` or `manual`.
Unset means `manual` when `agent_extra_args` carry a reserved argument, else
`last`. An explicit
`last`/`never` with one is refused at create, set, edit and start. Manual, unsupported and agentless boxes are
untouched. [3](#source-3) [4](#source-4)

[FACT] The controller-owned record lives at
`<space config>/state/boxes/<box>.session.yaml`, outside `boxes/`. It is
strictly decoded, replaced atomically and scoped by account, agent, box ID and ID format;
another scope's record is retired (`account-changed`). `last_generation`
survives retirement, so generations are never reused. Destroy removes the
record first, and a failed removal keeps the declaration and fails, so a
same-name box never inherits it. Export omits records: an import starts fresh
tracking and assigns on the first managed agent launch, while same-disk space recreate keeps
them. [5](#source-5) [6](#source-6) [7](#source-7) [17](#source-17)

[FACT] Under `last` the next launch resumes the last conversation the agent
reported, else the assigned one (see [following switches](conversation-following.md)),
unless another box of the same account and agent runs, dispatched or left
uncertain it under either ID; an unreadable record or probe refuses. A
reported `mismatch` or divergence refuses nothing. `never` and `--new-session`
move both IDs to `previous` (at most 8) and start a fresh conversation.
`--new-session` on start or attach refuses a live holder first; restart
retires after its teardown. On a current native box without conversation tracking, yoloctl refuses `box restart --new-session` before stopping the box. Exit status
alone is never a resume verdict; a nonzero resume exit with no reported start
is `failed`. Failure itself never selects a fresh conversation. [8](#source-8) [9](#source-9) [10](#source-10)

[FACT] Public start, restart and direct recreate try to start an agent
session with the ordinary attach launch path even when `--no-attach` or
nonterminal input skips the viewer. Start can fill in a missing holder on
an already-running box and reuses a live holder. A known detached startup
failure exits 2 with its cause after a successful box action. This step
never rolls back the box change. Cancellation, uncertain effects and
run-identity errors keep their own results. Prompt and launcher
preparation compare their container reads with the operation's expected run.
An automatic privileged endpoint restart uses the same run check and returns
a failed box restart as a lifecycle error. Reconcile, `box set`, `box edit` and the port commands request a detached session after successful agent container allocation. Set, edit and the port
commands prepare it before teardown and request it after releasing the box
lock, inside their space guard. Create and copy prepare a real agent's session
before creation and start it detached when no attach owns it; the accepted
pre-native remedy's recreate starts it as direct recreate does. [29](#source-29) [30](#source-30) [28](#source-28) The two
upgrade restart loops report reuse or the new launch’s startup evidence. The
first deciding resume report retains its source and ID even if the agent later
switches, and a matching status line alone leaves resume unverified. [23](#source-23) [24](#source-24)
[25](#source-25) [26](#source-26) [27](#source-27)

[FACT] Before allocating a new resume, Claude checks the Target's saved file
in its native leaf. Confirmed absence retires both IDs as
`saved-conversation-missing` and selects one fresh UUID; inaccessible or
incomplete storage refuses. An ordinary retry reuses the allocation. `box attach --new-session` discards a pending resume before dispatch.
The notice and shared status explain the replacement. Presence does not prove
resumability; see [saved-file checks](resume-file-presence.md).
[8](#source-8) [20](#source-20) [21](#source-21)

[FACT] Views read the record without locks. `box show` prints a
`Conversation:` line. `box show --json`, `box list --json` and the read-only
`box session NAME [--json]` share one snake_case `conversation` object that
never contains the launch token or observation cursor. `box session` (in
`box.show`'s registry class) adds the holder state: running, not-running, lost
or unknown, an undecidable probe never shown as idle. It reads no transcripts
and changes nothing. The restart offer names each box's next conversation,
never a resume. [11](#source-11) [12](#source-12) [13](#source-13)
[18](#source-18)

[FACT] Record, launch, ownership, policy, argv and status regressions use
fixtures; no real Claude, VM, crash or reboot is exercised.
[14](#source-14) [15](#source-15) [16](#source-16)

## Sources

1. <a id="source-1"></a> [profile.go](../../internal/agentprofile/profile.go#L151-L203) — `Profile.Session` and `SessionSpec`; `ObserveSpec` at L231 and `validateSession` at L601.
2. <a id="source-2"></a> [claude.yaml](../../internal/agentprofile/builtin/claude.yaml#L59) — the Claude block.
3. <a id="source-3"></a> [policy.go](../../internal/agentsession/policy.go#L53) — `EffectivePolicy`, `ReservedArg`, `Argv`.
4. <a id="source-4"></a> [agentbox.go](../../internal/agentbox/agentbox.go#L202-L222) — `AgentSession`, `ResumePolicy`; validation at L643–L651; cmd checks in `requireResolvableManifest`.
5. <a id="source-5"></a> [layout.go](../../internal/layout/layout.go#L359) — `BoxSessionPath`.
6. <a id="source-6"></a> [record.go](../../internal/agentsession/record.go#L90) — `Record`, `Validate`, `Load`, `Remove`, `save`, `retire`, `Target`.
7. <a id="source-7"></a> [launch.go](../../internal/agentsession/launch.go#L15-L96) — `BoxLock`, `LoadLocked`, `Save`; destroy in cmd/yoloctl agentbox.go `removeAgentboxConfig`.
8. <a id="source-8"></a> [session_identity.go](../../cmd/yoloctl/session_identity.go#L177-L450) — `plan`, `launch`, `uncertainError`, `checkOwner`, `namesConversation`. Verified at `821c3af0d2fa`.
9. <a id="source-9"></a> [session_identity.go](../../cmd/yoloctl/session_identity.go#L504-L618) — `retireForNewSession`, `bindLiveLaunch`, `liveHolderError`, `preflightAgentboxRestart` and `restartManaged` (cmd/yoloctl/agentbox.go L2943-L3112). Verified at `821c3af0d2fa`.
10. <a id="source-10"></a> [session_identity.go](../../cmd/yoloctl/session_identity.go#L131-L167) — `noteExit`, `exitHint`, `noteHolderLost`.
11. <a id="source-11"></a> [status.go](../../internal/agentsession/status.go#L22) — `Status` and its view types, `Describe`, `Line`.
12. <a id="source-12"></a> [boxstate.go](../../internal/boxstate/boxstate.go#L153-L232) — `Box.Conversation`, resolver hook; projected at L485–L487 after inventory.
13. <a id="source-13"></a> [controller_sessions.go](../../cmd/yoloctl/controller_sessions.go#L472) — `restartConversationNote`, which names the last reported conversation after a switch.
14. <a id="source-14"></a> [agentsession_test.go](../../internal/agentsession/agentsession_test.go#L1) — record, transitions, policy, status.
15. <a id="source-15"></a> [session_identity_test.go](../../cmd/yoloctl/session_identity_test.go#L1) — tracked lifecycle with fakes.
16. <a id="source-16"></a> [launch_token_test.go](../../internal/session/launch_token_test.go#L1) — legacy decoding, token format; holder round trip in `TestHolderLifecycle`.
17. <a id="source-17"></a> [session_records_test.go](../../internal/spacearchive/session_records_test.go#L1) — export omission; readDeclarations in state.go L31-L75.
18. <a id="source-18"></a> [box_session.go](../../cmd/yoloctl/box_session.go#L1) — view, probes and output; tests in box_session_test.go.
19. <a id="source-19"></a> [codex.yaml](../../internal/agentprofile/builtin/codex.yaml#L88-L110) — the Codex block; `TestCodexLearnsAndResumesByThread` in internal/agentsession/agentsession_test.go.
20. <a id="source-20"></a> [session_resume_file.go](../../cmd/yoloctl/session_resume_file.go#L17) — bounded native presence request and explicit outcomes.
21. <a id="source-21"></a> [session_resume_file_test.go](../../cmd/yoloctl/session_resume_file_test.go#L22) — absent/saved/unknown, Target, replay and persistent status regressions.
22. <a id="source-22"></a> [Pi session profile](../../internal/agentprofile/builtin/pi.yaml#L29-L35) — UUID resume, native selectors and reporter. Verified on `86c1afda7764ed5ba941b126a6f65cfdf6a49f75` and accompanying changes.
23. <a id="source-23"></a> [Lifecycle session tail](../../cmd/yoloctl/agentbox.go#L340-L421) — `maybeAutoAttachOrStartSession`; public entry points in `newAgentboxStartCmd`, `newAgentboxRestartCmd` and `recreateTail`.
24. <a id="source-24"></a> [Shared ensure](../../cmd/yoloctl/session_client.go#L411-L570) — `bindExpectedSessionRun`, `ensureAgentSession`; the public running start calls the same run check at
    [agentbox.go L1029–1033](../../cmd/yoloctl/agentbox.go#L1029-L1033).
25. <a id="source-25"></a> [Lifecycle session tests](../../cmd/yoloctl/agentbox_start_session_test.go#L326) — detached starts, preflight, holder reuse, changed runs, malformed prompt and endpoint-restart inspections, recreate and offer boundaries.
26. <a id="source-26"></a> [Prompt inspection](../../cmd/yoloctl/box_prompt.go#L22-L51) — `prepareSessionPrompt`; role publication and retirement are in `applyBoxChange` (cmd/yoloctl/agentbox_reconcile.go). `sessionStartModeOf` and `mainRecordFn` use the same check in session_client.go via `inspectSessionRun`. `restartForMainSession` checks the bound run before its stop in `restartForMainSession`.
27. <a id="source-27"></a> [Detached startup sampling](../../internal/agentsession/apply.go#L167-L260) — `StartupObservation` folds a private record and retains the deciding report.
28. <a id="source-28"></a> [Set and edit session tests](../../cmd/yoloctl/set_edit_session_test.go#L87-L333) — set on missing, confined, drifted, in-sync, restarted, failed and agentless OpenCode and Pi boxes; local and controller edit as host and operator; the allocated run bound through the real ensure, with a stop or a new start in the gap.
29. <a id="source-29"></a> [Create, copy and help tests](../../cmd/yoloctl/create_session_test.go#L18) — detached, nonterminal, terminal attach, manifest-only and agentless forms; the proposed help words.
30. <a id="source-30"></a> [Port session tests](../../cmd/yoloctl/port_session_test.go#L15) — an absent mapping on a missing container creates it and starts the session without a no-op claim; in-sync port changes start nothing.
