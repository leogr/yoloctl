# Built-in box skills and startup prompt

Verification: `08f48ee0594d1f1543434d89bf948e4b28078d0a` and accompanying box skill delivery changes.
Workflow pages verified at `467dcc9ed312e890e479753feb6a4430952f3105` and accompanying changes.
Channel setup workflow verified at `b7fc6130` and accompanying changes.
Operator skill rename verified on `4a7f243c` and accompanying changes.
Per-box startup instructions verified on `8041c3aa` and accompanying changes.
Shared chat rules verified on `e1a17226` and accompanying changes.
Team board delivery verified on `53018e06` and accompanying changes.
Frozen team text verified on `d4bbc4db`.
Chat CLI, runtime and service anchors re-checked at `7fc8530f` and accompanying changes.

[FACT] On controller startup, including a controller upgrade, yoloctl writes
its embedded skill pages under `/opt/yoloctl/box-skills`. Four
skill directories contain the empty, team, operator and combined sets. A
refresh replaces individual files in those directories, so a box bound to a
directory can read the updated text. The controller also retires the old
shared prompt file, preserving the prompt mount and any per-box prompt
directory named `AGENTS.md`. [1](#source-1) [2](#source-2)

[FACT] The published team skill includes the six built-in templates under
`yolo-team/templates/NAME/manifest.yaml` and the matching instructions under
`yolo-team/roles/NAME/ROLE.md`. The catalog reads those templates from the
same embedded assets. Preview and creation work before the new box sees the
read-only skill mount. [2](#source-2) [30](#source-30)

[FACT] Each published folder is set to mode 0755 explicitly, also when it
already exists, because the controller's umask 077 would otherwise leave it
unreadable by the box user. [2](#source-2)

[FACT] Real agent boxes default to `yolo.team.skill`. Use
`--no-team-skill` on create, copy or set to omit it. Every agent box binds
its selected set read-only at `/usr/local/share/yoloctl/skills`, including
the empty set when it has neither skill. An operator shell gets the operator
set even if its authority comes from an explicit capability. Both confined
and privileged launch paths use the same selection. The box gets the
operator skill only when it has the operator grant. [3](#source-3)
[4](#source-4) [5](#source-5) [13](#source-13) [14](#source-14)

[FACT] Features install discovery links in Codex’s and Claude’s system
skill folders and at `~/.agents/skills`. The runtime recipe includes the
operator links when the operator grant comes from a capability alone.
The account’s normal native state
mount remains independent. AIRC continues to ship its own skill through
`yolo.chat.skill`. The team skill's main page teaches chat routing, quick
replies, closing questions, file sharing and command cards under **Every chat
message**. Its chat reference covers retained channels, restart, catch-up and Mermaid. The coordinator
reference adds the coordinator's chat duties. [5](#source-5) [6](#source-6)
[7](#source-7) [15](#source-15)

[FACT] The controller publishes `yolo-space-operator` in the operator and
combined sets and retires the previous name there. Existing operator boxes
can read the renamed skill in the mounted set immediately after the controller
update. Old images still point their discovery links at the retired name.
Explicit recreation installs the new links through the changed image recipe.
[2](#source-2) [5](#source-5) [15](#source-15) [18](#source-18)

[FACT] The team skill feature links the standalone `yolo-team` board and
ticket tool into `/usr/local/bin` from the mounted box programs. Recreation
installs the link in an existing box after the controller upgrade. See
[team board tool](team-board.md). [31](#source-31)

[FACT] The team skill defines one default `BOARD.md` with In progress,
To do and Done tables. The manager keeps it current and moves completed rows
to `ARCHIVED.md` under the team note's archive rule. The default rule archives
a row once its commit is pushed. Coordinators keep assigned ticket records
current and give the manager their changes and receipts. The manager compares
the installed skill fingerprint with the team note, and the person's approval
precedes migration. The shared coordinator reference covers reading current
directives and checking the state of standing tasks after restart.
[7](#source-7)

[FACT] The manager presents the initial Apply all / Edit / Skip proposal in
`#space`. Apply all runs the reviewed CLI steps within the manager's effective
operator grant. Host steps are offered to the person as Confirm cards. Setup
records applied access, role acknowledgment, runtime binds, JOIN and READY
separately. Coordinators join `#space` and record their delegated channels and
boxes in the team note or its linked channel notes. The chat reference uses
one named connection and listener across channels. [7](#source-7)

[FACT] The stage reference gives DevOps one reusable agentless
`stage-<project>` box with a recorded reset and project exceptions.
The project environment records any privileged box, whether it has KVM and
root, and who owns it. The stage reference covers template preview, host
confirmation for a privileged start, a private SSH alias and a throwaway
space for VM-wide tests. [7](#source-7)

[FACT] Actual creation of a built-in agent container with the team skill
installs the current three stable sources and the selected adapter file under
`/opt/yoloctl/box-skills/team-text/BOX`. The two create routes publish before
the Codex projection, including when a chat member is replaced. Only that box's
`prompt/` is bound read-only at `/usr/local/share/yoloctl/prompt`. The
`yoloctl.team_text` label records the first 12 hex digits of SHA-256 over the
three sources, with a NUL between files and final newlines retained.
[13](#source-13) [14](#source-14) [32](#source-32) [33](#source-33) [34](#source-34)

[FACT] The launch publisher verifies the observed private bind, version and
declaration. It renders `BOX/AGENTS.md` from the frozen sources. An enabled
manager or coordinator gets a read-only `facts.json` with the original live
workdir, role and adapter. The prompt's chat references follow the applied chat
installation and membership. Opt-out removes the rendered file and hook
selection while keeping the installed sources and version. Box destruction
retires the publication with either manifest option. [21](#source-21)
[32](#source-32) [35](#source-35) [36](#source-36)

[FACT] Retained legacy binds, custom profiles and independent prompts without
the team skill use the legacy publication. The per-box startup file is mode
0644 and can be passed by environment, file or directory argv, or a JSON list.
Reattaching to a live holder skips publication. Opt-out retires that file
and clears the launch environment key for the old hook. [3](#source-3)
[8](#source-8) [9](#source-9) [10](#source-10) [19](#source-19)
[20](#source-20) [22](#source-22) [23](#source-23) [24](#source-24)
[25](#source-25) [26](#source-26) [27](#source-27) [28](#source-28) [29](#source-29) [37](#source-37)

[FACT] The existing read grant on `/usr` covers both prompt paths. The
inspector distinguishes declared mounts from the reserved skill sources.
The reconciler accepts the retained shared source and the expected private
read-only source for a v1 installation. A version difference alone causes no
reconciliation. A genuine skill-mount change still requires explicit
recreation. [11](#source-11) [12](#source-12) [16](#source-16) [17](#source-17)

## Sources

1. <a id="source-1"></a> [Controller startup](../../cmd/yoloctl/controller_internal.go#L533) — publishes before serving.
2. <a id="source-2"></a> [Skill publisher](../../cmd/yoloctl/controller_skills.go#L18) — embedded pages, safe folders and file replacement.
3. <a id="source-3"></a> [Skill mounts](../../internal/agentbox/skills.go#L20) — exact selection and read-only mount targets.
4. <a id="source-4"></a> [Feature defaults](../../internal/agentbox/compose.go#L165) — effective feature union and opt-out.
5. <a id="source-5"></a> [Discovery links](../../internal/features/team_skill.go#L11) — system and shared skill paths.
6. <a id="source-6"></a> [AIRC install](../../internal/features/airc.go#L72) — upstream client, server and skill.
7. <a id="source-7"></a> [Embedded skill](../../assets/embed.go#L24) — under `assets/team/yolo-team/`, see rule 8 and **Every chat message** in `SKILL.md` and the manager and coordinator duties in `roles/manager/ROLE.md` and `roles/coordinator/ROLE.md`. Under `references/`, see the board, standing tasks, fingerprint and channel notes in `team.md`, **In the chat** and **When the skill changes** in `coordinator.md`, **Quick start in #space** in `setup.md`, retention, reconnect, catch-up and Mermaid in `chat.md`, and stage setup and reset in `stage.md`.
8. <a id="source-8"></a> [Prompt specification](../../internal/agentprofile/default_prompt.go#L16) — one environment, argv or JSON route.
9. <a id="source-9"></a> [Untracked launch](../../cmd/yoloctl/session_client.go#L865) — wake, fallback and prompt composition.
10. <a id="source-10"></a> [Tracked prompt launch](../../cmd/yoloctl/session_identity.go#L359-L391) — managed starts and resumes.
11. <a id="source-11"></a> [Baseline policy](../../internal/agentbox/compose.go#L474) — read-only `/usr`.
12. <a id="source-12"></a> [Runtime comparison](../../internal/agentbox/skills.go#L36-L68) — classifies and compares inspected skill mounts.
13. <a id="source-13"></a> [Native creation](../../internal/agentbox/openshell_create_linux.go#L53-L88) — mounts and private publication before Codex requirements.
14. <a id="source-14"></a> [Privileged creation](../../internal/agentbox/live.go#L391-L435) — same publisher and mount selection.
15. <a id="source-15"></a> [Runtime features](../../internal/agentbox/privileged.go#L35-L59) — includes operator image setup from an effective capability.
16. <a id="source-16"></a> [Replacement consent](../../internal/agentbox/reconcile.go#L184-L186) — protects the existing container before applying effects.
17. <a id="source-17"></a> [Diff plan](../../internal/agentbox/diff.go#L233-L251) — records the mount difference independently of the displayed reason.
18. <a id="source-18"></a> [Composed image](../../internal/agentboximage/composed.go#L39-L47) — the rendered recipe determines the image reference.
19. <a id="source-19"></a> [Prompt publication](../../cmd/yoloctl/box_prompt.go#L137) — render, replace and retire the per-box file.
20. <a id="source-20"></a> [Managed launch](../../cmd/yoloctl/session_client.go#L644-L682).
21. <a id="source-21"></a> [Runtime destruction](../../cmd/yoloctl/agentbox_destroy.go#L151-L164) — retires both publication forms.
22. <a id="source-22"></a> [Hook settings](../../internal/features/agent_observe.go#L76-L151).
23. <a id="source-23"></a> [Hook reader](../../helpers/agent-observe/src/prompt.rs#L10-L52).
24. <a id="source-24"></a> [Claude profile](../../internal/agentprofile/builtin/claude.yaml#L7-L10).
25. <a id="source-25"></a> [Codex profile](../../internal/agentprofile/builtin/codex.yaml#L7-L10).
26. <a id="source-26"></a> [OpenCode profile](../../internal/agentprofile/builtin/opencode.yaml#L1-L6).
27. <a id="source-27"></a> [agy profile](../../internal/agentprofile/builtin/agy.yaml#L1-L5).
28. <a id="source-28"></a> [Pi profile](../../internal/agentprofile/builtin/pi.yaml#L1-L28).
29. <a id="source-29"></a> [Profile selection and opt-out](../../cmd/yoloctl/agent_prompt.go#L13-L31).
30. <a id="source-30"></a> [Embedded template reader](../../internal/boxtemplate/catalog.go#L80-L115) — one team asset for catalog lookup and publication.
31. <a id="source-31"></a> [Board tool link](../../internal/features/team_skill.go#L26-L28) — the team skill feature links `yolo-team` from the mounted program set.
32. <a id="source-32"></a> [Private installation](../../internal/agentbox/team_text_create.go#L23-L132) — eligibility, sources, mount and label.
33. <a id="source-33"></a> [Legacy chat layout replacement](../../cmd/yoloctl/controller_chat_data_upgrade.go#L208-L274) — `migrateOneChatDataBox` uses shared managed allocation.
34. <a id="source-34"></a> [Version and stable template rendering](../../internal/agentbox/team_text_render.go#L41-L93).
35. <a id="source-35"></a> [Launch selection](../../internal/agentbox/team_text.go#L149-L212) — load the observed bind and original workdir.
36. <a id="source-36"></a> [Launch publication](../../internal/agentbox/team_text.go#L292-L359) — stable text, selector and hook selection.
37. <a id="source-37"></a> [V1 launch selection](../../cmd/yoloctl/agent_prompt.go#L37-L61) — `sessionPromptProfile`.
