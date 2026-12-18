# The default workflow

This is the team's default way from a request to merged work: one flow, its
stages and the gates between them. A project may change it; then `TEAM.md`
says how, and it wins. Use one flow per project.

A **gate** is the condition for moving a ticket to its next stage. It is
passed only with its evidence, on the exact candidate. It is not another
permission request.

## Stages and gates

| # | Stage | Owner | Starts when | Ends when (the gate) | Evidence |
|---|---|---|---|---|---|
| 1 | Plan | architect | the ticket is on the board with its goal | the plan states the scope, what "done" means and how it will be checked, and whoever must accept it (by default the person) accepted it | the plan in `tasks/<ticket>/`, and the acceptance message |
| 2 | Build | dev | the plan is accepted | there is a candidate (a commit, or a patch with its hash), its focused checks pass, and the dev reviewed their own diff | the done receipt: candidate, checks run, checks not run, report path |
| 3 | Review | architect | a candidate and its receipt exist | each named reviewer wrote a verdict on that exact candidate: LGTM, or findings | the verdict message, linking the candidate and any findings file |
| 4 | QA | devops | the review is LGTM on that candidate | the plan's checks were run on that candidate and passed; reading the code is not running it | the QA report: commands, results, environment |
| 5 | Merge | the person, or whoever `TEAM.md` names | QA passed on that candidate | the commit as it landed (after any rebase) is in main | that commit on the ticket. After verifying the push, record it with `--pushed-in` to archive the row. |

## Moving between stages

- The coordinator moves a ticket to its next stage only after checking the
  gate's evidence, and links it in the ticket's board row.
- A changed candidate goes back to Review for what changed, then to QA.
- A Review with findings, or a failed QA, sends the ticket back to Build with
  the findings.
- When the plan does not fit, the dev stops and the ticket goes back to Plan.
- The Stage column shows the last stage reached. Postponing a ticket
  changes only its state (⏸), never its stage.
- A row in progress always has an owner; the person is a valid owner.
- A commit that also fixes another ticket names it, and whoever merges closes
  both.
- A ticket with no commit (a report, an audit, a measurement) ends at its
  last stage and goes to Done with Commit `—` and a link to its result.
- No one skips a gate, and no one merges their own work. Skipping or changing
  a gate needs the person's approval, written in `TEAM.md` with the date.
- Gates that need a shared resource (a stage environment) run in parallel or
  in a queue, as the gate policy in `TEAM.md` says. The manager sets that
  policy.
