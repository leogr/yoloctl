---
name: yolo-space-operator
description: Inspect, create, run, or manage yoloctl boxes and administer the current space's managed chat for the user's authorized task.
---

Use the ordinary `yoloctl box ...` CLI. Start with `yoloctl box list --json`
and `yoloctl box inspect NAME`; use a subcommand's `--help` for its current
flags. The same commands work from the host and from an enabled operator box.

Inside a box, authority covers box operations and explicit managed chat
administration in the current running space.
It includes other existing accounts, stronger box capabilities, delegation
through `yolo.space.operator`, and destroying workloads. Use that authority only for
the user's task. It does not grant space, account, catalog, or host management.

- To create a related workspace, use `yoloctl box copy SOURCE NEWNAME --no-attach`.
  Copy duplicates settings, not files. Host workdirs remain shared; an ephemeral
  workdir starts empty. The selected account shares its native agent state.
- Use `--account NAME` only for an existing account appropriate to the task.
  There is no implicit account creation. Inspecting a box never proves an
  account's credentials are safe to expose.
- `--workdir .` and relative mount sources inside an operator box map through
  its actual project binds. Ephemeral or private account paths cannot become
  host shares. New host mount grants require the user on the host.
- For a bind, pass `--mount` the absolute host source. A `/workdir/...` alias works
  only under your own granted binds; an unmapped alias is refused, which does
  not prove a grant is missing. You cannot list space grants. A template
  preview and its matching apply check host binds against live shares,
  including with `--manifest-only`. Use preview for a read-only review.
  A manifest-only apply saves a declaration and can change chat access.
- For private scratch space use `--mount tmpfs:/tmp/build:size=8g`. It has
  no host source. A path inside it cannot supply a host bind or the VM's
  copy of a custom role. On create from a template or copy, supplying
  `--mount` replaces the inherited list. On `box set` it adds a target
  or resizes a tmpfs. Use `box edit` for other mount changes.
- Use `yoloctl box exec NAME -- COMMAND ...` for a separate confined command.
  `box attach` joins the persistent agent session; it is not command execution.
  Prefer `--no-attach` for creation in automation.
- Use `yoloctl box session BOX` to find running exec IDs. To watch one,
  use `yoloctl box attach BOX --exec ID`. The view is read-only and closes
  independently of the exec. Add `--interactive` only when authorized to send
  input to an exec that already has a PTY. Input acts as the exec's user,
  which can be VM root in a privileged box. An initiator can allow replay
  from the beginning with `yoloctl box exec --share BOX -- COMMAND …`.
- Use `box set` for settings or `box edit` to edit the declaration.
  The editor rejects a stale save. Read the planned effect before proceeding.
  If application fails, check what was saved and what is running. Follow the
  specific remedy. The old container may retain permissions until stopped or
  successfully updated.
- Setting or clearing a role can restart a running box, even on a repeat. If the box already needs recreation, the role waits for recreation. Select a custom
  role again to apply edits to its text. Save active work before any stop.
  A restart interrupts processes and forwards and empties declared `tmpfs`
  mounts. It keeps the container and prompt version and uses the normal
  saved agent session default.
  A role change alone leaves a stopped box stopped and an absent box absent.
- Image, effective feature, mount, workdir, account, resource, network mode,
  operator and `fs.workdir.write` changes can replace the container. A switch
  into or out of team mode replaces an existing container once, even with
  a role change. Save container-only files first. Existing drift can require
  an explicit `box recreate` or host upgrade. A privilege switch or secret
  mapping change on an existing container still needs explicit recreation.
- Other policy-only changes restart a confined box. A verified privileged
  box keeps running for those changes alone. Agent extra args apply at the
  next managed session start. Use CSV quoting in `--agent-extra-args` for values containing
  quotes or commas, for example `'--settings,"{""env"":{""K"":""v""}}"'`.
  When a command creates or replaces an agent container and starts it,
  it also tries to start the agent session.
- A lost connection may leave an operation applied. Keep its reported request
  ID, inspect the target before retrying, and ask a host operator to query
  `yoloctl space operation SPACE ID`. Do not automatically repeat destructive
  or non-idempotent commands.
