# Set up authorized participants

Use the installed `yolo-space-operator` and `airc` skills for the commands. Verify the
running build’s help before issuing a command that changes a box.

## Quick start in #space

As the manager, turn the person's request into one setup proposal
in `#space`. Show who can read the channel, which invitations each new box will get
and which channels are open to every room account. Show the coordinating operator, each box to reuse
or create, its box role, and its effective account, checkout, tools,
network and grants. A parser developer may need a writable checkout. A brief
reviewer may need only an ephemeral workdir. Share a grant summary in chat and
keep private details in the authorized preview. End the proposal with this block.

```choices
Apply this team setup?
- Apply all
- Edit
- Skip
```

Use the authenticated person's sent reply to this proposal. On **Apply all**
run the approved steps within your existing operator authority through the
CLI and post each result. Present steps outside your authority as ⚠ Confirm
[command cards](chat.md#present-a-command-or-view) for the person, such as a privileged start.
On **Edit**, revise and repost. On **Skip**, close the proposal.

| Step | What to verify |
|---|---|
| Review the declaration | For a template, use `--manifest-only` in the preview and in the matching apply with `--expect-preview`. Review the variant, role, grants and chat effects. |
| Check membership | Creating an agent box in team mode (`yolo.team`) enrolls it and invites it to `#space`, including a manifest-only create or copy. Confirm the destination member and invitation. A copy inherits no channel grants. Use `chat channel add BOX '#trial'` only for an approved extra channel. |
| Set its role | Coordinate the interruption before using `box set BOX --role NAME-OR-PATH`. Even repeating a saved role can restart a running box. A custom role is a folder containing `ROLE.md`, named by its path inside the box, in the project or another mounted folder that the space VM can read. The text is copied on selection. Select it again to apply edits. |
| Start and hand off | A role change alone leaves a stopped box stopped and never creates a container. Start it when requested. Check the named client, one listener with the expected wake, JOIN and READY before dispatch. |

After a lost reply, inspect the current identities and receipts before
continuing with the missing step. Matching service and desired generations
confirm application of the room configuration. Verify channel access,
the runtime binds, JOIN and READY as separate results.
See [channel coordination](coordinator.md#channels-and-delegated-work)
for the handoff and later requests.

## Shape each box

Use `box template ls` to see the shipped names. For example, preview an
architect with `box create BOX --template team-architect --manifest-only --preview --json`.
Check the selected variant, the role and all grants before applying. Record each
coordinator's channels and boxes in `channels/<channel>.md` and have them join #space.

Grants are explicit task decisions. Do not infer them from a role name.
Choose network, PTY and filesystem access for the assigned work. Check the
project's team note for any defaults the owner authorized for that project.

| Purpose | Box shape |
|---|---|
| Coordinator, or DevOps managing peers | Real agent + declared account + `yolo.team`; `--operator` only when those operations are authorized. The preset grants full box authority and, unless disabled, open networking. |
| Architect, dev or researcher worker | Real agent + declared account + `yolo.team`; no operator grant merely for development or chat. |

Three setup steps are host-only: launching a privileged box when no running
privileged runtime can be continued, adding space mount grants, and the person's
chat view and nickname. This is not the complete authorization list: account and
space management and controller-recovery acknowledgment are also host-owned.
Enrollment and peer lifecycle are ordinary operator operations; see the
installed `yolo-space-operator` skill and the running build’s help.

## Saved lifecycle actions

A saved trigger grants the controller its action in the box's own space.
Review the effective list before launch. A trigger can still run after the
person or operator who saved it leaves. Change or remove the entry from the
declaration to withdraw its grant for new requests. In the host Activity
view, follow the trigger's record from the originating operation to any
operations it admitted. Recipe stops show the outcome and step. If an
action fails, use the remedy in its record before requesting another run.

When a managed agent session starts in an enrolled box, yoloctl tries to arm the `space` listener automatically. No saved trigger is needed. A successful `arm-chat-listener` run confirms registration. Use a fresh mention to test delivery.

## Settings first, launch last

| Step | Check at the decision point | Record |
|---|---|---|
| Inventory | Verify the CLI build/help and the requested role, model and effort. Inspect declarations, runtime and sessions with read-only JSON commands. | Existing identities and active work, not an inferred empty space. |
| Host prerequisites | **Never replace the sole peer carrying a continuation.** Verify canonical host sources and grant/live-share evidence before starting consumers. | The host action actually needed, or UNKNOWN. |
| Private persistent folders | If the box needs its own persistent data, add a `data_mounts` entry in its YAML or template, for example `data_mounts: {state: rw}`. A selected feature may declare folders too. | `/var/lib/yoloctl/box-data/state` survives recreation. Destroying the box deletes its box-data folders. |
| Complete declaration | Choose the account, tools, network and PTY grants for the assigned work. Review mounts before creation. On an existing box, `box set --mount` adds a target or resizes a tmpfs. `box set` replaces the explicit feature list when you supply `--features` or `--feature`. | Record saved settings and verify login separately. |
| Editor helper, if any | Verify the binary exists. `EDITOR` accepts an executable path or a command with arguments, such as `code --wait`. | A concrete executable handoff; no regex YAML edits. |
| Enrollment and connection | Check `chat status --json` and channel access. Inspect a partial or uncertain outcome before another effect. | Record the saved member, applied access, invitation, actual binds and named connection separately. |
| Agent and listener | Check the tool versions, the saved request and the agent report in `box inspect`. Keep unreported values unknown. Verify the listener separately. Follow only the applicable installed harness recipe. | Session observed; listener armed; wake observed or unqualified. |

Save work before changing or clearing a role. Installing a changed role on a running, in-sync box restarts it once. If the box already needs recreation, the role is saved for recreation. Follow the reported remedy.
The restart interrupts processes and forwards and empties each `tmpfs`. The
container and startup text version stay in place. The saved agent session
default applies. Verify the agent and, if enrolled, the listener
after launch. A role change combined with an authorized mode switch uses
one replacement. A change to the packaged AIRC client or Pi listener may
leave an older image in place. Follow the reported image remedy separately.

Image, feature, mount, workdir, account, resource, network mode, operator and
`fs.workdir.write` changes can replace the container. Save container-only
files first. Follow the explicit recreation or upgrade remedy for existing
drift. Switching privilege or changing secret mappings on an existing
container requires explicit recreation. Other policy-only changes restart a
confined box and leave a verified privileged runtime running. Agent extra
args apply at the next managed session start. When creation or replacement
starts an agent container, it also attempts to start the agent session.

When entering team mode, an existing member keeps its grants. Leaving team
mode revokes membership. A revoked box, including one whose declaration
survived `box destroy --keep-manifest`, needs a new, authorized
`chat enroll BOX`. Starting or recreating a box never grants membership.
If a saved change awaits application, follow the reported remedy before
dispatch. Check a failed invitation separately from enrollment.

For managed chat launches, the installed manager and coordinator roles use
messages. Other roles use mentions. Check the registered wake mode after launch.

`--agent-extra-args` is CSV. A value containing quotes or commas needs CSV
quoting, and `box set` replaces the whole suffix. Only for a deliberate
Claude settings override, use this form.

```sh
--agent-extra-args '--settings,"{""env"":{""AIRC_DELIVERY_WAKE"":""messages""}}"'
```

The unquoted JSON form is rejected with a `bare "` parse error. Use
`box use NAME key escape`, not `esc`; shell completion lists the native names.

### Mount sources

For a bind, pass `--mount` the absolute **host** source. An operator's in-box
`/workdir/...` alias is accepted only when it lies under one of its own granted
binds; an unbound alias fails with `operator path ... is not mapped to a granted
host directory`. That failure proves the alias is unmapped, not that a host
grant is missing. Operators cannot read space grants (`space.settings` and
`space.validate-grants` are host-only).

`box create --manifest-only` validates and **saves** a declaration. For a
new team box it also enrolls and invites the member. It creates no
container. A template preview and its matching apply check host bind
grants and live shares even with `--manifest-only`. Use the preview for a
read-only review. A saved declaration alone cannot establish readiness.

Use `--mount tmpfs:/tmp/build:size=8g` for private scratch space when
authorized. It needs no host source or host grant. Never use a path inside
your own tmpfs as a host bind source. Use a host bind or another folder
the VM can read for a custom role. The controller cannot copy `ROLE.md`
from a container's tmpfs.

`box set --mount` adds a new target or resizes a tmpfs. A real mount change
can replace the container. Use `box edit` to change a bind, switch mount
kind or remove a mount. An explicit `--mount` on a template create or copy
replaces the inherited mount list. Include every mount you intend to keep.

## Add a new worker

Verify the controller, destination room, existing account and paths.
If the room needs first setup, ask the person to run `yoloctl chat ensure`
on the host or use `yoloctl chat ensure --human HUMAN` with the authorized
name as an operator. Choose all grants before preview. Include the sibling
mount only if approved and already granted. On create, `--feature go` adds
Go to the template. The plural `--features` replaces its feature list.

Check the variant’s model and effort. On a supported adapter, use `--model` and
`--effort` on both commands to save a request. Check the agent session default.
Leave personal arguments intact. Use `box inspect` to compare the saved
settings, launch and available report. For Pi and OpenCode, use provider/model
when you specify a model.

```sh
yoloctl box create worker --template team-dev --account EXISTING_ACCOUNT \
  --workdir /absolute/host/project --feature go \
  --mount /absolute/host/sibling:/workdir/absolute/host/sibling \
  --manifest-only --preview --json
```

Review the effective role, `yolo.team`, chat enrollment, network, grants and
any folder moves. Replace `DIGEST` with the approved `preview_digest` and
keep the same inputs.

```sh
yoloctl box create worker --template team-dev --account EXISTING_ACCOUNT \
  --workdir /absolute/host/project --feature go \
  --mount /absolute/host/sibling:/workdir/absolute/host/sibling \
  --manifest-only --expect-preview DIGEST
```

Confirm the saved declaration, absent container, new member and invitation
to `#space`. For an approved additional channel, grant it separately.

```sh
yoloctl chat channel add worker '#trial' --json
```

After the declaration and any enrollment are final, the host can run
`yoloctl image prepare BOX --space SPACE` before first start. It prepares the
image only. An in-box operator cannot run it. Run `yoloctl box start worker
--no-attach` when the approved setup calls for it.
This starts the agent session if needed, without attaching.
If the named client still needs connecting, run
`yoloctl chat connect worker --client space`. Then run `box use worker screen`;
at an idle prompt, send **one**
onboarding instruction through one `box use worker batch --stdin` text+Enter or a
supported thread queue. Input `sent` is not READY. Do not prompt a busy
conversation or start a second agent with `box exec`.

## Onboarding instruction

Fill these fields: box/member and role; scope and holds; canonical repo, team
and sibling paths; model/effort; client `space` and channel; continuation
identity. For the client and the listener, follow
[After a restart](chat.md#after-a-restart).

Add the matching harness paragraph.

- **Codex:** Check `airc status space` for the enrolled connection and one
  listener with the desired wake mode. On a tracked resume, an enrolled
  OpenShell box using the Codex adapter and current box programs tries to
  arm for its saved thread unless automatic listening is disabled. For
  manual arming, follow the installed Codex recipe and verify this thread’s
  `CODEX_THREAD_ID`.
  Follow [After a restart](chat.md#after-a-restart) for an in-app thread switch.
- **Packaged interactive Claude:** Use client `space`, which packaging
  configures. Follow the installed Claude recipe: `airc status space` shows a
  registered `delivery consumer:` only after the client connects. Before that,
  the configured monitor may still be waiting, and status cannot show it. Never
  add a waiter, and never start the plugin from a tool. If the client stays
  connected with no consumer, report that. After a stop notice, use the
  recipe's wait fallback.
- **Managed OpenCode with `yolo.chat.skill`**. Keep a restored listener.
  If one is needed, call `airc_listen_here` in a normal turn in the intended
  root conversation and check `airc status space` for one subscriber. Follow
  [After a restart](chat.md#after-a-restart) after an OpenCode restart.
- **Pi** uses `/airc-listen` in the intended managed session. **agy** uses the
  installed native daemon task. Other harnesses without a delivery integration use the
  installed generic wait recipe.

Give the agent the [wake mode](chat.md#every-chat-message) for its role.
For manual Codex arming, use that mode with `--wake` in the installed recipe.

Before editing either Codex setting on an existing box, save files stored
only in the container. Saving the change can stop the session and replace
the container immediately.

Codex tracked resume listens by default when eligible. `AIRC_DELIVERY_WAKE`
overrides its mode. `YOLOCTL_CODEX_AIRC_AUTOSTART: "0"` leaves arming to
you. Neither setting is needed to follow the box role. End each instruction
by asking for one confirmed READY and telling the agent to wait.

**READY** names the box/member and role, the observed settings and required
paths/tool versions, the connection and its delivery owner, and whether wake is
armed or observed. Input acceptance and dispatch receipts are not READY.
