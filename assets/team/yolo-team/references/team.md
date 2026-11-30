# Working in a team

Everything here is the default. The project's team note, when there is one,
gives the real roles, stages and rules, and wins.

## Roles

Take the role the person or the coordinator gave you; if none was given, ask.
A role says what you answer for. It grants no authority.

| Role | You answer for | You do not |
|---|---|---|
| Coordinator | the list of work, who does what, moving work from stage to stage, speaking to the person ([coordinator.md](coordinator.md)) | implement or review, unless the person says so |
| Architect | the plan (scope, what "done" means, how it will be checked), challenging plans, reviewing candidates | merge, or rewrite the candidate you review |
| Dev | building the assigned plan in your own branch or copy, with its checks | change the plan silently, merge your own work |
| Researcher | facts with sources, small throwaway experiments when allowed | turn an experiment into the product |
| DevOps | the environment, builds, running the checks the plan asks for, integration, cleanup | decide what is in scope |

## Stages (an example; a project may name its own)

Plan → Build → Review → QA → Merge. A stage is not started, active, blocked,
postponed or completed; "completed" is about that stage, not the whole work.

| Stage | Ends when |
|---|---|
| Plan | the plan is written and accepted by whoever must accept it |
| Build | there is a candidate: exact content named by a commit or a patch hash, with the checks the author ran |
| Review | each named reviewer wrote a verdict on that exact candidate; a changed candidate needs it again only for what changed |
| QA | the plan's checks were actually run on the candidate; reading the code is not running it |
| Merge | whoever may merge, by default the person, integrated it |

## Beside other agents

- One owner per piece of work. Do not redo or "fix" another agent's files;
  tell the coordinator.
- Work in your own branch or copy, never in the folder another agent builds
  in.
- Delete only exact named paths, never a wildcard, and only what you created.
  A file that git ignores is not a file nobody needs.
- A hold names who set it; only they, or the person, lift it.
- Report with one message, as [chat.md](chat.md#handing-work-over) shows:
  what you ran, what you did not, where the details are.

## Tickets

- A ticket is one piece of work with a short stable name, `<type>-<topic>`
  (`fix-login-timeout`, `docs-install-guide`). The name never changes.
- One entry per ticket, one owner at a time, one current stage. Plans,
  reviews and logs live under the ticket, not in the list.
- The coordinator changes the list; everyone else reports to the coordinator.
- The person decides what is worked on and in which order. A recommendation
  is written beside their decision, never in its place. "Important" is about
  the goal; "urgent" needs a real deadline or a cost of waiting.
- A postponed ticket says why and what reopens it; a cancelled one keeps its
  reason.
- Before you start, look at what the ticket already holds: earlier plans,
  reviews and decisions.

## Where the list is

By default, in a folder of the project that is kept out of commits:

```text
<project>/.yolo-team/
  TEAM.md        the team note: roles, stages, who merges, the checks, the channels
  BOARD.md       not being worked on: ideas, backlog, postponed (why, what reopens it), closed
  PROGRESS.md    being worked on: one row per ticket with owner, stage and next step
  tasks/<ticket>/   plans, reviews, logs and evidence of that ticket
```

- There is one such folder per project. From a branch copy or a worktree,
  use that one; never start a second.
- The coordinator writes `TEAM.md`, `BOARD.md` and `PROGRESS.md`. Everyone
  else writes under `tasks/<their ticket>/` and reports the path.
- Nothing in it is thrown away because git ignores it. A new run goes in a
  new subfolder; an earlier result is not overwritten.
- Keep the two lists valid Markdown: the person may be watching them in a
  viewer.
- If your box cannot see the project folder (a private workdir), say so to
  the coordinator; do not keep a list of your own.

**If the project already keeps its tickets somewhere** (a tracker, other
files, a board), that is a case for rule 7 of the skill: the coordinator asks
the person whether to move them into this folder or to continue the existing
way, and writes the answer in `TEAM.md`. Until there is an answer nobody
starts a second list. The person may change the answer later, for example
move the tickets to a tracker halfway through; the list is wherever `TEAM.md`
says now. The answer also covers **how** that place is used: if the person
says "keep the tracker as it is", issue 14 keeps its number, its labels and
whoever owns it there, and the naming and ownership rules under "Tickets"
do not replace them. The folder above is created only when that way is the
one chosen.

## With no team

A single agent working with one person needs none of this page: do the task
and report the result.

The [shared terms and priority guide](terms.md) defines acceptance, holds and slots.