- Stopping a `box use`/`box attach` client, or closing its output, never pauses
  the space. Once its setup is authorized it finishes without the client and
  may start the session afterwards. A signal before the attachment starts
  ends the client with status 75; check `box session BOX` before retrying.
- Stopping or destroying your own box can cut off the reply. Revoking one
  operator does not undo boxes or delegated operators it already created.

If the controller reports a version mismatch or an unavailable space, report
its suggested host action. A refusal or a box reason (`program_set_damaged`)
that names `yoloctl space recreate`, such as a damaged copy of the box
programs, is a host action too: report it with the cost it states to the
person, whose decision it is. Do not modify
infrastructure, disk files, or account storage to work around it.

## Model and effort

Save a model, an effort or both in the box. Saving leaves a running conversation
alone. When yoloctl requests a new conversation it sends your settings where the
agent supports them. On managed resume it asks the agent to restore the previous
conversation. Your extra arguments follow the managed arguments. The agent
decides how to handle them and can reject a conflict. In `box inspect` you can
compare the saved request, available launch details and what the agent reported.
If the requested model does not exist, the agent can reject your first message
or answer with a different model. You may see no warning before you send it.

Use `box set BOX --model MODEL --effort LEVEL` to save a request. Leave the
person’s extra arguments intact. They follow all managed arguments, even on
resume. Claude and agy can reuse a supported pair reported for that
conversation. When requesting a new Codex conversation, yoloctl puts the saved
model and effort defaults in `requirements.toml`. Use --agent-session=new to
request a new conversation, even with --agent-session-default=unmanaged. The
saved default stays unchanged. Save work before restarting. For Pi and OpenCode,
use provider/model when you specify a model.

yoloctl looks for an exact model ID, then a family match in the known provider’s
catalog. A family can select a different ID after an update. A value marked “not
mapped” has no verified match. Use the full ID to request a particular model.
For Pi and OpenCode, include the provider even for a family name. For example,
use `--model github-copilot/gpt-5.6-sol`. If a saved name lacks the provider,
upgrade keeps the name and tells you which box to correct before starting it.
With --agent-session=unmanaged the box can start without that correction because
yoloctl leaves the saved model and effort out. Use `box set BOX --model
PROVIDER/MODEL` or clear it with `box set BOX --model=`.

## Administer managed chat

Use the ordinary CLI from the operator box; routine setup and enrollment do not
need host commands. The selected controller must already be running and match
the helper build. Start with `yoloctl chat status --json`.

These are separate examples. Choose the authorized operation for the
observed state.

```sh
yoloctl chat ensure --human person
yoloctl chat enroll worker --channel '#trial' --connect --client space
yoloctl chat disconnect worker --client space
yoloctl chat revoke worker
```

The first setup needs the human's name explicitly. Subsequent ensure calls
retain that identity without `--human`.

A new agent box in team mode (`yolo.team`) is enrolled and invited to `#space`. This includes
team copies and `--manifest-only` operations. A copy gets a fresh identity in
the destination room. It inherits no credentials or channel grants.
Manifest-only creation saves the declaration without a container.
Verify membership and the invitation before granting other channels with
`chat channel add BOX CHANNEL`.

Switching into team mode enrolls a first-time participant. An existing
member keeps its grants. Leaving team mode revokes that member even if
the box keeps the chat tools. Both forms of `box destroy` attempt revocation
and remove box data. Check any cleanup warning. `--keep-manifest` retains
the declaration. A revoked member stays revoked across start, recreate and
a return to team mode. Restore access only with an authorized
`chat enroll BOX`. A fresh membership has a new client store.

Manual enrollment needs `yolo.chat.skill`, included by `yolo.team`. It
leaves the container and session as they are. Add `--connect` for a running
box. For a new member, choose invitations with `--channel` or omit it for
`#space`. For a box that is already a member, use `chat channel add BOX CHANNEL`.
`chat revoke` accepts a box name for its active membership or a member ID
from status. A 32-character lowercase hexadecimal argument is always an ID.
Verify the ID when a name has been reused. Revocation removes access,
disconnects that member's clients and clears its private chat files.

