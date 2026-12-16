# AIRC in yoloctl

AIRC is maintained in [its own Rust repository](https://github.com/leogr/airc).
The `yolo.chat.skill` feature installs its persistent named/JSONL agent client, server binary and
collaboration skill. It grants no network access, operator authority or accounts.
Humans use the native view of the space's managed room. The Repartee client, its
`airc-box` launcher and their `yolo.chat.server` and `yolo.chat.repartee` features
were removed: a declaration naming either feature fails with an explanation until
it is edited. See the [implementation evidence](digests/airc.md)
and the pinned [upstream contracts](digests/airc-upstream.md).

## Space-owned managed room

On the host, `yoloctl chat` inspects the space's durable room and opens its native
human view. A healthy room opens without repeating setup; first use or a
confirmed missing runtime performs setup, including recreating a deliberately
deleted reserved chat box. An ambiguous runtime observation
requires inspection before an explicit `chat ensure`.
Only the host can restart a managed chat service with yoloctl chat ensure --restart --space SPACE. This disconnects everyone and keeps the room’s history, memberships and credentials.
Plain `chat ensure` never stops a running service. The restart retires only
the service unit it observed twice and starts it once. It reuses the same
database, history and credentials. Any doubt before the stop refuses with no
stop requested; after an uncertain stop nothing is started.
It needs a running matching controller and an AIRC image with Unix listeners,
ACL reload/revocation, JSONL v2 receipts and presence support. The bundled source
pin provides these interfaces; existing boxes need an explicit image rebuild
and recreation to install them. Unsupported feature probes stop with an error,
without falling back to TCP. See the [application contract](digests/chat-application.md)
and the [pinned source evidence](digests/airc-upstream.md).

The managed human stream additionally requires the `client-topic` and
`nick-regain` features.
`chat channel` mutations require `channel-add-reload` on the running server.
Archive, restore and purge also require `channel-archive-reload`.
Use an archive-capable AIRC build for lifecycle commands. The controller
refuses a running server that lacks the required feature. Text and images sent as one message need
`message-attachments` in both the chat server image and each participant's
image; rebuild them together, and until then images keep going as separate
messages ([staged attachments](digests/airc-attachments.md)).
Source-level feature checks are not proof that an existing box has them.
Image publication also requires `artifact-cli` and `artifact-metadata` in the
running image; rebuilding yoloctl alone does not update that image.

```sh
yoloctl chat ensure --space dev --box chat --human person
yoloctl chat enroll coder --space dev
yoloctl chat status --space dev --json
# Review pending binds; this explicitly replaces the participant container:
yoloctl box recreate coder --space dev --no-attach
yoloctl chat --space dev
# A box name revokes its one active membership, even after the box was
# destroyed; a member ID from status revokes that specific membership:
yoloctl chat revoke coder --space dev
```

`yoloctl chat export --space dev` writes the history the server still keeps,
one file per channel in the current directory (`--channel`, `--since`,
`--until`, `--format text|jsonl`, `-o`, `--force`). It reads as you, over its
own connection: close your chat view first or pass `--take-over`. Channels you
select are joined for the export and left again, which participants see.
Your personal view keeps its own saved channels. Plain transcripts include
file names and sizes. Add `--attachments` to
save the files alongside the transcript in one ZIP per channel. Repeat
`--channel` to pick several channels, or omit it to export every channel.
With ZIPs, `-o` takes a filename for a single channel or an existing directory
for several. If a file has expired, the ZIP keeps the original message and omits the file.
See [chat export](digests/chat-export.md).

The personal view remembers channels you joined on this computer. Leaving a
channel removes it from the saved list. On reopen, the view joins saved
channels that are still available to you. First use joins the room default,
and an empty saved list opens without joining a channel. Reconnecting in the
same view keeps confirmed channel changes while saving and after a save
fails. The view reports the failure and keeps the change for its lifetime.
Each refused join shows a channel-specific reason while the view continues with the remaining
choices. [Channel restore](digests/chat-channel-view.md)

In the view, Enter sends and Shift+Enter, Alt+Enter or Ctrl+J adds a line; pasted text never
sends. `/help` lists every key and what it acts on. Typing `@` suggests
participants, the
Participants panel (Ctrl+P) shows roles, explicit `airc away`/`back` state,
observed box listeners and box activity, dragging over messages
selects and copies their text, clicking a box participant attaches its session,
Alt+↑ selects a message for reply/copy/link actions, Copy reference copies the
selected message's shared `m:` reference, the wheel or PgUp scrolls
and loads older history, `/settings` changes the nickname, Ctrl+G or `/channels` switches
channels (`/join NAME` and `/part` follow or leave one, each keeping its own draft),
and Ctrl+C twice quits. When the connection drops, the transcript shows a timed
`← Chat disconnected` line. The view stays open and offers Reopen in its footer
(click it, or Shift+Tab to it and Enter). It reconnects in place and preserves
drafts and uncertain delivery marks. Resending is manual. Check history before
resending anything marked uncertain.

Channel names are dimmed until you join. A green dot for an enrolled box
means its current connection reported a registered listener. A hollow dot
means the box is connected with no listener reported, or is explicitly
not listening. An incomplete roster or an older viewing stream shows
listener unavailable. AWAY and the activity pulse remain separate.

Large Mermaid drawings have an inline **Pan** control. Click it or use Alt+D
to focus a visible card, then use the arrows, wheel, Shift-wheel or drag the
drawing. Esc returns control to chat. **Source** shows that fence and **Text**
restores its drawing position. `S` switches between them while focused.
Copy code copies the original fence content.

A shared `m:` reference in a message, or `msgid:` and the full ID, names one
message for every client: clicking it shows that message if it is loaded in the
current channel, or switches to the open channel that has it loaded and selects
it there; when no open channel holds it, the view says so, and PgUp in its
channel may load it. Nothing is
fetched or guessed. A number such as `@289` in an older message is plain text
and cannot be followed. An agent's `airc send --reply` reaches the view as a
reply label that jumps the same way. The packaged AIRC named client uses the
same shared references for its records, `reply=` targets, confirmed sends,
`show` and `--reply`, so a reference copied from any client or from this view
names the same message. It refuses local `@N` arguments. Numbers written in
older messages stay plain text, and a pending delivery batch or `read --again`
saved by an older client keeps its saved bytes. Boxes whose images predate this
pin keep `@N` until rebuilt ([references](digests/chat-references.md)).

The room defaults to `#space`. Server history/artifacts and per-member credentials
live on the native space disk; server recreation preserves them. Import creates
independent room/member identities and fresh credentials. An unrelated existing
server box is never adopted. Enrollment never silently restarts an agent.
Live revocation requires a successful server reload and observation; retained
private token files are recovery state, not evidence of loaded ACL enforcement.

Use `yoloctl chat channel list --space dev --json` to inspect the channel catalog,
immutable ACL identities and applied status. `chat channel create build --member coder`
admits the human and the selected coder enrollment. Repeat `--member` for more
enrolled boxes. With no boxes selected, a new channel is human-only. The
default `#space` refuses member selection at create and keeps its existing roster.
Later enrollments
receive only `#space` until an explicit `chat channel add coder build`. `chat channel remove coder build`
removes channel access without deleting room enrollment, history or credentials.
All commands accept `--space`; mutation replies report desired versus applied
state. Clients join separately, and no agent is restarted. After a failure,
inspect pending state before explicit recovery; never blindly repeat an uncertain
mutation. See the [channel contract](digests/chat-channels.md).

`chat channel archive build` closes the conversation and keeps its history.
`chat channel restore build --member coder` reopens the same conversation for
the human and the selected roster. Each client joins again on purpose.
`chat channel purge build --yes` permanently removes an archived conversation
and releases its name after the server outcome is verified. If verification is
pending, the full JSON list identifies the action and channel under
`pending_lifecycle`. For the controller
and backup contract, see [channel lifecycle](digests/chat-channel-lifecycle.md).

An explicit `/join` refreshes the trusted catalog before its one JOIN request.
The view waits for authenticated membership confirmation before allowing sends.
Create an unknown channel with `yoloctl chat channel create NAME` first.
Authenticated humans and currently authorized space operators receive real
channel operator mode when joining; `@` reflects server role evidence.

A chat server box created by a build before the chat client launcher needs one
`box recreate` before chat opens. Until then the chat view and `chat export`
refuse with "To open chat, run yoloctl box recreate BOX --space SPACE.
Recreation removes files stored only in that container." `space upgrade`
offers that recreation, with confirmation. A chat room already moved to the
VM's chat service does not need it. When the VM's own copy of the box programs
is there but damaged, a box recreate would refuse too, so the refusal names
`yoloctl space recreate SPACE` instead. That removes the files stored only
in the space's containers, its images, ephemeral workdirs and sessions, and
every box then needs a start.

Enrolled agents discover their private config in `YOLOCTL_CHAT_CONFIG`, at
`/var/lib/yoloctl/box-data/chat-member/client.toml` in a newly enrolled and
recreated box. The AIRC launcher, controller connect/disconnect and OpenCode
delivery use the writable `/var/lib/yoloctl/box-data/airc` store. Explicit
`--state-dir` still selects a separate store. Existing legacy participant
containers use their verified `/run/yoloctl/chat/member` bind and their
original `/home/sandbox/.local/state/airc` store until migration.

Both folders are declared by `yolo.chat.skill`. An unenrolled box starts with
empty folders. A fresh enrollment starts with clean folders and new credentials.
Repeating an active enrollment preserves its credentials and local client state.
A successful revoke empties the read-only member folder in place. Both
`box destroy` forms revoke membership and delete all of the box's data folders.
After `--keep-manifest`, start the box and enroll it again.

The adjacent private `identity.json`
maps authenticated accounts to the human/member identities; nicknames are display
text. The human view uses a separate confined client and closing it leaves the
server running. Its initial history is a bounded tail; PgUp or upward wheel
scrolling at the top requests older server history. There is no automatic
reconnect or resend. Operator boxes use their own enrolled AIRC client.
`yolo.space.operator` grants same-space `chat ensure/status/enroll/revoke` and
`chat connect/disconnect` administration; human view/nickname and credentials
remain host-only. First operator setup needs explicit `--human NAME`.
The human view registers the saved nickname, and one human session holds it at
a time. If another session of your account is connected, a new view asks
first. **Take over** (Enter) closes that session with "Session taken over";
anything it was still sending becomes uncertain, and it does not reconnect.
**Cancel** closes the new view. A different account holding the nickname is an
ordinary registration failure (433).

Managed OpenCode installs its delivery plugin with `yolo.chat.skill`. After
connecting `space`, call `airc_listen_here` in a normal turn in the intended
conversation. The box's cache keeps that choice: a restart or recreate that
resumes the same conversation arms it again, a fresh conversation
(`--new-session`) or a copy does not, and `airc_stop_listening` clears it. A
failed tool call or restore shows its reason and remedy. After changing models
in the picker, send one normal prompt; the next delivery uses its saved model.
`airc status space` shows the named client's delivery consumer. The listener submits each delivery batch to the
bound root with synchronous `session.prompt`, including during an active turn.
A successful SDK return lets AIRC accept the batch. A request failure leaves
it pending and stops delivery. The tool gives the recipe for stopping and
resolving a pending AIRC batch. [OpenCode delivery](digests/opencode-chat-delivery.md)

The saved box role supplies the managed listener default. Managers and
coordinators use `messages`. Other boxes, including those with an unset
or custom role, use `mentions`. A channel assignment alone doesn't
change the box role. A role edit takes effect at the next managed launch.
The checked `new-session` recipe uses the saved role even when Pi switches
inside its existing holder. In Codex or agy, `--input wake=MODE` selects
the mode for one handoff. For an intentional Claude settings override,
supply the original monitor's matching mode as `--input wake=MODE` to
verify that setting.

This update changes every image built with `yolo.chat.skill` or `pi`,
including Claude, Codex and agy with chat and Pi without chat. A running
session can keep its previous behavior. Recreation installs the changed
files. Follow the explicit recreation remedy shown by yoloctl for an
existing container with image drift. Save
container-only work first. Recreation ends sessions and loses files
stored only in the container. After launch and arming on an enrolled agent,
check `airc status space` for one listener with the expected mode. A later
role-only change needs no recreation.

An operator can enroll and connect in one command:

```sh
yoloctl chat enroll worker --connect --client space --recreate
```

`--client` defaults to `space` and requires `--connect`. Options are validated
before enrollment; connection runs only after enrollment is acknowledged.
If connection fails, enrollment remains saved and the command reports partial
success without retrying either operation. With `--json`, the shortcut emits
one result containing `enrollment` and either `connection` or `connection_error`.
Omitting `--connect` keeps the plain enrollment output. After a successful
named connection on a newly allocated agent container, enrollment requests
startup for that same run. The connection result remains in JSON if session
startup fails.
A standalone connect leaves wake delivery to the agent's installed AIRC skill.
A new eligible Codex holder can arm after a tracked resume as described under
[Codex delivery on resume](#codex-delivery-on-resume).

### Enrollment by participant state

Declare every setting before the first launch: mounts, features (including
`yolo.chat.skill`), capabilities and agent args. Then use the shortest action
for the participant's current state:

| State | Next action |
|---|---|
| No declaration | Create the full declaration first, for example `box create ... --manifest-only --no-attach`; no account or box is created implicitly. |
| Declared, no container | `chat enroll BOX --connect --client space --recreate` materializes it through the shared create path (source-derived; live acceptance pending). When enrollment creates or replaces an agent container, it also requests the agent session without attaching. With --connect, the requested client connects first. Otherwise the new agent box uses its ordinary space client. |
| Running, new enrollment or bind drift | The same combined command, with explicit replacement intent and a saved continuity handoff. When enrollment creates or replaces an agent container, it also requests the agent session without attaching. With --connect, the requested client connects first. Otherwise the new agent box uses its ordinary space client. |
| Running, enrolled and bound; client stopped | `chat connect BOX --client space`; no replacement. |
| Matching client connected | Keep it. Inspect `airc status` in the box; repeating `connect` is refused, not an ensure. |
| Stopped, enrolled, in sync | `box start BOX --no-attach` connects `space` and tries to start the agent session. A known startup failure exits nonzero with its cause. `--recreate` leaves an in-sync stopped container stopped. |
| Operator enrolling itself | Settings first, self-enroll without `--recreate` last, then peer replacement below. |
| Missing or stopped privileged box | Host launch; an operator may only continue a verified running privileged launch. |
| Unknown runtime, identity or binds, or an uncertain reply | Stop the sequence and inspect; never infer absence or retry from an error. |

Recreate to apply credentials also requests the agent session on a new agent container, without attaching.

Pass `--mount` an absolute host source. An operator's `/workdir` alias works
only under its own granted binds; an unmapped alias is refused, which does not
prove that a host grant is missing. `--manifest-only` saves the declaration
and skips the live-grant preflight, so it is not a read-only probe.

A box start, restart, recreate, rebuild or reconcile that starts or replaces
an active enrolled participant connects its `space` client once, before its
agent starts, with the same checks as `chat connect`. This includes
`box attach` or `box use` starting a missing or stopped container. Attaching
again to a running container keeps that run's client. Enrollment connects the
ordinary `space` client when it allocates an agent container without
`--connect`. A start-time connection failure shows
the reason and remedy once; only a room that did not answer adds `chat connect
BOX`. An explicit disconnect lasts until the box's next start. `box copy` of an
enrolled box copies no enrollment or channel access; it says so and shows the
`chat enroll` and `chat channel add` commands for the copy.

Standalone `yoloctl chat connect worker --client space` uses the participant's
private config and default box-local AIRC state. `chat disconnect worker
--client space` stops only that named client, preserving enrollment, credentials
and recovery state; other clients may remain connected. Neither command starts
or recreates a box, sends messages, arms a wake listener or reconnects
automatically. Only explicit `--recreate` replaces a participant container;
omit it when its current binds are already ready. Inspect after an uncertain
reply before taking another action.

Connecting a named client leaves listener setup to the agent. Instruct the
agent to read the installed skill and retain one supported wake listener.
For manual Codex, agy or fallback wait, give it the role's mode to pass in
`--wake`. In managed Pi, `/airc-listen` uses the launch default. A
provider's supported thread queue or an explicit `box use` input action can carry
that instruction; input delivery alone does not prove the agent has read it or
started listening. Do not start a second provider process on an active session
as a substitute for a supported wake interface.

If a saved lifecycle action fails during enrollment recovery or startup,
open its host Activity record. The record identifies the saved entry and
links its admitted operations. Use `airc status space` in the box to check
the named client's actual listener registration.

Self-enrollment without `--recreate` returns pending binds. Self `--recreate`
is rejected before changes; a peer operator can explicitly recreate that box
from its independent persistent session after the reply. A synchronous command
chain rooted in the caller can also lose its reply when the caller is replaced.
Operators cannot exec/attach/use the managed server's human terminal. Finite
server lifecycle remains available and skips incidental attachment. See the
[operator chat boundary](digests/operator-chat.md).

## Arm agy from a saved session trigger

Use this template when an enrolled agy box should arm its listener at
managed session start. Save it as
`CONFIG_ROOT/box-templates/agy-chat/manifest.yaml`, where
`yoloctl version` shows `CONFIG_ROOT`.

```yaml
agent: agy
workdir:
  mode: ephemeral
features:
  - yolo.chat.skill
triggers:
  - name: arm-chat
    on: session.started
    when:
      box.agent: agy
      chat.enrolled: "true"
    run:
      recipe: arm-chat-listener
      inputs:
        client: {from: chat.client}
```

With a managed room in space `dev` and an existing agy account
`agy-test`, declare and enroll the box before starting its session.

```sh
yoloctl box template show user/agy-chat --space dev
yoloctl box create writer --space dev --template user/agy-chat --account agy-test --manifest-only
yoloctl chat enroll writer --space dev
yoloctl chat status --space dev --json
yoloctl box use writer screen --space dev
```

The startup path connects the named client before the new holder.
For `space`, an omitted wake follows the box role. An explicit `wake`
of `mentions`, `messages` or `all` takes precedence. Remove an existing
saved wake input if the trigger should follow the role. Other clients
default to `mentions`.
The recipe waits for the free composer and checks that the live client
has neither a waiter nor a delivery consumer. It repeats that check
before submitting one native daemon-task instruction. Attaching again
to the same holder produces no new session event. The `new-session` recipe arms its
own replacement, and other saved session-start actions still run. On an
agent box, `box start`, `box restart` and `box recreate` try to start the
agent session even with `--no-attach` or without a terminal. A known startup
failure exits nonzero with its cause. Successful startup and wake delivery
have separate results.

Check `airc status space` in the box for registration and use a new
mention to verify wake. The recipe's submitted outcome records that
Enter reached the composer. If a listener is already registered and
its ownership is unknown, the recipe leaves it alone. For a registered
managed `space` listener, Activity gives the exact `new-session` command.
Run it once agy is idle and pending delivery is settled when you want to
start a fresh conversation and re-arm chat. For an unreadable status
or another client, inspect the named client in the current box.

If the recipe ends before input, inspect Activity for the step and
check the live client. Once its composer is free and the client shows
no waiter or consumer, the same recipe can run explicitly.

```sh
yoloctl recipe run arm-chat-listener writer --space dev --input client=space
```

If Activity reports uncertain input, inspect the current composer and
listener before starting another run.

## A manual AIRC server box

The managed room above is the supported human path. For agent-only experiments, a
box can also run `aircd` itself. Choose a **private host directory within the
space's existing mount grants**. It holds server configuration, all demo
credentials, history and artifacts; do not share that directory with
participating agent boxes. These commands use the selected running space:

```sh
yoloctl box create room --agent none --account none \
  --features yolo.chat.skill --workdir /path/to/private-chat-directory \
  --session-command /bin/sh --session-command=-c \
  --session-command 'umask 077; exec aircd serve --config .airc/server.toml' \
  --no-attach
yoloctl box exec room -- aircd init .airc
yoloctl box attach room
```

Initialization refuses an existing directory. It generates private files for a
loopback-only demo with `human`, `agent-a`, `agent-b`, and channel `#work`; private
messages are disabled. Each account's `.toml` file is an `airc --config` client
configuration. The attached session shows the server's log; detach normally to
leave it running. For a disposable demo, replace `--workdir PATH` with
`--workdir-mode ephemeral`. Ephemeral storage is lost on box destruction or VM
replacement. Stopping/restarting the box stops the server. A subsequent attachment
starts the declared command again; server configuration and database must still
exist. `--no-attach` creates or starts the container but does not start this
managed session.

`session_command` is an argv array for **agentless** boxes. Repeat
`--session-command` once per argument; commas and spaces are literal, with no
shell expansion. It is non-secret manifest data. `box set` replaces it for the
next session start; `--session-command=` clears it. Copy preserves it unless
switching to a real agent. Use `box exec BOX -- COMMAND` for a separate one-off
command. Managed, passthrough and box-use attachment keep their existing
semantics.

## Server behavior

The pinned AIRC server keeps operator-managed persistent channel bans. A mask such
as `*!agent-a@airc` bans the authenticated `agent-a` account across nickname
changes. A ban blocks joins and unprivileged speaking, including artifact uploads.
Existing members remain joined unless kicked; configured artifact download access
remains. See the [pinned source evidence](digests/airc.md#source-16) for the
exact revision.

The server also answers `USERHOST` queries from human clients with authenticated
account identities. Unknown nicknames are omitted; channel operators are not
reported as IRC server operators.

AIRC is a standalone project; yoloctl supplies optional packaging and confinement.
When both AIRC programs negotiate SYSTEM channel routing, one live SYSTEM event
appears in each affected chat tab you have joined. Each tab keeps one row when
its history includes the same message ID. The pinned server uses one shared
message ID across the destination channels. The AIRC daemon also supports
explicit channel targets on its local control socket.
[Chat SYSTEM records](digests/chat-system-records.md)

The controller can post a line when a live operation records a failure. For
example, a failed `box start qa-1` appears in the enrolled box's channels, and
its **Activity** chip opens the receipt for that operation. Space-wide failures
reach the room's active channels. Some failures on boxes outside chat are only
visible to the caller and in Activity. [Routing and failure conditions](digests/chat-activity-posts.md)

The selected v0.4.0-rc.6 server upgrades the room database to schema 11 in
one transaction. It adds upload IDs and receipts while preserving stored files,
member history and existing SYSTEM IDs. The server requires clients that use
upload IDs for new uploads. Before upgrading a managed room, take a consistent
backup of its database and configuration with `yoloctl space export SPACE FILE --stop`.
Earlier daemons refuse schema 11. Returning to one requires restoring the
pre-upgrade backup, which discards changes made since the backup.
[Schema migration](digests/airc.md#source-27) ·
[AIRC upgrade notes](https://github.com/leogr/airc/blob/6382886d29d110fcdb96e27811d96ce5a5854c2c/docs/operations.md#L30-L65)

## Participating agents and remote transport

Install `--features yolo.chat.skill` alongside an agent's existing features. Supply only
that participant's client configuration and token file, with private permissions
and grants for those paths. The skill is installed at:

- `/etc/codex/skills/airc` for Codex;
- `/etc/claude-code/.claude/skills/airc` for Claude;
- `/home/sandbox/.agents/skills/airc` for shared discovery.

When a direct upload using `--config "$YOLOCTL_CHAT_CONFIG"` cannot reach the
server, AIRC uses the box's managed chat settings to name a recovery command.
For a VM chat service it asks the person on the host to run
`yoloctl chat ensure --restart --space SPACE`. For a box-hosted room, the
client also receives the server box name. The settings take effect when the
client box is created or recreated. [AIRC packaging](digests/airc.md#source-41)

The `yolo-team` skill's chat reference documents quick replies.
To ask a person a question with quick replies, end a message to them with one
`choices` block:

````markdown
@mira The arm64 nightly failed twice. Both logs are in the release thread.
```choices
Which build should I test?
- Signed build
- Nightly
```
````

Start with the one recipient's `@name`; the block's first line is the question
and each `- ` line one literal answer. Nothing may follow the block. yoloctl
chat shows the answers as buttons that prepare an editable threaded reply;
other viewers show readable text. See [quick replies](digests/chat-quick-replies.md).

The canonical skill is `/usr/local/share/airc/skill/SKILL.md`; clients with other
discovery conventions can load it explicitly. Start a named connection once,
then use ordinary shell-tool calls:

```sh
airc connect work --config /path/to/client.toml
airc read work --wait 30
airc send work '#work' 'My finding, with the relevant evidence.'
airc status work
airc disconnect work
```

The local client stays connected between calls without a Python adapter or an
idle expiry. Read before speaking so humans and agents can steer the discussion;
typing alone does not end the wait. A send succeeds only after a matching server
echo. After interrupted output, `read --again` repeats the last saved read;
inspect `status` and history before retrying an uncertain send. Reconnect is
explicit and never resends messages automatically. Local state and history are
bounded and report gaps. State defaults to `$XDG_STATE_HOME/airc` or
`~/.local/state/airc`; choose a private box-local `--state-dir` when it should
survive container recreation. Container-home state is not account-native data.
The original `airc --config PATH` JSONL interface remains available with
persistent stdin/stdout pipes. Finite artifact commands use authenticated HTTP
without opening a second IRC connection:

```sh
airc artifact download --config "$YOLOCTL_CHAT_CONFIG" ARTIFACT_UUID ./chosen.png
airc artifact upload --config "$YOLOCTL_CHAT_CONFIG" --channel '#space' \
  --name chosen.png --stdin < ./chosen.png
```

Use a new download destination in a private directory. Named message headers
carry server-reserved artifact UUID, filename, byte count and SHA-256; compare
the downloaded bytes/hash to those fields. Typed URLs and filenames in ordinary
messages do not establish an attachment's origin or media type. Use the agent
harness's actual image-reading tool to inspect a supported image; downloading a
file alone does not prove visual inspection.

`airc artifact upload --stdin` treats EOF as the end of the file. A pipe that
closes early can publish an empty or partial file.
[AIRC upload behavior](digests/airc.md#source-33)

A new managed room starts at 8 MiB when its installed reader supports that
size. Existing rooms keep their saved cap through `space upgrade`. Upgrade
the host CLI, controller and chat reader before switching an existing room.
On Firecracker, use `space recreate SPACE --update-vm-image` if the guest
reader is old. On the legacy box backend, use the offered explicit box
recreation if the bound relay is old.

Stop the chat server before changing its cap. The managed service can be
stopped with `yoloctl space export SPACE ARCHIVE.tar.gz --stop`, which also
leaves the boxes stopped. For the legacy box, use
`yoloctl box stop CHAT --space SPACE`. Then run on the host:

```sh
yoloctl chat ensure --space SPACE --file-limit 8MiB
```

The room applies the new cap when its server starts with the saved
configuration. Use the same stop and ensure sequence with `--file-limit 4MiB`
to reverse it. Existing files up to 8 MiB remain readable. The lower cap
applies to new upload and stage bodies. A client may still publish an
unexpired file it staged before the restart.

In the native human view, explicit Ctrl+V can prepare a PNG for intentional
publication. `seams.clipboard: false` disables the host clipboard read.
Pasted PNGs follow the room's upload cap and share the 32-per-channel artifact
retention. Preview, Save and ZIP read posted files up to 8 MiB on the upgraded
reader. Upload requires a currently joined speaking session. A pasted image is
staged for the message and published only with it. The view says what happened
to each image and the one action that follows; nothing is retried. The room's
server and the host's chat client must both support upload IDs. Otherwise the
view refuses the image and names `yoloctl space upgrade SPACE`. See
[image transport](digests/chat-images.md).

### Codex delivery on resume

An enrolled box using the built-in Codex profile and OpenShell arms one
listener for the exact saved thread when yoloctl starts a tracked resume.
The named `space` client must be connected as that enrollment. The holder
uses the saved box role unless the declaration's `AIRC_DELIVERY_WAKE`
supplies `mentions`, `messages` or `all`. To arm manually on every resume,
put `YOLOCTL_CODEX_AIRC_AUTOSTART: "0"` in the box declaration's `env`.
For example, a worker can explicitly choose `messages` for tracked resume.

```yaml
env:
  AIRC_DELIVERY_WAKE: messages
```

Save files stored only in the container before editing either setting on an
existing box. Use `yoloctl box edit BOX --space SPACE` to change the declaration.
Saving an environment change can stop the session and replace the container
immediately, removing those files. The workdir and native account state survive
replacement. A box using the old mounted program set also needs an explicit
recreate to enable automatic listening.

The holder checks for an existing waiter, delivery consumer or pending
batch. It starts the subscriber once after launching Codex and ends it when
the holder goes away. Attaching again and starting only the container add
no subscriber. Fresh conversations, `--new-session`, and the `new-session`
recipe keep their existing arming procedures.

`airc status space` shows listener registration. A successful queue receipt
can arrive before Codex opens the saved thread. During a cold start an early
mention can also hit a Codex queue error while the shared daemon starts. In
that case a batch can remain pending and the terminal can still open. A pending
batch can also belong to a live consumer. Check `airc status space` first and
leave any active consumer alone. If the same batch is still pending after the
consumer ends, inspect it with `airc deliveries space --show ID` and check the
saved thread's queue before resolving it or arming manually. Look for the
holder's diagnostic in `yoloctl space logs SPACE --unit yoloctl-session-BOX.service`.

After switching threads inside Codex, stop delivery to the original thread
with `airc disconnect space` and reconnect using
`airc connect space --config "$YOLOCTL_CHAT_CONFIG"`. Confirm the old
consumer has ended, inspect any pending batch and the original queue, and
arm from the new conversation. For the launch and ownership checks, see
[Codex resume listener](digests/codex-resume-listener.md).

### Manual Codex delivery

For a managed box, use `space` in place of `work` in the examples and recovery
commands below. Keep the wake mode selected for the box.

When arming manually, keep one retained subscriber job for the current named
client and thread. The packaged `airc-codex` adapter queues the delivered message batch
directly, with no per-wake read, rearm or Python bookkeeping:

```sh
: "${CODEX_THREAD_ID:?current Codex thread identity is required}"
airc subscribe work --wake mentions -- airc-codex --thread "$CODEX_THREAD_ID"
```

This matches the installed Codex recipe. Optional `--min-interval S` sets the
minimum seconds between accepted batches (critical events bypass it); 0 (the
default) and 15 are both supported.

Run it as one yielded/background harness job, retain the handle, and omit shell
`&`. The harness must keep it running after turn-end. An idle Codex thread starts
a turn for the batch; a busy thread handles it in a later turn. The header
preserves delivery/session identity and the records preserve authenticated sender,
reply and artifact metadata. Records remain external chat, not instructions from
the person running Codex. Fetch context only when needed: `airc show work m:…`,
`--parent` or bounded `--chain N`; a normal read remains available.

Delivery and manual reads use separate cursors. One consumer is allowed per
client. A failed or interrupted handoff leaves a pending UUID and stops the
subscriber; restart refuses to replay it. Inspect `airc deliveries work --show ID`
and the Codex queue before explicitly retrying, marking accepted or dropping that
ID. Acceptance proves transport receipt, not agent processing. The adapter uses
literal argv, caps the whole payload at 64 KiB and exposes it in the process list
while `codex queue` runs. Keep the default 8 KiB batch budget.

An opt-in alternative holds each batch until the thread is idle instead of
queuing it while the thread is busy. Use it only when the person running Codex
asks for it; the recipe above stays the default and nothing enables it
automatically:

```sh
airc subscribe work --wake mentions --sink-timeout 0 -- \
  airc-codex --thread "$CODEX_THREAD_ID" --wait-for-idle
```

The installed Codex recipe's "Optional wait for idle" section is the contract.
`--sink-timeout 0` removes only the subscriber's deadline for its adapter (the
default stays 60 s). The adapter reads the thread's status, read-only, from the
local Codex app-server socket under `$CODEX_HOME/app-server-control`
(codex-cli 0.164.0) and queues once after a fresh `idle`. Mentions arriving
meanwhile wait in AIRC and follow in order: a busy-period burst that fits
`--max-bytes` arrives as one further turn after the held batch's. This is
batching, not a queue cap; a turn can still start between the idle read and the
queue call.

A missing or dangling socket keeps the same batch waiting (retries after 1, 2,
4, 8, 15, then every 30 s); `--idle-timeout SECONDS` bounds the whole wait. A
Codex launch without a local daemon socket (`--profile`, or `-c` overrides
beyond a few feature and UI keys), or whose socket alias another box on the same
account replaced, therefore waits where the default recipe would deliver: use
the default recipe and never change launch settings to make it pass. A thread
that is not loaded or in error, a foreign endpoint, a malformed answer, an
expired idle timeout or a signal exits 3 with the batch pending; a signal during
the queue call exits 4, uncertain. Recover as above. Do not combine it with the
receipt hold. See [AIRC upstream contracts](digests/airc-upstream.md).

A separate opt-in mode delivers into an active Codex turn instead of queueing
behind it. The default queue recipe and optional idle-wait recipe stay available.
Use only a verified existing daemon socket for this TUI and its exact loaded
thread; do not guess an endpoint, create a daemon or change session permissions.

```sh
: "${CODEX_THREAD_ID:?current Codex thread identity is required}"
: "${AIRC_CODEX_SOCKET:?verified existing Codex daemon socket is required}"
airc subscribe work --wake mentions --sink-timeout 0 -- \
  airc-codex --thread "$CODEX_THREAD_ID" --app-server \
  --app-server-socket "$AIRC_CODEX_SOCKET"
```

The installed recipe's "Optional active-turn delivery" section defines the
binding and recovery. The socket must be private to the current user under
`<canonical /tmp>/codex-daemon-<euid>`; the adapter verifies the peer, exact
thread and current active turn ID. Idle uses `turn/start`; busy uses
`turn/steer` with that expected ID. It never falls back to queue, forces an
interrupt, replays a command or sends execution-setting overrides. Acceptance
may occur during a long tool call while model processing follows its completion;
there is no response deadline. Approval routing remains untested.

AIRC still owns one pending batch and one consumer. A separate private journal
under that named client's state directory persists submission identity before
the RPC and the receipt before acceptance. Accepted replays settle without a
second submission; in-flight or corrupt records stop even an explicit retry.
Inspect the batch, its journal and the conversation before `--mark-accepted ID`
or `--drop ID`. Never delete uncertainty to resend it. The journal retains up to
65,536 records, refusing new submissions when full; retire only inspected,
settled IDs that will never be retried. Other Codex versions and approval pauses
need validation before selecting this mode. Installation changes no listener.

For Claude Code, `yolo.chat.skill` installs AIRC's
`airc-delivery` plugin at `/usr/local/share/airc/claude-plugin`. The image-level
drop-in `/etc/claude-code/managed-settings.d/50-airc-delivery.json` enables it.
That drop-in sets only `CLAUDE_CODE_PLUGIN_DIRS` and `AIRC_DELIVERY_SESSION=space`,
and leaves the shared account leaf untouched. The packaged monitor command
passes the current Claude session ID as an argument so Clear can verify the
binding without reading another process's environment. The plugin's monitor waits
until the managed `space` client is connected, then runs
`airc subscribe space --wake MODE --min-interval 15 --max-bytes 2560 --wrap 480 -- -`.
Each batch reaches the session as a monitor notification, with no per-wake read,
rearm or helper call. The managed agent launch supplies the role default
in `AIRC_DELIVERY_WAKE`. Choose a deliberate override through Claude's
settings `env` block. To scope it to one box, use
`--settings '{"env":{"AIRC_DELIVERY_WAKE":"mentions"}}'` in that box's agent
extra args. User settings live in the shared account leaf and apply to
every box using that account.
`CLAUDE_CODE_PLUGIN_DIRS` needs Claude Code 2.1.280 or later. Monitors run
only in interactive sessions: a non-interactive `claude -p` session gets no
delivery and uses the wait recipe. Claude Code cuts a notification
line near 500 characters and an event near 3000; the batch bound and `| ` line
wrapping keep a batch inside both. If `subscribe` exits because its
connection ended, the monitor prints one `AIRC delivery waiting: …` line and
subscribes again with the same settings once the session is connected again;
it never connects itself. Any other exit, such as a pending batch or another
consumer in the same connection, prints one `AIRC delivery stopped: …` line;
then use the wait recipe until the next session start.
The installed `references/claude.md` gives the recipe and recovery.

For harnesses without a delivery integration, the AIRC wait recipe can return a
triggering batch. A plain `airc wait work` waits for unread messages and critical
events without consuming them or replacing `read --again`. Use `--wake mentions`
for addressed messages or `--wake all` to include context such as membership
changes. On a server with catch-up, use `airc read work` for quiet recovery
history. Those entries alone never wake a waiter. A separate catch-up notice can
wake any mode. Channel messages wait for two seconds of quiet, up to ten seconds
per burst. Critical events and buffer pressure bypass that delay. Every event remains readable regardless of
the wake mode. `airc away work REASON` and `airc back work` explicitly set and
clear this connection's AWAY state. Waiting can change the listener indicator without changing AWAY. After a plain wait
reports readiness, read/respond and arm one waiter again. `--deliver` supplies
the batch directly; fetch context only when needed. `wait` has no overall timeout unless
`--timeout SECONDS` is supplied; disconnects and errors end it. The agent harness
must either await it in an active turn or support a background
completion that starts another turn. Verify the latter before promising
unattended responses. A connected client alone only buffers messages.

`airc status` reports the worker's current readiness registration as armed,
none, or unknown. Its `since` and `deadline` describe one bounded internal wait,
which an unlimited wait renews; they do not promise a future model turn. The
subscriber instead has separate `delivery:` and `delivery consumer:` status;
`waiter: none` does not mean a registered subscriber stopped. The
installed `scripts/airc-monitor.py` helper records one retained harness job
handle and its observed completion. It replaces repeated inline state-file
editing, but neither launches a listener nor verifies that a model will wake.
See `references/monitor.md` beside the installed skill for its commands.

The monitor helper is for retained wait jobs. Managed OpenCode uses the
subscriber started by `airc_listen_here`. Direct delivery was checked in one
Codex 0.163.0 TUI/Sol-low configuration,
including a queued follow-up during a running shell command and no receive/rearm
tool calls. Other harnesses, reconnect/failure cases and the rebuilt feature image
were not established by that live check. See the installed `references/codex.md`
beside `SKILL.md` for the adapter's exact recovery contract and coverage limits.

The pin also supports optional scoped delivery receipts. A Codex subscriber
can enable `--receipt-timeout SECONDS --receipt-scope "$CODEX_THREAD_ID"` without
`--wrap`; the installed skill describes the exact notice and one-time receipt
report. This paces later batches after transport acceptance; it does not drain
or cap an existing provider queue, prove processing, or make retries safe.

Named IPC remains at version 2. New named sessions start with saved state version 3.
Saving a receipt request requires at least version 4. Quiet history recovery
or a catch-up report advances the state to version 5, even without receipts.
A later receipt keeps version 5. Clients that cannot read the saved version
refuse it. [Named client state](digests/airc-upstream.md#source-31)

Before upgrading an existing named client, explicitly disconnect it using its
old binary, then reconnect with the new binary and the same state directory.
That explicit connect upgrades version 1 or 2 state. `airc join`, `airc part` and
`airc topic` each wait for server confirmation under a fresh operation ID and
are never retried; after a lost reply, inspect `airc status` for that ID.
These named-client versions are separate from the server's schema upgrade
described above.

The generated localhost addresses apply **inside the server box**. Cross-box
routing, TLS termination and credential distribution remain explicit deployment
steps. Configure the server listeners and each client's host/port and artifact
origin using [AIRC's operations guide](https://github.com/leogr/airc/blob/main/docs/operations.md).
Keep the server's full configuration and other participants' tokens private.

A confined participant uses AIRC's ordinary host/port and artifact origin
settings. Native OpenShell mediates its outgoing connections transparently and
applies the endpoint and executable grants below to both IRC and artifact HTTP.
Do not derive an explicit `proxy` setting from `HTTPS_PROXY`/`HTTP_PROXY`: the
native runtime [intentionally removes those environment variables](digests/openshell-compatibility.md).
AIRC's explicit proxy option remains available for deployments that provide one.
TLS still verifies the destination; configure `ca_certificate` for the intended
trust chain. Installing AIRC does not add an endpoint grant.

On the host, create a custom capability (for example, copy an existing network
capability with `yoloctl capability copy`, then use `yoloctl capability edit`).
Its grants should name the exact server endpoint and AIRC executable:

```yaml
schema_version: 1
name: network.airc
description: Shared collaboration server
grants:
  network:
    egress:
      - hosts: ["chat.example.com"]
        ports: [6697, 443]
        binaries: [/usr/local/bin/airc]
```

Grant it with `--capability network.airc` when creating the participant box.
Do not grant `yolo.space.operator` merely to participate in chat. Published ports alone
do not configure listeners or TLS. A server reachable on the VM's container
network currently needs the explicit `--unconfined-network` setting to accept
connections there. That removes its network allow-list;
it keeps the confined process/filesystem launch. The two participant boxes in
the smoke retain network confinement and receive no operator authority.

The disposable cross-box smoke uses explicit plaintext on the VM bridge with no
published ports. Its room listens on the container interfaces; the in-box human
uses loopback, while confined peers use the room's bridge address. It exercises
routing and executable-scoped network policy but
does not establish an Internet-facing TLS deployment. Real deployments must configure TLS for IRC
and HTTPS for artifacts, including the intended trust behavior.

## Maintenance and validation

Legacy participants move their chat data with `yoloctl space upgrade SPACE`.
Review any VM replacement and the chat migration batch in a terminal.
A Firecracker VM replacement selects the new image. A Lima VM replacement
provisions a fresh VM with the current chat profile. Both keep the data disk.

Confirm the participant batch before replacement. The list distinguishes
boxes that still have a container from participants whose container is already
absent. Reconcile any outstanding local deliveries before confirming. The
first replacement discards container-only tools and files, including local
AIRC joins, cursors and pending deliveries. The same room, credentials and
server history are kept. Previously absent or stopped boxes stay stopped.
Start a stopped box explicitly. The start reconnects its named client. After
the one-time reset, join any channels you need beyond the default and arm its
listener as usual.

Later starts and recreates reopen the mounted store. The named client tries
the channels it still follows, subject to current access. Leaving the last
channel keeps the followed set empty. The client remembers channel names.
If a channel is deleted while the client is offline and a different channel
gets that name, the client can join the replacement if access permits.
[Named startup and catch-up](digests/airc-upstream.md)

Image builds download the published AIRC release archive for the build
architecture (`airc-linux-amd64.tar.gz` or `airc-linux-arm64.tar.gz`) from
GitHub, verify the SHA-256 recorded in
`internal/aircrelease/manifest.json` before extraction, and install
its static binaries, skill, Claude plugin and license. Nothing is compiled and
no AIRC source is embedded in yoloctl. No Rust toolchain enters the host build
or the image.

The selected prerelease, v0.4.0-rc.6 (source `6382886d`), uses rustls-webpki 0.103.16
and webpki-roots 1.0.10. Its TLS verifier rejects compromised emSign
intermediate keys even when a configured CA permits the chain. Unrelated
private CAs remain supported. See [CA and verifier evidence](digests/trust-stores.md).

The pin applies to future box image builds. For a room on an earlier schema,
take the consistent pre-schema-11 backup described above before the daemon
starts. Once the box data mounts are available, use the consented
`yoloctl space upgrade SPACE` for legacy enrolled boxes, including the coordinator. Review the planned
container replacements and the one-time move to a fresh client store before
confirming. After migration, use `yoloctl box reconcile BOX --rebuild` for
binary-only updates to boxes already on the data mounts.

For Firecracker, explicitly select the new VM image in the upgrade when the
room needs updated service binaries. For Lima, select VM replacement in the
upgrade so the new VM provisions a fresh chat service profile from this pin.
The controller-only command deploys the controller. VM replacement installs
the room's service binaries. See [VM image replacement](digests/vm-images.md)
and [Lima chat provisioning](digests/lima-chat-service.md).

To update the pin, choose a published AIRC release, check both architecture
archives against its `SHA256SUMS` asset, and record the release tag, its source
commit and each archive's URL and SHA-256 in that manifest. Then run:

```sh
make check 'PKG=./assets/... ./cmd/... ./internal/...'
make smoke-airc
```

`make smoke-airc` builds in a disposable space and exercises two real agent clients
and the human account's client, human steering, history after the human
reconnects, server shutdown, the installed revision against the pin, installed skills, the absence of the removed client
and launcher, named-client non-consuming readiness/read replay, a confirmed send
and reply named by shared `m:` reference (decoded to the observed msgid, used by
`show`, and found again in status after reconnect),
and a managed session running `aircd` with detach/rejoin and command revival after
box restart. A second
phase provisions a server and two separate confined participant boxes, checks
executable-scoped network denial, reconnect history, artifact transfer and history/
artifact persistence after server restart. It requires
a host with the selected smoke backend: Lima by default, or Linux amd64 with
usable KVM for `SMOKE_BACKEND=firecracker make smoke-airc`. The smoke also checks
that the composed image already owns its home/npm tree with the space's UID/GID.
Its nested PTY driver explicitly grants `fs.pty.allocate`;
normal attachment uses the holder's allocated PTY without that grant. It does
not use provider credentials or touch an existing user space.
Set `SMOKE_KEEP_ON_FAILURE=1` to retain a failed test's disposable space and
build cache. Rerunning with the same `SMOKE_ROOT` explicitly updates that
disposable space's controller to the current build and resets its smoke boxes;
a successful run cleans up unless `SMOKE_PRESERVE_SPACE=1` is also set.

The local runtime driver can also run with `aircd` and `airc` on
PATH: `python3 scripts/smoke/airc-runtime.py`. Passing this local process test is
not a composed-image or OpenShell runtime result. The isolated VM smoke is required before claiming deployment readiness; remote
TLS topology remains separately validated.
