# CLI selection and availability

[FACT] Host and in-box operator clients use the same Cobra box definitions,
flags, aliases and completion callbacks. Host selection uses explicit space
flags/positionals, nonempty `YOLOCTL_SPACE`, global context, then `default`, in
that order. Operator/native scope remains fixed. The full TUI pins its own default and can
switch it through its space menu after confirming local tab closure. A
successful `space create SPACE` from its palette moves it to SPACE: at once
when its own space does not exist and no tab is open, otherwise after that
confirmation. `box create NAME` chooses
the space before resolving account defaults. `box run` and root `run`/`ps` are
unavailable; use named `box create`, `box attach` and `box list`. [1](#source-1) [2](#source-2) [24](#source-24)

[FACT] A host command that requires an absent named space reports
`space "NAME" does not exist` and exits with status 1. VM SSH and boot logs
can still inspect a retained legacy Lima VM. Retained Firecracker or libkrun
metadata without a bootstrap requires recovery. The host checks saved metadata
without starting a VM. `space logs --host NAME` can still
read historical records for that name. [1](#source-1) [19](#source-19)

[FACT] A missing named box reports `box "NAME" does not exist in space
"SPACE"`. Commands that require the box exit 1. An idempotent `box stop`
prints the message as a notice and exits 0 after applying its existing cleanup
rules. Retained containers keep their existing recovery and log paths.
[41](#source-41)

[FACT] Host-only `box cp BOX:PATH DEST|-` recovers retained container files
from running or stopped boxes through a running matching controller, without
starting the box. `box copy` still copies settings only. An existing writable
host directory can receive files even when its parent refuses staging.
Filesystem destinations use constrained staging and publication. `-` emits
the upstream tar unchanged.
Operators cannot use this endpoint. [34](#source-34)

[FACT] Command warnings, notices and mutation-result prose go through the
shared logger to stderr; data tables, JSON, dry-run plans and raw session
streams keep their writers. Clipboard-policy attachment warnings use the same
logger without rerouting application bytes. Routed mutations report outcomes after the final
controller reply; host lifecycle steps finish after cleanup. Typed unknown
results retain their text/status without invented retry or hold guidance.
[27](#source-27)

[FACT] Host `space create` and stopped `space set` accept
`--nested-virtualization auto|on|off`. Existing absent preferences mean auto.
Before VM boot, eligible macOS Lima vz/aarch64 instances enable it automatically.
Other Lima auto routes explain why yoloctl did not enable it. Explicit off
silences that notice. For Lima, `space show` distinguishes the saved preference,
instance-file value and current host eligibility. Firecracker skips the notice,
and `space show` explains that nested KVM depends on host KVM support and the
guest kernel. [31](#source-31)

[FACT] New space names, including import destinations, use 1–16 ASCII
characters: an alphanumeric first, then alphanumeric, dot, underscore or hyphen.
Existing longer names remain usable. New macOS Lima spaces use
`~/.config/yoloctl/lima`; each records its home in the bootstrap, while absent
fields preserve the legacy location. Explicit home overrides remain supported;
Linux storage selection is unchanged. No automatic migration occurs.
Lima placement also refuses overlaps with existing spaces' host grants,
naming the conflicting space and path; creating a space never silently stops
or remounts another space.
[20](#source-20)

[FACT] Box names use 2–63 ASCII characters: an alphanumeric first, then
alphanumerics, `.`, `_` or `-`, excluding reserved infrastructure names.
Create and copy reject invalid names before controller selection, including
`--manifest-only`; manifest validation enforces the same box rule. Other entity
kinds retain their one-character minimum. Existing one-character box declarations
fail validation; they are never silently renamed or deleted. [1](#source-1)

[FACT] `box create --operator` is a creation-time convenience: it adds the
operator and agent chat features and defaults networking to unconfined.
Explicit network/workdir choices and extra features survive; the stored
declaration has no expanding operator role. Automatic enrollment follows effective team mode.
The same shared flag is available through shell and palette completion.
[5](#source-5)

[FACT] Repeat `box create --secret KEY[:ENV]` to request account secrets for
one box. `box set --secret` adds mappings. Use `box edit` to remove or
remap a rule. `box copy` inherits the references and uses the destination
account. Explicit flags replace the list, and `--secret=''` clears it.
`box show` and its JSON show requested names. On an existing container, apply
the changed list with `box recreate`. [40](#source-40)

[FACT] `box list` shows `PROMPT` and `box show` prints `Prompt:`. Both
JSON forms carry `prompt_text`. A solo or team installation reads
`different` if its mode or version differs. A version difference alone
causes no drift, recreation offer or reconcile effect.
Only full `box show` reports a damaged private copy or an unavailable Codex
projection, with its remedy. [1](#source-1)

[FACT] Before upgrading, keep the yoloctl version that created your backup. You need it
to import a backup containing a box with schema_version 1. Run `yoloctl space
upgrade SPACE` on the host. Export the space again after upgrading. The upgrade
updates valid box declarations to schema_version 2 and changes
agent_session.resume to agent_session.default, mapping last to keep, never to
new and manual to unmanaged. Update templates and scripts too. Replace
--agent-session-resume with --agent-session-default and use the new values.
Replace --new-session with --agent-session=new. [36](#source-36)

[FACT] Until now yoloctl left the conversation to the agent in a box that has no
agent_session setting and whose extra arguments choose a conversation, for
example --continue or --resume. After the upgrade such a box uses keep: yoloctl
asks for the box’s conversation and your arguments follow. The agent can reject
the conflict and not start. To keep the old behaviour, run `yoloctl box set BOX
--agent-session-default=unmanaged`. [36](#source-36)

[FACT] An ordinary create with the helper omitted installs Rust. Explicit
`--openshell-helper go` selects Go. A copy inherits the stored choice,
including omission. Inspect distinguishes the desired and installed helpers.
[50](#source-50)

[FACT] `box template ls` lists built-in names and `user/NAME` references.
`box create --template REF --preview --json` reviews the selected variant and
its grants. Apply the same inputs with
`--expect-preview` to bind creation to that review. Use `--variant NAME` to
choose explicitly or `--manifest-only` for a declaration. `box set --role`
applies a changed role to the installed startup text. An in-sync running box
restarts and launches its agent with the saved agent session default. A stopped
box keeps its container stopped;
a missing container installs the selection at first creation. A box with
recreation drift saves the role and names the recreation remedy. Repeating an
already-installed selection does nothing. [47](#source-47)

[FACT] Save a model, an effort or both in the box. Saving leaves a running conversation
alone. When yoloctl requests a new conversation it sends your settings where the
agent supports them. On managed resume it asks the agent to restore the previous
conversation. Your extra arguments follow the managed arguments. The agent
decides how to handle them and can reject a conflict. In `box inspect` you can
compare the saved request, available launch details and what the agent reported.
If the requested model does not exist, the agent can reject your first message
or answer with a different model. You may see no warning before you send it.
yoloctl looks for an exact model ID, then a family match in the known provider’s
catalog. A family can select a different ID after an update. A value marked “not
mapped” has no verified match. Use the full ID to request a particular model. [59](#source-59)

[FACT] With --agent-session-default=keep, yoloctl asks for the box’s conversation when
available and requests a new one otherwise. With --agent-session-default=new, it
requests a new conversation on each launch. With
--agent-session-default=unmanaged, the agent chooses the conversation, model and
effort. Your extra arguments do not change the setting. Use
--agent-session=keep, --agent-session=new or --agent-session=unmanaged to
override any default for one launch. Start and attach leave a running box up.
They join a live session without applying or saving the override. On a box with
--agent-session-default=unmanaged, `yoloctl box restart demo
--agent-session=new` requests a new tracked conversation with the saved
settings. The next ordinary launch uses --agent-session-default=unmanaged again.
Restart interrupts work and clears tmpfs contents. Set agent_session.default to
keep, new or unmanaged. A box without this setting uses keep. A template or copy
can supply a default. Use --agent-session-default= to clear it. A launch
override changes neither the declaration nor any copies. [13](#source-13) [59](#source-59)

[FACT] For Pi and OpenCode, include the provider even for a family name. For example,
use `--model github-copilot/gpt-5.6-sol`. If a saved name lacks the provider,
upgrade keeps the name and tells you which box to correct before starting it.
With --agent-session=unmanaged the box can start without that correction because
yoloctl leaves the saved model and effort out. Use `box set BOX --model
PROVIDER/MODEL` or clear it with `box set BOX --model=`. [59](#source-59) [60](#source-60) [61](#source-61)

[FACT] When yoloctl requests a new conversation, it gives OpenCode any saved
model and usable effort as defaults. OpenCode can still use another model, even
for the first message. On resume, OpenCode chooses. If the saved conversation is
missing, OpenCode can start a new one with that ID and its own defaults.
[63](#source-63)

[FACT] For Pi, yoloctl splits `provider/model` at the first slash and passes
the provider and model separately. Pi passes effort as `--thinking`.
The agent can use a later argument, reject a duplicate or treat an argument as
prompt text. For example, Pi’s mcp command can become prompt text after managed
flags. [60](#source-60)

[FACT] Save a model with `box set BOX --model MODEL`. A model label can include its
effort. The agent handles any extra arguments you supply. With
--agent-session=unmanaged, yoloctl leaves out the saved model and effort. [59](#source-59) [62](#source-62)

[FACT] Codex can use a native model instead of both box defaults, including with Ollama
or LM Studio. If your provider uses different model names, save the full model
ID it lists. To pass a single empty argument in a shell, use
`--agent-extra-args='""'`. To clear the list, use `--agent-extra-args=`. [59](#source-59)

```sh
yoloctl box copy source demo --agent-session-default=unmanaged --agent-session=new
```

[FACT] Each `box create --env KEY=VALUE` sets one nonsecret entry and leaves
other template env keys alone. [47](#source-47)

[FACT] Use `box create` or `box set` with `--triggers` to replace the saved
list, or edit the list with `box edit`. Use `[]` to clear it. A trigger-only
edit does not restart a box. Preview shows the effective list before creation
and box inspect shows the saved list. The saved entry grants that action in
its own space. The stopped event accepts ordinary operator command actions
and requires a peer for any command that needs a running box. Follow the
action and its child operations in Activity. [53](#source-53)

[FACT] `session.started` observes a new managed holder.
`agent.session_started` observes the first qualifying foreground startup
or resume report from a reporter that emits this hook and can bind the hook source and session ID.
`box.recreated` observes a verified replacement. If the new run starts,
matching recreated entries run before matching started entries.
[53](#source-53)

[FACT] Starting a supported managed agent session in an enrolled box
tries to arm its `space` listener. The controller selects one starter
for matching events in the operation and run. The built-in
`arm-chat-listener` can also run directly. It keeps the current
conversation and reports success after verifying live registration.
A valid pending batch does not stop a `space` subscriber's arming; a native
wait or named client still stops on it.
`new-session` owns arming for its replacement holder.
[53](#source-53) [46](#source-46)

[FACT] VM backend completion lists adapters linked into the host build without
probing a VM. Prepared-image arguments complete host directories. These
callbacks cover both space creation and import. [1](#source-1)

[FACT] Only a tagged build for Linux amd64, Linux arm64 or a Mac with Apple
silicon offers the libkrun trial. A Linux host needs KVM access. libkrun on a
Mac needs macOS 15.3 or later. Older Macs stay with Lima. Shared files can be
damaged. In this example,
replace `PROJECT` with a disposable project and `DIR` with the matching
image directory printed by the packager.
[65](#source-65) [66](#source-66)

```sh
bin/libkrun/yoloctl space create lab --workdir PROJECT --account tester --backend libkrun --vm-image DIR
```

[FACT] `space import` takes the same pair of flags for a new destination.
A restart uses the saved choice. A build without that driver can
show the trial space as `Unavailable` alongside ordinary spaces. Use the
matching trial build to manage it. [65](#source-65) [67](#source-67)

[FACT] For a stopped libkrun space, `space set lab --shared-file-memory refuse`
changes every shared folder at the next start. Use `allow` to restore the
current default explicitly. Lima and Firecracker reject the flag. Import
to either warns and drops an explicit choice. Keep schema-1 trial images
with their original build. [65](#source-65) [66](#source-66) [67](#source-67)

[DERIVED] To verify the setting, check that the VirtioFS mount lacks
`dax` and try a file-backed `MAP_SHARED` mapping on a disposable regular
file in a writable grant. Expect success with `allow` and `ENODEV` with
`refuse`. Refusal prevents lost edits through shared memory only.
Ordinary writes can still overwrite each other. A SQLite WAL client
can fail when writing or even reading a project database. [65](#source-65)

[INFERENCE] With `allow`, programs can use shared files as memory. If
two spaces or the computer and a space edit the same file at once,
changes can be lost silently. Using one WAL database across systems
risks corruption because its clients need a common WAL index. [65](#source-65)

[FACT] If the application can choose a database directory, a box declaring
`data_mounts: {db: rw}` can use `/var/lib/yoloctl/box-data/db` for the
database and its side files on the native disk. **`box destroy` deletes
this folder even with `--keep-manifest`.** [68](#source-68)

[FACT] For Lima, `space create`, `space import`, `space start` and `space recreate`
reject a socket path that is too long for the selected home and space name,
before VM/disk effects or recreation teardown. The diagnostic gives the computed
path, byte count and strict platform limit; choose a shorter name or a shorter
home for a new space. Reads and cleanup retain their existing behavior.
[19](#source-19)

[FACT] Host-only `space upgrade [SPACE]` selects this build for a configured
space, restarts eligible stale sessions and checks every declared box. It first
offers a VM recreate when this build proves the VM does not match it. After
VM consent, it boots a stopped VM with its selected controller to inspect
chat before replacement. Chat migration has its own consent. A No or EOF
there defers VM replacement, leaves the old VM running and exits successfully.
Without a VM replacement, a chat room whose server lacks upload IDs ends the
upgrade before the controller update. [36](#source-36)
Each replacement requires terminal consent. For multiple replacements the first
recreation prompt offers `all` for the displayed list. A yes approves the
named box. A verified build mismatch can offer replacement for a stopped
box, which stays stopped after replacement. A stopped box with only saved
edits keeps its follow-up command. The selected controller validates and writes
upgraded declarations before chat and ordinary box review. A custom feature
that cannot be used stops the upgrade before it changes anything. A box
file still in schema 1 that declares `yolo.chat.skill` gets `yolo.team` when it is
rewritten. At the end of the upgrade, each verified running box still needing recreation stops.
Its conversations stay; its running sessions and port forwards stop, and its
tmpfs contents are lost. Completed replacements and
boxes without recreation drift stay running. Explicit declines keep a
successful exit when everything else completes. Unresolved actions and
failures return nonzero. Completion accepts running or stopped configured spaces. [36](#source-36)

[FACT] When the VM still has the shares at the computer's paths, upgrade first
asks once, default No, for a new VM. Boxes are started by hand afterwards.
Without a yes, and for `space start --update-controller`, the command ends with an
error that names the upgrade, and nothing has changed. [36](#source-36)

[FACT] A command that starts or restarts a space asks once, default No, before it
makes missing shared folders again, empty. Without a terminal or a yes it ends
with an error that names what to do. A file or a symlink at a share's own name is
refused without a question. [64](#source-64)

[FACT] Host-only `space set SPACE --memory auto|SIZE --cpus N` and
`space edit SPACE` change VM RAM/CPU settings only while the VM is verified
stopped. Omitted set flags retain their saved values; `auto` recomputes concrete
RAM, while CPU count remains explicit. `space create --cpus` defaults to `auto`
and saves a concrete count; set/edit never reselect it. `space create --disk`
defaults to `auto` (half of the free host space, 30–50 GiB); `space set --disk`
and edit's `disk:` only grow it, saved for the next `space recreate`, and
show/list name a saved size not yet applied [14](#source-14). Create
prints the selected CPU, memory and system disk sizes. Each automatic
selection includes its reason and override flag. [12](#source-12)
[14](#source-14) `--data-disk` on create and set (with `--no-backup`) sizes
and grows the data disk; a grow finishes at the next start and is recorded at the next stop
[15](#source-15). `space set --image-layer-compression none|gzip` (set only)
chooses how newly built image layers are stored in the VM from the next start;
none is the default and is saved as an omitted field [17](#source-17). [12](#source-12)
Edit exposes a flat `cpus`/`memory`/`disk`/`data_disk` YAML document. Editor waits release the lifecycle lock;
saving rechecks the original bootstrap and stopped state. Neither command boots
or restarts a VM. Desired settings survive backend-application errors; the next
explicit start synchronizes them before booting. An unfinished import takes
only a new CPU count, a new memory size, or nested virtualization off. [10](#source-10)

[FACT] Lima launcher diagnostics are captured in the private host log
`<config-root>/logs/host.log`, including successful warnings. Native chat
and telemetry callbacks retain private stderr captures and return failure
context to the view. Empty/absent Lima homes are skipped before listing;
foreground application streams retain their explicit destinations.
A native worker forwards application logs without filtering launcher warnings.
`space logs --host` shows all host diagnostics; an explicit SPACE filters
records by stored space context. Old/unattributed records appear only unfiltered.
`-n` selects matching records across both files; `-f` follows rotation.
The shared renderer shows the operation and complete unquoted body; debug keeps
selected stored bytes. This view does not contact a VM.
The log is bounded (1 MiB plus one previous generation), and a failure to
write it never fails an operation that succeeded.
[21](#source-21)

[FACT] Account auth status distinguishes local material from provider validity.
Claude profile import uses --anthropic-dir for its selected
config/credential/selection; legacy --file remains separate. Preserve a disposable login before
redirecting a managed launch or recreating a box; bare direct exec needs the
explicit config-path environment prefix. AWS keys use private account-secret
input, explicit provider/env/capability settings and recreation after changes;
the optional aws feature adds only the CLI. [22](#source-22) [23](#source-23)

[FACT] Box/account/runtime commands require a running matching controller.
Offline `space list/show` provide boot/VM metadata, with unavailable declarations
identified explicitly. `space list` shows the system disk and the saved data
disk separately. [15](#source-15) Aggregation reports unavailable spaces and returns a
nonzero partial-result status rather than presenting them as empty. Read views
never boot the VM. [1](#source-1) When the selected adapter confirms a
stopped space, native commands show `yoloctl space start SPACE` in the
diagnostic. Stream failures keep their original result and already printed
output. `space ssh` still accepts explicit `--start`. [39](#source-39)
[42](#source-42) [43](#source-43)

[FACT] Shared resolution separates declaration, runtime, session and drift.
A reachable controller may report uncertain container runtime; destructive
inventories must instead fail on uncertainty. JSON contracts are command-specific;
exit codes preserve remote child status and otherwise use tagged-user/generic
classification. [1](#source-1)

[FACT] For `box start`, `box restart` and direct `box recreate`,
`--no-attach` skips the viewer and the command still tries to start an agent
session. Nonterminal input has the same behavior. A known detached startup
failure exits 2 after the box action and reports the cause. Public reconcile,
`box set`, `box edit` and both port commands request a detached agent session
after an actual agent container allocation. `box create` and `box copy` try to
start the new agent box's session even with `--no-attach` or without a terminal.
`--manifest-only` saves the declaration without allocating a container. Team
agent create and copy include enrollment and the default invitation. Mode
switches enroll or revoke within the requested replacement. [58](#source-58) [55](#source-55) [56](#source-56)

[FACT] `box session BOX` lists authorized running exec IDs. Use `box attach BOX
--exec ID` to watch one. `--interactive` sends input only to an exec that already
has a PTY. Use `box exec --share BOX -- COMMAND …` to offer replay from the
beginning. [51](#source-51)

[FACT] `box attach --box-use` (also `attach --box-use`) accepts versioned JSON
Lines interaction through a separate managed frontend. It is mutually exclusive
with `--passthrough` and shares the existing controller authorization and attach
lifecycle. Human and agent attachments remain interactive peers. [3](#source-3)

[FACT] `box use BOX ACTION` is a finite convenience over that same attachment:
screen, history, text, key, wait or a bounded JSONL batch. It retains structured
identity/results, stops the batch on rejection and detaches afterward. Wait
uses this attachment's observation baseline; it does not infer completion.
The command can start a missing session or stopped box, with autoupdate skipped
by default. If the controller cannot connect, the command reports the
connection failure. [3](#source-3)

[FACT] The v1 request and response schemas validate individual JSON objects.
Screen replies can report the uniform rendition of cells starting at a
visible cursor. A style-only change advances the observation revision.
The process exit status is separate from the frontend's `detached` record.
A receipt failure can leave valid action results on stdout and still return
a nonzero exit status. [3](#source-3)

[FACT] `recipe ls/show/copy/edit/destroy` manage recipes (small programs over
one box) and their screen sets like the feature catalog: built-ins plus custom
files, a built-in name never reused. `recipe check NAME|--file PATH [--frames
FILE]` validates a recipe and prints each agent's programmed input bound,
commands, guards and whether the recipe answers questions. The preview
keeps the same profile throughout each possible run. When profiles share
an adapter, a refusal for one leaves the possible actions of the others
visible. The preview shows incidental panel closes and Pi's
conditional interruption separately.
Saved full frames can carry the same cursor suffix evidence as live recipe
checks. Checking runs no recipe. Operators can run `recipe ls`, `show` and `check` against their local
catalog and files. Catalog editing requires the host CLI. [44](#source-44)

[FACT] `recipe run NAME|--file PATH BOX` runs a recipe against a running box
from the caller's side, with the box's metadata as `${box.*}` and commands as
ordinary `box exec` requests. It prints the outcome first and only declared
outputs and uses a command's exit only when
its receipt proves the command started. [45](#source-45) A run that reaches a
screen step attaches first, through box use, to exactly the running launch
the inventory proves, never starting one, and types only on an empty prompt
what it then sees whole; Enter goes once, on that text. The one exception is
the built-in `quota` on Codex: it sends `/status` and Enter together, as one
holder input, on an empty prompt. Operators run recipes in their current space
through the same controller checks as box use. [45](#source-45) [46](#source-46)

[FACT] `recipe run compact BOX` and supported `quota` runs can start while
the agent works. They wait for commands that need an idle composer. Codex
can accept the read-only `/status` on a recognized working composer.
Compact sends one native `/compact` and verifies the result in the same
conversation. Built-in screen recipes close a recognized informational
panel once per appearance. They leave decisions, drafts they cannot claim
and unrecognized screens to the terminal's owner. [46](#source-46)

[FACT] The new-session recipe restarts the box with --agent-session=new for Claude,
Codex, agy, OpenCode and Pi. It leaves the saved default unchanged. Restart
interrupts processes and forwards and clears tmpfs contents.
The default `interrupt=no` stops on recognized work in the original conversation.
Use `--input interrupt=yes` only when intending to end that work. Success
requires a live AIRC listener bound to the new conversation at the wake mode
captured from the saved role or an accepted explicit input. Follow the
phase-specific recovery reported by a stopped run in the session it names.
If the restart succeeded but the listener is unconfirmed, check the active
conversation and use the installed listen procedure there. Do not restart again
to arm the listener. [54](#source-54)

[FACT] Read-only `box session BOX [--json]` shows the box’s agent session
default, launch setting, available tracking record, launch and resume requests,
prior conversations and agent reports. Reports can include activity, usage,
model and effort even without conversation tracking. This read-only view starts
nothing and reads no transcripts or account state. [13](#source-13)
When the agent reports that a model is unavailable, Chat shows “model error” and
Details shows “Model not available”. ! means the reported model or effort
differs from the original request for this conversation. ≠ means it differs from
the current box settings. Both can appear together. A missing warning does not
confirm which model answered. After a stop, the time beside a report tells you
when the agent supplied it. A past request for input is no longer active.
yoloctl records model and effort together. It shows the selected level or, when
the agent uses its default, the level from the agent’s model list if known. If a
full report gives a model but no level is available, you see `default`. That
word alone says nothing about the effort used for a turn. After a change it can
take another report to show both. Activity and plan usage can still appear
separately. [16](#source-16) [59](#source-59)

[FACT] Host-only `follow PATH` watches a file inside the selected running VM's
current grants, with guest-side completion and no automatic boot. Relative paths
search the space default workdir, shared folders and covered declared host workdirs. Multiple matches require a choice. Shell and palette completion offer merged relative children of those bases and absolute grant roots. Type a dot at the start
of a component to complete hidden names. A literal `~name` is workdir-relative.
The forms `~` and `~/...` expand to the host user's home.
Explicit `--host` reads an ordinarily readable host file and cannot combine with `--space`. `--format auto|text|markdown`
selects rendering; auto recognizes Markdown extensions. Whole documents through
2 MiB render completely; larger files use a browsable 1 MiB plain window.
A file opens at the top; Follow moves to the end when both of its first two
scheduled checks show appends, later after two in a row with the end visible,
or on `f`/End. A check of a file at rest reads no content; `r` reads it again.
[25](#source-25)

[FACT] `space view` is a host-only live view of one running space. It reads
through one long-lived internal stream after the usual bundle and running-VM
check, so it never starts a VM. It refuses box operators and shows unavailable
inventories as errors. Its detail popups render the matching command's `--json`
output instead of a separate view of the same data. A RUNNING dot pulses on managed terminal output or on CPU/disk load sustained for 3 s, never on input, network or brief load; unproven activity is dimmed rather than shown idle. [4](#source-4) [11](#source-11)
[INFERENCE] A viewer resize usually makes the application redraw, which is real
PTY output and briefly reads as activity. [11](#source-11)

[FACT] `activity [SPACE] [--operation ID]` is a live, read-only view of the
operations a running space's controller records: who asked, what, on what and
how each ended, saying only what a record proves. The host watches the named
space and an operator box only its own; it never boots a VM and needs an
interactive terminal. The JSON `space operation SPACE` stays host-only.
[48](#source-48)

[FACT] Host-only `chat` ensures the owned server and opens the native human
view. `chat ensure/status/enroll/revoke` are finite typed controller operations
available to same-space operators as well;
`status --json` distinguishes desired generation, server readiness and pending
participant binds. Boxes with `yolo.chat.skill` get private chat folders at creation.
Enrollment writes membership into those folders. A new member receives an
invitation to #space by default. Each `--channel` selects a destination
instead. An existing member uses `chat channel add` to request an invitation.
Revocation takes a box name
(its one active membership) or an immutable member ID and removes the private
files after the server applies the withdrawal. None of these commands boots
a VM or adopts a box as the server: the room runs as a VM chat service, and a
room still on its old server box gets only the `space upgrade` remedy.
Required AIRC interfaces are probed; an unsupported image fails without a TCP
fallback. `chat connect/disconnect BOX`
acts on one named participant client, independently of enrollment or an agent
wake listener. Host-only `chat nickname NICK` preserves
authentication and saves the next connection's display nickname; reconnect the
human view explicitly. Box lifecycle role synchronization preserves published
changes as pending when the VM chat service is stopped or failed; `chat ensure`
explicitly starts it. [6](#source-6) [7](#source-7) [8](#source-8) [38](#source-38)

[FACT] Host-only `chat ensure --restart` retires the VM chat service unit it
observed twice and starts it once, even if it still answers. It keeps the
room's data and credentials and disconnects every client; any doubt before the
stop refuses with no stop requested. [57](#source-57)

[FACT] `chat enroll BOX --connect [--client space]` connects one named
client after enrollment acknowledges the exact member and running target.
A stopped or absent box only enrolls. Connection failure retains membership
and reports partial success.
`--client` requires `--connect`; JSON is one combined result. Omitting
`--connect` preserves enrollment behavior. Agents still arm their own wake
listeners. [8](#source-8)

[FACT] Chat enroll, connect/disconnect and revoke complete their declared-box,
current enrolled-box and immutable-member arguments through the bounded native
completion worker. Host and operator clients retain the same explicit authority
and fixed-space rules; unavailable controllers produce no fallback suggestions.
Shell and palette use the same Cobra endpoint. [1](#source-1)

[FACT] `chat channel list` shows the channel catalog and current access.
`list --catalog-only` reads one native manifest and labels server application
unobserved. Completion and ordinary Chat refresh use that catalog. In a room
using live access, Add invites an enrolled box by immutable membership and
channel identity. Remove withdraws restricted-channel access and disconnects
that account's sessions there. `chat channel open CHANNEL` opens access to the
room. `chat channel close CHANNEL --keep-joined` keeps existing grants and
grants access to accounts joined when the channel closes. Both ask for
confirmation. Create and restore first apply the restricted channel with
the human founder, then invite the selected enrolled boxes. A partial result
names invitations confirmed, refused or left unsent. [9](#source-9)

[FACT] Host-only `chat export` writes the history the chat server still keeps,
one file per channel (`--format text|jsonl`, `--channel`, `--since`/`--until`,
`-o`, `--force`), over the human's own stream: it joins only channels it needs
and parts them again, pages each channel to its start and writes a channel only
once complete. `--attachments` writes one ZIP per selected channel with the
transcript and verified available files. An open chat view must be closed or
taken over (`--take-over`). [30](#source-30)

[DERIVED] Review validation, space selection, controller authorization, resolver
depth, writers and completion together. A correct host-only RunE change is
incomplete if helper dispatch, unknown outcomes or server validation differ.
[1](#source-1) [2](#source-2)

[FACT] Host-only `yoloctl image prepare [BOX] [--space S]` waits for image
preparation in a running space. Without `BOX` it prepares the shared base.
With `BOX` it uses the saved declaration to select the image for a new
container. It reuses complete cached images. Missing images can require
downloads and feature installers. Preparing the image leaves boxes alone and
leaves runtime setup and agent updates to the ordinary start path. [17](#source-17)

[FACT] Image jobs show BuildKit steps for original and joined clients: an
inline block on a terminal, one line
per step change otherwise, tool output with `--log-level debug` and a failed
step's last lines on failure; quiet work is reported every two seconds at debug.
Image builds may share unfinished preparation while each command keeps
its own application receipt. Ctrl-C releases a private attempt when its last
requester leaves; cancellation is best effort, so leftover work may still use
VM resources. There is no preparation acknowledgment. A typed interruption
before both job and request permission can offer `retry? [y/N]` on a terminal;
only an explicit yes sends a new request. Ordinary solve failures retain their
build error without this retry shortcut. A pre-Solve connection failure reports
not started. Wait notices name a verified lock holder
or tracked image job when known; stale owners fall back to a generic notice.
[17](#source-17)

[FACT] Hidden host-only `install` verifies complete releases and asks before
upgrades; `--yes` accepts a managed upgrade and never resolves unknown
conflicts. It never runs a space command: it prints each space's update or
optional recreate command for the user to run. At a terminal (or with
`--add-to-path`/`--completion`) it can append a marked PATH or completion block
to the shell's startup file. [18](#source-18)

[FACT] Read-only `version` and `version --json` report the build channel and
resolved config/cache roots without creating the Lima home. The external Lima
version probe is bounded. Ordinary commands retain startup setup. [18](#source-18)

[FACT] Global `--log-level debug|info|warn|error` (default `info`), `-q` (same
as `warn`) and `--color=auto|always|never` select what the shared log renderer
shows and whether it colours; they override `YOLOCTL_LOG` (same values) and
`YOLOCTL_DEBUG=1` (`debug`). `-v` prints the version.
Data output (`--json`, receipts, streams) is not rendered by it. [26](#source-26)
Pretty terminal logs wrap at the current column count with hanging detail
indentation; unknown-width and non-terminal output stay unchanged. [35](#source-35)

[FACT] Successful and skipped substeps are grouped below their parent's final
line when it is available. Failed and uncertain substeps print as they end.
Line output streams progress and debug detail. [37](#source-37)

[FACT] When a collapsed host step had Lima output lines, its summary is
followed by `VM launcher log: yoloctl space logs SPACE --host`; this names
launcher diagnostics, not transient restart/npm details. [32](#source-32)

[FACT] `box logs` preserves application output that resembles a Lima warning.
At debug level both streams keep their original bytes. [39](#source-39)

[FACT] `space logs` renders the VM log with the shared logger, follows its name
across rotation, and preserves raw stdout bytes with `--log-level debug`.
Lima host-agent status events show readable forwarding, vsock, cloud-init
and VM status with original timestamps; unfamiliar records remain visible.
`space logs SPACE --unit NAME` reads a guest service's log (session holder,
port forwarder, audit or the controller) from the running VM; only yoloctl's
own records are parsed, and child output stays literal text.
Background logs we own use plain timestamped records and bounded
current/previous generations. The libkrun helper sends its final error
to the current VM log even after rotation.
Lima/vendor and parsed marker formats retain their existing owners and bytes.
[28](#source-28) [39](#source-39)

[FACT] Host-only `audit` opens the read-only Falco view; `audit status`,
`enable`, `disable`, `logs [SPACE] --follow --json` and finite JSONL `export [SPACE] --output`
use the running controller. Host-only `audit rules import/list/remove/edit`
manages native ordered files and Falco selection; one file is at most 2 MiB.
Invalid changes preserve the prior selection; enabled accepted changes restart
capture. Editor conflicts preserve the host text. Rules can be prepared while
audit is disabled, without enabling it. Space export/import preserves selected
rule sources and selection but restores audit disabled. Custom syscall events
request the same selected attribution fields as built-ins, without author-supplied
placeholders; imported output templates are not executed by yoloctl. Audit
never starts a stopped space. Enable is
explicit; viewing never installs tools. Old Firecracker images require explicit
`space recreate NAME --update-vm-image`; audit never replaces media. Exports refuse overwrite and publish
only completed privacy-filtered output. Pretty logs show the wrapped pinned rule
message without its repeated rule heading or availability assignment, shared
severity glyphs/tones and consecutive repeat summaries with full UTC dates.
The optional logs/export SPACE and an explicit `--space` must agree;
`--verbose` adds aligned retained fields. Log-level filtering and folding never
change JSON/export records. The origin distinguishes
Falco-reported VM processes, unlabelled containers and missing IDs without
inventing box metadata. Unavailable assignments stay hidden in pretty text. Follow
summaries appear initially and when loss/gap state changes; growth of an
already nonzero metadata-gap counter is quiet. Terminal colour
respects `NO_COLOR` and redirection. [29](#source-29)

[FACT] `--mount tmpfs:TARGET:size=8g` on create, copy and set declares a
tmpfs; `box set --mount` adds a target or resizes a tmpfs, and box edit changes
or removes the rest. Show and inspect print `tmpfs (8 GiB) → TARGET` and add
`type` and `size_bytes` to JSON. [1](#source-1) [47](#source-47)

[FACT] Box, template and feature YAML may declare `data_mounts` as a map
from folder names to `ro` or `rw`. Use `box show`, `box inspect` and
`box diff` to see the resolved folders. Both forms of `box destroy` remove
the box data root. [52](#source-52)

[FACT] `box cache clear NAME` empties only the box's owned separate cache,
refusing running or unknown runtime state. Older boxes with caches inside
the writable layer require their tool's cache command or explicit recreation
(which discards non-bound files). Default recreate keeps separate caches;
`box recreate --clear-cache NAME` requests clearing between removal and creation.
[33](#source-33)

[FACT] Human clock-only displays include the date for times outside today in
the displayed timezone. [49](#source-49)

## Sources

1. <a id="source-1"></a> [CLI, output and completion evidence](../digests/cli-state.md).
2. <a id="source-2"></a> [Dispatch and transport evidence](../digests/controller.md).
3. <a id="source-3"></a> [Box-use request/observation contract](../digests/box-use.md).
4. <a id="source-4"></a> [Live space view](../digests/space-view.md).
5. <a id="source-5"></a> [Operator preset and authority](../digests/operator.md).
6. <a id="source-6"></a> [Managed chat runtime](../digests/chat-runtime.md).
7. <a id="source-7"></a> [Managed roles, settings and attachment](../digests/chat-settings.md).
8. <a id="source-8"></a> [Operator chat commands and limits](../digests/operator-chat.md).
9. <a id="source-9"></a> [Managed channel catalog and stream](../digests/chat-channels.md).
10. <a id="source-10"></a> [Stopped-space resources and recovery](../digests/resources.md).
11. <a id="source-11"></a> [Observed box activity](../digests/box-activity.md).
12. <a id="source-12"></a> [Automatic VM CPUs](../digests/vm-cpus.md).
13. <a id="source-13"></a> [Following agent conversation switches](../digests/conversation-following.md).
14. <a id="source-14"></a> [VM system disk size](../digests/vm-disk-size.md).
15. <a id="source-15"></a> [Data disk size and offline grow](../digests/data-disk-grow.md).
16. <a id="source-16"></a> [Agent state and used-only context](../digests/agent-state.md).

17. <a id="source-17"></a> [Image preparation and interactive retry](../digests/image-preparation.md).

18. <a id="source-18"></a> [Installation, build identity and host homes](../digests/installation.md).

19. <a id="source-19"></a> [VM adapters and Lima socket bounds](../digests/vm-adapters.md).

20. <a id="source-20"></a> [Lima storage and names](../digests/lima-storage.md).

21. <a id="source-21"></a> [Host and Lima diagnostics](../digests/host-diagnostics.md).

22. <a id="source-22"></a> [Native credential formats and import](../digests/claude-auth.md).

23. <a id="source-23"></a> [AWS CLI and Bedrock configuration](../digests/bedrock.md).

24. <a id="source-24"></a> [Per-TUI space selection](../digests/tui-space-switch.md).

25. <a id="source-25"></a> [Live file view](../digests/follow-view.md).

26. <a id="source-26"></a> [Log presentation](../digests/log-presentation.md).

27. <a id="source-27"></a> [CLI logging and outcomes](../digests/cli-logging.md).

28. <a id="source-28"></a> [Background log storage](../digests/background-logs.md).

29. <a id="source-29"></a> [VM-native audit contracts](../digests/audit.md).

30. <a id="source-30"></a> [Chat export](../digests/chat-export.md).

31. <a id="source-31"></a> [Nested virtualization](../digests/nested-virtualization.md).

32. <a id="source-32"></a> [Expanding a running step](../digests/step-expand.md).

33. <a id="source-33"></a> [Per-box caches](../digests/box-caches.md).

34. <a id="source-34"></a> [Host box-file recovery](../digests/box-files.md).

35. <a id="source-35"></a> [Terminal log wrapping](../digests/log-wrapping.md).

36. <a id="source-36"></a> [Space upgrade](../digests/space-upgrade.md).
37. <a id="source-37"></a> [Log steps](../digests/log-steps.md).
38. <a id="source-38"></a> [Managed chat membership application](../digests/chat-application.md).
39. <a id="source-39"></a> [Stored log views](../digests/log-views.md).
40. <a id="source-40"></a> [Box secret declaration and delivery](../digests/auth.md).
41. <a id="source-41"></a> [Missing box diagnostics](../digests/missing-box.md).
42. <a id="source-42"></a> [Controller selection and stop diagnostic](../digests/controller.md).
43. <a id="source-43"></a> [VM shell preflight](../../cmd/yoloctl/space.go#L1187).
44. <a id="source-44"></a> [Recipes: format, catalog and check](../digests/recipes.md).
45. <a id="source-45"></a> [Recipe runs: commands and box metadata](../digests/recipe-runs.md).
46. <a id="source-46"></a> [Recipe runs: screen steps](../digests/recipe-screens.md).
47. <a id="source-47"></a> [Box templates and roles](../digests/box-templates-roles.md).
48. <a id="source-48"></a> [Activity view](../digests/activity-view.md).
49. <a id="source-49"></a> [Human display dates](../digests/human-display-dates.md).
50. <a id="source-50"></a> [OpenShell compatibility](../digests/openshell-compatibility.md) — ordinary helper selection, copy and verified inspection.
51. <a id="source-51"></a> [Running exec attachment](../digests/exec-attach.md).
52. <a id="source-52"></a> [Native per-box data folders](../digests/box-data-mounts.md).
53. <a id="source-53"></a> [Lifecycle trigger declarations](../digests/lifecycle-triggers.md).
54. <a id="source-54"></a> [Start a new conversation and restore chat delivery](../digests/recipe-new-session.md).
55. <a id="source-55"></a> [Agent conversations and detached startup](../digests/agent-conversations.md).
56. <a id="source-56"></a> [Managed enrollment and connect](../digests/operator-chat.md).
57. <a id="source-57"></a> [Chat service restart](../digests/chat-service-restart.md).

58. <a id="source-58"></a> [Team-mode chat membership](../digests/team-chat-membership.md).
59. <a id="source-59"></a> [Launch model and effort](../digests/resume-model-effort.md).
60. <a id="source-60"></a> [Pi launch arguments](../digests/pi.md).
61. <a id="source-61"></a> [OpenCode profile and account settings](../digests/opencode.md).
62. <a id="source-62"></a> [Antigravity launch settings](../digests/agy-model-resolution.md).
63. <a id="source-63"></a> [OpenCode launch settings and resume](../digests/opencode-resume.md).
64. <a id="source-64"></a> [Shares before a start](../digests/folder-mounts.md).
65. <a id="source-65"></a> [Linux trial and shared file mappings](../digests/libkrun.md).
66. <a id="source-66"></a> [Explicit trial media](../digests/libkrun-image.md).
67. <a id="source-67"></a> [Destination flags and import checks](../digests/space-archives.md).
68. <a id="source-68"></a> [Native box folders](../digests/box-data-mounts.md).
