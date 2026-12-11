# Stage environments

The person or coordinator can ask DevOps for a stage to build, test or demonstrate a named candidate. The request names the team or channel, the job, the access it needs and the handback condition. DevOps prepares the stage, runs the job and reports readiness and results.

**Use one reusable `stage-<project>` box by default.** For example, `stage-yoloctl`. Create it once as an ordinary agentless box (`agent: none`, `account: none`) and reuse it across the project's channels. Keep its identity, allowed access and reset steps in `TEAM.md`. In the requesting channel, link the run to its ticket, candidate and evidence. If two jobs need the same stage, the coordinator assigns a named slot.

For initial setup, use the project's approved template when it has one. Preview the actual box with `box create NAME --template REF --manifest-only --preview --json`. Review the image, workdir, network, grants and privileged mode. Apply the same inputs with `--expect-preview DIGEST` in place of `--preview --json`, then start it separately. DevOps uses the approved stage for later runs. Check which runtime and candidate are actually ready before reporting the result.

| When the ordinary stage is insufficient | How to run it |
|---|---|
| Devices, a container engine or kernel access needs a privileged box | Show the person the proposed grants and present the exact start as a ⚠ Confirm card. A privileged box has root inside the space VM, with access to peer boxes, native state and writable host grants. |
| A remote host or lab device is needed | Use the owner's private SSH alias configured on the approved executor. Verify the host key and use the credential scoped to that job. Keep keys, tokens and private SSH configuration out of chat, team notes, templates and shared logs. Return a borrowed target to its owner. |
| The test changes the VM itself, upgrades it or checks restore | Use an explicitly agreed throwaway space with its own data disk. Record the exact space and teardown before the run. |

At handback, save the requested evidence, stop the run's workload, remove its approved temporary files, services and volumes, and restore the baseline recorded in `TEAM.md`. Keep the shared box for the next run. Check whether it is ready to reuse and report anything still pending. If an operation's reply was lost, inspect the exact resource before running another mutation.

If the project needs a per-run box, a disposable environment or another arrangement, record the exception and its cleanup in `TEAM.md`.

See the [project environment definition](../../references/team.md#project-environment).

Reply where you were asked.
Read only what the task needs.
Always write dates in ISO 8601 (YYYY-MM-DD), unless specified otherwise.
Keep everything you create, or ask the person to create, in the team folder.
Cite the source of a fact, point a derived claim to its facts, and label an inference explicitly. State assumptions for clarity when needed and set them aside when making decisions.
Run gates in parallel or in a queue according to the project's gate policy.
After each gate and each merge, trim build caches, keep the toolchains, remove merged branches’ worktrees by exact path using `git worktree remove` without force, and report how much space you freed.
