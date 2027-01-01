# Lifecycle and concurrency

[FACT] Host `box cp` reads files from an owned retained container, running or
stopped, without a lifecycle mutation or a session start. It requires a running
matching controller and never substitutes a new container after concurrent
removal/recreation. It is file recovery, separate from settings-only `box copy`
and whole-space archives. [28](#source-28)

[FACT] Explicit box reconcile is driven by its manifest and inspected runtime. Material
container changes recreate; policy changes generally restart, with workdir
read-only transitions requiring recreation; ports can update live. Agent args
apply at the next session. Account contents do not trigger reconcile. CPU/memory
limits are compared in normalized units, including removal of an explicit cap.
Primary workdir detection uses recorded runtime arguments, keeping additional
project mounts distinct; uncertain workdir metadata refuses reconciliation.
A declared tmpfs is compared by target and bytes, so adding, removing, moving
or resizing one recreates; each start, restart or recreate gives it an empty
filesystem, and unreadable size evidence refuses reconciliation.
Start/restart preserves existing containers. Starting an already-running agent
box can start a missing session while preserving the container. Starting a
stopped box or restarting refuses changes requiring
replacement, before teardown where detected. Post-start failures are returned
without replacement; explicit reconcile/recreate applies replacement changes.

[FACT] When another box holds a declared host port, recreation refuses
before ending the old session, withdrawing its forwards or removing its
container. The same replacement preflight refuses overlaps with the skill,
prompt and agent observation mounts needed by the new box. The separate final
stop of an unreplaced box during `space upgrade` still applies. [1](#source-1) [29](#source-29)

[FACT] When reconcile creates or replaces an agent container, including with --rebuild, it also requests the agent session without attaching. `box set`, `box edit`, `port forward` and `port unforward` do the same when they create or replace one; `box create` and `box copy` try to start the new agent box's session even without a terminal, and the accepted pre-native recreation remedy starts it detached. The agent can use the account, consume quota and run session triggers. A session failure after that leaves the applied container and the saved declaration. [44](#source-44) [45](#source-45) [46](#source-46)
[FACT] Set and both edit paths compare the old and new declaration before
saving. On native confined boxes, plans that reach reconcile retain the image
before admission, including existing-container policy and port changes. A
requested replacement or restart applies once; earlier recreation drift prevents
automatic replacement and names the explicit recreation remedy.
When a team switch would enroll or revoke, earlier recreation drift refuses
the switch before saving. Combining a team switch with a privilege or secret
mapping change requires changing that setting separately, recreating the box
and repeating the switch. Entering team mode from an agentless box with new
secret mappings first selects a real agent and account in solo mode with those
mappings and any requested privilege. An already enrolled box lists
`yolo.chat.skill` explicitly in that solo edit to keep its membership. The
person recreates the box before repeating the team switch. An unchanged value
writes nothing. Trigger-only changes and next-session settings require no
reconcile. Role changes on a running in-sync agent box publish the selected
prompt while its expected run is stopped and relaunch the agent once.
[1](#source-1) [18](#source-18) [45](#source-45)

Missing containers can still materialize on start/restart. A restart whose
native stop completed lets its own start skip retiring that exact run again,
and refuses before any effect a box that no longer holds that run; any other
start retires it first. [34](#source-34) When apply fails after
`box set` or `box edit` saved a declaration, the error says it is saved and
applying it failed,
with the cause and its applicable retry command. Inspect current state and
fix the cause before retrying: effects may be partial. If the saved change
removed permissions, the previous container may retain them until reconcile,
recreate or stop succeeds. A failed team apply with a potentially surviving
previous container keeps that warning and the applicable team recovery. The error does not imply rollback.
[1](#source-1) [2](#source-2)

[FACT] An older confined or privileged container can keep running without
the current read-only program set. Space upgrade names the browser peers,
agent reporter and image-paste helper in its advice. Explicit box recreation
installs the current set. A conflicting
declaration mount must be moved or removed. Saving a mount correction through
`box edit` applies the requested replacement when the existing container is
in sync; earlier recreation drift retains its own remedy.
[35](#source-35) [41](#source-41)

[FACT] Each start opens the box's host folders anew below their shares and mounts
what it opened. A symlink that leaves its share, a missing folder or a share that
is not mounted refuses the start before the engine is called. [48](#source-48)

[FACT] `box stop` and `box start` decide only from a read of the container after
one attempt: stop runs each cleanup step once and reports leftovers without
failing; a start that submitted an engine start rolls a failure back with stop's
steps. When another operation holds the space lock, `box stop` stops the exact
container beside it without waiting and leaves cleanup to the next stop or start.
A stop ends at most two minutes after its SIGKILL; a container that has not ended
by then counts as running whatever the read shows, and a space stop names its box
and still turns the VM off.
Space stop, recreate, destroy and `export --stop` count a box as stopped when
its only failure is a busy namespace unmount after its verified stop. The
unmount attempt stays recorded for recovery. [1](#source-1)
An operation that finds its box's expected run gone (absent, stopped, replaced
or restarted) performs no further effect on it and never starts again a run it
had started; a new native run (start or policy restart) launches only the saved
policy and never restores the previous one. [23](#source-23)
A create, start, restart, recreate or rebuild that starts an enrolled chat participant
connects its `space` client once before the agent starts; a failure warns and
leaves the box running. Team entry and exit use the membership operation within the one requested replacement. [47](#source-47) [40](#source-40)
A pre-native box is never started or restarted: a restart or policy apply first
stops its exact run through the session-aware stop (a start never stops), then
returns the recreation remedy; only an explicit, separately confirmed recreate
moves it to the native runtime. [27](#source-27)
Leftovers of an ended run are removed by the next start or stop under
exact ownership checks. Every operation that ended without a proven result,
start and stop included, is `interrupted` and holds nothing. [22](#source-22)
[17](#source-17)

[FACT] Ordinary container start/stop/removal and maintenance/legacy-port execs
use the exact inspected full ID, so a hex-like box name cannot select a peer's
ID prefix. Names remain cleanup/endpoint keys; scoped native-ID ownership and
confined SSH commands retain their existing contracts. Legacy port forwarding
uses a fixed system PATH for DNAT rule installation and removal. [1](#source-1)

[FACT] A box's privileged/confined launch mode is create-only drift classified
from runtime evidence, never a label alone. Only an explicit `box recreate`
switches it; reconcile, set, edit, rebuild and start refuse. Policy-only changes
never restart a proved privileged box because its policy is not enforced. A
privileged endpoint hangs up a disconnected session instead of orphaning it.
A channel explicitly marked as the managed main session additionally ends the
endpoint after its process exits and bounded finish completes, including when
its holder is gone; unmarked shell/exec exit does not stop the box.
[14](#source-14)

[FACT] Runtime teardown includes holder, session artifacts, ports and orphan
network cleanup. A drained space shutdown attempts to save all boxes’ remaining
agent reports before the VM stops, including boxes already stopped.
A running container does not prove a living agent session;
a box that is not running is listed as stopped, its last exit or lost session
beside it ([stop-box](../digests/stop-box.md)).
A current confined box's stop is the engine stop of the exact container, with
its checks. A ready native box using the updated helper signals its supervisor
first, then any remaining boundary in the same five-second grace. Existing boxes
take the updated helper on explicit recreate. [31](#source-31)
A privileged box and a box on the old upstream runtime are first
signalled over the box's SSH endpoint and then stopped by the engine; that
route does not depend on PID 1 forwarding SIGTERM.
A sandbox socket inode does not prove a listening SSH endpoint. Readiness
returns a confirmed container exit promptly with its code and a logs hint.
Use the managed applier, shared resolver and actual readiness probe. [1](#source-1)
[3](#source-3) [4](#source-4)

[FACT] Host lifecycle locks and native controller mutation locks are separate.
Native space locks precede entity locks and span apply/update work. Image
preparation runs outside both guards, sharing controller jobs under a VM-sized
cap; apply consumes retained immutable bytes. Cancelled private attempts release
their slot immediately, with best-effort BuildKit cancellation. Npm latest-version
probes run before apply, bound to the current profile/catalog snapshot; native
probes and installation remain in apply.
[18](#source-18) Attach
streaming and editor waits release them; editor saves detect concurrent changes.
[FACT] A new or stopped VM receives the saved resources before the final
check of shared folders. Starting the retained VM for inspection preserves
its mount locations and disables formatting. [6](#source-6)
Space recreation preserves account disk/declarations and starts a fresh VM,
but boxes require explicit starts. On Firecracker, destroy checks other disk
owners before removing the VM. Destroy confirms the VM is gone before deleting
the disk and bundle. Intermediate failures retain recovery metadata. The selected
adapter supplies termination evidence and disk operations. An uncertain
Firecracker launch cannot authorize disk deletion. If Firecracker
VM creation returns an error, it cleans up only the instance directory
created by that attempt. The data disk survives for retry.
[1](#source-1) [6](#source-6) [30](#source-30)

[FACT] Interrupted commands are never replayed. The controller resolves only
reviewed durable evidence or exact read-only postconditions; an outcome it cannot
prove is closed as `interrupted`, with what it recorded and an observation of
current state, and holds nothing, for every operation. A receipt-storage
failure keeps the record in controller memory, publishes it late and refuses
no command; maintenance stays explicit.
[17](#source-17)

[FACT] Plain Firecracker recreation retains its selected VM image. Explicit
`space recreate --update-vm-image` (or `--vm-image DIR`) verifies replacement
media before teardown and updates its controller while retaining native data.
The saved checkpoint selects the image for a retry. After selection the retry
verifies the same image and keeps the replacement VM. `--rollback-vm-image`
requires compatible previous media. Ordinary commands cannot bypass pending recovery. Automatic
image cache identity includes recipe inputs, while existing spaces never silently
switch media. Controller-only updates do not replace the kernel/root image.
[8](#source-8)

[FACT] A stopped libkrun VM needs readable, valid local SSH identity
files before launch. Restore access to the original file named in the error.
A cancellable first start can wait through a silent
image load. Ctrl+C cancels the wait. Init flushes the containerd filesystem
before writing the load marker. Init skips the load on a subsequent
boot of the same system disk when the marker exists. A stopped process
and released disks do not establish that the guest unmounted ext4 before
power-off. [49](#source-49) [50](#source-50)

[FACT] Plain libkrun recreation rechecks the retained image. To begin a
replacement use `space recreate NAME --vm-image DIR`. Only a pending
update supplies a target for `--update-vm-image`. Resume with the same
build. Rollback selects compatible previous media and leaves native data
at its current contents. [51](#source-51)

[DERIVED] A CA trust fix in the VM recipe therefore reaches an existing
Firecracker space only through explicit image replacement, and a Lima space
through `space recreate`. Box images need `image refresh`, then
`box reconcile BOX --rebuild` for each affected box; a plain recreate reuses an
existing composed image. The VM's Go registry clients predate Go's
intermediate-key distrust, so the repaired store protects only their default
verification: custom trust that re-adds a retired root is not covered, and
OpenShell's proxy trust is outside this repair. [8](#source-8) [15](#source-15)

[FACT] AIRC's selected compiled verifier separately rejects compromised emSign
intermediate keys, including under supplied anchors. The source pin affects
feature image builds; existing boxes use it only after explicit rebuild/recreate.
[15](#source-15)

[FACT] Lima container-stack pins reach existing spaces through the explicit
host sequence: update the controller, recreate the space, then start selected
boxes. Controller update alone leaves instance provisioning intact; an old
unpinned instance may follow changing host Lima defaults. See the
[Lima upgrade and preservation boundary](../digests/vm-adapters.md#lima-stack-upgrades).
[6](#source-6)

[FACT] A controller update leaves running sessions on their previous holder,
which the new build cannot attach to. `space start --update-controller` then
lists those boxes from the holders' own answers and restarts them only after an
explicit terminal yes or `--restart-sessions`, through ordinary `box restart`
bound to the listed holder and refused if that session changed. A restarted
managed workload runs again on return: the chat server through one `chat ensure`
that must report the server ready, another `session_command` through the shared
session start; a failure exits nonzero with the recovery command. Scripts only
get the commands, with those recovery steps. A restart ends the agent process
and tries to launch its next session without attaching. A known startup failure
counts the box restart, reports the cause and lets approved restarts continue.
The controller update command then exits nonzero. The restart report describes startup
evidence as of return, including when output is quiet. A listed box that also requires
recreation, which a restart refuses, is left running with its explicit
recreation commands; a pre-native box is not set aside, but stopped and refused
by its restart, and the run fails naming its recreate command [27](#source-27); and an attach refused by an older holder names the remedy
full drift inspection proves (restart, explicit recreation, or undetermined
with `box inspect`). [11](#source-11) [13](#source-13)

[FACT] `space upgrade` shares the installer’s read-only comparison of the
Firecracker image or Lima container-stack pins. Upgrade also checks the Lima
chat profile. A proven mismatch prompts for VM recreation, default No. The
comparison reports other Lima template differences as not detectable. [29](#source-29)
If the person accepts replacement of a stopped VM, upgrade boots the retained
VM and its selected controller to inspect chat. When the selected bundle
differs, a verified temporary companion reads the retained native chat
inventory. The guest checks its installed chat programs and identifies any
service writer. Declining the separate chat migration leaves that VM running.
Without a VM replacement, a chat room whose server lacks upload IDs keeps
the space on its current build. [29](#source-29) It combines the
controller update and holder-bound restarts with a full box drift plan, including
earlier-build OpenShell helpers and changes to a box’s selected helper family. A verified Go installation with the selector omitted gets the Rust-default replacement offer.
Before box changes, the first recreation prompt offers `all` when two or more
boxes need replacement. It shows the target list and effects, including each
privileged launch. `all` approves that list for this run. A yes approves the
named box. VM, chat data and policy restart decisions have their own prompts.
A replacement
drops container-only state, keeping the workdir, account state and separate
cache. On Firecracker and Lima, a chat room still on its old server box moves
to the VM service before box planning and keeps its room and credentials; a
move needs this build's VM, so upgrade offers the VM replacement first. Until
then every chat command gives only the `space upgrade` remedy. A retry of
chat data migration keeps a participant's prior state only with proof that
the upgrade retired the approved runtime. For an approved running agent,
chat data migration requests its detached session after allocating the
replacement and attempting the normal chat connection. An agent that does not
start, or a shared folder that is refused, leaves its box outstanding and the
migration continues. An accepted
stopped replacement prepares its new container and leaves its task stopped. The
exact reserved chat server declaration is excluded from ordinary box
review. See [VM chat service](../digests/chat-service.md) for backup and
recovery.
Stopped boxes with only saved settings drift get a follow-up command. The
selected controller first publishes strictly validated declaration changes,
preserving existing identities and membership. At the end of upgrade each
verified original running target still needing recreation stops through its
bound session-aware lifecycle. Its conversations stay; its running sessions
and port forwards stop, and its tmpfs contents are lost. A completed replacement stays running. For a kept declaration, a read
failure while checking whether recreation is needed leaves the run untouched
and the stop unresolved. A successful inventory with no matching container
settles absence for an invalid kept declaration's final-stop check. An explicit
decline preserves success when all required stops and other actions complete. The summary counts
replacement declines and reports confirmed stops separately. Unanswered
prompts, unsuccessful writes and unresolved actions remain outstanding. [29](#source-29)

[FACT] Export captures declarations, native account files and declared managed
chat data after admission is drained and workloads are stopped. A box on
schema 1 requires `space upgrade` before export, including before
`--stop` stops any boxes [7](#source-7). Import restores
into a fresh disk/identity,
can select another VM adapter, and leaves boxes stopped. Host definitions travel in a
separate reviewed part. Host projects, VM runtime and sessions stay outside
the archive. [32](#source-32) Recovery state never serves ordinary
reads. Export omits native sockets and known Codex process artifacts, retains
saved history/settings, and makes internal absolute links portable without
following them. Clean outside absolute symlinks are retained verbatim; their
target contents are not archived. The old schema-2 migration
command is removed. Managed room imports use fresh identities and credentials;
desired enrollment survives and schema-12 grants are mapped to the new accounts
before activation. The room starts on its normal lifecycle. [10](#source-10)
Agent conversation records are not archived. The imported box has no tracked
target; a new tracked launch assigns or learns a conversation. Imported
transcripts stay available for manual recovery. Same-disk space recreate
keeps the records. [7](#source-7)
[10](#source-10) [12](#source-12)

[FACT] To switch builds and update box declarations, run `yoloctl space upgrade SPACE`
on the host. Both `yoloctl space start SPACE --update-controller` and `yoloctl
space recreate SPACE` leave the box declarations unchanged. If any still use
schema_version 1, run `yoloctl space upgrade SPACE` before starting or
restarting boxes. [10](#source-10)

[DERIVED] For a lifecycle failure, separate desired state, runtime availability,
session state and storage identity before retrying. A reachable controller can
show declarations when container runtime is unknown; stopped controllers cannot.
Destructive operations require an authoritative inventory. `box destroy` retains
the declaration and returns a runtime probe error even with `--force`; reusing a
UI fallback for deletion would discard that safety distinction.
[1](#source-1) [3](#source-3) Every start of a stopped native box first
retires every generation except the selected one: it detaches their mounts,
deletes their namespace entries and moves and deletes their folders, with one
warning for anything unexpected, so a box keeps its current and its previous
generation. [39](#source-39) Native removal deletes, with a warning, an
unselected generation without its record whose entries match the exact
creation order of a start; its history is unknown. Nothing in the box's own
folders refuses a destroy: an unrecognized entry, a selection that cannot be
read or a cut first start's unexpected contents is one warning, and the
removal stops and removes the exact container once and deletes both of its
folders whole. An unconfirmed engine stop or removal, a failed check of the
container or of storage before the next effect, a container that cannot be
confirmed as this box's, or a cancellation ends it with an error.
[36](#source-36) [39](#source-39) A box whose create was cut before its first
`current.json` and whose folder holds nothing a started box writes is
removed with create's own cleanup; start names `box recreate` only then.
[38](#source-38)
Removal reads each generation of a long-lived box under its own name budget,
checks the whole read before its first effect, and describes a later failure
from the exact container's state. [37](#source-37) Every native create of a
box's container and every destroy also delete the space's box folders that no
container references by its incarnation label or a bind source; when the two
container reads fail or disagree, this is skipped with a warning.
[39](#source-39) [DERIVED] With 22–27 names per started generation and two
generations kept between starts, a box uses about 55 of the 1,024 names its
shared root and generations listing allow.

[FACT] Explicit deployment configures bounded BuildKit cache retention; the
running controller collects unreferenced composed images. Declarations and all existing
containers protect their images; incomplete inventories prevent deletion.
Before a build/pull, low root-disk space triggers cleanup and a measured free-space
check. User data and stopped boxes are retained; cleanup cannot guarantee space
for workloads whose retained data exceeds the VM's capacity. [5](#source-5)

[FACT] New confined boxes use a separate VM-local `.cache` bind. Stop/start,
restart and ordinary recreate keep it. Explicit `box cache clear` requires a
known stopped container; `box recreate --clear-cache` clears only after removal
and before creation. Explicit destroy removes only that box's verified leaf. Older containers without the bind do not gain recreation
drift. Automatic image/cache collection never removes box caches.
[25](#source-25)

[FACT] Native per-box data folders survive stop/start, restart, recreation,
cache clearing and replacement of a VM that keeps its data disk. Mount
changes are applied by recreating the container. Disabling a folder keeps its
files on the disk. Both box destroy forms remove the owned box data root,
including inactive leaves whose permissions changed. [42](#source-42)

[FACT] Build admission's free-space requirement is min(20% of disk, the native
`storage.build_reserve_max` cap), default 10 GiB; `none` keeps 20%, `0GiB`
requires no reserve. Host `space storage set` changes it live. Cleanup targets,
errors and cancellation remain unchanged; this is no quota. [26](#source-26)

[FACT] Host `space storage` is a lock-free controller read that partitions the
system disk into each container's writable layer, images, BuildKit cache and
the remainder. It measures keyed boxes before global totals and delivers partial
results within the enclosing deadline; unknown sizes stay unknown instead of
folding into the remainder. `--disk data` instead ranks the data disk's
account and agent leaves, declarations and remainder, crediting a shared file
once. [33](#source-33) Space view warns before either VM disk runs out. Neither frees
space. [16](#source-16)

[FACT] `space storage` help names explicit in-box Go/npm/pip cache-cleaning
commands. Recreating a box also discards its writable layer, including files
other than caches; workdir/account binds are preserved. [24](#source-24)

[FACT] Firecracker separately measures host capacity for its sparse writable
disks: startup requires 4 GiB available. Its existing helper pauses the VMM below
2 GiB or when measurement fails, and resumes after both backing filesystems have
4 GiB. Paused spaces expose the reason and reject normal lifecycle work until
recovery; they must not be force-killed by graceful-stop fallback. This periodic
guard reserves no capacity and cannot prevent every host-space race. Older
running helpers need a normal VM restart to acquire it. [9](#source-9)

[FACT] Firecracker controller crashes can recover automatically after verified
worker cleanup, with five delayed attempts per failure episode. Uptime of at
least 60 seconds resets the budget; repeated slow crashes can therefore continue.
Clean exit, intentional stop and poweroff suppress restart; stop joins the old
run with a two-minute acknowledgment window. Cleanup failure blocks
replacement. `active` describes a process, while
backoff/cleanup is `activating`; neither proves readiness. Existing spaces need
`space recreate NAME --update-vm-image`: native data and conversations stay,
running sessions stop, ephemeral workdirs are lost. Controller-only updates cannot replace PID 1.
[19](#source-19)

[FACT] Install never runs a space lifecycle command: it prints each space's
commands for the user to run, and `space start`/`recreate` take no installer
consent input. [20](#source-20)

[FACT] Opt-in Falco runs as root VM infrastructure outside boxes. Audit control
does not boot/recreate a VM or restart a box; failure is reported separately.
The independent native disk retains audit state/logs through recreation, while
space backup retains selected rule sources/selection, omits audit infrastructure,
and import starts disabled. [21](#source-21)

[FACT] Storage reports measure a box's whole separate cache on its mount.
Older unbound boxes report caches "in the layer". Failed cache measurements stay
unknown and are not hidden in the remainder. Feature-declared cache directories
are prepared at creation/start and restored after explicit clearing. Go and Cargo
features place their caches inside this bind by default. [25](#source-25)

[FACT] Saved lifecycle actions run after the effect that produced their
event releases its locks or finishes its owned setup. Stopping an
already-stopped box and attaching to an existing holder create no matching
event. A successful stop can have a subsequent start in Activity when an
entry such as `restore` requests `[box, start, writer, --no-attach]` on
`box.stopped`. The stop and the trigger each keep their own outcome. [43](#source-43)

## Sources

1. <a id="source-1"></a> [Reconcile, locking and teardown evidence](../digests/lifecycle.md).
2. <a id="source-2"></a> [Account-content semantics](../digests/auth.md).
3. <a id="source-3"></a> [Resolver failure contracts](../digests/cli-state.md).
4. <a id="source-4"></a> [Holder and attachment evidence](../digests/sessions.md).
5. <a id="source-5"></a> [Storage cleanup and pressure checks](../digests/storage-gc.md).
6. <a id="source-6"></a> [Adapter process and disk proof](../digests/vm-adapters.md).
7. <a id="source-7"></a> [Archive and restore contracts](../digests/space-archives.md).
8. <a id="source-8"></a> [VM image selection and replacement](../digests/vm-images.md).
9. <a id="source-9"></a> [Host storage pressure and recovery](../digests/host-storage.md).
10. <a id="source-10"></a> [Managed chat archive boundary](../digests/managed-chat.md).
11. <a id="source-11"></a> [Sessions after a controller update](../digests/controller-update-sessions.md).
12. <a id="source-12"></a> [Agent conversation identity](../digests/agent-conversations.md).
13. <a id="source-13"></a> [Remedies for sessions of another build](../digests/session-remedies.md).
14. <a id="source-14"></a> [Privileged development boxes](../digests/privileged-boxes.md).
15. <a id="source-15"></a> [CA trust stores](../digests/trust-stores.md).
16. <a id="source-16"></a> [VM disks in space view and `space storage`](../digests/space-view-disks.md).

17. <a id="source-17"></a> [Interrupted-outcome recovery](../digests/controller-recovery.md).

18. <a id="source-18"></a> [Controller image preparation](../digests/image-preparation.md).
19. <a id="source-19"></a> [Controller supervision](../digests/controller-supervision.md) — failure episodes, stop and image rollout.

20. <a id="source-20"></a> [Installation and space advice](../digests/installation.md).

21. <a id="source-21"></a> [VM-native audit contracts](../digests/audit.md).

22. <a id="source-22"></a> [Box stop and start results](../digests/box-stop-start.md).

23. <a id="source-23"></a> [Expected run per box](../digests/expected-run.md).

24. <a id="source-24"></a> [Explicit cache remedies](../digests/box-cache-remedy.md).

25. <a id="source-25"></a> [Per-box cache ownership and lifecycle](../digests/box-caches.md).
26. <a id="source-26"></a> [Build reserve](../digests/build-reserve.md).

27. <a id="source-27"></a> [Pre-native boxes](../digests/pre-native-boxes.md).

28. <a id="source-28"></a> [Host box-file recovery](../digests/box-files.md).

29. <a id="source-29"></a> [Space upgrade](../digests/space-upgrade.md).
30. <a id="source-30"></a> [Firecracker process and disk proof](../digests/firecracker-runtime.md).
31. <a id="source-31"></a> [Native shutdown and main-exit observation](../digests/openshell-main-exit.md).
32. <a id="source-32"></a> [Host-definition backup and review](../digests/space-host-definitions.md).
33. <a id="source-33"></a> [Data disk usage](../digests/data-disk-usage.md).
34. <a id="source-34"></a> [Restart's completed native stop](../digests/restart-retirement.md).
35. <a id="source-35"></a> [Browser peer rollout](../digests/host-integrations.md) — selected pair, launch and compatibility.
36. <a id="source-36"></a> [Box removal after an interrupted preparation](../digests/interrupted-preparation.md).
37. <a id="source-37"></a> [Removal of a box with a long runtime history](../digests/removal-history.md).
38. <a id="source-38"></a> [Removal of a box whose first start was cut](../digests/abandoned-first-start.md).
39. <a id="source-39"></a> [Retirement of superseded generations and unreferenced box folders](../digests/generation-retirement.md).
40. <a id="source-40"></a> [Chat connect at box start](../digests/chat-start-connect.md).
41. <a id="source-41"></a> [Managed chat human stream: the launch choice](../digests/chat-stream.md).
42. <a id="source-42"></a> [Native per-box data folders](../digests/box-data-mounts.md).
43. <a id="source-43"></a> [Lifecycle trigger declarations and execution](../digests/lifecycle-triggers.md).
44. <a id="source-44"></a> [Public reconcile and `agentAllocation`](../../cmd/yoloctl/agentbox_reconcile.go#L126-L216) — detached startup after an actual agent container allocation.
45. <a id="source-45"></a> [Set and edit apply](../../cmd/yoloctl/agentbox_reconcile.go#L931-L1259) — shared change plan and apply, including role restarts; allocations use `reconcileAndPrint` at L1470.
46. <a id="source-46"></a> [Agent conversations and detached startup](../digests/agent-conversations.md) — ports, create, copy and the pre-native remedy.

47. <a id="source-47"></a> [Team-mode chat membership](../digests/team-chat-membership.md).
48. <a id="source-48"></a> [Mounting a box's host folders](../digests/folder-mounts.md).
49. <a id="source-49"></a> [Trial boot and release](../digests/libkrun.md).
50. <a id="source-50"></a> [Offline images and retention](../digests/storage-gc.md).
51. <a id="source-51"></a> [Explicit replacement](../digests/libkrun-image.md).
