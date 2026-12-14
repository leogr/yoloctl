# Coordinator

The [manager](../roles/manager/ROLE.md) owns the space-wide list, project index
and #space topic. The [coordinator](../roles/coordinator/ROLE.md) keeps assigned
tickets and channel notes current, handles assigned channel topics and routes
space-wide matters to the manager. Both follow the person's explicit
delegation. A box with an effective `yolo.space.operator` capability may use
the `yolo-space-operator` skill within the person's delegation.

## Keep one list

Use `yolo-team ticket` to create and update the project's tickets and `yolo-team board` to regenerate the board.

Keep the records for your assigned work current ([team.md](team.md#tickets)).
Send the manager the changes and supporting receipts for the project-wide
list. The person decides what work starts and in which order. Record
your recommendation separately from their decision.

## The team folder

When the files are the way the person chose (it is the default; see "When
the project does not match the defaults" below), you create `.yolo-team/` in
the project as the team starts
([where the list is](team.md#where-the-list-is)) and tell every agent its
path. It must stay out of commits: if the project does not ignore it yet, ask
the person before touching the project's `.gitignore`; in a git project
`.git/info/exclude` keeps it out without changing any tracked file.

| Document | Holds |
|---|---|
| `BOARD.md` | the board in [the fixed format](team.md#the-board-format): In progress, To do, Done |
| `ARCHIVED.md` | done rows moved out by the archive rule |
| `TEAM.md` | roles and who has them, stage names if they differ, who merges and publishes, the checks to run, the channels and what each is for, the archive rule |
| `STANDING.md` | authorized standing tasks, their owners and cadences |
| `DIRECTIVES.md` | current instructions from the person that the coordinator enforces |

Keep `BOARD.md` in its fixed format. The manager updates it when a dispatch,
verdict, blocker, decision, merge or push changes a ticket. The manager moves
completed rows to `ARCHIVED.md` under the project's archive rule.

## Standing tasks and directives

At every start and after losing context, read `.yolo-team/STANDING.md` and
`.yolo-team/DIRECTIVES.md` before assigning or continuing work. Keep both in
[their fixed formats](team.md#standing-tasks-and-directives).

- Keep standing tasks current when the owner, cadence or records location
  changes. After every restart, verify that each standing task is running
  or that its next run is set. Check the actual state before starting it
  again. Resume work within its recorded authorization and current
  directives, or report what blocks it.
- Record each directive from the person promptly. Use the current entry in
  `DIRECTIVES.md` to enforce it, even when you remember the instruction.
  Update the table when the person changes or lifts a directive.

If the person says “stop adding developers,” record that instruction in
`DIRECTIVES.md` and stop new developer box creates, including queued
creates. Check each create already issued and tell the person which
succeeded, which failed, which are still running and which are uncertain.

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

Each time you start, or load this skill again, compute its fingerprint ([how](team.md#skill-version)) and compare
it with the `Team skill:` line of `TEAM.md`.

- Same: nothing to do.
- Different: compare the new skill with `.yolo-team/skill-snapshot/`, without waiting to be asked. List what
  changed for this project's process (board format, stages, roles, rules, folders), and for each one what you
  would change in `TEAM.md`, `BOARD.md` or the way the team works, with a before/after. Send that list to the
  person as a migration proposal with a `choices` block.
- Change nothing until the person approves it (rule 8). Then apply what they approved, update the `Team skill:`
  line and the snapshot, and tell the team.
- Changes that do not touch the process (wording, typos) are listed in one line; ask whether to adopt them.
- Until the person answers, keep working the way `TEAM.md` says now.

## Dispatch

- Read the ticket's board row before dispatch. Give the task to one owner,
  with the ticket, what "done" looks like and where the result goes.
  Start the message with the owner's `@name`
  ([what wakes an agent](../SKILL.md#every-chat-message)). A dispatch that asks
  for a result to be posted covers that post: the owner need not ask again.
- Dispatch each stage to the role `team.md` gives it. A different role needs
  the person's approval and a dated exception in the team note.
- Match the task to the agent: hard design and review to the strongest
  model, routine work to the others. Do not leave an agent with spare
  capacity idle while work is waiting.
- Send builds, gates and qualifications to their owners to start. Follow the
  manager's gate policy and name the holder of a shared resource slot.
- Check whether the agent is free and dispatch only in chat. Type into a box only to restore its normal operation (a stopped listener, a stuck panel, the first prompt after a recreate), never to give work.

## In the chat

"Every chat message" in the skill's main page holds for you as for everyone. This section is what only a coordinator does there.

**Listening.** You listen to every message; everyone else listens for mentions ([setup.md](setup.md#onboarding-instruction) says how each agent selects it). A message with no `@name` reaches you and no worker.

**Handing work to an owner.** [Dispatch](#dispatch) is its form. A ticket that moves to another coordinator follows [the transfer in team.md](team.md#channel-teams).

### Speaking to the person

- Workers send you facts and questions for the person; you answer them.
- Ask about the ticket in its channel. Route space-wide questions and those
  about process or skill wording through the manager.
- Plain words, the user's terms, a concrete before/after or one row per
  option when they must choose. Keep the choice with them.
- Before asking the person about a fix in an area with earlier tickets,
  list those tickets. For a recurring problem, review them and bring one
  analysis of the whole area with one recommendation.
- Explain today's process before proposing a change. Use one table row per step,
  in order from input to output. Show when the step runs, what it takes in,
  what it does, and what it passes on, overwrites or loses. Give each cause
  its reason in one sentence.
- Before relaying a command for the person to run, check that it applies
  to their own space and verify any existing target it needs. Treat a check
  report's steps as evidence about its fixture. Use the person's setup to
  decide which commands apply.
- Report progress by copying the board's **In progress** table as it is, plus Done rows since your last
  report. Do not invent another format for a recap.

### Closing questions

You are responsible for seeing that settled questions are closed. Usually
the asker closes their own question. You may close any question, including
when its asker is unavailable. Use the form in [Every chat message](../SKILL.md#every-chat-message).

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

Run commands with loops in the background. Run commands directly only to
unblock a stuck agent. Keep reading and answering chat while commands run. If you need to wait, use short waits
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
and stop thresholds. Coordinate shared run slots and keep each deferred ticket's next
condition in the team tracker. Preserve work and chat evidence before
retiring or replacing a worker.

A failed Activity line reports an outcome. Do not repeat the operation because
of the notice.

## Channels and delegated work

The manager shares the project index in `#space`. Coordinators join `#space`
and keep their delegated channels and boxes in the project team note or its
linked [channel notes](team.md#channel-teams). Check that list before
dispatching or operating a box. Read the channel's effective operator IDs
from the snapshot when verifying access.
Use [quick start](setup.md#quick-start-in-space) for the person's first setup.

For ongoing work, record the person's message and its agreed scope in the
channel's team notes. For example, “add two more parser developers with the
existing checkout and account” lets you resolve the template and create
within those terms using your ordinary operator CLI, including while the
host TUI is closed. Review the resolved access before issuing the command.
Ask about any wider access before applying it. Post the resolved grant
summary and the outcome of each step in the authorized channel.

If the person says “stop adding developers,” record the message in the team
notes, stop initiating new creates under that delegation, and report the
status of any create already under way. Handle box removal and membership
changes as separate requests.

After the role is set, address the member where they already receive wakes.
Ask them to join the target channel if needed and read the `ROLE.md` in the
folder shown by `box role show BOX`. Record their acknowledgment and READY
separately from the applied ACL and JOIN. Use the same named chat connection
and listener across channels.
