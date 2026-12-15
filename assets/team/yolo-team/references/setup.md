# Set up authorized participants

Use the installed operator and AIRC skills for the commands. Verify the
running build’s help before issuing a command that changes a box.

## Quick start in #space

As the [manager](../roles/manager/ROLE.md), turn the person's request into one setup proposal
in `#space`. Show the channel and who could read it, including `#space` access
from new room enrollment. Show the coordinating operator, each box to reuse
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
[command cards](../SKILL.md#present-a-command-or-view) for the person, such as a privileged start.
On **Edit**, revise and repost. On **Skip**, close the proposal.

| Step | What to verify |
|---|---|
| Declare a new box | For a template, use `--manifest-only` in the preview and in the apply bound by `--expect-preview`. Keep the reviewed inputs. Check the declaration and absent runtime. |
| Enroll and grant access | Enroll a new member with `chat enroll BOX`. Confirm the declaration and exact member ID with `#space` access. For another channel, add the current member using the reviewed channel ID and fresh generation. A box with an active enrollment goes straight to the missing channel grant. Confirm the exact ACL and that `applied_generation` matches `generation`. |
| Set its role | Review the template’s selected variant and role before applying. For an existing box, use `box set BOX --role NAME-OR-PATH`. A custom path is the box-side folder containing `ROLE.md`. The next managed session reads it through the startup instructions. |
| Start and hand off | If the plan calls for a running box, use the named start step after access and the role are set. Check the private chat binds, then observe JOIN and READY. A pre-existing container can have applied membership and still need recreation for its binds. Show that as a separate explicit choice. |

After a lost reply, inspect the current identities and receipts before
continuing with the missing step. A matching server generation proves the ACL
even when the container is absent. Track the bind, role acknowledgment, JOIN and READY
as separate results. See [channel coordination](coordinator.md#channels-and-delegated-work)
for the handoff and later requests.

## Shape each box

Use `box template ls` to see the shipped names. For example, preview an
architect with `box create BOX --template architect --manifest-only --preview --json`.
Check the selected variant and all grants before applying. Record each
coordinator's channels and boxes in the team note and have them join #space.

Grants are explicit task decisions. Do not infer them from a role name.
Choose network, PTY and filesystem access for the assigned work. Check the
project's team note for any defaults the owner authorized for that project.

| Purpose | Box shape |
|---|---|
| Coordinator, or DevOps managing peers | Real agent + declared account; `--operator` only when those operations are authorized. The preset grants full box authority and, unless disabled, open networking. |
| Architect, dev or researcher worker | Real agent + declared account + `yolo.chat.skill`; no operator grant merely for development or chat. |

An ordinary box uses the Rust OpenShell helper by default. To keep Go for that box, set `openshell_helper: go` in its declaration, or create it with `--openshell-helper go`. An existing box switches to the Rust helper when it is recreated; until then it keeps its current helper. Recreation ends its sessions and loses files stored only in the container.

Three setup steps are host-only: launching a privileged box when no running
privileged runtime can be continued, adding space mount grants, and the human
chat view/nickname. This is not the complete authorization list: account and
space management and controller-recovery acknowledgment are also host-owned.
Enrollment and peer lifecycle are ordinary operator operations; see the
installed operator skill and the running build’s help.

## Saved lifecycle actions

A saved trigger grants the controller its action in the box's own space.
Review the effective list before launch. A trigger can still run after the
person or operator who saved it leaves. Change or remove the entry from the
declaration to withdraw its grant for new requests. In the host Activity
view, follow the trigger's record from the originating operation to any
operations it admitted. Recipe stops show the outcome and step. If an
action fails, use the remedy in its record before requesting another run.

For an enrolled agy box, bind `client` from `chat.client` in the saved
`session.started` action for `arm-chat-listener`. Omit `wake` for the
box role. Check Activity for submission and `airc status space` for
registration. Use a fresh mention to check wake.

## Settings first, launch last

| Stage | Check at the decision point | Record |
|---|---|---|
| Inventory | Verify the CLI build/help and the requested role, model and effort. Inspect declarations, runtime and sessions with read-only JSON commands. | Existing identities and active work, not an inferred empty space. |
| Host prerequisites | **Never replace the sole peer carrying a continuation.** Verify canonical host sources and grant/live-share evidence before starting consumers. | The host action actually needed, or UNKNOWN. |
| Private persistent folders | If the box needs its own persistent data, add a `data_mounts` entry in its YAML or template, for example `data_mounts: {state: rw}`. A selected feature may declare folders too. | `/var/lib/yoloctl/box-data/state` survives recreation. Destroying the box deletes its box-data folders. |
| Complete declaration | Choose the account/auth route and required tools; choose network and PTY grants required for the assigned work. Put mounts, features and args in the first declaration or one `box set`. | Desired settings saved; credential presence is not login success. |
| Editor helper, if any | Verify the binary exists. `EDITOR` is one executable path and cannot carry arguments. | A concrete executable handoff; no regex YAML edits. |
| Enroll and connect | Use the shortest state-appropriate command below. Inspect a partial or uncertain outcome before another effect. | Saved membership, applied binds and named connection, separately. |
| Agent and listener | Observe the actual model/effort (the `Conversation:` line of `box show`) and tool versions; set them with `/model` in the session when they differ, and re-check after every restart/recreate. Follow only the applicable installed harness recipe. | Session observed; listener armed; wake observed or unqualified. |

Not every later change forces replacement. Image/feature, mount, workdir,
account, resource, network and operator changes recreate the container, and so
does a capability change that flips the workdir between read-only and writable
(`fs.workdir.write`). Other policy-only changes restart a confined box and leave
a proved privileged runtime running. Agent extra args apply at the next managed
session start. When a command creates or replaces an agent container and
starts it, it also tries to start the agent session. Use `--manifest-only` to
save a new declaration without starting the box.

A listener update that changes `yolo.chat.skill` or `pi` changes the
image of every box with either feature, including Pi without chat.
Follow the explicit recreation remedy for an existing container with
image drift. Save container-only work first. Recreation ends sessions
and loses files stored only in the container. After launch and arming on
an enrolled box, check `airc status space` for one listener with the
expected mode. A later role-only change needs no recreation.

`--agent-extra-args` is CSV. A value containing quotes or commas needs CSV
quoting, and `box set` replaces the whole suffix. Only for a deliberate
Claude settings override, use this form.

```sh
--agent-extra-args '--settings,"{""env"":{""AIRC_DELIVERY_WAKE"":""messages""}}"'
```

The unquoted JSON form is rejected with a `bare "` parse error. Use
`box use NAME key escape`, not `esc`; shell completion lists the native names.

### Mount sources

Pass `--mount` the absolute **host** source. An operator's in-box
`/workdir/...` alias is accepted only when it lies under one of its own granted
binds; an unbound alias fails with `operator path ... is not mapped to a granted
host directory`. That failure proves the alias is unmapped, not that a host
grant is missing. Operators cannot read space grants (`space.settings` and
`space.validate-grants` are host-only).

`box create --manifest-only` validates and **saves** a declaration. It skips the
live-grant preflight that runs at materialization. Use it only for a declaration
you intend to keep; never as a read-only probe or proof of a live share.
`box set` has no `--mount`; an existing box needs an explicitly reviewed
`box edit`, not an invented flag or generic regex tool.

## Add a new worker

After verifying the running controller, existing account and intended paths:

```sh
# First room setup only; later ensure omits --human and keeps the identity.
yoloctl chat ensure --human HUMAN
yoloctl box create worker --agent codex --account EXISTING_ACCOUNT \
  --workdir /absolute/host/project --features go,yolo.chat.skill \
  --mount /absolute/host/sibling:/workdir/absolute/host/sibling \
  --manifest-only
yoloctl chat enroll worker --json
```

Add the mount only when the task needs it and its grant exists. Choose any
additional network or PTY grants before launch. Add the assigned
model/effort args (Claude `--model`/`--effort`, Codex `-m`, agy `--model`) as
defaults for a new conversation. See
model and effort on resume. Do
not set a Codex effort with `-c model_reasoning_effort=…`: that override runs
Codex without its daemon, so chat shows no effort
(Codex reporter). Add explicit capabilities. Check enrollment. After the
declaration and any enrollment are final, the host can run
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

## Enroll yourself through a peer

Self `chat enroll --recreate` is refused before any write. Sequence:

1. Save your handoff and exact conversation/thread ID.
2. Apply **all** settings, plus any explicitly authorized temporary resume args.
3. Self-enroll without `--recreate`, **last**. While chat binds are pending, a
   `box set` with valid changed settings can save them and then fail with
   `managed chat bindings changed; explicit box recreate required`. Unchanged
   values are not saved again, and validation errors fail before saving, so
   inspect the declaration rather than assume either outcome.
4. Confirm an authorized peer is onboarded and listening in its **independent
   persistent managed session**. A synchronous `box exec peer` chain still
   depends on your box.
5. The peer runs `box recreate SELF --force --no-attach`. After it succeeds,
   run `chat connect SELF --client space` if needed and confirm the intended
   conversation is idle in `box use SELF screen`.
6. The peer clears the temporary args only after verifying the intended
   session. Then it submits the saved continuation once.
7. The restored agent checks its connection, listener and wake mode. If it
   needs to arm, it follows its installed harness recipe.

If a set already failed, the peer inspects the saved declaration rather than
repeating it. Claude resumes its tracked conversation; a Codex exact-thread
resume needs explicit authorization and observation. See
conversation identity.

## Onboarding instruction

Fill these fields: box/member and role; scope and holds; canonical repo, team
and sibling paths; model/effort; client `space` and channel; continuation
identity. Check `airc status space` first. Keep a connected client and follow
[Chat stopped?](../SKILL.md#chat-stopped) for a stopped one. Check the
consumer's wake against the box role or requested override. A channel
assignment alone doesn't change the box role. With an unset or custom role
use `mentions`. For manual Codex, agy or fallback wait, substitute that mode
in the installed command. Leave an active consumer alone. Inspect pending
delivery before arming.

Add the matching harness paragraph.

- **Codex:** Check `airc status space` for the enrolled connection and one
  listener with the desired wake mode. On a tracked resume, an enrolled
  OpenShell box using the built-in profile and current box programs arms for
  its saved thread. For a fresh conversation or a box that needs manual arming,
  follow the installed Codex recipe and verify this thread's `CODEX_THREAD_ID`.
  Follow [After a restart](chat.md#after-a-restart) for pending delivery or
  an in-app thread switch.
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
- **Pi** uses `/airc-listen` in the intended managed session. **agy** uses
  its saved `arm-chat-listener` action or the installed native daemon-task
  procedure. Other harnesses without a delivery integration use the
  installed generic wait recipe.

Give the agent the [wake mode](../SKILL.md#every-chat-message) for its role.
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
