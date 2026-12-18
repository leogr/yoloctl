# Box skills and startup instructions

Verification: `df91933d70c1c43e769e7f112271a3415307ebf3` and accompanying changes.

[FACT] A real agent gets solo mode unless its box or profile names
`yolo.team`. Team mode includes `yolo.chat.skill` once, even when both
features are explicit. Chat alone leaves the mode solo. An agentless
box has no startup prompt. It can still select the tools and team
pages. [1](#source-1) [2](#source-2)

[FACT] The controller writes five sets under
`/opt/yoloctl/box-skills/sets` at startup. Existing binds to the old
directories keep those files. Each selected set is bound read-only at
`/usr/local/share/yoloctl/skills`. An agentless box without either
selection has no skill bind. [2](#source-2) [3](#source-3) [4](#source-4)

| Set | Pages |
|---|---|
| `box` | `yolo-box` |
| `box-team` | `yolo-box` and `yolo-team` |
| `box-operator` | `yolo-box` and `yolo-space-operator` |
| `box-team-operator` | all three |
| `operator` | `yolo-space-operator` for an agentless box with only the operator grant |

[FACT] The operator pages follow the operator grant. Team mode installs
discovery links and the `yolo-team` board tool. AIRC supplies its own
skill. The team pages include chat, roles, project workflow and the
[template catalog](box-templates-roles.md). [4](#source-4) [5](#source-5)
[6](#source-6) [7](#source-7)

[FACT] At creation the installer freezes the mode template, six roles
and applicable hook under `prompt-text/BOX` beside `installed.json`.
It renders the selected role once. Only the public prompt directory
is mounted at `/usr/local/share/yoloctl/prompt`, read-only. The first
line of `BOX/AGENTS.md` gives the mode and version, also recorded in
`yoloctl.prompt_text=MODE:VERSION`. The version is the first 12 hex
digits of SHA-256 over the mode template and then the six role files in
name order, separated by a single zero byte. Custom role contents and
published bytes have their own digests. [8](#source-8) [9](#source-9)
[10](#source-10)

[FACT] A fresh or resumed session checks the installed mode, binds,
record identity, frozen inputs, hook and published text digest.
The controller can fill an empty declaration ID. It uses the installed
role, warns about a pending selection and updates the hook and reminder
selector without rendering the text. Only a team manager or coordinator
gets a selector. Controller startup refreshes its offered prompt version
while preserving the installed one. A legacy container supplies no new
prompt. A version difference alone causes no drift. A changed skill bind
requires recreation. [2](#source-2) [11](#source-11) [12](#source-12)
[13](#source-13) [14](#source-14)

[FACT] Profiles deliver via `default_prompt` arguments, an environment
variable or a JSON list. Claude uses the append file with snapshots
off. OpenCode uses its instructions list and agy the prompt directory.
The Codex adapter delivers via [managed requirements](box-data-mounts.md)
and Pi via its extension even in solo mode. Both reject a second route.
A copied profile without an adapter can still use `YOLOCTL_PROMPT_FILE`
through the SessionStart hook. [12](#source-12) [15](#source-15)
[16](#source-16) [17](#source-17) [18](#source-18)

## Sources

1. <a id="source-1"></a> [Effective features](../../internal/agentbox/compose.go#L171-L211) — `effectiveFeaturesWithProfile`.
2. <a id="source-2"></a> [Mounts](../../internal/agentbox/skills.go#L14-L77) — `Mode`, `boxSkillMounts` and `skillMountsChanged`.
3. <a id="source-3"></a> [Set names](../../internal/boxskills/paths.go#L5-L39) — `Set`.
4. <a id="source-4"></a> [Publication](../../cmd/yoloctl/controller_skills.go#L19-L81) — `publishBoxSkills`.
5. <a id="source-5"></a> [Image links](../../internal/features/team_skill.go#L11-L28) — `teamSkillInstallDockerfile`.
6. <a id="source-6"></a> [AIRC install](../../internal/features/airc.go#L72).
7. <a id="source-7"></a> [Embedded texts](../../assets/embed.go#L15-L24) — `BoxTeamSkill`.
8. <a id="source-8"></a> [Private installation](../../internal/agentbox/prompt_text_create.go#L36-L121) — `installPromptText`.
9. <a id="source-9"></a> [Version and rendering](../../internal/agentbox/prompt_text_render.go#L28-L108) — `version` and `renderPrompt`.
10. <a id="source-10"></a> [Record](../../internal/agentbox/prompt_text.go#L47-L77) — `PromptRecord`.
11. <a id="source-11"></a> [Installation checks](../../internal/agentbox/prompt_text.go#L179-L318) — `loadObservedPromptText` and `verifyPromptText`.
12. <a id="source-12"></a> [Launch](../../cmd/yoloctl/box_prompt.go#L21-L59) — `prepareSessionPrompt`.
13. <a id="source-13"></a> [Reminder](../../internal/agentbox/prompt_text.go#L331-L400) — `prepareLaunch` and `RefreshPromptSelectors`.
14. <a id="source-14"></a> [Runtime comparison](../../internal/agentbox/diff.go#L229-L263) — `diff`.
15. <a id="source-15"></a> [Profile routes](../../internal/agentprofile/default_prompt.go#L16-L82) — `WithDefaultPrompt`.
16. <a id="source-16"></a> [Route selection](../../cmd/yoloctl/agent_prompt.go#L21-L44) — `sessionPromptProfile`.
17. <a id="source-17"></a> [Exclusive delivery](../../internal/agentprofile/profile.go#L580-L592) — `Validate`.
18. <a id="source-18"></a> [SessionStart](../../helpers/agent-observe/src/prompt.rs#L10-L52) — `hook`.
