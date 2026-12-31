# yoloctl repository guide

This is the authoritative guide for coding agents. yoloctl is a pre-release,
local-first CLI/TUI that runs coding agents in OpenShell-confined containers
inside VMs.

## Working on yoloctl

In a yoloctl box, follow your startup text and the pages it names. On the host,
read the [team rules](assets/instructions-v1/team-mode.md) and the
[team pages in this checkout](assets/team/yolo-team/SKILL.md) when working with
the team.
For UI changes, use the [UI rules](docs/digests/ui-rules.md).

## Finding the implementation

| Area | Entry points |
|---|---|
| Controller, RPC and operator | `internal/controller`, `internal/spaceenv`, `internal/operator`, `cmd/yoloctl/controller_*.go` |
| CLI and context | `cmd/yoloctl/main.go`, `context.go`, command files |
| Space, account and native disk | `internal/spaceconfig`, `internal/account`, `internal/accountstate`, `internal/vm`, `internal/vmapi`, `internal/vmservice` |
| Box declarations, policy and reconcile | `internal/agentbox`, `internal/boxstate`, `cmd/yoloctl/managed_applier.go` |
| AIRC collaboration packaging | `internal/features/airc.go`, [integration guide](docs/airc.md) |
| Catalogs and composed images | `internal/agentprofile`, `internal/features`, `internal/capabilities`, `internal/agentboximage` |
| Persistent sessions and terminal transport | `internal/session`, `internal/sandbox`, `internal/termio` |
| TUI, embedded terminal and completion | `internal/tui`, `internal/terminal`, `cmd/yoloctl/completion.go` |
| Embedded runtime and policy | `assets`, `internal/agentbox/testdata/policy_golden` |
| Runtime checks | [scripts/smoke/README.md](scripts/smoke/README.md) |

Start investigations at the [KB index](docs/README.md), then read the relevant
spec and its cited digests/code. Load only the topics needed for the task.
Implementation and tests are authoritative; document discrepancies instead of
silently preserving an old assertion.

## Model and persistence

Evidence: [model](docs/specs/model.md), [controller](docs/specs/controller.md)
and [accounts](docs/specs/accounts.md).

- A **space** owns a VM, host mount grants, a default host workdir, an
  explicit default account, and an independent native ext4 data disk.
- A **box** declares its agent/account, base image, workdir, features,
  capabilities, env, mounts, ports, resources and agent extra args. Its manifest
  is desired state; use the shared box-state resolver for runtime views.
- An **account** is a space-owned, multi-agent identity. Same-name accounts in
  different spaces are independent. Real agents require a declared account;
  agentless commands/shells use `agent: none` and `account: none`. Non-secret
  `session_command` argv selects an agentless managed workload and takes effect
  on its next session start. Missing identities are
  never implicitly created. `space create` requires `--account NAME`.
- An **agent** adapter provides launch/auth/state conventions, a base-image
  default and required features. Features install tools and require positive
  capabilities; explicit box capabilities plus feature requirements form policy,
  plus one agent-origin grant: read access to the managed npm prefix when the
  profile names an npm package.
  Every agent behaves for the person like Claude and Codex, with no extra
  steps, complexity or guarantees.

Construct config paths through `internal/layout`. The host retains only the
schema-3 space bootstrap (disk identity, grants, UID/GID, VM settings, bundle and
generation). One root controller per VM owns `config/space.yaml`, `config/boxes/`
and `config/accounts/` on the independent data disk. Native account leaves share
that disk and are exposed at `/var/lib/yoloctl/account-state/<account>/<agent>`.
Bind only the selected leaf. Never substitute a host share or empty directory
for native state or declarations.

Ordinary box/account/runtime commands, including reads and `--manifest-only`,
require a running matching controller. They never boot a VM or use host-side
declaration fallbacks. Explicit space lifecycle owns deployment; use
`space start --update-controller` to select a new build. Schema-2 migration is
removed; `space export`/`space import` back up and duplicate current spaces on
a fresh native disk. An export keeps host-side user definitions in a separate
part, and import asks about each item. Archive recovery files are never declaration fallbacks. Do not add a host daemon or cross-kernel declaration locks.
Only the narrow read-only catalog directories are shared with the controller;
workers resolve them through private snapshots.