`enroll --connect` connects the named client only after enrollment and invitations succeed;
the default client is `space`. Client options are checked before enrollment.
If connection fails, enrollment remains saved. `--client` requires
`--connect`. The agent establishes its delivery consumer or waiter using its
installed AIRC skill.

For a solo participant with separately approved chat access, declare all
settings first. Check each outcome before proceeding.

```sh
yoloctl box create worker --agent codex --account EXISTING_ACCOUNT \
  --workdir /absolute/host/project --features go,yolo.chat.skill \
  --manifest-only --no-attach
yoloctl chat enroll worker --channel '#trial' --json
yoloctl box start worker --no-attach
```

| Participant state | Next action |
|---|---|
| Membership saved, service application pending | Inspect `chat status --json`, then use `chat ensure` for the pending change. |
| Member active, invitation failed | Check current access. Grant only the missing approved channel with `chat channel add BOX CHANNEL`. |
| Declaration saved, membership absent | Check the immutable box ID and enrollment authority. For a compatible or absent runtime, use `chat enroll BOX` if approved. |
| Running, enrolled and bound; client stopped | `chat connect BOX --client space`; no replacement. |
| Matching client connected | Keep it; repeating `connect` is refused, not an ensure. |
| Stopped, enrolled, in sync | `box start BOX --no-attach` starts the agent session if needed. On success, connect only if needed and check the listener. |
| Missing or stopped privileged box | Host launch only. |
| Unknown state or uncertain reply | Stop and inspect; never retry from an error alone. |

Connect/disconnect acts on one named AIRC client in a running enrolled box,
using the writable AIRC store selected for that membership. It never changes
membership, starts/recreates the box, sends messages or arms an agent wake
listener. Disconnect affects only the chosen client; another named client may
remain connected. Use the existing AIRC skill for reads, sends and one supported
delivery consumer or waiter. There is no automatic reconnect or retry after an uncertain reply.
Never copy tokens/configs between boxes or ask for the human credential.

Human chat view/nickname and low-level recovery remain host-only. Use
`chat ensure` to start and apply the managed service, and ordinary participant
clients for conversation.

Only the host can restart a managed chat service with yoloctl chat ensure --restart --space SPACE. This disconnects everyone and keeps the room’s history, memberships and credentials.

## Read plan usage

Read an agent's plan usage (quota) from `yoloctl box show BOX --json`, or
`yoloctl box list --json` for every box: `conversation.observed.plan` gives
each window's used percent and reset, and when the agent reported it.
Each box shows its own report. When comparing boxes in the same space, use the
newest report time for each account and agent. Do not type `/usage` or `/status` into a box
or run a recipe to read it. A box whose agent has not reported a plan has no
reading; say so.

## Interact with an existing agent

Use this procedure when the user's task calls for sending prompts or keystrokes
to another box's persistent agent session:

For finite operations, prefer the built-in helper:

```sh
yoloctl box use NAME screen
yoloctl box use NAME text "Please review this change"
yoloctl box use NAME text --stdin < prompt.txt
yoloctl box use NAME key enter
yoloctl box use NAME wait --wait-timeout 5s
yoloctl box use NAME history --limit 50
yoloctl box use NAME batch --stdin < requests.jsonl
```

It preserves JSON ready/session/client records and responses, then detaches.
It has attach's ensure semantics: it may start a session or restart a stopped
box. Agent autoupdate is skipped by default. `sent` means the session holder
queued the input, not that the agent read or executed it. Inspect before input
and after uncertain delivery; never blindly resend.
Wait obtains this attachment's baseline and reports changes/settling, not agent
completion. A timeout response still includes the current observation. Do not
reuse a revision from a different attachment.

