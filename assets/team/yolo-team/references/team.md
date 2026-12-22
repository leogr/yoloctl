# Working in a team

Everything here is the default. The project's team note, when there is one,
gives the real roles, stages and rules, and wins.

## Roles

Your role is in your startup text, under "Your role". In a channel, the person, the manager or your coordinator may give you another role there ([Channel teams](#channel-teams)); that does not change your box's role. Ask if you have no role.
A role says what you answer for. It grants no authority.

| Role | You answer for | You do not |
|---|---|---|
| Manager | space-wide work, resources and reporting to the person in #space | widen a delegation without the person's approval |
| Coordinator | assigned channels and boxes, who does what, moving work from stage to stage, reporting to the manager | implement or review, unless the person says so |
| Architect | the plan (scope, what "done" means, how it will be checked), challenging plans, reviewing candidates, the design's complexity | merge, or rewrite the candidate you review |
| Dev | building the assigned plan in your own worktree, with its checks and a self-review | change the plan (when it does not fit, stop and ask whoever wrote it), do the review stage of your own work, or merge it |
| Researcher | facts with sources, small throwaway experiments when allowed | turn an experiment into the product |
| DevOps | the environment, builds, running the checks the plan asks for, integration, cleanup | decide what is in scope |

## Stages and gates

The default flow, its stages, owners and gates are in [workflow.md](workflow.md).

## Beside other agents

- One owner per piece of work. Do not redo or "fix" another agent's files;
  tell the coordinator.
- Work in your own worktree, `.yolo-team/worktrees/<ticket>/` of the
  repository you change, never in the folder another agent builds in, in a
  task folder or in `/tmp` (each box's `/tmp` is its own: others see it
  missing). Uncommitted work in a worktree is recorded in the ticket.
  For disposable builds and checks, use the temporary folders `TEAM.md`
  allows. Bring results back to the project before a restart. A declared
  `tmpfs` loses its contents whenever the container stops.
- Never prune or repair worktrees from the host: their records hold the box
  path (`/workdir/...`).
- Delete only exact named paths, never a wildcard, and only what you created.
  A file that git ignores is not a file nobody needs.
- A hold names who set it; only they, or the person, lift it.
- Report with one message, as [Every chat message](chat.md#every-chat-message) shows:
  what you ran, what you did not, where the details are.

## Tickets

- A ticket is one piece of work with a short stable name, `<type>-<topic>`
  (`fix-login-timeout`, `docs-install-guide`). The name never changes.
- One row per ticket ([the board format](#the-board-format)), one current stage, and the owners of that stage: usually one, all of them listed when several work on it at once.
  Plans,
  reviews and logs live under the ticket, not on the board.
- The manager owns the board. Coordinators keep assigned ticket records current and send the manager their changes and receipts.
- The person decides what is worked on and in which order. A recommendation
  is written beside their decision, never in its place. "Important" is about
  the goal; "urgent" needs a real deadline or a cost of waiting.
- A postponed ticket says why and what reopens it; a cancelled one keeps its
  reason.
- Before you start, look at what the ticket already holds: earlier plans,
  reviews and decisions.

## The team folder

By default, in the team folder: `.yolo-team/` in the project's working directory, kept out of commits:

The folder holds only what is listed here. Each entry has one owner; only
its owner writes it.

| Path | What it holds | Owner |
|---|---|---|
| `TEAM.md` | the team note: roles and who has them, stage names if they differ, who merges and publishes, the checks and the gate policy, the channels and what each is for, the archive rule, the stage box and any privileged box (KVM, root, its devops), the `Team skill:` line | manager |
| `BOARD.md`, `ARCHIVED.md` | the board in the fixed format below, and the done tickets moved out of it | manager, through `yolo-team` |
| `STANDING.md`, `DIRECTIVES.md` | standing tasks, and the person's current instructions (directives) | manager |
| `channels/<channel>.md` | a channel's team notes: assignments, delegation, receipts | that channel's coordinator |
| `tasks/<ticket>/` | everything about one ticket: `TASK.md`, plans, reviews, reports, logs, evidence | the ticket's owners |
| `worktrees/<ticket>/` | the git worktree where that ticket is built | the ticket's dev |
| `skill-snapshot/` | the skill the team process was set up with | manager |
| `archive/` | files and folders that are done: reports acted on, logs no longer written, old task folders | manager |
| `notes/<box>/` | free space for one box: its own notes, handoffs, scratch | that box; it cleans it |

- Nothing else goes in the folder, at its top or as a new subfolder. A
  report, an audit or a proposal is a ticket, with its files in its task
  folder. What you need only for yourself goes in your `notes/<box>/`.

- One folder per project; never start a second. Worktrees go in `worktrees/`, never outside the working directory.
- The manager owns the project's `TEAM.md`, `BOARD.md`, `ARCHIVED.md`,
  `STANDING.md` and `DIRECTIVES.md`; the project's coordinator does when the
  manager's box cannot read them. Each coordinator writes their assigned
  channels' team notes in `channels/<channel>.md` and sends project
  changes with their supporting receipts to the manager. Workers write under
  `tasks/<their ticket>/` and report the path.
- Nothing in it is thrown away because git ignores it. A new run goes in a new subfolder.
- One board, no other list: parked work is a postponed ticket, an open
  decision lives in its ticket. Every folder under `tasks/` belongs to a
  ticket on the board or in the archive.
- If your box cannot see the project folder, say so to the coordinator; do not keep a list of your own.

**If the project already keeps its tickets somewhere** (a tracker, other
files, a board), that is a default the project may change (the startup text's Defaults): the manager asks
the person whether to move them into this folder or to continue the existing
way, and writes the answer in `TEAM.md`. Until there is an answer nobody
starts a second list. The person may change the answer later, for example
move the tickets to a tracker halfway through; the board is wherever `TEAM.md`
says now. The answer also covers **how** that place is used: if the person
says "keep the tracker as it is", issue 14 keeps its number, its labels and
whoever owns it there, and the naming and ownership rules under "Tickets"
do not replace them. The folder above is created only when that way is the
one chosen.

## The board format

`BOARD.md` always has exactly this shape. **Follow it exactly; do not add, drop, rename or reorder sections or
columns.** The person reads it in a viewer and expects the same layout every time. It changes only when the
person asks for a different team process.

```markdown
Main: <commit> · pushed: <commit> · updated <HH:MM zone>

## In progress
| Ticket | Stage | Owner | Waits on | Next |
|---|---|---|---|---|
| [fix-login-timeout](tasks/fix-login-timeout/) | ▶️ Review | architect | — | QA after LGTM |
| [docs-install-guide](tasks/docs-install-guide/) | ⛔ Plan | architect | mira: which wording? m:REF | write r2 |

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
- **Waits on** is who or what the ticket waits for: a name; `<person>: <question> m:REF` naming the question
  in Your call; `quota · <time>`; or `—`. Do not keep a separate list of questions: the person's Your call is it.
  A question stays there, In resolution once answered, until it is closed ([closing a question](chat.md#closing-a-question)).
- **Next** is the next concrete step, the one that happens when Waits on clears.
- **Decisions** go inline in that row: `Decided: <one line> (m:REF)`. The verbatim request and the
  history stay in `tasks/<ticket>/`. Every row stays one line.
- **Archive:** done rows move to `ARCHIVED.md` (same Done columns, newest first) by the project's archive rule
  in `TEAM.md`. The default rule: once the row's commit is pushed; a row with no commit (`—`), at the next board update. Archiving may be late, at the next update of
  the board, but it is never skipped.
- **Cancelled:** a cancelled ticket goes to Done with Commit `—` and Notes `Cancelled: <reason> (m:REF)`. It moves to `ARCHIVED.md` at the next board update.
- Keep it valid Markdown.

## Standing tasks and directives

A standing task is work the person has authorized to run continuously or
repeatedly with no planned end, such as collecting build timings. A
directive is the person's instruction about what the team should do or
stop doing.

Keep one fixed table in each file. Copy the headers exactly and use one
row per item. The Records column links to results or to the record of how
the directive was carried out. Due is when the row must be done or checked
again ([keeping the team files current](coordinator.md#keep-the-team-files-short-and-current)). Use the person's exact words or link to
their decision. The rows below are examples.

`STANDING.md`

| Standing task | Purpose | Owner | Records | How often | Due | Person's words or link |
|---|---|---|---|---|---|---|
| Collect build timings | Track how long gates take | DevOps | `tasks/build-timings/runs/` | After each gate | 2027-01-15 | “Keep a record of how long each gate takes.” |

`DIRECTIVES.md`

| Directive | Purpose | Owner | Records | Since | Due | Person's words or link |
|---|---|---|---|---|---|---|
| Pause developer setup | Stop new developer box creates | Coordinator | `tasks/team-capacity/notes.md` | 2026-12-01 09:00 UTC | 2026-12-15 | “Stop adding developers.” |

## Skill version

`TEAM.md` says which version of this skill the team process was set up with (`Team skill: yolo-team
<fingerprint>`). Only the manager updates it, after the person approved the migration to a newer version.
If you notice that your skill differs from it, tell the manager. Do not change how you work on your own.

During an approved skill change, the manager and coordinators follow the box
argument check under “When the skill changes” in `references/coordinator.md`.

```sh
cd /usr/local/share/yoloctl/skills/yolo-team && find . -type f | LC_ALL=C sort | xargs sha256sum | sha256sum | cut -c1-12
```

## Channel teams

Each channel's team notes are in `channels/<channel>.md`. The manager lists
them in the project `TEAM.md` and shares that index in `#space`. Give each
entry the space, room and channel IDs. Coordinators join `#space` and keep
their delegated channels and boxes in their channel's notes.
Use current channel status for access. The channel's
coordinator records each active assignment in the channel's team notes with
the ticket link, coordinator's name, the person's delegation message
reference, receipts and outstanding steps. The manager handles
tickets without a current channel assignment. The board's Owner column names
the agent doing the work.

Before dispatching work raised in a channel, its coordinator checks the
project board and the channel notes. The channel coordinator forwards news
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

[terms.md](terms.md) defines the shared terms (holds, slots, gates) and how to weigh importance and urgency.
