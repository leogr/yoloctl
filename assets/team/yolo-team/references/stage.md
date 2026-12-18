# Stage environments

The person or coordinator can ask DevOps for a stage environment to build, test or demonstrate a named candidate: the project's stage box by default, or one of the environments in the table below, inside or outside the space. The request names the team or channel, the job, the access it needs and the handback condition. DevOps prepares the environment, runs the job and reports readiness and results.

**Use one reusable `stage-<project>` box by default.** For example, `stage-yoloctl`. Create it once as an ordinary agentless box (`agent: none`, `account: none`) and reuse it across the project's channels. Keep its identity, allowed access and reset steps in `TEAM.md`. In the requesting channel, link the run to its ticket, candidate and evidence. If two jobs need the same environment, the coordinator assigns a named slot.

Record any privileged box, whether it has KVM and root, and its devops in `TEAM.md` ([the team folder](team.md#the-team-folder)).

For initial setup, use the project's approved template when it has one. Preview the actual box with `box create NAME --template REF --manifest-only --preview --json`. Review the image, workdir, network, grants and privileged mode. Apply the same inputs with `--expect-preview DIGEST` in place of `--preview --json`, then start it separately. DevOps uses the approved stage box for later runs. Check which runtime and candidate are actually ready before reporting the result.

| When the stage box is not enough | How to run it |
|---|---|
| Devices, a container engine or kernel access needs a privileged box | Show the person the proposed grants and present the exact start as a ⚠ Confirm card. A privileged box has root inside the space VM, with access to peer boxes, native state and writable host grants. |
| A remote host or lab device is needed | Use the owner's private SSH alias configured on the approved executor. Verify the host key and use the credential scoped to that job. Keep keys, tokens and private SSH configuration out of chat, team notes, templates and shared logs. Return a borrowed target to its owner. |
| The test changes the VM itself, upgrades it or checks restore | Use an explicitly agreed throwaway space with its own data disk. Record the exact space and teardown before the run. |

At handback, save the requested evidence, stop the run's workload, remove its approved temporary files, services and volumes, and restore the baseline recorded in `TEAM.md`. Keep the shared box for the next run. Check whether it is ready to reuse and report anything still pending. If an operation's reply was lost, inspect the exact resource before running another mutation.

If the project needs a per-run box, a disposable environment or another arrangement, record the exception and its cleanup in `TEAM.md`.