Preserve UUID/ownership-marker/live-bind verification, no-follow I/O, strict
entity decoding, atomic writes with file/directory fsync, and stable locks.
Formatting an existing account disk is forbidden except the explicit pending-initialization recovery path,
which proves that all guest-visible data is zero before retrying.

Host workdirs are canonicalized on the computer and mirrored under `/workdir`;
ephemeral workdirs are VM-local and disposable. In the VM a share lies at the
place `vmapi.GuestPath` gives. Code there never resolves or opens a computer's
path by itself: it asks for the place and opens below the share. Box binds must
fit live space grants.
Never widen VM mounts from a box command. Preserve rejection of config-root
and infrastructure/data-disk intersections, including the disk mount alias.
`box copy` copies settings; it does not copy files or identities across spaces.

Select the VM engine and shared-folder implementation together in
`internal/vm`. Honor the saved choice. Use the host default only for a new
destination without an explicit choice. Validate saved engine names in `vmapi`
even without the driver.

Callers may pass or display the choice. They must never branch on engine names
or private paths, or use engine-specific shortcuts through `vm`. Ask `vm` to
inspect the whole proposed change before acting. Inspection never starts a VM
or installs an image. Keep VM removal separate from data disk deletion.

Limit concrete imports to `internal/vm`, engine and share implementations,
guest setup and the two entry points that wire them. Test direct imports and
review aliases and literals by hand. Document each exception’s caller, import
and reason in the same change.

Read DNS from verified guest network settings independently of the service
manager. Pass all the space’s shared paths to `vmapi.GuestPath`. The outermost
grant determines placement and the deepest determines access.

Auth has two independent paths: declared account secrets injected at container
creation, and native state written by the agent or imported once. Import is not
synchronization. Account contents are not reconcile drift; changed environment
secrets need explicit `box recreate`. Native import refuses active consumers.
Forced account deletion stops consumers and removes native state before its
manifest. Never print secret values or put them in labels or launch argv.
Never put a credential in any file, including terminal recordings (`.cast`)
and base64-encoded strings.

## Confinement and lifecycle rules

Evidence: [confinement](docs/specs/confinement.md),
[lifecycle](docs/specs/lifecycle.md) and [sessions](docs/specs/sessions.md).

Agent workloads must use OpenShell's sandbox launch/SSH path. The one exception
is an explicit privileged box (`privileged: true`, `--privileged`; never a
capability or feature), which deliberately runs a privileged container behind
yoloctl's own endpoint (space-VM root; see
[privileged boxes](docs/digests/privileged-boxes.md)). Only the host launches
one; operators may manage it and use, restart or recreate it while it runs, so
keep every container-launch seam guarded and the host warning explicit. The outer
container has elevated setup capabilities; `nerdctl exec` bypasses the inner
policy. Existing package maintenance uses that path deliberately. Do not use
it to launch agent workloads or long-lived sidecars. Use system containerd.

Preserve computed-policy checks and byte-exact policy goldens. The opt-in
`fs.pty.allocate` capability grants `/dev/pts` and `/dev/tty`; never add the
`/dev/ptmx` symlink as a writable policy path. The supervisor allocates the
managed session PTY before Landlock. In-box PTY tests need the opt-in grant.

`unconfined_network` is an explicit process-mode escape hatch: it removes the
inner netns/proxy egress allow-list while retaining the other sandbox layers.
It is not a capability. The sandbox user's home is `/home/sandbox`, separate
from workdir; entrypoint UID/GID alignment is not user-namespace remapping.

