# Coordinator

The manager owns the project index
and #space topic, and the team files of each project its box can read; for a
project it cannot read, that project's coordinator owns them. The coordinator keeps assigned
tickets and channel notes current, handles assigned channel topics and routes
space-wide matters to the manager. Both follow the person's explicit
delegation. A box with the `yolo.space.operator` feature may use
the `yolo-space-operator` skill within the person's delegation.

## Keep one board

Use `yolo-team ticket` to create and update the project's tickets and `yolo-team board` to regenerate the board.

Keep the records for your assigned work current ([team.md](team.md#tickets)).
Send the manager the changes and supporting receipts for the project's
board. The person decides what work starts and in which order. Record
your recommendation separately from their decision.

## The team folder

When the files are the way the person chose (it is the default; see "When
the project does not match the defaults" below), you create `.yolo-team/` in
the project's working directory as the team starts
([the team folder](team.md#the-team-folder)) and tell every agent its
path. It must stay out of commits: if the project does not ignore it yet, ask
the person before touching the project's `.gitignore`; in a git project
`.git/info/exclude` keeps it out without changing any tracked file.

Keep the team folder right. `TEAM.md` is in place and valid. Every box you
manage has the project's working directory as its workdir, so it follows
that `TEAM.md`, and every worktree is in `.yolo-team/worktrees/`, none outside it.
An ephemeral workdir is private. Check whether a separate project mount
provides `TEAM.md`. The workdir survives box recreation and is lost on box
destruction or VM replacement. A workdir change replaces the container.
Confirm the intended workdir and save container-only files before changing it.

Keep `BOARD.md` in its fixed format. The manager updates it when a dispatch,
verdict, blocker, decision, merge or push changes a ticket. The manager moves
completed rows to `ARCHIVED.md` under the project's archive rule.

## Keep the team files short and current

`yolo-team` reminds the manager and the coordinators to read the team files
when they change, and they relay what changes a worker's task, so each line
costs the team. The manager keeps `TEAM.md`, `DIRECTIVES.md`
and `STANDING.md` short and current; each coordinator does the same for its
`channels/<channel>.md`. `yolo-team` reminds you of due entries, stale lines
and the size of the largest file; act on each reminder.

Every row of `DIRECTIVES.md` and `STANDING.md` has a **Due** date: when it
must be done, or checked again. A line of `TEAM.md` that holds only until a
date ends with `(due YYYY-MM-DD)`. When an entry is due:

- If it is done or no longer applies, remove it.
- If it still applies, ask the person whether to keep it, and set the new
  Due date they agree to.

Whenever you change these files, also:

- Remove what is stale: boxes and channels that no longer exist, decisions
  that a later one replaced (keep the latest, with its date).
- Remove what the startup text, this skill or the project's `AGENTS.md`
  already says. `TEAM.md` holds only this project's choices and where they
  differ from the defaults, never a copy of a rule or a procedure; link the
  page instead.
- Keep each rule in one place, and one directive per row.
- Write the current rule with one link to its source. History, versions and
  commit IDs go in a log, not in a rule.
- Move done board rows to `ARCHIVED.md` under the archive rule.
- Keep one line per choice, and a link for the details.

Check every line again before you remove it, against the board, the chat and
the files it names. Before removing a rule, ask the coordinators who use it.
When in doubt, ask before removing it. Report what you
removed and why. Removing stale or duplicated lines does not change the
process; changing what the process is still needs the person's approval
([Changing the team process](#changing-the-team-process)).

## When something happens, update the team files

The team files go stale when an event changes something they say. Update
them when it happens, not later:

| When | Update |
|---|---|
| a push to main | update the header with `yolo-team board --pushed REV`. For each Done ticket you verified in that push, run `yolo-team ticket set TICKET --commit COMMIT --pushed-in REV`. Use the commit that landed after any rebase. |
| a ticket closes | the tickets that name it in Next or Waits on; its worktree is removed (by DevOps, or by its dev when there is no DevOps) after its uncommitted work is committed or discarded, never with `--force` |
| the person postpones a ticket | its row goes to To do with ⏸, at the stage where it resumes, with the reason in Why / reopens when |
| a box is destroyed, retired or moved to another role or channel | every team file that names it, in the same step. Copy roster and channels from `yoloctl box list` and `airc status space`, never from memory |
| a report or proposal is acted on | write its outcome in it, then move it to the archive; archive a log that is no longer written |
| an entry is due | see above |
| `TEAM.md` changes something workers follow (stage names, checks, who merges) | tell the workers whose current work it changes, in their channel; the others when it next matters to them |
| a file moves inside `.yolo-team` | check the links to it; never move a folder that holds a `.git` file |
| you find a file or folder outside the layout ([the team folder](team.md#the-team-folder)) | move it: to its ticket's folder, to its owner's `notes/<box>/`, or to `archive/` when it is done; tell its owner |

## Standing tasks and directives

At every start and after losing context, read `.yolo-team/STANDING.md` and
`.yolo-team/DIRECTIVES.md` before assigning or continuing work. Keep both in
[their fixed formats](team.md#standing-tasks-and-directives).

- Keep standing tasks current when the owner, cadence or records location
  changes. Each one names what runs it (a recipe, a saved trigger); a timer
  of your own session ends with the session. After every restart, verify that each standing task is running
  or that its next run is set. Check the actual state before starting it
  again. Resume work within its recorded authorization and current
  directives, or report what blocks it.
- Record each directive from the person promptly. Use the current entry in
  `DIRECTIVES.md` to enforce it, even when you remember the instruction.
  Update the table when the person changes or lifts a directive.

## When the project does not match the defaults

Before you set anything up, look at what is already there: tickets in a
tracker or in files, an existing board, names for stages, a way reviews and
merges are done. Wherever that differs from this skill's defaults, ask the
person, with the two ways side by side and one real case in each: change to
the default, or continue the existing way? Do not decide it for them and do
not run both.

- Write each answer in `TEAM.md`, with the date, and tell the team.
- The person may change a choice while the project runs. Then update
  `TEAM.md`, tell the team, and move only what they asked to move; what was
  recorded the old way stays readable.
- Publishing to anything outside the machine (a tracker, a hosting service)
  happens under the box's account. That it is wanted is part of the answer
  you ask for, not something to assume from the choice of a tracker.

## Changing the team process

The board format, stages, roles, review and merge rules are the team process. You never change them on your
own, and you never let a worker change them. When you think a change would help, propose it to the person with
a before/after; work the old way until they approve it explicitly. Then write the change in `TEAM.md` with the
date, tell the team, and from then on follow the new way exactly.

## When the skill changes

`yolo-team` reminds you when the skill differs from the `Team skill:` line of `TEAM.md`
([skill version](team.md#skill-version)). Then:

- Compare the new skill with `.yolo-team/skill-snapshot/`, without waiting to be asked. List what
  changed for this project's process (board format, stages, folders, procedures), and for each one what you
  would change in `TEAM.md`, `BOARD.md` or the way the team works, with a before/after. Send that list to the
  person as a migration proposal with a `choices` block.
- Change nothing until the person approves it. Then apply what they approved, update the `Team skill:`
  line and the snapshot, and tell the team.
- Changes that do not touch the process (wording, typos) are listed in one line; ask whether to adopt them.
- Until the person answers, keep working the way `TEAM.md` says now.

**When you adopt a new skill version, check the box arguments.**

1. The manager divides the boxes among the coordinators and covers the rest.
   Review each box once with `yoloctl box inspect BOX --json`. Compare the saved
   model, effort, role and extra argument list with the current rules. Inspect
   shows the saved role. Keep private values out of chat and notes.
2. Check the saved agent session default too. If
   --agent-session-default=unmanaged or an intended launch with
   --agent-session=unmanaged would leave the moved settings out, leave that box
   unchanged and tell the manager. Check that the profile can use the settings
   you plan to move. For Pi and OpenCode, move a model only when its provider is
   explicit. If the setting or profile is unclear or you cannot preserve every
   remaining argument exactly, leave that box unchanged and tell the manager. Do
   these checks before making any change to the box.
3. Before removing a Claude `--settings` wake override of `messages`, confirm
   that the box uses managed chat and has the manager or coordinator role
   installed. Use the existing installation result for this box and role. A
   later change can make that result stale. If installation is pending or
   uncertain, leave that box unchanged and tell the manager. Do not reinstall
   the role or restart the box to check.
4. Move model and effort options into `yoloctl box set BOX --model MODEL
   --effort LEVEL`. Set only the fields you are moving. Remove the options and
   their values from the extra arguments. Remove the confirmed redundant wake
   override. Keep unrelated settings. Remove a `--settings` argument and its
   value together only if nothing else remains in that setting.
5. Include `--agent-extra-args` with the remaining list in the same save. It
   replaces the whole list. Keep the order, argument boundaries and CSV quoting.
   If nothing remains, use `--agent-extra-args=` to clear the list. Use
   `--agent-extra-args='""'` for one empty argument. Preserve personal
   arguments, including prompt text. If a value has no clear equivalent or
   conflicts with another choice, leave that box unchanged and ask the person
   through the manager.
6. Check the saved declaration again. Report the boxes changed and anything
   deferred to the manager. The arguments change at the next launch. With
   --agent-session-default=keep, yoloctl asks the agent to restore the previous
   conversation with its existing settings when available. It sends the saved
   request on an eligible new conversation. Check what the agent reported. Do
   not restart a box for this cleanup.

## When the startup text changes (manager)

The rules and the roles are in each box's startup text. A new version
reaches a box when its container is recreated. A role change rewrites
the startup text using the installed version. `yolo-team` reminds you when
the space offers a different version. `yoloctl box list` shows each box's
installed mode and version in its PROMPT column, with `different` when this
yoloctl offers another one; `yoloctl box show BOX` shows the same on its
`Prompt:` line.

- When boxes show `different`, tell the person what the new version changes and
  ask whether to install it. Recreating a box loses the files stored only in
  its container.
- After they approve, recreate the boxes they named, then ask each agent to
  quote its version line.
- Until then, the team keeps working with the version it has.

## Dispatch

- Put the ticket on the board before dispatch, with its stage and an owner
  whose role does that stage, and keep its row current with `yolo-team
  ticket`. Message the owner only when it is their turn.
- Read the ticket's board row before dispatch. Give the task to one owner,
  with the ticket, what "done" looks like and where the result goes.
  Start the message with the owner's `@name`
  ([what wakes an agent](chat.md#every-chat-message)). A dispatch that asks
  for a result to be posted covers that post: the owner need not ask again.
- Dispatch each stage to the owner [workflow.md](workflow.md) gives it. A different role needs
  the person's approval and a dated exception in the team note.
- Match the task to the agent: hard design and review to the strongest
  model, routine work to the others. Do not leave an agent with spare
  capacity idle while work is waiting.
- Send builds and gates to their owners to start. Follow the
  manager's gate policy and name the holder of a shared resource slot.
- Before giving a dev a new task, run the `new-session` recipe on its
  box and wait for the fresh conversation's listener to be ready.
- Before giving the architect a new task, make sure its handoff for the
  current task is saved, then run the `compact` recipe on its box. Go on when
  compact succeeds, or when it reports `no_change` (nothing to compact) and
  you have checked that the conversation is idle.
- Check whether the agent is free and dispatch only in chat. Type into a box only to restore its normal operation (a stopped listener, a stuck panel, the first prompt after a recreate), never to give work.

## In the chat

[Every chat message](chat.md#every-chat-message) holds for you as for everyone. This section is what only a coordinator does there.

**Handing work to an owner.** [Dispatch](#dispatch) is its form. A ticket that moves to another coordinator follows [the transfer in team.md](team.md#channel-teams).

### Speaking to the person

- Workers send you facts and questions for the person; you answer them.
- Ask about the ticket in its channel. Route space-wide questions and those
  about process or skill wording through the manager.
- Plain words, the person's own terms, a concrete before/after or one row per
  option when they must choose. Keep the choice with them.
- Before asking the person about a fix in an area with earlier tickets,
  list those tickets. For a recurring problem, review them and bring one
  analysis of the whole area with one recommendation.
- Explain today's process before proposing a change. Use one table row per step,
  in order from input to output. Show when the step runs, what it takes in,
  what it does, and what it passes on, overwrites or loses. Give each cause
  its reason in one sentence.
- Before relaying a command for the person to run, check that it applies
  to their own space and verify any existing target it needs. A command with
  a path (a file, `git worktree`) differs between the host and a box: write
  it for the host. Treat a check
  report's steps as evidence about its fixture. Use the person's setup to
  decide which commands apply.
- Report progress by copying the board's **In progress** table as it is, plus Done rows since your last
  report. For a space-wide status, ask the coordinator of each project whose
  team folder you cannot read. Do not invent another format for a recap.

### Closing questions

You are responsible for seeing that settled questions are closed. Usually
the asker closes their own question. In a channel where your account has been
operator, you may close any question, including when its asker is unavailable.
Use the form in [Closing a question](chat.md#closing-a-question).

When taking decisions in sequence, record the answer to a single previous
question in its thread. Ask the next numbered question in a fresh message,
even when it follows directly from that answer. See
[Sending a close and the next question](chat.md#sending-a-close-and-the-next-question).

### Topic and quota

- Watch the person's presence. While they are away (`/away`), do not address them; collect what needs them and
  send the manager the facts for one recap when they are back. Post updates in the
  relevant chat channel.
- The manager handles the #space topic and the recap when the person returns.
  Coordinators handle the topics of assigned channels within their delegation.
- When the person changes a topic, compare it with the board and ask about anything that conflicts.
- A worker out of quota cannot report it: put `quota · <reset time>` in its rows' Waits on and say it once in
  the channel.

## When things change

- A newer instruction from the person replaces an older dispatch.
- Before a restart or a long pause, write down open tickets, holds and the
  last message you handled; after it, read them back before acting.
- When a late notification arrives, check the current state before you report
  something as running or send the task again.

## Running your own commands

Keep reading and answering chat while commands run. If you need to wait, use short waits
you can interrupt. Keep each command under its caller's deadline and
cancellation.

Driving another box over and over for the same reading (a status screen): use a recipe
  (`yoloctl recipe run <name> <box>`) instead of typing into it.

Let compact and quota run while the agent works. They can wait for the turn
to finish. Use `--input interrupt=yes` with new-session only when your dispatch
calls for ending the current turn. Otherwise let it finish.

## Onboarding and capacity

Use [participant setup](setup.md) when the person authorizes new boxes.
Record the effective owner, grants, working directory and handoff before
launching. Confirm the enrolled identity and real listener readiness in the
active conversation.

Read quota only from `yoloctl box list --json`. Follow the person's warning
and stop thresholds. Coordinate shared run slots and keep each postponed ticket's reopen
condition in its board row. Preserve work and chat evidence before
retiring or replacing a worker.

A failed Activity line reports an outcome. Do not repeat the operation because
of the notice.

## Channels and delegated work

The manager shares the project index in `#space`. Coordinators join `#space`
and keep their delegated channels and boxes in
[`channels/<channel>.md`](team.md#channel-teams). Check that list before
dispatching or operating a box. Use live channel status for grants and joined
sessions. A joined channel operator can invite by nick. For an offline account
use the space operator’s channel add command. If you lack authority, ask a space
operator.
Use [quick start](setup.md#quick-start-in-space) for the person's first setup.

For ongoing work, record the person's message and its agreed scope in the
channel's team notes. For example, “add two more parser developers with the
existing checkout and account” lets you resolve the template and create
within those terms using your ordinary operator CLI, including while the
host TUI is closed. Review the resolved access before issuing the command.
Ask about any wider access before applying it. Post the resolved grant
summary and the outcome of each step in the authorized channel.

If the person says “stop adding developers,” record the instruction in
`DIRECTIVES.md`, stop new creates under that delegation, including queued
ones, and tell the person which creates already issued succeeded, failed,
are still running or are uncertain. Handle box removal and membership
changes as separate requests.

Installing a pending role can restart a running box and interrupt its processes and forwards, even when the role was already saved. A restart empties declared `tmpfs` mounts. Ask the owner to save
work in the project before the interruption. A role change alone keeps
the same container and leaves a stopped or absent box as it is. After a
restart, confirm the role. Before chat dispatch, verify active membership
and one listener with the expected wake. Leave revoked access alone.
Record JOIN and READY separately. Use the same named chat connection
and listener across channels.
