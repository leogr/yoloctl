# VM-native Falco auditing

Verification: `1f70a4ce74a6c3979ef7838f5748175f56c1bc0d` and accompanying changes. Audit observation, readiness and preflight waits re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes.

[FACT] Auditing is opt-in and initially disabled. The host's `audit` command
opens a read-only view; `status`, `enable`, `disable`, `logs`, `export` and
`rules list/import/remove/edit` use
the running matching controller. They never boot or recreate a VM. Operators
have neither the registered frontend surface nor server authority for audit
operations. Opening or filtering the view does not install or enable auditing. Existing
native settings with absent or disabled audit state remain off during controller
startup; no BPF/image capability probe or service start is required.
[1](#source-1) [2](#source-2) [3](#source-3)

[FACT] Desired enablement, tool version and rules digest belong to native space
settings. Tools/config/logs live in the root-only `audit` directory on the
independent data disk, separate from account leaves and box binds. Runtime
health lives under the controller's volatile run root. Native data survives
space recreation; space backup retains selected rule source/order/selection while omitting
audit logs/tools and enablement; import remains disabled. [4](#source-4) [5](#source-5) [6](#source-6)

[FACT] Explicit enable downloads the architecture-specific official Falco
0.45.2 tarball into an owned host cache, checks its fixed size/SHA256, and
transfers it through the controller. Native installation selects only Falco
and the bundled container plugin into an immutable private version directory;
archive and selected-file digests/modes are checked before reuse/execution.
No package scripts, falcoctl, floating rules updates or external event sinks
are installed. [7](#source-7) [8](#source-8)

[FACT] The fixed `yoloctl-audit` root service runs outside boxes: Lima uses
systemd with control-group teardown and a ten-second stop timeout; Firecracker
uses PID-1 owned cgroups/reaping with exact launcher/environment validation,
without automatic restart. The collector
checks kernel BTF and runs its applicable pinned preflight phases before
reporting loaded health. Each phase has a separate two-minute fail-safe,
including the real modern-eBPF preflight. There is no kmod fallback.
Foreground readiness follows the caller and rechecks health after a failed
service-state attempt. The controller applies certain enabled desired state
after verified startup. Startup reconciliation independently bounds each lock
or service request at two minutes and yields to controller cancellation. A
reserved or uncertain audit operation prevents reconciliation. A controller
operation that cancels or delays it leaves it pending for the next five-second
pass; a failed attempt is not repeated. Disable
requires acknowledged service stop and retains logs/tools. Falco failure does
not stop workloads; control uncertainty uses a separate audit receipt domain.
The controller's ordinary global storage-uncertainty rules still apply. The
collector captures the first eight stderr lines/up to 4 KiB while draining the
rest; failed health retains the phase/exit or timeout. Host status escapes controls and
caps the final diagnostic at 1024 bytes. Event stdout never enters this
diagnostic; it is absent from log/export records. Non-Falco failures retain
their own cause instead of a blanket kernel explanation.
[2](#source-2) [9](#source-9) [10](#source-10) [11](#source-11) [19](#source-19)

[FACT] Firecracker audit first makes a read-only PID-1 support query.
A foreground toggle uses the caller context and refuses old images before
effects, with an explicit `space recreate NAME --update-vm-image` hint.
Status gives capability and service-state observations one minute. A
broken connection or unanswered query keeps known fields and reports
unavailable. A recognized old-init rejection or an incompatible reply
reports unsupported. Audit commands never replace media. The bundled kernel
includes BTF/JIT/tracing; this is not live load proof.
[19](#source-19) [20](#source-20) [21](#source-21)

[FACT] Pinned rules cover runtime/admin sockets, infrastructure, workload
BPF/modules, namespaces, process inspection, selected file denials and persistence.
The noisy anonymous-executable rule is disabled; `yolo-audit-test` is the controlled
signal. The added escape family enables only successful UID-to-root requests
and its separate `yolo-esc-test` ancestry control; six candidates stay disabled.
Results distinguish success/refusal, not policy mechanism or escape proof. Fixed paths
and explicit context narrow setup/debugger, broker/helper-startup-read and host-maintenance exceptions. Namespace-only
root-runc-init and denied sandbox-parent self-check predicates use fixed runtime
identities without labels; matching same-binary activity can also be hidden.
[Rule paths and container recognition](audit-rules.md) explain symlink unpack
noise, the broker-read predicate and the scope of these detection heuristics.
[2](#source-2) [16](#source-16)

[FACT] Container plugin 0.7.6 enables native-containerd and CRI matching on only
the system containerd socket, with a two-second engine timeout. The CRI matcher
recognizes nerdctl systemd scopes; native metadata enumeration still covers its
default namespace without requiring the guest CRI service. Schema-1 launch
labels feed the C++ plugin's bounded private controller snapshot. Missing,
stale or ambiguous identity stays unavailable; events remain visible. Context
is not per-process confinement proof; native identity/hits/noise need host
qualification. [12](#source-12) [15](#source-15) [17](#source-17)
[18](#source-18) [23](#source-23)

[FACT] The collector persists bounded, selected process/user/container/path/result
fields and a rendering of the pinned rule template (fixed selected fields for
unknown rule names). All syscall rules request the same selected fields,
independently of imported output placeholders. Arbitrary raw output,
argv, environment and buffers remain excluded. Unknown metadata stays unavailable;
[output and follow contracts](audit-output.md) define JSON, pretty/TUI display,
shared colour/levels, consecutive-repeat summaries, bounded first-owner details
and quiet polling. Terminal controls are escaped.
Collector drops, driver drops (unknown until reported), metadata gaps and
retention gaps are visible. This is best-effort detection, without remediation
or a complete, VM-root-tamper-proof trail. [12](#source-12) [13](#source-13) [22](#source-22)

[FACT] Event segments rotate at 64 MiB total. Reads exclude events older than
seven days; minutely collector/controller maintenance expires them while
VM infrastructure runs. Controller maintenance requires a confirmed inactive or
failed collector, regardless of desired enablement, and retains native locking
and receipt holds. Viewers own independent bounded reads and cannot block
the collector. Export fixes an upper cursor/time, applies interval/box filters,
reports gaps/counts, and publishes privacy-filtered JSONL only after a complete
controller result. The private host file is fsynced and linked without replacing
an existing file; interrupted/invalid exports never publish a partial result.
Export also works with auditing disabled while the controller is running.
[1](#source-1) [2](#source-2) [14](#source-14)

[FACT] Host rule management retains ordered native generations and a rules-only
editor, with conflict preservation. Removal completion reads stored custom names
from the running controller and offers nothing if unavailable. One dry-run validates before publication;
enabled accepted changes restart capture, disabled changes remain off. Loaded
health is bound to the selected generation. [24](#source-24)

## Sources

1. <a id="source-1"></a> [Host commands](../../cmd/yoloctl/audit.go#L1) — `newAuditCmd`, `scanAudit`, `publishAuditExport`.
2. <a id="source-2"></a> [Native handlers](../../cmd/yoloctl/controller_audit_linux.go#L1) — authorization, toggle, health, reconciliation and retention.
3. <a id="source-3"></a> [Read-only view](../../internal/auditui/view.go#L1) — `Model`, bounded requests, filters, pause and details.
4. <a id="source-4"></a> [Native settings](../../internal/spaceconfig/native.go#L1) — `loadNative`, `saveNative`.
5. <a id="source-5"></a> [Private paths](../../internal/layout/audit.go#L1) — native disk, run root and host cache selection.
6. <a id="source-6"></a> [Archive selection](../../internal/spacearchive/state.go#L78) — `WriteState` includes selected rule sources, excluding infrastructure/enablement.
7. <a id="source-7"></a> [Pinned artifacts](../../internal/audit/artifacts.go#L1) — `Pinned`, `Fetch`, `Install`, `VerifyInstalled`.
8. <a id="source-8"></a> [Falco 0.45.2 release](https://github.com/falcosecurity/falco/releases/tag/0.45.2) — official architecture tarballs.
9. <a id="source-9"></a> [Guest service adapter](../../internal/vmservice/service.go#L95-L169) — `Start`, `StopAcknowledged`.
10. <a id="source-10"></a> [Collector](../../internal/audit/collector_linux.go#L1) — modern-eBPF qualification, owned child and health.
11. <a id="source-11"></a> [Audit holds](../../internal/controller/holds.go#L1) — `CheckAuditReconcile`, independent resource conflicts.
12. <a id="source-12"></a> [Pinned config/rule](../../internal/audit/config.go#L1) — `Configuration`, `Rules`, `ServiceConfig`.
13. <a id="source-13"></a> [Event privacy](../../internal/audit/types.go#L1) — `ParseEvent`, `Clean`, explicit availability and counters.
14. <a id="source-14"></a> [Log storage](../../internal/audit/logs.go#L1) — `Scan`, `Append`, `Prune`, finite cursors and bounds.

15. <a id="source-15"></a> [Observation labels](../../internal/agentbox/labels.go#L1) — `EncodeLabels`, `DecodeLabels`; explicit audit defaults do not change drift fields.
16. <a id="source-16"></a> [Pinned rules](../../internal/audit/rules.yaml#L1) — signal families, selected outputs and narrow actor exceptions.
17. <a id="source-17"></a> [Container 0.7.6 implementation](https://github.com/falcosecurity/plugins/blob/plugins/container/v0.7.6/plugins/container/go-worker/pkg/container/containerd.go) — `get`, `getFullContainersInfos`, namespace enumeration and bounded lookups.

18. <a id="source-18"></a> [Metadata extraction](audit-metadata.md) — C ABI, generation/freshness/identity bounds, packaging and limits.

19. <a id="source-19"></a> [Fixed PID-1 audit unit](../../internal/vmguest/units_linux.go#L109) — `validateUnit`, `manageUnit`; closed launch/query regressions in audit_unit_linux_test.go.
20. <a id="source-20"></a> [Firecracker support query](../../internal/vmservice/service.go#L216-L269) — `AuditSupported`; old-image pre-effect regression in cmd/yoloctl/audit_image_linux_test.go.
21. <a id="source-21"></a> [Kernel recipe](../../assets/vm/firecracker/inputs.py#L37) — `KERNEL_EXTRAS`, `publish_kernel`; cross-host ELF/config regression in assets/audit_kernel_test.go.

22. <a id="source-22"></a> [Selected rendering](../../internal/audit/output.go#L1) — `SelectedFields`, `RenderOutput`.

23. <a id="source-23"></a> [Rule paths and container recognition](audit-rules.md) — pinned matcher configuration, symlink semantics and qualification limits.

24. <a id="source-24"></a> [Native rule management](audit-rule-management.md) — immutable store, single validation, host CLI and selected apply.