Batch accepts 1..32 existing JSON requests (at most 256 KiB total), each with a
distinct correlation ID; blank/whitespace-only lines are rejected. All input is
read and validated before attaching;
requests run in order, stopping on the first rejection. An optional detach must
be last. Wait without `since` uses the batch's last screen/wait, or emits a fresh
baseline screen first. Batch is not atomic against another participant's input.
For example, a text request followed by key enter submits once on one attachment.
The default overall deadline is two minutes including session startup (`--timeout`,
at most ten minutes), plus bounded receipt cleanup. Printed per-action results
remain valid if attachment receipt cleanup later times out. No Python helper or
terminal PID handling is needed.

For ongoing response-driven interaction, use `yoloctl box attach NAME --box-use` with a long-lived subprocess and
stdin/stdout pipes. This managed frontend restores the shared screen locally and
returns compact JSON observations on request. The user and other agents can
stay attached and interact with the same session. It follows their geometry.
`--passthrough` remains a separate compatibility mode; do not combine the flags.

- Read the initial `ready` record (interface version 1, session and client IDs).
  Send one JSON request per line with a unique correlation `id` and an `op`:

  ```json
  {"id":"1","op":"screen"}
  {"id":"2","op":"text","text":"Reply with OK"}
  {"id":"3","op":"key","key":"enter"}
  {"id":"4","op":"wait","since":1,"timeout_ms":30000,"settle_ms":100}
  {"id":"5","op":"history","offset":0,"limit":50}
  {"id":"6","op":"detach"}
  ```

- Inspect the screen before sending input. `text` inserts text without Enter;
  `key` uses the session's current keyboard modes. Use `modifiers:["ctrl"]`
  with `key:"key_c"` only when an interrupt is intended. Multiline text requires
  the application's bracketed paste mode. Text is limited to 16 KiB.
- Pass the actual last screen/wait `revision` as `since` for changed rows.
  Apply rows by their zero-based index when `full:false`; replace the displayed
  window when `full:true`. Cursor and `start_row` use absolute screen indices.
  Responses cap text at 32 KiB and 200 rows and flag truncation. Fetch history
  only when needed; its offset counts backward from the newest retained line.
- Prefer bounded `wait` requests to repeated polling. A settled screen or
  timeout does not prove the agent finished. Read the resulting response.
  Commands are processed in order; a pending wait delays subsequent requests.
- `input.peer_revision` and `last_peer` report another attachment's activity,
  including agent peers. Inspect changed drafts/output and decide whether to
  hold or continue. These are advisory signals, not ownership or permission;
  simultaneous input can still mix. Do not infer another participant's intent
  from activity alone.
- `sent` acknowledges forwarding, not execution. IDs do not deduplicate actions.
  After uncertain delivery, inspect before sending again. `detach`, stdin EOF
  after queued requests, or process termination leaves the agent running;
  verify the session afterward. No PTY or PID lookup is needed for this mode.

When using the existing compatibility frontend, follow this PTY procedure:

1. Inspect the box and its session state. `box attach` can start a missing
   session and restart a stopped box; it is not a read-only viewer. Attachments
   share input and terminal geometry with other viewers.
2. Run `yoloctl box attach NAME --passthrough` in a long-lived terminal tool
   with a PTY. Retain the tool's session handle for input/output and identify
   the local attach process PID for cleanup; these are different identifiers.
   Passthrough is useful for captured terminal interaction. Default managed
   attachment remains preferred for human use and full screen restoration.
3. Drain the initial bounded replay, which can still be large and contain ANSI
   controls. Limit displayed output and inspect the current prompt or dialog
   before typing. Do not interrupt existing work unless the task requires it.
4. Send the prompt through the terminal handle, then send Enter (`\r`) separately.
   Inspect the result: the application may buffer pasted text or require an
   additional confirmation. Send another Enter only when the visible state
   calls for it. Read the fresh agent response; echoed input or replay alone
   does not prove success. Do not blindly resend a prompt after a timeout.
   For a connectivity test, request a unique acknowledgement without tools,
   file changes or additional agents.
5. Detach by sending SIGTERM to that exact local attach process
   (`kill -TERM PID`). Typing Ctrl+C into the PTY sends input to the agent and
   may interrupt its work. Do not exit the agent or stop the box to detach.
   Wait for the local client to exit, then verify with `box list --json` that
   the target session remains running.
