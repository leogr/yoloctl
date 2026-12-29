# VM controller, transport and recovery

Verification: `272abb082790962572505495756706d40d73f06c` and accompanying N1/N2 changes; acknowledgment removal re-read at `433a380405cd3f5dc4b1b12b2ed06a6c4ed4a96e` and accompanying changes; re-read cited sources when changing behavior. Exec-preflight re-read at `351da19df8eb0c537435095db835d13678bc5372` and accompanying changes. The Go account-state action re-read at `6833ceb7d1d75e0cf136d598f0cbbb32eb8e3679` and accompanying changes. Updated source anchors checked at `eb2f9469` and accompanying changes.
Caller and request deadlines re-read at `c6eca54e3cbaaba438bc3cd130a6d19e115ff5c5` and accompanying changes. A drain its caller ends verified on `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes. A rendered failure's message on `ExitError` at `02bc8eb92737785f679257bff9aa85ff01692ea5` and accompanying changes.
Worker drain and opening-exchange fail-safes verified on `608fe76786cd0cd7bfa4ea8ad3c436d60c048356` and accompanying changes.
Storage verification route re-read at `b467b7db965825f46b0de9b3b48b992269595df8` and accompanying changes.
Exec input handling verified at `5e00f928a404fb7027186acd35df045a548ff1c8` and accompanying changes.
Editor launch verified on `755fbebe8a10` and accompanying changes.
Guest connections checked at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.

Catalog load reuse verified on `5a4b9acf13bce7f18501300ad49117613ee08a91` and accompanying changes. Editor recovery re-read on `1287d0b6c342fdb78f67f396aedc27af67296bbc` and accompanying changes.

[FACT] Public clients reuse the service's Cobra definitions and route registered
operations to one root controller inside the selected VM. Host clients use a
fixed adapter SSH bridge to its private admin socket; operator clients use their
provisioned Unix endpoint. Workers execute the same services locally, scoped by
a fixed root-owned context. There is no host controller daemon or generic
shell/filesystem RPC. Ordinary routed reads and the selected VM lookup follow
the command context. The local terminal stays interruptible before controller
hello and during the read. [1](#source-1) [2](#source-2) [3](#source-3) [41](#source-41) [42](#source-42)

[FACT] After checking the bootstrap and selected bundle, preflight reports a
confirmed stop with `yoloctl space start SPACE`. The user-error exit class is
unchanged. A declared space without a VM keeps its start command. A VM that
is still starting supplies no start hint. [42](#source-42) [46](#source-46)

[FACT] The host stores schema-3 boot authority; defaults, box/account declarations
and secrets live in private `config/` directories on the existing ext4 data
disk. Runtime loading verifies the selected executable, disk UUID/marker/live
bind and directory ownership without preparing or repairing storage. Explicit
deployment/import owns bind preparation. Native declaration I/O is bounded, no-follow and
restricted to that store. The controller reads its own storage in Go
([native route](native-account-storage.md)) within a two-minute fail-safe. A
direct host check (space recreate) runs the installed companion's
account-state action and follows its caller; its
read-only verification bounds output capture, with a two-minute bound only on
the output drain after the action exits. Incomplete output supplies no identity. [31](#source-31)
Writes flush the file, rename, then flush its parent;
post-replacement flush failure reports an uncertain commit. Native deletion
also flushes its directory. Host shares carry no declaration lock or write.
[3](#source-3) [4](#source-4) [5](#source-5) [6](#source-6)

[FACT] Explicit deployment reaches guest tools through the selected driver
before the controller is serving. A mount change rechecks the proposed grants
over the same tool route after drain. A refusal leaves the grants unchanged
and names the start command that reopens the controller. [36](#source-36)

[FACT] After deployment the host polls controller readiness for up to two minutes
in total. Each ping retains the ordinary ten-second guest diagnostic bound;
caller cancellation or an earlier deadline wins, including over a simultaneous
successful reply. Failed pings do not renew the total budget or imply process
death, and the loop does not redeploy or restart the controller.
[36](#source-36)

[FACT] Protocol 3 uses bounded length-prefixed JSON frames. Handshake requires
matching bundle, protocol, space and supplied generation. Methods and flags are
validated against the explicit registry/shared Cobra surface; positional flag
injection is rejected. Secret/import payloads use a private worker descriptor,
not argv or receipts. Fixed worker intake claims payload/checkpoint ownership
and any recognized phase/launch handles before runtime loading can exec a child;
its typed envelope must use exact canonical encoding. Optional launch observation
does not grant effects. [28](#source-28) [29](#source-29) [30](#source-30) Stdout/stderr remain separate for nonterminal calls;
terminal calls relay a PTY, resize and signals. Managed attachments additionally
relay a private duplex session channel, with independent input credits and
no snapshot parsing from stdout. [21](#source-21) Stdin EOF does not stop output;
input credits bound buffering. The initiating `box exec` client forwards bytes
returned with a read error before sending EOF. On remote success it returns
any local input failure already observed, without waiting for a blocked read.
[17](#source-17) [14](#source-14) The inherited checkpoint stream has one physical
owner for effect, image, advisory and original-handoff checks; canceled waiters
leave active exchanges untouched. Fully received parent uncertainty survives
concurrent cancellation. [32](#source-32) Untouched local cancellation also
leaves the original handoff reusable; active stream loss and original pin loss
remain sticky. Classification ignores nested caller-supplied error markers.
[33](#source-33)
Control-only requests send no stdin/EOF frames.
Unless stdin and stdout are both terminals, a routed command leaves input to the
caller, so a shell loop keeps its list and a pager its keys. Only `box exec` and
`attach`, and the questions of `box recreate` and `account destroy`, get it
(`readsPipedInput`). [41](#source-41)
A worker's structured log records use one more private pipe, appended after
every other inherited descriptor and recorded by pipe identity; intake claims
it close-on-exec before runtime loading, so tools never inherit it. The
request carries the host verbosity. The controller relays each record as a
`log` frame and reads the pipe to EOF before the exit frame, waiting at most
2 s after the worker exits, then sends an explicit incomplete-stream record;
a partial or corrupt tail is reported, not parsed. An exit frame names an
`interrupted` receipt state (also accepting legacy states); the client exposes it, and
whether it already rendered a failed/unknown outcome record, on `ExitError`;
for a known failure it rendered, the record's message (`Outcome`; the
exit's own text is unchanged).
[34](#source-34) [35](#source-35)

[FACT] A pipe-mode worker writes into pipes the controller owns, so waiting for
it ends at its exit. The controller then kills the worker's group and joins the
checkpoint descriptor and the output, each within a two-minute fail-safe; from
that exit on every client write has the same bound, also through the server's
own later joins. A client that stopped reading is detached; only a
cancellation that preceded the worker's exit interrupts its recorded result.
After an expired output join a source that has nothing to read and no end is
held by a process outside the group: the PTY master is read through a
pollable duplicate, so that wait ends too, and the command is reported
interrupted. Each wait of the opening exchange (hello read and write, request
read) has its own two-minute fail-safe. [43](#source-43) [44](#source-44) [45](#source-45)
Bridge closure permits a bounded graceful exit before killing a stuck process.
[17](#source-17) [18](#source-18) [2](#source-2) [7](#source-7) [8](#source-8)

[FACT] One native space lock serializes declaration/runtime apply and update.
Controller-owned image preparation runs outside it; see
[image preparation](image-preparation.md) for cap, private publication and cancellation.
Entity locks follow it. Catalog/status reads bypass it; identity-guarded
chat attachment lookup still takes a shared lock. Existing-holder attachment and
active exec/attach streams release setup admission; local editor waits hold no
mutation lock. Editor save compares declaration/settings bytes and file identity,
catalog digest and boot generation, rejecting concurrent or identical-inode
replacement. Each worker uses a private catalog snapshot from two matching
inventories of the read-only host catalog directories. It skips hidden files,
such as an editor's lock, and refuses symlinks with visible `.yaml` names. If
the local box editor exits with an error or the edited copy cannot be read, the
client dispatches no apply. It retains a remaining regular file that differs
from the original and reports its path. Account editor local failures still
remove the temporary copy. [9](#source-9) [10](#source-10) [11](#source-11) [47](#source-47)

[FACT] The shared editor launcher runs an executable path directly when it
resolves. For an `EDITOR` command with arguments, the shell reads the command
and receives the edit file as one argument. [48](#source-48)

[FACT] The worker lazily shares one custom capability load across effective-set
additions and OCI folder grant calculations. Install planning lazily shares one
ordinary Feature load. Both retain load errors for the private snapshot's
lifetime. Without an installed snapshot those paths read the live catalogs.
Effective sets borrow the nested slices of cached capabilities as read-only
data for the worker's lifetime.
The cache lives outside the OpenShell helper's compiled source inputs.
[37](#source-37) [38](#source-38) [39](#source-39) [40](#source-40)

[FACT] A drain persists maintenance before waiting for admitted setup and a
running recovery check. It waits as long as its client does, with no bound of
its own: the client sends nothing after the request, so its leaving (Ctrl+C or
its own budget) ends the wait. A caller already gone closes nothing, and one
that leaves during the maintenance write or the wait gets no success. When the
last waiting drain ends that way and no drain has completed since admission
closed, it reopens admission; the operations it waited for go on. A completed
drain, or maintenance from before it, keeps admission closed. [12](#source-12)
[14](#source-14) While draining, new work is refused except `box stop`, which is admitted
and never waits at its gate ([box stop and start](box-stop-start.md)). Host-only resume durably clears
maintenance after export without restarting workers or clearing receipt failures. Independent session units survive controller
restart. The guest supervisor terminates old controller workers before a new
instance starts; startup then recovers pending receipts with the finalization
classifier. No request is automatically replayed after a lost reply.
`space operation` only reads (no acknowledgment option or method); interrupted outcomes hold
nothing and nothing is retried or undone. Gating, evidence, automatic observation,
running reservations and receipt-storage repair are in
[interrupted-outcome recovery](controller-recovery.md).
[12](#source-12) [13](#source-13) [22](#source-22) [26](#source-26)

[FACT] Effect gates start at `effect_phase: waiting`. Private duplex FD 4
acknowledges `BeginEffects` after retaining `started` in the original live
admission (written now or late); stdout cannot
authorize effects. After authorization, signals, panic or a missing normal
completion, process-wait errors, malformed checkpoints and explicit uncertain
effects close interrupted unless the controller knows setup or completion.
Stored waiting history after a process restart cannot prove an ungranted gate.
Only `box.attach` also owns authorized setup: its client's loss detaches
instead of canceling, and finalization follows the execution, not the client.
[23](#source-23) [24](#source-24) [8](#source-8) [12](#source-12) [27](#source-27)

[FACT] `box.exec` checks its declaration and authoritative runtime inventory
before any SSH dial, without session probes or implicit starts. Missing, invalid,
stopped or unavailable targets return known refusals. SSH handshake, channel and
PTY preparation precede command permission; setup releases immediately before the
exec request. Setup failures say the command was not started. A lost exec-request
reply, later interruption or missing remote exit status records non-fencing
`interrupted`: queryable, never replayed and never reserving its box. Receipts
keep known remote exit statuses. Legacy exec outcomes migrate on controller startup. [2](#source-2) [13](#source-13) [25](#source-25)

[FACT] Unit/PTY tests exercise frame/scope rejection, byte streams, flow control,
resize/final output, signal status, cancellation, revocation, failed receipt
writes, drain, recovery, publication and
catalog snapshots. They do not establish Linux/macOS live VM behavior; the
isolated controller and archive scripts are separate runtime gates.
[14](#source-14) [15](#source-15) [16](#source-16)

[FACT] Frontend fixtures inject operator metadata detection so host-offline
tests remain isolated inside an operator-enabled development box. Operator
guard tests exercise disallowed commands and cross-space routing without a
runtime connection. Production detection still reads the provisioned endpoint;
this test seam does not change server authorization. [19](#source-19)
[20](#source-20)

## Sources

1. <a id="source-1"></a> [cmd/yoloctl/controller_lifecycle.go](../../cmd/yoloctl/controller_lifecycle.go#L29) — newClientRootCmd.
2. <a id="source-2"></a> [cmd/yoloctl/controller_internal.go](../../cmd/yoloctl/controller_internal.go#L46) — controllerOperations, runControllerWorker, controllerCommandArgs.
3. <a id="source-3"></a> [internal/controller/runtime.go](../../internal/controller/runtime.go#L18) — `LoadRuntime`, `VerifyRuntimeStorage`, `PrepareRuntimeForLifecycle`, `PrivateDir`.
4. <a id="source-4"></a> [internal/spaceconfig/bootstrap.go](../../internal/spaceconfig/bootstrap.go#L25) — Bootstrap, Settings.
5. <a id="source-5"></a> [internal/manifestio/io.go](../../internal/manifestio/io.go#L26) — Read, Write, Remove.
6. <a id="source-6"></a> [internal/safepath/safepath.go](../../internal/safepath/safepath.go#L159) — WriteFile, ReadFileInfo, RemoveFile.
7. <a id="source-7"></a> [internal/controller/protocol.go](../../internal/controller/protocol.go#L208) — framing, MatchHello, Authorize, Request.Validate.
8. <a id="source-8"></a> [internal/controller/worker.go](../../internal/controller/worker.go#L60) — RunWorker process/PTY lifecycle.
9. <a id="source-9"></a> [cmd/yoloctl/space_operation.go](../../cmd/yoloctl/space_operation.go#L23) — native mutation guard and fast attach.
10. <a id="source-10"></a> [cmd/yoloctl/controller_documents.go](../../cmd/yoloctl/controller_documents.go#L192-L312) — revision checks and editor apply.
11. <a id="source-11"></a> [internal/controller/catalogs.go](../../internal/controller/catalogs.go#L18) — `CatalogSnapshot`; `TestCatalogSnapshotSkipsHiddenFiles` in protocol_test.go.
12. <a id="source-12"></a> [internal/controller/server.go](../../internal/controller/server.go#L160) — Drain, admission, recovery refusal, receipts and stream dispatch.
13. <a id="source-13"></a> [internal/controller/receipts.go](../../internal/controller/receipts.go#L103) — authorizedCommand, interrupt, Recover, Begin, retention.
14. <a id="source-14"></a> [internal/controller/protocol_test.go](../../internal/controller/protocol_test.go#L411-L472) — `TestExecInputReadError`, `TestExecExitDoesNotWaitForStdin` and other stream, recovery, framing, drain and publication regressions; `drain_caller_test.go` a drain its caller ends.
15. <a id="source-15"></a> [internal/controller/worker_test.go](../../internal/controller/worker_test.go#L115) — worker byte streams, PTY and cancellation regressions.
16. <a id="source-16"></a> [scripts/smoke/space-archive.sh](../../scripts/smoke/space-archive.sh#L1) — archive runtime smoke; controller-operator sibling covers live operator RPC.
17. <a id="source-17"></a> [internal/controller/client.go](../../internal/controller/client.go#L180-L533) — `Call`, including stdin and exit handling, and `methodHasInput`.
18. <a id="source-18"></a> [internal/controller/transport.go](../../internal/controller/transport.go#L39) — bounded graceful commandTransport.Close; subprocess regressions in transport_test.go.
19. <a id="source-19"></a> [cmd/yoloctl/controller_client_test.go](../../cmd/yoloctl/controller_client_test.go#L149) — stubOperatorClient and frontend guard/routing regressions; host-offline fixture in controller_test.go.
20. <a id="source-20"></a> [cmd/yoloctl/controller_client.go](../../cmd/yoloctl/controller_client.go#L45) — loadOperatorClient and selectControllerTarget; production metadata loader unchanged.

21. <a id="source-21"></a> [Managed view transport](session-views.md) — request validation, descriptors, protocol framing and transport tests.

22. <a id="source-22"></a> [Guest supervisor](controller-supervision.md) — failure-only restart, verified cgroup cleanup, stop joining and VM-image rollout.
23. <a id="source-23"></a> [Effect protocol](../../internal/controller/effects.go#L34) — trusted gate, checkpoints and completion.
24. <a id="source-24"></a> [Effect regressions](../../internal/controller/effects_test.go#L18) — real workers, locks, malformed/stdout bytes, durable checkpoint failures, recovery, exec outcomes and retention.
25. <a id="source-25"></a> [cmd/yoloctl/run.go](../../cmd/yoloctl/run.go#L108) — `execInAgentboxInteractive`; `preflightBoxExec` in exec_preflight.go; production-registry and real SSH regressions in exec_receipt_test.go and exec_preflight_test.go.
26. <a id="source-26"></a> [No acknowledgment](../../internal/controller/interrupted_test.go#L1) — `TestAcknowledgeMethodsAreGone`; CLI `newSpaceOperationCmd` and `TestSpaceOperationHasNoAcknowledgeOptions` in exec_receipt_test.go.
27. <a id="source-27"></a> [Owned attach setup](attach-setup.md) — gate order, error-free output, held input and acknowledged handoff.

28. <a id="source-28"></a> [Early worker intake](../../cmd/yoloctl/controller_worker_intake.go#L105) — pre-runtime capture; runtime/auth/effect checks still apply.
29. <a id="source-29"></a> [Mandatory ownership](../../internal/controller/worker_private_input_linux.go#L120) — raw full-pair eligibility and unknown handles untouched.
30. <a id="source-30"></a> [Canonical payload](../../internal/controller/worker_private_input.go#L33) — exact closed typed worker decoding.

31. <a id="source-31"></a> [Storage verification transport](../../internal/accountstate/verify.go#L53) — the host route's verify-only bounded output/pipe settlement and closed UUID response; the controller's own route is `executeNative` in native_linux.go.

32. <a id="source-32"></a> [Physical checkpoint owner](../../internal/workercheckpoint/channel.go#L97) — sole original File, closed operations, cancellation admission and complete-reply preservation; transport possession supplies no VM/SDK grant.

33. <a id="source-33"></a> [Original handoff checkpoint](../../internal/vmanchor/worker_checkpoint_binding_linux.go#L76) — local cancellation versus sticky original source/stream failure; physical channel classification is outermost-only.


34. <a id="source-34"></a> [Worker log pipe](../../internal/controller/worker.go#L83) — log pipe creation, `LogFD`/`LogPipe` after the handoff pair, relay goroutine and `joinWorkerLog` before return; `OpenWorkerLog` in worker_log_linux.go; intake claim in cmd/yoloctl/controller_worker_intake.go and `InitWorker` in controller_internal.go `runControllerWorker`.
35. <a id="source-35"></a> [Log frames](../../internal/controller/log_transport.go#L1) — `LogVerbosity`, `frameLog`, `relayWorkerLog`, `joinWorkerLog`; client.go `case "log"`/`"exit"`, `ExitError.Rendered`/`State`/`Outcome`, `OutcomeRendered`; server.go exit `State`.

36. <a id="source-36"></a> [Deployment readiness](../../cmd/yoloctl/controller_deploy.go#L439-L464) — `controllerReadyTimeout`, `waitControllerReady`.
    [Guest tools and bridge](../../cmd/yoloctl/controller_deploy.go#L74-L116), [recheck after drain](../../cmd/yoloctl/controller_mounts.go#L125-L146) and [connection tests](../../cmd/yoloctl/controller_connection_test.go#L52-L134).
37. <a id="source-37"></a> [Snapshot loader](../../internal/catalogsnapshot/catalog.go#L14-L46) — `Use`, `Loader`; `executeControllerWorker` selects the private copy before dispatch.
38. <a id="source-38"></a> [Capability consumers](../../internal/capabilities/capabilities.go#L464-L553) — `CatalogNetworkBinaries`, `EffectiveSet.Add`, `Capabilities`, `Effective`; reader check in `cmd/yoloctl/catalog_snapshot_consumers_test.go`.
39. <a id="source-39"></a> [Feature install planning](../../internal/features/features.go#L509-L544) — `InstallPlan`, using the snapshot loader from `internal/features/user.go`.
40. <a id="source-40"></a> [Helper input audit](../../scripts/check-helper-inputs.py#L37-L76) — compares the compiled identity and actual Linux amd64/arm64 production inputs against Go's selected packages.

41. <a id="source-41"></a> [Routed read](../../cmd/yoloctl/controller_client.go#L453) — `callControllerTerminal`.
42. <a id="source-42"></a> [VM lookup](../../cmd/yoloctl/controller_deploy.go#L145-L163) — `checkControllerSpace`.
43. <a id="source-43"></a> [Worker drain](../../internal/controller/worker.go#L385-L461) — `drainUntil`, checkpoint and output joins after the group kill, own output pipes (L189–L210), `drainSource` (L492–L533), `pollableDup` (L557–L575).
44. <a id="source-44"></a> [Opening exchange](../../internal/controller/server.go#L351-L385) — `readFrame`, `writeFrame`; `DrainDeadline` and `Exited` on the connection (L1080–L1087), the cancellation before exit in finalization (L1130–L1136), the exit frame write (L1183).
45. <a id="source-45"></a> [Fail-safe](../../internal/controller/failsafe.go#L9) — `controllerFailSafe`.
46. <a id="source-46"></a> [Stopped-space diagnostic](../../cmd/yoloctl/view_space_status.go#L15) — preflight wording, pinned lookup and error wrapping.
47. <a id="source-47"></a> [Local editor recovery](../../cmd/yoloctl/controller_client.go#L321-L397) — `editThroughController`; `controller_edit_recovery_test.go`.
48. <a id="source-48"></a> [Shared editor launcher](../../cmd/yoloctl/agentbox_reconcile.go#L557) — `runEditor`; `TestRunEditorCommand` in agentbox_reconcile_test.go.
