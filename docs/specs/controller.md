# Space controller and operator boundary

[FACT] One controller inside each VM owns defaults, box/account declarations and
secrets on the native data disk. The host owns boot authority, host grants,
catalogs and UI preferences. There is no installed host daemon, shared declaration writer,
or host/guest advisory lock. The Firecracker adapter has one private host helper
per running VM for device transport; it has no controller authority.
[1](#source-1) [2](#source-2) [5](#source-5) [21](#source-21)

```mermaid
flowchart TB
  subgraph Host
    CLI["yoloctl CLI / TUI"]
    Boot["Boot record: disk identity, grants, UID/GID, VM settings, bundle"]
    Catalogs["Global catalogs: agents / features / capabilities"]
    Projects["Host projects"]
    UI["Context and TUI preferences"]
  end
  subgraph VM["One space VM"]
    Controller["Root controller + shared CLI workers"]
    subgraph Data["Independent persistent ext4 data disk"]
      Config["config: space defaults / boxes / accounts and secrets"]
      Native["account-state: per-account / per-agent native files"]
      Meta[".controller: activation, maintenance, operation receipts"]
    end
    System["System disk: OS, binaries, images, containers, ephemeral workdirs"]
    Volatile["/run: native locks and scoped sockets"]
    Box["Operator box: identical yoloctl frontend + read-only guidance"]
    Holders["Independent session holders / terminal replay"]
  end
  CLI -->|"Adapter SSH: fixed admin bridge"| Controller
  CLI -->|"explicit lifecycle"| Boot
  Boot -->|"verified root context"| Controller
  Catalogs -->|"read-only mounts, per-operation snapshot"| Controller
  Controller --> Config
  Controller --> Meta
  Controller -->|"verified native helper"| Native
  Controller --> System
  Controller --> Volatile
  Box -->|"own incarnation socket; box methods only"| Controller
  Projects -->|"explicit granted binds"| Box
  Native -->|"selected leaf only"| Box
  Controller --> Holders
```

[FACT] Exec discovery and attachment are tied to the initiating request and
actual container run. Attach uses the same target authority as exec. The
initiator’s secondary mirror feeds the controller’s live views and optional
unlinked spool independently of command I/O and receipts. [25](#source-25)

[FACT] Ordinary declaration/runtime commands require a running, matching
controller. They never boot or perform offline declaration edits. Explicit
deployment and the grant check after drain reach guest tools independently
of that controller. [1](#source-1) [5](#source-5) `space start` and explicit
import/update own deployment. Recreate retains the data disk;
destroy deletes it after VM termination. An interrupted mutation is queried by
request ID and never automatically replayed. Explicit `space upgrade` uses
host-only workers to publish strictly validated declaration projections and
stop exact old runs that still require recreation. [28](#source-28)
Fixed worker infrastructure is claimed before runtime verification can launch
a child; optional launch observations do not authorize effects. [1](#source-1)
Every mutation authorizes effects from its live admission and footprint over a private
worker channel; confirmed cancellation before authorization is `recovered`
`not-applied`. The controller also resolves an outcome from a durable
completion record or a reviewed read-back of an exact account or chat-revoke
document. An ended operation without a proven result closes as `interrupted` and
holds nothing. One bounded current-disk, recorded-scope observation records the
container state separately from historical success; an unavailable observation
is recorded as such. Matching document proofs can still establish applied once.
Ordinary recording failure preserves the current live result and reservations,
then publishes the latest record late. Actual native-storage safety remains separate.
Receipt-storage recovery rechecks current UUID, ownership and live bind read-only;
workers and verifiers never prepare that bind. [15](#source-15)
Fixed root service startup prepares the verified disk’s bind before serving,
including after a guest reboot. [17](#source-17)
`box exec` requires a declared, running box before SSH setup. Target and SSH
setup failures return known refusals before the command request. An authorized
exec whose result is lost is interrupted and never replayed. A local stdin
read failure makes an otherwise successful `box exec` fail. A remote failure
keeps its exit status. [1](#source-1)
Interrupting a `box attach`/`box use` client does not end an owned setup: before
authorization it cancels cleanly; afterward the controller finishes setup, which
may start a session after the client left. A signal before handoff ends the
client (status75), never the setup. [12](#source-12)
Running executions still exclude conflicting work. `space operation` only
reads: no option or method acknowledges an outcome. [1](#source-1) [3](#source-3)
`control.receipts.watch` streams the same records whenever they change, to the
host and to an operator box of the space, which see the same frame, notes and
explanations included. [24](#source-24)
[DERIVED] Admission now records a box `target`, so a controller build older
than this one cannot read such a receipt and reports its durable history as
unavailable. [24](#source-24)

[FACT] Image preparation is a separate controller-owned phase, outside native
space/entity apply guards. Each attempt exports privately; only the controller
publishes public tags after the requesting operation is permitted. Last-requester
cancellation or recovery abandonment immediately releases capacity and same-input
waiting. Its output remains non-consumable and residual work remains accounted
for; no image-preparation acknowledgment or history wait is required. Legacy
unqualified effects and public apply keep their existing recovery rules.
Returned preflight refusals preserve their original reason, including disk
headroom, as preparation failures without interrupted-build retry advice.
Each requester receives plain build logs through stderr, with bounded independent
delivery for joined clients and quiet-phase feedback. Interactive clients keep
these lines at column zero while raw, without rewriting session output or
redirected stderr.
Managed requests retain their private view channel throughout preparation and
revalidation, including queued input for the eventual attachment.
[16](#source-16)

[FACT] Firecracker PID 1 restarts an abnormally exited controller only after
verified worker cleanup, beginning with a five-second delay. Five automatic
attempts per episode are bounded; 60 seconds of process uptime resets that
budget, so a slow crash loop can continue indefinitely and remains visible in
guest-log cumulative counts. Stop cancels and joins restart work. Restart does
not replay commands, clear maintenance/holds or establish build termination.
Existing spaces require an explicit VM-image recreate to install this policy.
[17](#source-17)

[FACT] Admission and effect gates serialize mutations, except `box stop`: it is
admitted while the controller drains, its gate never waits for running
executions, and when another operation holds the native space lock it stops the
box's exact container beside it. Ordinary recording failures and finished
outcomes do not fence it; actual native-storage identity checks still apply. [19](#source-19)

[FACT] Two kinds of background work run as short-lived `controller-internal`
workers on an idle, certain controller and yield to every admitted mutation:
disposable storage cleanup and, while someone reads the box inventory, at most
one read per minute of the daemon of each live tracked Codex launch. Neither is an
operation: no receipt, never replayed. [13](#source-13) [14](#source-14)

[FACT] Human box create/recreate/start/list and successful space start warn
below the existing image-preparation disk reserve. These optional observations
do not clean storage or change results; JSON and internal reads keep their
output, and the view keeps its existing thresholds. [20](#source-20)

[FACT] `yolo.space.operator` is opt-in full box authority within one space, including
existing accounts, stronger capabilities and delegation. Per-incarnation socket
access and live server checks enforce scope at request and pre-effect admission.
In-flight commands are not periodically re-authorized; stream, controller and
lifecycle cancellation still applies. CLI help and skills do not enforce security.
Binary copies and shared account state do not transfer authority. Operator
recipe runs use the same registered inventory, exec and attach operations as
their ordinary box commands. [4](#source-4)

[FACT] A privileged box (`privileged: true`) limits that authority only at
launch: operators may declare, manage, stop and destroy privileged boxes and
exec in, attach to or use a running one, gaining space-VM root, but never create
or start a privileged container. Restart/recreate of a box the same request proved to be a
running current privileged launch continues it. Declared, stale or uncertain
runtime privilege counts. Host launches warn that every operator gains that
access. [11](#source-11)

[DERIVED] Add future agent powers as explicit registered operations and grants
on this controller. Retain shared command validation, typed requests, exact
bundle compatibility and server-side scope checks; a helper-only restriction
would not protect a privileged executor. [1](#source-1) [4](#source-4)

[FACT] Managed chat separates durable native ownership/membership from observed
application. Host and explicitly authorized operator runtime operations ensure
the VM chat service under the reserved server name, render
private Unix configuration, reload membership and verify exact generation,
digest and live incarnation. Participant binds need explicit recreation.
The confined human JSONL stream has no host credentials or arbitrary command/file
operations; each view's stream registers the saved nickname, one human session
at a time: another view of the account is replaced only after an explicit Take
over. Desired-only recovery APIs still report runtime unapplied; unsupported
AIRC feature probes fail explicitly. Operators can administer membership and
named participant connections, while human view/settings and arbitrary server
execution/attachment remain host-only. Team box changes include a chat-domain
write footprint when they change membership, and a saved trigger cannot perform
automatic enrollment. [29](#source-29) [6](#source-6) [7](#source-7) [8](#source-8)
[22](#source-22) [23](#source-23)

[FACT] The fixed VM chat service uses the verified guest profile on Lima and
the selected guest image on Firecracker; no box serves a room. The controller
checks daemon identity before it opens a human stream. A room still on its old
server box gets only the `space upgrade` remedy until the host upgrade moves
it. See [VM chat service](../digests/chat-service.md).

[FACT] The controller has a send-only callback for SYSTEM posts through the
running chat daemon's verified private control socket. It follows the room's
saved backend and issues one request per attempt [7](#source-7). At live
finalization, a known failed command can queue an Activity line. The publisher
checks the receipt and box identities before sending in finish order. Space
failures use the room's active channels. Box failures require a verified target
account and daemon support for routing to its live joins at publication.
Command results, receipt recovery and drain proceed independently of chat
[27](#source-27).

[FACT] The finite read-only `chat.channel.catalog` operation returns one verified
native desired manifest with an explicit runtime-unobserved discriminator.
It performs no room reread, runtime-wide inventory, mutation lock, repair or
retry; independent live operator authority checks remain required. Existing
list/status observations and all action-time checks retain their contracts.
[9](#source-9)

[FACT] Status/catalog observations and opening a verified healthy human stream
remain available during unrelated mutation locks. Opening first inspects readiness;
uncertain runtime evidence does not trigger automatic setup. [7](#source-7) [23](#source-23)

[FACT] Channel ACL mutations reuse that authority and require one verified
pre-reload/acknowledgment/post-reload incarnation. The stream rechecks current
native channel access before each channel operation. Trusted catalog refresh
can replace identities in an open stream without changing membership.
An equal or newer generation can update the catalog after identity checks.
An older generation leaves it in place. List alone retries a concurrent
native change once within one five-second budget, retaining the initial room/disk/human
identity and repeating authority checks; status stays single-attempt. This behavior
requires deploying the controller with `space start --update-controller`. [9](#source-9)

[FACT] Host-only image publication uses a separate typed, effect-gated
operation with immutable room/channel identity and validated PNG bytes on stdin
within the saved room limit, up to 8 MiB. It invokes the confined artifact CLI
without a new IRC connection or staging mount. A possible publication with no
verified reply remains uncertain; no upload is replayed automatically.
Transcript attachment metadata comes only from validated reserved tags, never
message text.
[10](#source-10)

[FACT] Audit control/viewing/export are host-only registered operations;
operator authority grants no audit access. Desired state is native, while a
separate audit receipt domain records its control operations. Startup reconciliation
skips running audit reservations; interrupted audit outcomes hold nothing. Firecracker uses a fixed PID-1 collector unit and a
read-only support query before toggles; unsupported media needs explicit host
image recreation. [18](#source-18)

[FACT] Saved lifecycle actions use the space controller's private client
route and ordinary same-space operator operations. Each saved action depends on
its saved entry and source declaration. Automatic listener arming uses the same
route with proof of the launch and enrollment and a fixed recipe. Each action's
Activity record links the origin and child admissions, with no mutation
reservation. [26](#source-26)

## Sources

1. <a id="source-1"></a> [Controller implementation](../digests/controller.md).
2. <a id="source-2"></a> [Ownership and paths](../digests/declarations.md).
3. <a id="source-3"></a> [Lifecycle and archives](../digests/lifecycle.md).
4. <a id="source-4"></a> [Operator scope and guidance](../digests/operator.md).

5. <a id="source-5"></a> [VM adapters](../digests/vm-adapters.md).
6. <a id="source-6"></a> [Managed chat state and limits](../digests/managed-chat.md).
7. <a id="source-7"></a> [Managed chat runtime](../digests/chat-runtime.md).
8. <a id="source-8"></a> [Operator chat and human identity boundary](../digests/operator-chat.md).
9. <a id="source-9"></a> [Managed channel catalog and stream](../digests/chat-channels.md).
10. <a id="source-10"></a> [Image publication and recovery](../digests/chat-images.md).
11. <a id="source-11"></a> [Privileged development boxes](../digests/privileged-boxes.md).
12. <a id="source-12"></a> [Owned attach setup and client loss](../digests/attach-setup.md).
13. <a id="source-13"></a> [Automatic VM storage cleanup](../digests/storage-gc.md).
14. <a id="source-14"></a> [Codex refresh read](../digests/codex-refresh-read.md) — the controller's Codex daemon read.
15. <a id="source-15"></a> [Interrupted-outcome recovery](../digests/controller-recovery.md).

16. <a id="source-16"></a> [Controller image preparation](../digests/image-preparation.md).
17. <a id="source-17"></a> [Controller process supervision](../digests/controller-supervision.md).

18. <a id="source-18"></a> [VM-native audit contracts](../digests/audit.md).

19. <a id="source-19"></a> [Box stop and start results](../digests/box-stop-start.md).
20. <a id="source-20"></a> [Disk reserve notices](../digests/disk-reserve-warning.md).
21. <a id="source-21"></a> [Firecracker host runtime and helper](../digests/firecracker-runtime.md).
22. <a id="source-22"></a> [Managed chat membership application](../digests/chat-application.md).
23. <a id="source-23"></a> [Managed chat human stream](../digests/chat-stream.md).
24. <a id="source-24"></a> [Activity view](../digests/activity-view.md).
25. <a id="source-25"></a> [Running exec attachment](../digests/exec-attach.md).
26. <a id="source-26"></a> [Lifecycle trigger declarations and execution](../digests/lifecycle-triggers.md).
27. <a id="source-27"></a> [Chat posts for failed Activity operations](../digests/chat-activity-posts.md).

28. <a id="source-28"></a> [Space upgrade](../digests/space-upgrade.md).

29. <a id="source-29"></a> [Team-mode chat membership](../digests/team-chat-membership.md).
