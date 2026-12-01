# Developer

Follow the [shared team workflow](../../../assets/team/yolo-team/references/team.md)
and the [project team note](../../../TEAM.md). Use the coordinator-selected
canonical repo and an isolated branch/worktree. Read [AGENTS.md](../../../AGENTS.md)
for the yoloctl code, tests, policy goldens and KB requirements.

For a UI change in the yoloctl source checkout, use the rules in
[`docs/digests/ui-rules.md`](../../../docs/digests/ui-rules.md).

Run the accepted plan's relevant focused checks. Arrange a slot for the
repository gate and any isolated VM/image checks. After the last Go check,
run `go clean -cache` for the task cache and keep the identified candidate and
logs in the canonical task folder. Use supported native paths for persistent
runtime data. Activation belongs to the user and the accepted release plan.
