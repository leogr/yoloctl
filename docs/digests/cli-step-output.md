# CLI output under the steps block

Verification: `dc857939b14bace057ca9c009367a0672facbaa3` and accompanying changes; workload-stop steps on `7b73c96bc5b4dc747d174526b2c78dd8d41f47ca` and accompanying changes; upgrade stop diagnostics on `4a7f243c50b789b0b5dc67363c924b07fc097ca0` and accompanying changes; busy namespace unmount on `ce84dbee72fc9441110b929d9a986eb0799dfb05` and accompanying changes.

[FACT] Prolonged space-lock contention starts a host step with the existing
holder/advisory wording. Acquisition ends it successfully; a returned error
ends it failed. Uncontended locks stay silent. Lock timing, cancellation and
returned errors are unchanged. [1](#source-1)

[FACT] While the steps block is on the process terminal, a VM-side
`controller-internal` command's stderr (for example a destroy's workload
stop) goes through it: a line framed as a yoloctl record is shown again
through the process Logger above the block, any other line unchanged above it,
one complete line at a time. When the `stop-workloads` helper's final error
starts with a box stop failure, the host logs every line of that diagnostic,
including continuation lines. This also works with an older guest and without
a steps block, where the earlier stderr bytes pass through unchanged.
Container start/stop/rm, detached run and rmi never show their stdout, which
only echoes an ID or digest; their stderr is unchanged. Pull keeps its stdout,
where pinned nerdctl writes its progress.
[2](#source-2) [3](#source-3) [5](#source-5)

[FACT] `space export --stop` and `space stop` ask the root-only
`stop-workloads` helper for progress on its stdin. That helper then points its
own stdout at `/dev/null` and writes only framed step records to the original
descriptor: one "Stopping box NAME" step per running box, ended done, unknown
(an unacknowledged native stop) or failed. A box whose only failure is a busy
namespace unmount after its verified stop ends done. The host gives those root steps
the caller's current step as parent and hands them to the same sink as
controller records. A stream it cannot read, including a malformed record, gets one warning and is drained;
a started step whose end did not arrive is ended unknown. Destroy, recreate,
mount changes, create and import `--no-start` and export's restore of a stopped VM send no
request and keep the stderr notices, as does an older helper. The helper's exit
status alone is the result. [5](#source-5)

[FACT] Only with the default-info interactive step view, space start's
restart callback owns a scoped child step. Its diagnostic stdout/stderr enter
separate line buffers then the existing detail writer; final partial lines
flush before that step ends. Typed worker records retain `HostLogSink`, not the
replaced error writer. Plain/debug streams and records, exec/attach/data,
controller results and lifecycle ordering are unchanged. No npm banner parsing
or durable maintenance log is added. [4](#source-4)

## Sources

1. <a id="source-1"></a> [Lock-wait progress](../../cmd/yoloctl/space_operation.go#L25) — `acquireSpaceOperationLock`; space_lock_progress_test.go exercises real lock acquisition, cancellation and uncontended silence.
2. <a id="source-2"></a> [Child stderr under the block](../../cmd/yoloctl/infra_stderr.go#L1) — `infraStderr`, `infraLines`; controller_deploy.go `nativeInfrastructure`; cli_logging.go `cliOperation`; infra_stderr_test.go `TestInfraStderrGoesThroughTheStepsBlock`, `TestCLIOperationLeavesOneFinalLineUnderTheStepsBlock`.
3. <a id="source-3"></a> [ID echoes](../../internal/container/container.go#L1146-L1155) — `nerdctlEcho`, `Run` (detached), `Start`, `Stop`, `ImageRemove`, `Remove` (`ImagePull` keeps stdout); stop_id.go, remove_id.go; echo_output_test.go `TestNerdctlIDEchoesAreNotShown`.
4. <a id="source-4"></a> [Restart diagnostics](../../cmd/yoloctl/controller_restart_output.go#L16) — `restartSessionOutput`, `restartDetailStream`; controller_sessions.go `hostSessionRestartOffer`; controller_restart_output_test.go framed ownership/plain/debug/pinned-VT controls.
5. <a id="source-5"></a> [Workload-stop steps](../../cmd/yoloctl/stop_workloads.go#L25-L218) — `stopWorkloadsRequest`, `stopWorkloadRecords`, `runStopWorkloads`, `relayStopRecords`, `endStopStep`; space_lifecycle.go `stopSpaceBoxes`; controller_internal.go `stop-workloads`; controller_deploy.go `stopControllerSpace` (progress only from space stop); stop_workloads_test.go nesting, stray line, malformed record, cut stream, empty stream, request and unknown controls, `TestStopWorkloadsLogsFailuresFromOlderGuest`; controller_shutdown_test.go one step per running box, `TestSpaceShutdownCountsOnlyABusyNamespaceUnmountAsStopped` with and without progress.