Use session-aware teardown and `managedApplier` when restarting, recreating,
rebuilding or destroying runtime. Holder, marker/tombstone, socket, port and
orphan-netns cleanup are part of lifecycle correctness. Leftovers of an ended run
are removed by the next start or stop with exact ownership checks; they never
fail or hold a stop. `box stop` never waits for another operation, and no running
operation or drain refuses it: when the space is busy it stops the exact container beside the
running operation and leaves cleanup to the next stop or start. Stops are
idempotent and never cancel each other or any other operation.
When stop has no box lock, leave a complete exit with a launch token for the
next locked start or replacement to check before cleanup. This never delays
stop.
An operation
that finds its box's expected run gone performs no further effect on that box
and never starts again a run it had started. Container liveness and
agent-session liveness are distinct. A box whose session process (its agent
or `session_command`) is its main process stops when that process exits, with
or without its holder; a box without a session process, or one created before
the session launcher (it needs recreate), keeps running. A lost holder cannot
adopt its old child.
The agent daemon reaper is gone; an obsolete `session.daemons` in a custom
profile is dropped with a warning when the profile loads. A box created before
a runtime change is recognized from its record. One that needs recreation gets
a warning on every operation and, for a new interactive agent session, the
offer to recreate it. Outside `space upgrade` it is never recreated
automatically, because that loses data stored only in the container.
Start and attach never stop a running box. If an older privileged endpoint needs
only a restart, warn and start the missing session in place. An explicit restart
replaces the endpoint.
`space upgrade` asks one consent question for the boxes that need recreation
and recreates those the person accepts; a declined box stays broken until the
person recreates it. At the end of the upgrade, stop each running box that
needs recreation and was not recreated. Leave other boxes running.
Upgrades add no compatibility path for declined boxes.
Only during `space upgrade`, ignore unknown fields in stored box declarations
and drop unknown feature names. Report each dropped name with its box.
Write back only declarations that pass strict validation. Upgrades add no
per-feature migration except one: a box declaration still in schema 1 that
declares `yolo.chat.skill` gets `yolo.team` when the upgrade rewrites it.
Report each change without asking. Moving the chat server needs no
question and must not fail.
A pre-native (old upstream runtime) box is never started or restarted, not
even to apply a policy: a restart or policy apply stops its exact run through
the session-aware stop, a start never stops, and each returns the recreation
remedy; recreation needs separate explicit consent, also under
`--restart-sessions`. A new native run launches only the saved policy and never
restores the previous one (see [pre-native boxes](docs/digests/pre-native-boxes.md)).

To switch builds and update box declarations, run `yoloctl space upgrade SPACE`
on the host. Both `yoloctl space start SPACE --update-controller` and `yoloctl
space recreate SPACE` leave the box declarations unchanged. If any still use
schema_version 1, run `yoloctl space upgrade SPACE` before starting or
restarting boxes.
`space recreate` preserves disk/accounts/declarations and starts a fresh VM;
boxes require explicit starts. Accounts and conversations stay, running
sessions stop, and ephemeral workdirs and files stored only in containers are
lost.
Where supported, replace a VM image only through
`space recreate --update-vm-image` or `--vm-image DIR`. Keep both checkpoints
(`prepared` and `selected`), verification before teardown and same-build
recovery. Keep guest provisioning inside the selected implementation.
A controller-only update keeps the guest image and never introduces a chat
profile. A fresh VM can resume pending setup of its pinned profile.
`--rollback-vm-image` only recovers a
pending update with compatible media; it never rolls native data back.
`--update-vm-image` requires a default image or a pending update.
Automatic cache selection hashes recipe inputs; bump `imageRecipeVersion` when
assembly logic changes without changing those inputs. See [VM images](docs/digests/vm-images.md).
`space destroy` removes VM, disk and bundle; host projects survive. Failure
must retain enough declaration data for safe recovery. Verify VM termination
before deleting account disks.

When `space upgrade` finds the space's VM with shared folders still at the
computer's paths, it asks once and makes the VM new; without a yes the space
keeps its build. `space start --update-controller` on such a VM names
`space upgrade`. No container outlives that change, so no code handles one from
before.

