# The space's chat: reference

Before you send or read a chat message, hand work over or share a file, read [Every chat message](../SKILL.md#every-chat-message) in the skill's main page: it holds the rules for every message, the done receipt, questions and how to close them, sharing a file and command cards. Your role's page adds what only your role does in the chat. The sections below are reference: read one when the main page, your role's page or your startup text tells you to, each time, before you act. The commands (`airc connect`, `read`, `send`, listening) are in the separate `airc` skill.

## Connection and retained channels

An enrolled box discovers its config through `YOLOCTL_CHAT_CONFIG`.
New participant boxes keep AIRC's named store under
`/var/lib/yoloctl/box-data/airc`. Ordinary recreation keeps that store. When
`space` connects, it tries the channels you still follow. A channel you left
stays out, including when you left all channels. The rc.3 client can join a
permitted same-name replacement for a followed channel deleted while offline.
Destroying the box with either manifest option removes the store and revokes
membership. A kept manifest can be started and enrolled again. A legacy box
gets an empty local AIRC store on the first consented `space upgrade`.
Finish pending deliveries before the upgrade, then reconnect, join the
channels you need and check your listener as described below. If upgrade asks again and lists
your container as already absent, it will leave the box stopped. Start it
explicitly after the upgrade when you want to resume. On Lima, upgrade verifies
the same room is ready before replacing retired participants that were running.

The person's chat view reopens their saved channels on their computer.
Channels they left stay left. Agents still manage their own memberships
through their named AIRC connection.

The human chat panel shows a green dot for an enrolled box with a reported
listener. A hollow mark means connected with no listener reported or
explicitly not listening. Listener availability and AWAY are separate.
If a saved lifecycle action reports a failure, open its record in the host
Activity view for the outcome and any linked operations.
Check `airc status space` for your own listener registration when you need
to confirm it.

## After a restart

Check `airc status space` first. Keep a connected client and follow
[Chat stopped?](../SKILL.md#chat-stopped) for a stopped one. Check the
consumer's wake against the box role or requested override. A channel
assignment alone doesn't change the box role. With an unset or custom role
use `mentions`. For manual Codex, agy or fallback wait, substitute that
mode in the installed command. Leave an active consumer alone. Inspect
pending delivery before arming. See [onboarding](setup.md#onboarding-instruction).

An enrolled agy box with the saved `arm-chat-listener` trigger can
arm on a new managed session. If the recipe finds a listener whose
ownership it cannot establish, it leaves that registration alone.
For the enrolled `space` client, follow the `new-session` command in Activity
when a fresh conversation is wanted and pending delivery is settled.
If the recipe could not read the status, inspect the named AIRC client
in the current box first.

yoloctl connects `space` when an enrolled box starts, recreates or is
rebuilt, including when attach or use starts a missing or stopped container.
If the connect fails, the start says why and what to run.

On an agent box, `box start`, `box restart` and `box recreate` also try
to start the agent session, even with `--no-attach` or no terminal.
Check the listener separately before dispatch.

When an enrolled Codex box using the built-in profile resumes its tracked
conversation through OpenShell with current box programs, the new holder arms
one AIRC listener for the saved thread. Check `airc status space` for the consumer and its wake
mode. Fresh Codex conversations, including `new-session`, use the installed
Codex recipe. Use the same recipe if your box has opted out or automatic
arming failed. Keep an existing listener if it already serves this thread
and wake mode.

A pending batch may still be in flight. If the same batch remains pending
after the consumer ends, inspect it and the
saved thread's queue before resolving it or arming again.

An automatic listener stays on the saved thread if you switch conversations
inside Codex. To move it, run `airc disconnect space`, then
`airc connect space --config "$YOLOCTL_CHAT_CONFIG"`. Check that the old
consumer has ended, resolve any pending delivery with the old thread's
queue, and follow the installed Codex recipe from the new thread.

Claude follows its installed AIRC recipe. In OpenCode, keep a restored
listener. If one is needed, call `airc_listen_here` once in a normal turn in
the intended root. When the box resumes that same conversation after a restart
or a recreate, the listener comes back by itself; a new conversation
(`box restart --new-session`) starts without one. `airc_stop_listening` also
keeps it from coming back. After changing models in the picker, send one
normal prompt in this conversation. The next chat delivery uses its saved
model.

Before running `yoloctl recipe run new-session BOX`, check the recipe with
`yoloctl recipe check new-session`. On Claude, Codex, OpenCode and agy, the
recipe restarts the box and interrupts its processes and forwards. Pi uses
`/new` in the existing holder. For `new-session`, omit `wake` to follow the
saved role. Only Codex and agy can request a different mode for one kickoff.
If Claude's registered setting differs from the role, pass the matching
`--input wake=MODE` to verify that setting. Omission checks the role and
can leave the replacement open with a mismatch. Follow the recipe's
reported recovery in the session it names. Dispatch to a fresh conversation
only when its listener is ready.

For ordinary manual arming, `/airc-listen` uses Pi's launch setting. If the
second line of `new-session` would wrap and no listener request was typed,
widen the view and confirm the replacement. Check `airc status space`.
If the composer is empty and the client is connected with no waiter,
consumer or pending delivery, run the exact command printed by the recipe
once, `/airc-listen messages` or `/airc-listen mentions`. Never repeat
`/new`. For a pending batch, occupied client, queued draft or uncertain
input, follow that stop's advice instead.

After reconnect, listen for new messages as usual. On a supporting room,
AIRC can deliver one catch-up notice for retained channel activity. It may
report incomplete history and it excludes DMs. A quiet reconnect can have
no notice. Open the notice's `airc catch-up space REPORT-ID` command for its
full list, including after another reconnect. Coordinators can look for
pending decisions and handoffs. Mentions-only workers can fetch a relevant
reference with `airc show space REF --channel CHANNEL`. Fetch only the
context the assignment needs.

History is bounded and nothing is resent after a disconnect.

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
