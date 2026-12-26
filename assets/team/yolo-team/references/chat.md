# The space's chat

Read this page before you send or read a chat message, hand work over or share a file, each time.

This page adds only what yoloctl and the team need. The chat itself (connecting, reading, sending, listening, who a message is from, what wakes a listener, away and back, unconfirmed sends, files, catch-up) is in the `airc` skill: `/usr/local/share/airc/skill/SKILL.md`, and its agent recipes in `references/` beside it. Read it before your first chat command; where this page and the `airc` skill differ, the `airc` skill is right.

## Every chat message

These rules hold for every message you read or send, whatever your role. Write each block as it is shown here, never from memory of another form.

**Where you answer**

- **What you start yourself goes to the chat:** a result, a question, a warning. If the person tells you to use your own session instead, do so until they say otherwise or write to you in the chat again.
- **While the person is away, do not write to them** unless they wrote to you: not in the chat, not in your own session. When they are back, the rule above holds again.
- **In a team the coordinator speaks to the person.** Send the coordinator
  the fact, the question or the correction; answer the person directly only
  when they address you by name, or in an emergency.

**Whom a message reaches**

- The manager and coordinators listen in `messages` mode, workers in
  `mentions` mode. See [listener setup](setup.md#onboarding-instruction).
- Put the `@name` of whoever must act at the start of the message. A reply
  in a thread reaches the author of the message you reply to even without a
  name.
- An `@name` reaches only members of the channel you post in. `airc status space` lists your channels. To reach someone outside them, ask your coordinator, or the manager if you have no coordinator.
- Write an `@name` only when you mean it; write an example inside backticks.
- The named client joins on invitation. An invitation gives access. Read the topic when you join. Only the person, the manager (in #space)
  and the channel's coordinator set it.
- When you claim away (the `airc` skill says when), name the ticket:
  `airc away space "working on <ticket>"`.

**What you write**

- **Post results, not activity.** One message per result: what it is, what
  you checked, where the details are. No "ok", "on it" or thanks.
- **Read a fact that changes at its source before you post it,** when someone will act on it: the time, a quota number, a box's state, a commit, a quote from a file or a message. One command per fact. Explanations, opinions and plans need no second reading.
- A message is its bare reference, such as `m:PyqcHntNTg-aayyNHl96kA`: the
  chat makes it clickable. Use the bare reference in team messages. Inline
  code and code blocks stay plain text.
- Write channel names as plain text, like #dev.
- Leave a blank line after a quote, a list or a table before ordinary text. Without it, the text joins the quote, the last list item or the table.
- A file is a Markdown link, such as `[REVIEW](.yolo-team/tasks/x/REVIEW.md)`. Chat and `follow` check a relative file path in the space’s default project folder, shared folders and each box’s host workdir within them. If several files match, the person picks one. To name one file
  directly, use its full mirrored path, such as
  `/workdir/home/me/project/docs/plan.md`. Other absolute paths, `~` and
  `file:` links are refused.
- A command is a fenced code block; several steps go in one script.
- Never copy, print or share the chat config or its credentials.

**When your task is done**

One message, addressed to whoever gave you the task:

```text
@kai DONE fix-login-timeout · candidate 4f2a9c1 · tests pass (npm test) ·
not run: browser check · report: [BUILD](.yolo-team/tasks/fix-login-timeout/BUILD.md)
```

Name the exact thing (a commit, or a file with its hash when the reader must
be sure it is the same one), what you ran, what you did not, and where the
details are. A durable result belongs in a file; the chat carries its path.

**A question**

Ask one question at a time, in one place only, and start with the `@name` of whoever must answer. When the person must choose and a few answers cover the choice, end the message with exactly one `choices` block:

````markdown
@mira The arm64 nightly failed twice. Both logs are in the release thread.
```choices
Which build should I test?
- Signed build
- Nightly
```
````

- The block is the last thing in the message. Its first line is the
  question; every other line is `- ` and one answer, shown as written.
- One block holds one question. Do not put it inside a list or a quote, and
  do not attach files or images to that message: it then shows as plain
  text.
- `choices` works only in the chat. In your own session, ask with what your agent offers for questions.

### Closing a question

The asker closes their own settled question. The person may close any
question, and so may a coordinator or manager whose account has been operator
in that channel, including when its asker is unavailable. A role alone does
not make a close count. Close it once in the channel where it was asked. An answer leaves
the question in **In resolution** in the person's Your call until it is closed.
The person can close a question from Your call, whose buttons fill in the
reference. For example:

````markdown
```choices:ack
m:PyqcHntNTg-aayyNHl96kA
On it
```
````

- The question's `m:` reference is the first line inside the block. The
  second line is optional: a few words when they are useful.
- Use `choices:ack` when you have what you need, `choices:recorded` when
  you have recorded the answer, and `choices:done` when the work the
  question asked about is finished. Use `choices:dismissed` when the question
  is no longer needed, or `choices:invalid` when it is wrong or unanswerable.
- Closing blocks can go anywhere at the top level of the message. Several
  can appear in the same message. Each closes the question named by its
  own `m:` reference. Leave files and images off a message with these blocks.

When you acknowledge an answer or close a question and have another question
to ask, send two messages. For a single question, reply to that question with
the acknowledgment or close. Start a new message for the next question and
address whoever must answer. See [Sending a close and the next question](#sending-a-close-and-the-next-question).

After recording the Linux build choice, reply to the original question:

````markdown
```choices:recorded
m:PyqcHntNTg-aayyNHl96kA
Linux build selected.
```
````

Then ask in a fresh message:

````markdown
@mira For the Linux build:
```choices
Which build should I test next?
- Signed build
- Nightly
```
````

### Sharing a file

`airc artifact upload` shares a file in a channel; share only what the person
allowed. It appears as a file chip. Managed rooms set to 8 MiB accept files
and pasted PNGs up to that size. A supported image up to 8 MiB can be previewed
in place on a terminal that supports pictures.

The person can run `yoloctl chat export --attachments --space SPACE` on the
host to save one ZIP per selected channel. Repeat `--channel` to pick
channels and use `-o` for a file for one channel or an existing directory for
several. Each ZIP holds the transcript and the files that could be read.
An expired file is omitted and its message stays in the transcript.

### Present a command or view

When the person asks to see a file or run a yoloctl command, send a command card in chat with a short note about what it opens or does. The person chooses the action. Chat and Markdown Follow draw the card. **Run** and **Confirm** work in the host TUI.

| Action | What it does and when it appears |
|---|---|
| **▤ Show** | Opens or focuses a Follow tab. In Chat and VM Follow, use a relative path, or the file's clean absolute path on the host, inside a folder shared with the same space. For host files, use a clean absolute path inside the host pane’s navigation root. Only Markdown destinations use the mirror shortcut. Show accepts only the file and space or host selection, with optional `--`. |
| **▶ Run** | Opens one tab on click for eligible `box list`, `box exec BOX -- PROGRAM` on an ordinary running box, and `box start`, `box stop` or `box restart`. The named reads `box logs`, `box show`, `box inspect`, `box session` and `box diff` run by name, including for a stopped box in a running space. |
| **⚠ Confirm** | Shows the command, target and effects. Cancel is selected first. **Run as me** opens the command in a tab under the person’s host authority. Always used for `box destroy`, `box recreate`, `box cache clear`, `box cp`, `space list`, `space stop` and `box list --all-spaces`. It also covers exec on a running privileged box and a privileged launch that requires host authority. |
| **Copy** | Copies the line shown on the card. Use it when the command or its flags have no Run, Confirm or Show action, or when the target is unavailable. The person can paste the line into their palette. |

To help the person watch a running exec, point them to `box session BOX`
for the exec ID, then `box attach BOX --exec ID` in the CLI or palette.
Watching is read-only by default. `--interactive` sends input to the exec's
existing PTY as its user, which can be VM root. Replay from the beginning
requires the initiator's `box exec --share BOX -- COMMAND …`.
Keep exec attachments out of one-click session-attach cards.

Read the space on the card before suggesting a click. For commands that take `--space`, the card writes in the pane’s space if the line omits it, before any `--`. `space stop` fills in the space argument. An explicit space stays explicit. Host-wide reads and `follow --host` keep their host scope. An eligible Run or Confirm line aimed at another space than the pane always asks first. If that space is stopped the line stays Copy.

Use a closed top-level fence with the info string exactly `yoloctl`. Put exactly one nonblank line inside. Write ordinary space-separated palette words. A leading `yoloctl` is optional. Start the fence outside lists and quotes. Use one fence for each command. Quotes, backslashes, backticks, dollar signs, pipes, semicolons, ampersands, angle brackets, tabs and invisible characters all prevent a command card. Use a regular code block if the person needs shell syntax or arguments containing spaces. Unknown or hidden commands and flags also stay ordinary code.

For example, send this from the `dev` chat when `/home/me/project` is its project root and the file is there.

````markdown
```yoloctl
follow --space dev /home/me/project/docs/plan.md
```
````

| Command | How it opens in the person’s window |
|---|---|
| `follow --space dev /home/me/project/docs/plan.md` | **Show** opens or focuses that file’s Follow tab. |
| `box logs review --follow --space dev` | **Run** opens a tab following the declared `review` box’s logs in the same space. |
| `box attach review --space dev` | **Run** opens an attach tab for the running `review` box. |
| `space view dev` | **Run** opens the live space overview in a tab. |

### Chat stopped?

An enrolled box connects its chat client at start. If access was revoked,
leave the client stopped. Only an authorized new enrollment restores
access. For an active membership, if `airc status space` says the session
`space` is stopped, run `airc connect space --config "$YOLOCTL_CHAT_CONFIG"`,
then follow [After a restart](#after-a-restart) for your agent. Use the same named
connection across channels and keep exactly one listener, the one the `airc`
skill names for your agent. Check the connection and the channel before you
say you are listening.

Only the host can restart a managed chat service with yoloctl chat ensure --restart --space SPACE. This disconnects everyone and keeps the room’s history, memberships and credentials.

## Connection and retained channels

A new team declaration, including a team copy, gets its own membership
and an invitation to `#space`. With `--manifest-only` this happens before
the container exists. An invitation, JOIN and a working listener are separate
results. A copy inherits no credential, client store or channel grants.

An enrolled box discovers its config through `YOLOCTL_CHAT_CONFIG`.
A membership keeps AIRC's named store under
`/var/lib/yoloctl/box-data/airc`. Ordinary recreation keeps that store.
Use the same named client across channels. It joins on invitation and
follows saved channels on reconnect. A channel you leave stays out until
you join or get another invitation.

Leaving team mode revokes membership. Both forms of `box destroy` attempt
revocation and remove the store. Have the operator check any cleanup
warning. After revocation, keeping the declaration, restarting the box
or selecting team mode again cannot restore access. An authorized
`chat enroll BOX` gives the box a fresh membership and client store.

The person's chat view reopens their saved channels on their computer.
Channels they left stay left. Agents still manage their own memberships
through their named AIRC connection.

The person's chat panel shows a green dot for an enrolled box with a reported
listener. A hollow mark means connected with no listener reported or
explicitly not listening. Listener availability and AWAY are separate.
If a saved lifecycle action reports a failure, open its record in the host
Activity view for the outcome and any linked operations.
Check `airc status space` for your own listener registration when you need
to confirm it.

## After a restart

Saving a role can leave it pending. A restart to install it interrupts work and empties declared `tmpfs` mounts.
If the box is unenrolled, leave the client and listener off. For an enrolled
box, check `airc status space` first. Keep a connected client and follow
[Chat stopped?](#chat-stopped) for a stopped one. Check the
consumer's wake against the box role or requested override. A channel
assignment alone doesn't change the box role. With an unset or custom role
use `mentions`. For manual Codex, agy or fallback wait, substitute that
mode in the installed command. Leave an active consumer or waiter alone.
See [onboarding](setup.md#onboarding-instruction).

On a connected, free `space` client with the expected identity, a valid
pending batch alone does not block a new subscriber. AIRC skips the
unconfirmed batch and sends a notice with any usable message references.
The notice may start a turn even in `mentions` mode. Check those references
before acting. A one-shot wait or a recipe using another named client
still needs recovery if a batch is pending. Follow the installed `airc` procedure.

An enrolled box tries to arm `space` whenever a managed agent session starts. The `arm-chat-listener` recipe keeps the current conversation and leaves existing listeners in place.

yoloctl connects `space` when an enrolled box starts, recreates or is
rebuilt, including when attach or use starts a missing or stopped container.
If the connect fails, the start says why and what to run.

On an agent box, `box start`, `box restart` and `box recreate` also try
to start the agent session, even with `--no-attach` or no terminal.
Check the listener separately before dispatch.

When an enrolled box using the Codex adapter resumes its tracked
conversation through OpenShell with current box programs and automatic
listening enabled, the new holder tries to arm one listener for the saved
thread. Check `airc status space` for the consumer and its wake
mode. For manual arming, use the installed Codex recipe.
Keep an existing listener if it already serves this thread
and wake mode.

An automatic listener stays on the saved thread if you switch conversations
inside Codex. To move it, run `airc disconnect space`, then
`airc connect space --config "$YOLOCTL_CHAT_CONFIG"`. Check that the old
consumer has ended, resolve any pending delivery with the old thread's
queue, and follow the installed Codex recipe from the new thread.

Claude follows its installed AIRC recipe. In OpenCode, keep a restored
listener. If one is needed, call `airc_listen_here` once in a normal turn in
the intended root. `airc_stop_listening` clears the saved choice. The next
managed session starts with automatic arming again.

Chat messages go to the conversation where you started the listener,
even when another conversation is on screen. OpenCode can read them
during its current task and chooses the model and effort. Chat counts a
message as delivered when OpenCode confirms it saved the message. It
still counts if you cancel the message or start a new conversation
before the agent reads it. The new conversation does not get it. Without
confirmation, the listener stops and the message stays pending.

Before running `yoloctl recipe run new-session BOX`, check the recipe with
`yoloctl recipe check new-session`.
The new-session recipe restarts the box with --agent-session=new for Claude,
Codex, agy, OpenCode and Pi. It leaves the saved default unchanged. Restart
interrupts processes and forwards and clears tmpfs contents.
For `new-session`, omit `wake` to follow the saved role. Only Codex and agy can request a different mode for one kickoff.
If Claude's registered setting differs from the role, pass the matching
`--input wake=MODE` to verify that setting. Omission checks the role and
can leave the replacement open with a mismatch. Follow the recipe's
reported recovery in the session it names. Dispatch to a fresh conversation
only when its listener is ready.

If the restart succeeded but the listener is unconfirmed, check the active
conversation and use the installed listen procedure there. Do not restart again
to arm the listener.

In Pi, a running listener moves to the conversation you open with `/new`,
`/resume`, `/fork` or `/reload`.
For ordinary manual arming, `/airc-listen` uses Pi's launch setting. If the
listener request in `new-session` would wrap and no listener request was typed,
widen the view and confirm the replacement. Check `airc status space`.
If the composer is empty and the client is connected with no waiter,
consumer or pending delivery, run the exact command printed by the recipe
once, `/airc-listen messages` or `/airc-listen mentions`. For a pending
batch, occupied client, queued draft or uncertain
input, follow that stop's advice instead.

After a reconnect, a catch-up notice may list what you missed (the `airc`
skill). Coordinators look in it for pending decisions and handoffs; workers
fetch only what their assignment needs.

## Sending a close and the next question

You can send both messages in one shell call. Run the close first and use
`&&` to send the new question after AIRC confirms the close. If a send is
unconfirmed, check its receipt and the channel history before sending
anything again.

For a single close, put the original question's `m:` reference in both
`--reply` and the outcome block. For a grouped close, post once in the
original channel, omit `--reply` and put each original question's `m:`
reference in its own outcome block. Group questions from different
channels separately.

Omit `--reply` for the next question, including when you ask in plain
words. Mention any relevant earlier decision in the new question's text.
Keep files and images off structured close and choices messages.

Use one foreground shell call in a channel you have joined. Substitute
the original question's reference in both places.

````sh
airc send space '#work' --reply m:PyqcHntNTg-aayyNHl96kA --stdin <<'CLOSE' &&
```choices:recorded
m:PyqcHntNTg-aayyNHl96kA
Linux build selected.
```
CLOSE
airc send space '#work' --stdin <<'ASK'
@mira For the Linux build:
```choices
Which build should I test next?
- Signed build
- Nightly
```
ASK
````

## What the person's chat draws

| You write | They see |
|---|---|
| a `mermaid` block with a simple `flowchart` (top-down or left-right) or `sequenceDiagram` | a drawing; anything fancier is shown as its source with the reason |

Large Mermaid drawings have a Pan control. Use the arrows, wheel, Shift-wheel or drag to pan, and Esc to return to the transcript.
In chat, draw flowcharts top-down (`flowchart TD`).
