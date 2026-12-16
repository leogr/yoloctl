# Working in a team

Everything here is the default. The project's team note, when there is one,
gives the real roles, stages and rules, and wins.

## Roles

Take the role assigned by the person, the manager or your delegated coordinator. Ask if you have no assignment.
A role says what you answer for. It grants no authority.

| Role | You answer for | You do not |
|---|---|---|
| Manager | space-wide work, resources and reporting to the person in #space ([manager role](../roles/manager/ROLE.md)) | widen a delegation without the person's approval |
| Coordinator | assigned channels and boxes, who does what, moving work from stage to stage, reporting to the manager ([coordinator role](../roles/coordinator/ROLE.md)) | implement or review, unless the person says so |
| Architect | the plan (scope, what "done" means, how it will be checked), challenging plans, reviewing candidates | merge, or rewrite the candidate you review |
| Dev | building the assigned plan in your own branch or copy, with its checks | change the plan (when it doesn't fit, stop and ask its architect), review, merge your own work |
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
- Report with one message, as [Every chat message](../SKILL.md#every-chat-message) shows:
  what you ran, what you did not, where the details are.

## Tickets

- A ticket is one piece of work with a short stable name, `<type>-<topic>`
  (`fix-login-timeout`, `docs-install-guide`). The name never changes.
- One row per ticket ([the board format](#the-board-format)), one current stage, and the owners of that stage: usually one, all of them listed when several work on it at once.
  Plans,
  reviews and logs live under the ticket, not in the list.
- The manager owns the list. Coordinators keep assigned ticket records current and send the manager their changes and receipts.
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
  TEAM.md        the team note: roles, stages, who merges, the checks, the channels, the archive rule
  BOARD.md       every open and recently done ticket, in the fixed format below
  ARCHIVED.md    done tickets moved out of BOARD.md by the archive rule
  STANDING.md    standing tasks and where their results are recorded
  DIRECTIVES.md  the person's current instructions for the team
  tasks/<ticket>/   plans, reviews, logs and evidence of that ticket
```

- One folder per project. From a branch copy or a worktree, use that one; never start a second.
- The manager owns the project's `TEAM.md`, `BOARD.md`, `ARCHIVED.md`,
  `STANDING.md` and `DIRECTIVES.md`. Each coordinator writes their assigned
  channels' team notes at the paths linked from `TEAM.md` and sends project
  changes with their supporting receipts to the manager. Workers write under
  `tasks/<their ticket>/` and report the path.
- Nothing in it is thrown away because git ignores it. A new run goes in a new subfolder.
- If your box cannot see the project folder, say so to the coordinator; do not keep a list of your own.

**If the project already keeps its tickets somewhere** (a tracker, other
files, a board), that is a case for rule 7 of the skill: the manager asks
the person whether to move them into this folder or to continue the existing
way, and writes the answer in `TEAM.md`. Until there is an answer nobody
starts a second list. The person may change the answer later, for example
move the tickets to a tracker halfway through; the list is wherever `TEAM.md`
says now. The answer also covers **how** that place is used: if the person
says "keep the tracker as it is", issue 14 keeps its number, its labels and
whoever owns it there, and the naming and ownership rules under "Tickets"
do not replace them. The folder above is created only when that way is the
one chosen.

## Project environment

In the project's environment definition, record any privileged box, whether it has KVM and root, and the DevOps responsible for it.

## The board format

`BOARD.md` always has exactly this shape. **Follow it exactly; do not add, drop, rename or reorder sections or
columns.** The person reads it in a viewer and expects the same layout every time. It changes only when the
person asks for a different team process (rule 8 of the skill).

```markdown
Main: <commit> · pushed: <commit> · updated <HH:MM zone>

## In progress
| Ticket | Stage | Owner | Waits on | Next |
|---|---|---|---|---|
| [fix-login-timeout](tasks/fix-login-timeout/) | ▶️ Review | dev | architect | merge after the verdict |
| [docs-install-guide](tasks/docs-install-guide/) | ⛔ Plan | architect | mira: [which wording?](m:REF) | write r2 |

## To do
| Ticket | Stage | Why / reopens when |
|---|---|---|
| [qa-login-mac](tasks/qa-login-mac/) | ⏸ QA | after the Mac is available |

## Done
| Ticket | Commit | Date | Notes |
|---|---|---|---|
| [fix-crash-on-empty](tasks/fix-crash-on-empty/) | 4f2a9c1 | 2026-11-30 | not pushed yet |
```

- **One ticket, one row, one table.** A ticket is never in two rows. Moving it means removing its row from one
  section and adding it to another.
- **Stage** is the state icon then the stage name: ⚪ unstarted, ▶️ active, ⛔ blocked, ⏸ postponed,
  ✅ completed ([terms](terms.md)). Stage names are the project's (default Plan, Build, Review, QA, Merge).
- **Waits on** is who or what the ticket waits for: a name; `<person>: [question](m:REF)` linking the question
  in Your call; `quota · <time>`; or `—`. Do not keep a separate list of questions: the person's Your call is it.
  A question stays there, In resolution once answered, until it is closed ([closing a question](../SKILL.md#closing-a-question)).
- **Next** is the next concrete step, the one that happens when Waits on clears.
- **Decisions** go inline in that row: `Decided: <one line> ([m:REF](m:REF))`. The verbatim request and the
  history stay in `tasks/<ticket>/`. Every row stays one line.
- **Archive:** done rows move to `ARCHIVED.md` (same Done columns, newest first) by the project's archive rule
  in `TEAM.md`. The default rule: once the row's commit is pushed. Archiving may be late, at the next update of
  the board, but it is never skipped.
- **Cancelled:** a cancelled ticket goes to Done with Commit `—` and Notes `Cancelled: <reason> ([m:REF](m:REF))`. It moves to `ARCHIVED.md` at the next board update.
- Keep it valid Markdown.

## Standing tasks and directives

A standing task is work the person has authorized to run continuously or
repeatedly with no planned end, such as collecting build timings. A
directive is the person's instruction about what the team should do or
stop doing.

Keep one fixed table in each file. Copy the headers exactly and use one
row per item. The Records column links to results or to the record of how
the directive was carried out. Use the person's exact words or link to
their decision. The rows below are examples.

`STANDING.md`

| Standing task | Purpose | Owner | Records | How often | Person's words or link |
|---|---|---|---|---|---|
| Collect build timings | Track how long gates take | DevOps | `tasks/build-timings/runs/` | After each gate | “Keep a record of how long each gate takes.” |

`DIRECTIVES.md`

| Directive | Purpose | Owner | Records | Since | Person's words or link |
|---|---|---|---|---|---|
| Pause developer setup | Stop new developer box creates | Coordinator | `tasks/team-capacity/notes.md` | 2026-12-01 09:00 UTC | “Stop adding developers.” |

## Skill version

`TEAM.md` says which version of this skill the team process was set up with (`Team skill: yolo-team
<fingerprint>`). Only the manager updates it, after the person approved the migration to a newer version.
If you notice that your skill differs from it, tell the manager. Do not change how you work on your own.

```sh
cd /usr/local/share/yoloctl/skills/yolo-team && find . -type f | LC_ALL=C sort | xargs sha256sum | sha256sum | cut -c1-12
```

## Channel teams

The manager links channel notes from the project `TEAM.md` and
shares that index in `#space`. Give each entry the space, room and channel
IDs and a note path in the authorized project folder. Coordinators join
`#space` and keep their delegated channels and boxes in the team notes.
Use current channel status for access. The channel's
coordinator records each active assignment in the channel's team notes with
the ticket link, coordinator's name, the person's delegation message
reference, receipts and outstanding steps. The manager handles
tickets without a current channel assignment. The board's Owner column names
the agent doing the work.

Before dispatching work raised in a channel, its coordinator checks the
project board and linked channel notes. The channel coordinator forwards news
of an existing ticket to its coordinator and routes new work according to the
recorded delegation. The manager resolves unclear or overlapping
scope before dispatch.

Workers report results and questions to their ticket's coordinator. If a newer
receipt changes the stage, that coordinator sends it to the manager.
Quote the board row for status once it reflects the receipt. Only the ticket's
coordinator sends a reminder, after checking the row and latest receipt to see
whether action is still due.

When transferring a ticket within the receiving channel's delegation, the
sending coordinator gives the receiving coordinator the ticket link, latest
receipt and next action. The sending coordinator remains responsible until the
receiving coordinator accepts in chat. Each records that acceptance in their
own notes. The sender ends the old assignment, the receiver records the new
one, and the manager updates the existing board row. When the
manager is one of the parties, the board row serves as the project-side
record.

A box in two channels can have a different role in each.

Removing a box from a restricted channel ends its access there. Every room
account can read open channels. Destroying a
box affects its other teams too. Archive keeps the channel's retained
conversation. Review the exact intended readers before restore. Purge is a
separate permanent action. After independent import, open the destination
room, verify its current access and eligible operators, relink the notes to the new
identities and confirm any continuation of delegated work in conversation.

## With no team

A single agent working with one person needs none of this page: do the task
and report the result.

The [shared terms and priority guide](terms.md) defines acceptance, holds and slots.
