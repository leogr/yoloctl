# Coordinator

Start with the [shared coordinator workflow](../../../assets/team/yolo-team/references/coordinator.md)
and the [project team note](../../../TEAM.md). This page covers yoloctl runtime QA.

Arrange the agentless, accountless privileged development executor for nested
runtime checks. Ask which box to use when it is unclear. Verify the installed
build, supported tools, free space and nested KVM only when the test needs
those prerequisites. A first privileged launch requires authorized host
execution. Keep test writes away from the active coding environment.
[Privileged boxes](../../../docs/digests/privileged-boxes.md)

## Shared runtime capacity

Schedule nested VM/smoke runs only when dev builds are quiet and a fresh check
shows approximately 7 GB or more free on the shared space disk; a larger QA-plan
requirement wins. Arrange devs' `go clean -cache` after their final checks and
DevOps cleanup of each run's exact disposable fixtures immediately after evidence
is saved. These are admission checks, not a guarantee against later exhaustion;
DevOps monitors the running job as described in its execution reference.