When a command will start or restart a space, check its saved shared folders
before draining, stopping, replacing or booting its VM. Recreate missing folders
empty only with the person's yes at a terminal on the computer. Without it,
cancel the start or restart. A saved shared folder must itself be a real folder
at every start: for a file or a symlink there, name it and ask nothing.

Host lifecycle locks serialize boot authority; native VM locks serialize
controller declaration/runtime apply. Controller-owned image preparation runs
outside native space/entity guards, with private attempt outputs and locked
controller publication; see [image preparation](docs/digests/image-preparation.md). They are separate domains, never competing locks over a
host share. Acquire native space locks before entity locks. Editor waits and
attach/exec streaming run outside the mutation lock; editor saves must reject
concurrent changes to declarations or dependencies. Read-only views stay bounded
and never boot a VM; unavailable declarations are explicit, not an empty result.
Authoritative destructive inventories must fail on uncertain runtime state.

Preserve exact bundle/protocol/space/generation handshakes, shared Cobra command
semantics and stream bytes/status/EOF/resize/signals. Ordinary operation records
are kept in controller memory when storage fails and published late; recording
never refuses a command or replaces its result. Image job stages/orphan ownership
facts remain strict working state, and actual native-storage identity checks stay.
Never automatically replay a mutation after a lost reply. An operation that ended
without a recorded result is closed by the controller as interrupted, with what it
recorded and what it observes; it is not a state of the space and it holds nothing.
Present state is recorded as an observation, never as proof of historical success.
Running operations still exclude each other. Preserve explicit maintenance and
operator authority. See [interrupted-outcome recovery](docs/digests/controller-recovery.md).

`yolo.space.operator` is opt-in authority over all boxes in the current space, including
other existing accounts, stronger grants, delegation and destructive operations.
Keep its warning explicit. Authorization belongs to the server's operation
registry plus current grant/running-container/incarnation/bind checks at request
and pre-effect admission. In-flight commands are not periodically re-authorized;
explicit stream, controller and lifecycle cancellation remain. Neither a copied
helper, shared account nor installed skill grants authority. Do not expose
admin/session sockets or whole native/config disks to an operator. Reuse the
same CLI surface and lifecycle services for host and in-box clients.

## Images and terminal behavior

When yoloctl shows a time from another day without a date, add the date beside it, even on each chat message beneath a day divider, using the system locale's date format or YYYY-MM-DD when no locale is set.

Evidence: [composition](docs/digests/image-composition.md) and
[TUI](docs/specs/tui.md).

Claude, Codex, OpenCode and Pi feature installs must track `@latest`; do not pin their feature
versions. Antigravity (`agy`) installs the latest verified native release.
Infrastructure pins (OpenShell, terminal libraries, CI lint) are
separate and deliberate. Separate npm by role: the package an agent profile
names lives in `/opt/yoloctl/npm`, installed and updated only as the
`yoloctl-maint` user from its private home and cache, never writable by the box
user; every other npm install uses `/home/sandbox/.npm-global`. See
[agent maintenance](docs/digests/agent-maintenance.md).

