# Background log storage

Verification: `892c39e9e4b6f0dc31ffa4b2d3090ef65e33b663` and accompanying changes.

For VM and container log output, see [stored log views](log-views.md).

[FACT] The controller service, managed holder and Firecracker guest init use the
shared file Logger: plain UTC RFC3339 timestamps, levels and actor fields, no
colour, consecutive-record folding. Operator restore/serve/shutdown, deferred
maintenance, host-storage pause/recovery and VM-owned diagnostics use that
Logger. Of an agent launch the holder
logs only the program and argument count. These are diagnostic streams, never
operation receipts or proof of success. [1](#source-1) [2](#source-2)

[FACT] Private append logs share the host diagnostics rotation algorithm. Each
append locks the opened generation, checks its identity against the current
name before checking owner/0600/regular-file/single-link privacy, then writes or
rotates and reopens. Four attempts bound name races. Rotation keeps one `.1`
generation and syncs the directory; the existing host log additionally retains
its per-record file/directory sync and quoted-byte format. A stream Writer
splits large writes into at most 64 KiB chunks (or the smaller generation cap).
An oversized old file is replaced with its bounded suffix before normal
appends. No pathname truncation of a live inode is used. [3](#source-3)
[4](#source-4)

[FACT] Firecracker `vm.log` keeps up to 4 MiB per generation; managed guest
unit logs under `/var/log/yoloctl-units` and existing Firecracker
`prepare-*.log` files keep up to 1 MiB each plus one previous generation.
The prepare log remains in its existing cache directory, with its existing
role; no additional stored image-build log is introduced. Lima-owned runtime
logs and journald retain their existing owners and retention policies.
[5](#source-5) [6](#source-6) [7](#source-7)

[FACT] External child bytes are copied unchanged through a real inherited pipe
owned by the long-lived helper/supervisor. No CLI-side exec copier prolongs a
short-lived launcher. Closing the parent's copy does not stop a descendant's
writer. After confirmed producer retirement the receiver drains to EOF; a
unit supervisor retains the relay for an unknown surviving producer. The Firecracker
helper instead exits after its existing bounded retirement wait; its final error
is queued before that wait, with one early-return fallback and no duplicate
record. It does not join an unknown producer or force-close the reader. The
relay cannot outlive the helper process; data still pending at exit can be lost
if the sink stalls for the whole wait. A raw sink write failure is
remembered but does not change the child result or cause a logging-induced
SIGPIPE; subsequent writes still try. Helper records enter the same raw pipe,
so a copied chunk cannot insert them inside a complete small grow-marker write.
Pipe acceptance does not acknowledge persistence; the relay retains disk write
errors in `Writer.Err`. Disk/sink failures can lose diagnostics,
and normal rotation deliberately expires old history. Direct file handlers
receive write errors; captured helper handlers observe their pipe write
instead. Logging is synchronous and adds no disk-I/O timeout.
[4](#source-4) [5](#source-5) [6](#source-6)

[FACT] The libkrun helper replaces the inherited startup log descriptors
with its own pipe. The VM has separate output streams. On return the helper
drains its pipe and writes any final error once through the rotating writer.
This keeps the reason in the current `vm.log` after rotation when writes
succeed. A failed final write leaves the exit status unchanged. [12](#source-12)

[FACT] Vendor output, `YOLOCTL_VM_READY`, disk-grow confirmation markers and the
controller supervisor's episode counters retain their raw formats. Disk-grow
settlement reads the last 4 MiB across both log generations, including a marker
split at rotation; it does not extend that historical search window.
[5](#source-5) [8](#source-8)

[FACT] Regressions cover raw suffixes/two rotations, an oversized existing file,
unsafe current/history files, sink recovery, a real external producer, marker
interleaving with a bypass negative control, and
stdio drain with a child still holding the pipe. Presentation tests cover
partial/control bytes, folding and exact trace output. These are isolated
filesystem/process tests; native VM/daemon behaviour needs separate runtime QA.
[9](#source-9) [10](#source-10)

[FACT] Audit reconciliation/maintenance deferrals use audit warnings without
adding their private error details. A worker's failed completion-record write
is a controller error with the reserved error attribute; abandoned image work
is a builder warning after its orphan evidence is saved. These diagnostics use
the installed file/worker binding, carry no outcome, and do not alter operation
classification, durable evidence or existing admission/cancellation rules.
[11](#source-11)

## Sources

1. <a id="source-1"></a> [Process bindings](../../cmd/yoloctl/controller_internal.go#L412) — `serveController`; `session_hold.go` `newSessionHoldCmd`; `internal/vmguest/init_linux.go` `Run`; `internal/logging/logging.go` `InitFile`, `NewFileLogger`.
2. <a id="source-2"></a> [Controller notices](../../cmd/yoloctl/controller_operator.go#L75) — `restoreOperatorEndpoints`, `serveOperatorEndpoints`; `controller_storage.go` `scheduleStorageGC`; `controller_codex_observe.go` `scheduleCodexObserve`; `internal/session/holder.go` agent launch summary.
3. <a id="source-3"></a> [Append protocol](../../internal/rotatelog/append.go#L55) — `Append`, `appendLocked`, `rotate`; `internal/lima/diagnostics.go` `hostLogAppender`, `appendHostLog`.
4. <a id="source-4"></a> [Stream writer](../../internal/rotatelog/writer.go#L37) — `Open`, `Write`, `Err`, `BestEffort`; `pipe.go` `Pipe`.
5. <a id="source-5"></a> [Firecracker helper](../../internal/firecracker/helper_linux.go#L187) — `Helper`, `helper_log.go` `helperLogFinalizer`, `driver_linux.go` `Start`, `internal/rotatelog/startup.go` `OpenStartupFile`, `stdio.go:22–60` `CaptureStdio`.
6. <a id="source-6"></a> [Unit supervisor](../../internal/vmguest/units_linux.go#L232) — `managedUnit.start`, `watch`, `cleanGroup`.
7. <a id="source-7"></a> [Existing preparation log](../../internal/firecracker/prepare_linux.go#L60) — `prepareLocalImage`, `assembleLocalImage` progress callback in `assemble_linux.go`; `host_storage_linux.go` `hostStorageGuard.step`, `watch`; Lima `limaDriver.LogPath` in `internal/vm/lima.go`.
8. <a id="source-8"></a> [Raw grow settlement](../../internal/firecracker/datadisk_linux.go#L191) — `DataDiskGrowLogged`; `internal/rotatelog/read.go` `ReadTail`; `internal/vmguest/controller_linux.go` supervisor `logf`; `init_linux.go` ready/grow output.

9. <a id="source-9"></a> [Rotation regressions](../../internal/rotatelog/writer_test.go#L35) — raw producer, bounds, privacy, marker; `stdio_linux_test.go` `TestCaptureStdioDrainsBeforeHelperExit`; `marker_test.go` shared ingress and sink-failure controls; `internal/lima/diagnostics_test.go` host concurrency/stale-generation cases.
10. <a id="source-10"></a> [View and grow regressions](../../cmd/yoloctl/space_log_render_test.go#L25) — view tests; `internal/firecracker/datadisk_linux_test.go` `TestDataDiskGrowLoggedAcrossRotation`; `internal/firecracker/helper_log_test.go` final-record ordering/early-return/once controls; `controller_storage_test.go` scheduled diagnostics.

11. <a id="source-11"></a> [Initialized diagnostics](../../cmd/yoloctl/controller_audit_linux.go#L478) — `startAuditRetention`; controller_internal.go `recordWorkerCompletion`; internal/controller/image_orphans.go `SaveImageOrphan`; owned_diagnostics_linux_test.go and image_orphan_logging_test.go record/evidence/sink-failure controls.
12. <a id="source-12"></a> [openHelperLog](../../internal/libkrun/helper.go#L425-L445) — `Helper` at lines 178–197, `cmd/yoloctl/main.go:107–112` vm-internal exit and `internal/libkrun/helper_log_test.go:17–79` `TestHelperLogRotation`.
