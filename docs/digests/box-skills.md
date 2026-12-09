# Built-in box skills and startup prompt

Verification: `08f48ee0594d1f1543434d89bf948e4b28078d0a` and accompanying box skill delivery changes.
Workflow pages verified at `467dcc9ed312e890e479753feb6a4430952f3105` and accompanying changes.
Channel setup workflow verified at `b7fc6130` and accompanying changes.
Operator skill rename verified on `4a7f243c` and accompanying changes.

[FACT] On controller startup, including a controller upgrade, yoloctl writes
its embedded skill and prompt pages under `/opt/yoloctl/box-skills`. Four
skill directories contain the empty, team, operator and combined sets. A
refresh replaces individual files in those directories, so a box bound to a
directory can read the updated text. [1](#source-1) [2](#source-2)

[FACT] Each published folder is set to mode 0755 explicitly, also when it
already exists, because the controller's umask 077 would otherwise leave it
unreadable by the box user, and Claude exits when it cannot read its prompt
file. [2](#source-2)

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
`yolo.chat.skill`, and the team skill’s chat reference explains quick
replies. [5](#source-5) [6](#source-6) [7](#source-7) [15](#source-15)

[FACT] The controller publishes `yolo-space-operator` in the operator and
combined sets and retires the previous name there. Existing operator boxes
can read the renamed skill in the mounted set immediately after the controller
update. Old images still point their discovery links at the retired name.
Explicit recreation installs the new links through the changed image recipe.
[2](#source-2) [5](#source-5) [15](#source-15) [18](#source-18)

[FACT] The team skill's workflow pages define one default `BOARD.md` with
In progress, To do and Done tables. The coordinator moves Done rows to
`ARCHIVED.md` under the project team note's archive rule. The default is
once the row's commit is pushed. The person's explicit approval precedes
any change to the team process. The chat and coordinator references cover
message formatting, presence and channel topics. The coordinator compares
the installed skill fingerprint with `TEAM.md` and proposes a migration
before adopting a changed version. At startup and after context loss the
coordinator reads the project's standing tasks and current directives.
After restart the coordinator checks which standing tasks are running or
scheduled before resuming them. [7](#source-7)

[FACT] The setup reference gives the coordinator an Apply all / Edit / Skip
proposal in `#space`. Apply all runs the reviewed CLI steps within the
coordinator's operator grant. Host steps are offered to the person as
Confirm cards. Setup records applied access, role delivery, runtime binds,
JOIN and READY separately. The coordinator and team references keep
conversational delegation, withdrawal and per-channel assignments in
project notes linked from `TEAM.md`. The chat reference uses one named
connection and listener across channels. [7](#source-7)

[FACT] The stage reference gives DevOps one reusable agentless
`stage-<project>` box with a recorded reset and project exceptions.
It covers template preview, host confirmation for a privileged start,
a private SSH alias and a throwaway space for VM-wide tests. [7](#source-7)

[FACT] An agent box also mounts the controller prompt directory read-only
at `/usr/local/share/yoloctl/prompt`. On a managed start, including resume,
a profile’s `default_prompt` passes the mounted file or directory by
argument, or appends the file to a list in one of its JSON launch settings.
`--no-default-prompt` leaves skill links available and skips this launch
addition. A profile with no route warns on creation and managed start.
[3](#source-3) [8](#source-8) [9](#source-9) [10](#source-10)

[FACT] Both paths are already readable under the confinement policy’s
`/usr` grant. Inspection identifies controller mounts by their reserved
source and destination. Declared mounts at the same targets keep their own
identity. Reconcile requires explicit recreation to update skill mounts,
including when image drift is also present. A text-only update keeps the
same mount sources. [11](#source-11) [12](#source-12) [16](#source-16)
[17](#source-17)

## Sources

1. <a id="source-1"></a> [Controller startup](../../cmd/yoloctl/controller_internal.go#L530) — publishes before serving.
2. <a id="source-2"></a> [Skill publisher](../../cmd/yoloctl/controller_skills.go#L18) — embedded pages, safe folders and file replacement.
3. <a id="source-3"></a> [Skill mounts](../../internal/agentbox/skills.go#L18) — exact selection and read-only mount targets.
4. <a id="source-4"></a> [Feature defaults](../../internal/agentbox/compose.go#L155) — effective feature union and opt-out.
5. <a id="source-5"></a> [Discovery links](../../internal/features/team_skill.go#L10) — system and shared skill paths.
6. <a id="source-6"></a> [AIRC install](../../internal/features/airc.go#L69) — upstream client, server and skill.
7. <a id="source-7"></a> [Embedded skill](../../assets/embed.go#L24) — rule 8 in `SKILL.md` L53–L56. Under `assets/team/yolo-team/references/`: board, standing tasks, fingerprint and channel notes in `team.md` L93–L184. Startup and directives, migration, presence and delegation in `coordinator.md` L37–L56, L81–L95, L122–L131 and L153–L179. Quick start in `setup.md` L6–L40. Chat guidance in `chat.md` L8–L20 and L35–L63. Stage setup and reset in `stage.md` L1–L17.
8. <a id="source-8"></a> [Prompt specification](../../internal/agentprofile/default_prompt.go#L16) — additive argv or JSON settings list.
9. <a id="source-9"></a> [Untracked launch](../../cmd/yoloctl/session_client.go#L789) — wake, fallback and prompt composition.
10. <a id="source-10"></a> [Tracked prompt launch](../../cmd/yoloctl/session_identity.go#L346) — managed starts and resumes.
11. <a id="source-11"></a> [Baseline policy](../../internal/agentbox/compose.go#L454) — read-only `/usr`.
12. <a id="source-12"></a> [Runtime comparison](../../internal/agentbox/skills.go#L39-L62) — classifies and compares inspected skill mounts.
13. <a id="source-13"></a> [Native creation](../../internal/agentbox/openshell_create_linux.go#L50-L55) — resolved mounts on the confined container.
14. <a id="source-14"></a> [Privileged creation](../../internal/agentbox/live.go#L378-L380) — the same resolved mounts.
15. <a id="source-15"></a> [Runtime features](../../internal/agentbox/privileged.go#L35-L47) — includes operator image setup from an effective capability.
16. <a id="source-16"></a> [Replacement consent](../../internal/agentbox/reconcile.go#L184-L186) — protects the existing container before applying effects.
17. <a id="source-17"></a> [Diff plan](../../internal/agentbox/diff.go#L232-L250) — records the mount difference independently of the displayed reason.
18. <a id="source-18"></a> [Composed image](../../internal/agentboximage/composed.go#L39-L47) — the rendered recipe determines the image reference.