Keep the folder server inside the selected implementation. For SFTP, keep
`pkg/sftp/v2` pinned with its isolated decoder and cleanup patches.
Keep handle metadata descriptor-based, apply creation modes before publication,
and sync the mutated parent descriptors before namespace replies. SSHFS is not
native database storage; retain the [share boundaries](docs/digests/vm-shares.md)
and follow [dependency maintenance](third_party/README.md#pinned-sftp-server).

Automatic storage cleanup owns only unreferenced composed tags and unused
BuildKit cache. Preserve declaration/base/alias and actual-container identity
retention, complete inventories, native locking and foreground cancellation;
never expand it to box data or generic container/volume pruning. Controller-derived per-box cache directories
are retained across ordinary stop/start/recreate and cleared only by explicit
`box cache clear`, `box recreate --clear-cache` or box destruction, never by
automatic storage cleanup. See
[storage cleanup](docs/digests/storage-gc.md).
Image-build admission requires min(20% of the system disk, the native
`storage.build_reserve_max` cap), default 10 GiB; this changes no cleanup
target and imposes no quota on box writes.
Keep existing free-space checks on host backing filesystems separate from
checks inside the VM.
Keep storage pauses recoverable in memory: never turn them into a forced-stop
fallback or replay an interrupted operation. See [host storage](docs/digests/host-storage.md).

Keep `opensLiveSurface` as the single CLI-to-TUI routing rule. The palette
executes the same binary and uses Cobra completion. It splits whitespace;
it is not a shell parser. Pin terminal dependencies and evaluate upgrades with
focused keyboard/query/rendering regressions and the strict
`make test-terminal-fidelity` acceptance corpus (also in ordinary tests).
The pinned Ghostty WASM artifact builds with Go alone; regenerating it requires
the exact Zig toolchain and source hash recorded by `scripts/build-terminal.py`.
Keep its bridge, native patch, manifest, licenses and artifact consistent; check reproducibility
after changing them. The pinned host renderer carries isolated color, mouse and
text-input patches; follow [its maintenance notes](third_party/README.md) before changing it.
Passing the enumerated corpus is not proof of native
fidelity. Preserve input ordering and responsive control under PTY backpressure. State the tested
terminal versions, configurations and coverage limits when claiming parity.
Keep multiple attachments interactive. A slow output client must not hold the
session's shared state lock or stall other viewers.

Preserve application mouse ownership and complete gestures across tab/size
changes. Local tab selection uses native graphemes, wrap metadata and tracked
history; palette selection remains host-owned. Yoloctl local copy requires an explicit action,
never a mouse release, and shares the default-on `seams.clipboard` policy with
image paste and application OSC 52 writes. The native chat and follow views are such
applications: their human-authorized drag selection copies displayed text on
release through that same policy (see [chat interaction](docs/digests/chat-interaction.md) and
[follow view](docs/digests/follow-view.md)). Preserve application copy preferences
and bounded host terminal identity at launch; do not force agent settings. Do not assume
that a host-consumed copy shortcut reaches yoloctl.
Measure cell pixels explicitly; never infer them from padded window totals.
Keep host mouse unit changes acknowledged and serialized with tracking. Unknown
geometry must remain unknown, including in compatibility views.

The holder owns canonical VT state and answers terminal queries once. Managed
views restore exact-build/core snapshots over private inherited channels;
command stdout must never impersonate those channels. Keep standalone managed
attachment as the default and `--passthrough` as a bounded compatibility view.
All views retain input; serialize shared resizes and preserve explicit limits.
Keep input on one ordered path across snapshot publication so setup typeahead
survives. Per-view scrollback caps must not change canonical native retention;
the holder owns synchronized-output timeout events.

Handle OSC 52 only at the outer host boundary. Validate selection, base64 and
size; never allow OSC 52 reads or replay clipboard writes on reattach.
Keep inherited palette indices and application color overrides distinct. Deliver
bells only as live events; preserve native parser boundaries when filtering replay.
Nested clients set `YOLOCTL_TUI=1`. Managed image paste is a separate explicit
host action: read only after local Ctrl+V and validate PNG bounds. Reuse a copied
workdir PNG only after a confined read proves matching bytes; otherwise upload
through confined SSH. Paste the quoted guest path in input order. Browser requests use one
live managed view and host-owned policy, never terminal output or replay.
Do not add guest clipboard-read RPC, arbitrary file/opener commands, automatic
retries or host admin authority. One exception is narrow: native chat and
Follow in a host TUI may ask their TUI to present one visible line of a ```` ```yoloctl ```` fence.
Native chat may also present `yoloctl activity SPACE --operation ID` for a failed
Activity line: the chat view builds it from a local system record that the space's
controller sent through the chat server's private socket, with the operation ID it
checked. The TUI still parses and classifies the line; for the displayed space it
is one click, because it opens the audit view as the palette would and runs nothing.
The TUI parses and classifies the line itself and runs it once per click as the
person's ordinary command. One click can run `box list` for the displayed
space, even when it has no boxes. It can also run `box exec` on an ordinary
running box, on the disk and with the declaration ID the chip showed, that is
not the space's chat server. For exec, the card shows the program and
arguments; that program can change files inside the box. `box start`, `box
stop` and `box restart` are one click on an ordinary box, stopped or running,
and so are a privileged box's or the chat server's stop and a running
privileged launch's restart, as an operator may; so are the named reads
(`box logs`, `show`, `inspect`, `session`, `diff`) of any declared box, by
name as typed, and `box attach` of a running ordinary box and `space view`,
which open their live view as the palette would. A
one-click line keeps the operator's launch rules. `box destroy`, `box
recreate`, any other privileged launch, the chat server's start or restart and
every other command need the person's confirmation first. The
controller checks the command and the target before the first effect. A box's
TUI, passthrough and terminal output never send it. Preserve passthrough's terminal-only boundary;
see [host integrations](docs/digests/host-integrations.md) for exact limits.
A command card runs exactly what the typed command runs, with no extra identity
checks.

## Development and documentation workflow

Keep Git history linear. Integrate branches with `git merge --ff-only`; never
create merge commits. Coordinate rebases with the branch owner, preserve frozen
review artifacts, and validate the resulting candidate before integration.
Never credit a coding agent as co-author: no `Co-Authored-By` or other
agent-attribution trailers in commits, and no agent attribution lines in PR
descriptions. This overrides any agent or harness default. Always write
commit messages in the Conventional Commits format (`type(scope): summary`,
for example `fix(lima): pin the full container stack`).

Only leogr publishes main. He runs `bash scripts/push-main-checked.sh`, which
checks the candidate on Linux and macOS before fast-forwarding remote main.

When a plan adds an alternative to an existing product workflow, keep it
opt-in until leogr approves a change to the default. Use a real example to
show what the choice changes for the user. Describe each route's limits and
how to verify it.

When replacing or upgrading an implementation, functional parity with the
existing behavior is the bar. When a component is ported to another language,
parity means its product behaviour: the inputs, outputs, files and effects
that yoloctl or the person depend on. Do not reproduce the old language's
runtime artifacts, such as its errors, limits, locale handling or formatting
quirks. Product code, meaning what yoloctl ships or runs for the person, is
written in Go or Rust: Go for the main executable, Rust usually for a small,
self-contained binary, especially where performance matters. Other languages
in product code need leogr's explicit exception. Standing exceptions: shell,
where a container entrypoint, a launcher or an image build step needs it;
JavaScript for OpenCode plugins and Pi extensions; Zig
for the Ghostty terminal bridge; C for patches to the guest's Linux kernel.
Tests and maintenance tools may use another
language when it helps. Any guarantee, proof or check beyond what the
current implementation provides needs leogr's explicit approval, with its cost
shown, before plans, contracts or reviews may make it a requirement.
Choose the simplest design first, and add a limit, timeout, cap or guard only
where it protects against a concrete failure, never as a default and never on
user-owned local inputs without a concrete reason: plans, reviews and findings
must not require or invent such bounds, and "unbounded" is a finding only with
a concrete harm shown.

Give agents rules in conversation or skill text; do not add code that
enforces them.

A check that refuses must also resolve what it found: recover or update to the correct state when it can, or name the one action that fixes it. A refusal that leaves the person or an agent stuck is a bug. Advice follows the same rule: a view, plan, offer or prompt that suggests an action suggests one that can succeed. When a state needs a heavier remedy than the usual one (a damaged box program set needs `space recreate`, not `box recreate`), every place that would suggest the lighter one names the heavier one instead, with the same sentence as the refusal. Handle rare damage simply: one check and one sentence, with no repair machinery and no new guarantees.

Fix a defect instead of working around it. Never write text that documents a
defect, such as "check the history, it may have succeeded".

Never let a command fail because a short fixed timeout expired. A wait follows
its caller's deadline and Ctrl+C. A short limit is allowed only for one try
inside a loop that keeps rechecking. Where nothing else can end a single wait
(no client, detached, in-box or server work), use a two-minute fail-safe for
that one wait, never for the whole operation. An optional source in a view that
shows several gets one minute, then only that source is shown as unavailable.
Helpers that fail nothing (Tab completion, a Mermaid drawing shown as source)
may keep short limits but must never block the user.

Before every commit or push, run `make check` (docs, script tests, vet,
Darwin arm64 and Linux arm64/amd64 cross-vet, tests and lint).
Run `make check-native-reproducible` only for a stated purpose, such as
investigating a change in helper bytes after a toolchain update.
Keep this proof out of routine gates.
Use the CI-pinned lint fallback when no local linter exists. Run the relevant isolated
live smoke for VM/image/policy/account/auth/lifecycle changes. Report
unavailable host checks explicitly; do not treat a simulated test as runtime
validation. Do not modify the VM/account hosting the active
coding session to test it. Keep ignored research/build artifacts out of source
scans and commits. When large ignored trees are present, scope Go checks to the
maintained packages:
`make check 'PKG=./ ./assets/... ./cmd/... ./internal/... ./pkg/...'`.
The root package binds the separate OpenShell helper's production source inputs;
include it when scoping checks so its source/dependency regressions still run.

Before a candidate build is handed over, check its identity links (the OpenShell helper and the VM start program); change VM init only when the guest needs it.

Linux-only syscalls, constants and paths live in files with a `_linux.go`
suffix or a `//go:build linux` constraint; the darwin cross-vet in
`make check` enforces it. Test fixtures stay portable: Unix socket paths short
enough for macOS (under 104 bytes), no Linux-only devices or paths without a
`t.Skip` on other systems.

For macOS-facing changes, check the affected BSD file, process or terminal
behavior. For file creation, cover parent-group inheritance and the caller's
umask. Use macOS-compatible shell commands in host fixtures. Record the
macOS and toolchain architecture when reporting a native run or a Rosetta run.

For behavior changes, update CLI and manifest/runtime contracts together,
preserve shared resolver/lifecycle paths, and add focused regression coverage.
Policy golden changes must represent intentional policy changes.

When a change adds or changes a feature that agents or the person use through yoloctl (chat, TUI, recipes,
operator commands, Markdown features), the same change reviews the agent texts (`assets/instructions-v1/`,
`assets/box/`, `assets/team/yolo-team/`, `assets/operator/`) and updates them so
agents use the feature correctly. Reviewers check that review as part of their verdict.
Skill text says only what agents need often; rare cases go in command
messages or docs.

Immediately before a requested commit:

1. Inspect its diff for changes to documented behavior, constraints, identifiers,
   dependencies or validation requirements.
2. Re-read affected code/tests, update digest facts and citations, then dependent
   specs and the index. Remove stale claims. If there is no KB impact, state
   that assessment without creating a meaningless docs edit.
3. Run `make docs-check` for documentation structure/links and run repository
   checks. Commit implementation and its documentation together when committing
   is requested.

If a commit bypassed that review, apply it promptly afterward as a recovery
step. This does not require an extra docs commit after every normal commit.

The root README.md describes the latest tagged release; change it only when preparing a release. Everything under docs/ describes the current main and changes with the code.

The KB uses an index, high-level specs, and short implementation digests.
Distinguish `[FACT]`, justified `[DERIVED]`, uncertain `[INFERENCE]`, and
unverified `[ASSUMPTION]`. Digests retain directly verified facts; specs cite
those digests or code. Cite significant claims beside the text, with precise
files/symbols/lines and verification revisions. Digests never cite specs as
evidence. Keep history, proposals and session logs out of the permanent KB.

Follow the [KB evidence conventions](docs/README.md#evidence-conventions) for
numbered citations and verification revisions. `make docs-check` validates
structure, not truth; review claims against their referenced symbols. Keep
specs brief and digests generally under 900 words including sources.
