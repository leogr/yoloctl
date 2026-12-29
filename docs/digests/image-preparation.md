# Controller-owned image preparation

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes. Missing-container session preparation verified on `e05d46a4` and accompanying changes. Private exporter compression and its space setting verified on `f5928f39223f8851c230b898d6eb2fcfab16cc2c` and accompanying changes. Leftover temporary orphan files verified on `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes. Requested-change planning re-read at `2c77ef47dfce1702bd9252861516443cf093f3c7` and accompanying changes; launch-only Codex changes verified at `c449b6f58` and accompanying changes. Image names and build inputs verified on `63e2c50833a2e0f4b29f8935030a1e076e4b129f` and accompanying changes.

[FACT] Host `image prepare [BOX]` uses the ordinary running-controller route.
It renders the shared base or a saved declaration's image with force off.
The worker fetches any locked feature context outside the native guard. On
return it re-reads the declaration and drops the previous preparation entries
if the rendering or lock plan changed. The deferred effect gate records a
named image write and, for a named box, a declaration read. Complete local
targets are retained and validated. Newly built outputs expand all writes
before publishing, with a newly built managed base first. The command leaves
declarations and containers alone. The CLI and Activity report its result.
[48](#source-48) [49](#source-49) [3](#source-3) [52](#source-52)

[FACT] Missing-only preparation uses the current cache. Feature context may
still need registry reads on a hit. For a cold build, publication can replace
a tag populated concurrently, and a published base can remain if target
publication fails. Existing declaration and cleanup rules protect referenced
images. [48](#source-48) [3](#source-3) [50](#source-50) [51](#source-51)

[FACT] Images yoloctl builds are named below `localhost/yoloctl/`: the base
`agentbox`, `agentbox-composed` and one private `prepared/JOB` per job. The
same repositories under `yoloctl/`, used by earlier versions, stay reserved
too. No image lookup or pull asks a registry for a reserved name. OCI Features
are resolved separately and can contact the registry in the Feature reference.
When its complete local copy is missing, the base or a composed image is built
from its recipe; a personal image under a reserved name is refused with the
remedy, as are `image pull` and `image build --tag` for these names. The exact
earlier base name is read as the current one in declarations, profiles,
templates, commands and Dockerfiles. Cleanup and the default `image list` cover both spellings. [61](#source-61) [62](#source-62)

[FACT] A registry and its sign-in server may take any time to answer: the
request ends with its caller, not after containerd's own 30 seconds.
[59](#source-59)

[FACT] The VM controller owns jobs capped at
`max(runtime.NumCPU()-1, 1)` tracked attempts. Copied Dockerfile/context bytes, modes, image digests, platforms and arguments
form input identity;
force work has a controller-allocated nonce. New jobs compute the current input
identity at registration. The worker checks running reservations before preflight
and again before build. Ordinary jobs share work; force callers share only before build. Desired/base reads (including cached/new destinations) honor running publication reservations. Consumers keep separate apply receipts/interests. [1](#source-1) [2](#source-2) [12](#source-12) [13](#source-13)

[FACT] A recipe needing the native release installer names its SHA-256 instead
of carrying it, so the worker's request stays within the checkpoint frame. The
controller writes its own verified bytes into the build context as 0755,
whatever the umask or the recipe's file modes, and refuses
another digest, telling the person to run the command again. [12](#source-12) [39](#source-39)

[FACT] Requesters receive bounded independent stderr build progress, replay for
joiners and quiet-phase feedback; see [image build progress](image-progress.md).

[FACT] Preparation misses unwind space/entity guards; the driver warms then
revalidates, with two re-preparation loops. Lifecycle, cold attach, ports,
documents and chat use this boundary; holder attachment does not build.
Managed-base preparation precedes composed jobs without waiting for another slot.
A custom image without installs is pulled privately at the same point. [3](#source-3)
[4](#source-4) [5](#source-5) [14](#source-14) [15](#source-15) [16](#source-16) [17](#source-17)
Chat data migration prepares all approved replacements, including containers
that must stay stopped, before admitting its first effect. In that batch the two re-preparation loops apply to each
target. [3](#source-3) [40](#source-40)

[FACT] On a native box, `box edit` and `box set` prepare the image before
admitting effects for every requested change that reaches reconcile, including
existing-container policy and live port changes. Role-only, blocked and
save-only plans need no image preparation. They recompute the change plan after
every unlocked preparation pass while keeping the originally observed run
identity. Their pre-effect checks and reconcile preflight use
`defaultCreationContext` to retain cached images before saving, for confined
and privileged boxes. Container creation takes the retained digest and passes
`--pull=never`. A recipe change discovered
after saving returns the cause with inspection and explicit `box reconcile` as
the remedy. [33](#source-33) [56](#source-56) [57](#source-57)

[FACT] Session ensure (`box attach` and `box use`) also selects native creation
mode before warming a missing container, retaining cached custom and composed
images before apply. `box restart` of a missing container prepares its image
at the same point, for ordinary and privileged boxes; a restart that keeps its
container skips acquiring, building and publishing its runtime image. [60](#source-60) Existing stopped containers keep their recorded-generation
route; an unprepared recipe discovered after apply still refuses. [34](#source-34) [35](#source-35) [36](#source-36)

[FACT] A managed request keeps its inherited view channel open across image
preparation and npm-probe revalidation. The request owns one descriptor and
closes it on return; individual passes preserve queued input and the eventual
session attachment. [3](#source-3)

[FACT] Every solve receives a never-reused private output name. The closed exporter permits one private image, no push/canonical aliases, and
only inline cache. By default newly created layers are written uncompressed, because they are unpacked in the same VM and never pushed; a space whose bootstrap says `image_layer_compression: gzip` (host `space set --image-layer-compression gzip`, carried in the controller context at the next start) omits the attribute and keeps BuildKit's gzip; `space edit` keeps the saved value, and an older build refuses a bootstrap carrying gzip (strict decode). Existing layer blobs are untouched because `force-compression` is not set (`privateExporterAttrs`, `privateLayerCompression`; `spaceenv.Context.Validate`; [BuildKit v0.31.2 image exporter options](https://github.com/moby/buildkit/blob/v0.31.2/README.md#L292-L296)). It checks the returned
name and OCI descriptor against containerd, leases the retained content graph,
and records completion before consumers proceed. The job's lease holds each
local input. BuildKit reads it by digest, as an `oci-layout` named context,
from a read-only store that serves only what that lease holds. A reserved
image is accepted as an input only this way and gets no source rule. An
external input that is not local keeps its registry address with the exact
digest. [63](#source-63) BuildKit-parsed syntax frontend and FROM/COPY/RUN-mount inputs enter
identity; Dockerfile bytes remain unchanged. Source policy converts known external images
to immutable locators and denies unknown images. Converted images also get
frontend named contexts bound to those locators, except when the normalized
name matches any Dockerfile stage alias. These collisions retain source-policy
conversion: a named context would replace the stage and skip its instructions.
Noncolliding contexts resolve immutable metadata directly. [30](#source-30)
[31](#source-31) [32](#source-32)
Builds, base refresh and pulls stay private until publication. [6](#source-6) [23](#source-23) [24](#source-24)

[FACT] Native private preparation reads managed Codex catalog and package
metadata, or managed agy release metadata, from the exact selected image.
The controller reads a temporary read-only snapshot of that image's layers;
it launches no image workload. It accepts a Codex table only when the
version recorded at capture matches the final installed version. Its cache
binds the installed versions and Codex table to the immutable target digest
and platform. Controller startup verifies saved registrations and restores
their selections to memory. A warm retain of an already registered image
carries the normalized Codex catalog and original system requirements on
the private prepared-image reply. Container allocation uses those inputs
directly, including replacement with `--no-autoupdate`. If optional Codex
inputs exceed the existing reply capacity, the image remains usable with
its native requirements. A completed
inspection also records when the image has neither agent label or has no
usable metadata, so repeated retains reuse that result across restart. Failed or
canceled reads leave the image eligible for another inspection. Explicit
rebuild refreshes the selection. A successful recapture atomically replaces
the shared table bytes. Maintenance records its selected installation separately
from the last published defaults. Model and effort saves prepare no image.
Before ending the original holder, replacement with the Codex default prompt
previews its team inputs, retained file ownership and requirements composition
against the pinned image. An incomplete saved selection can be recaptured from
that same pin. Storage, metadata read or composition errors stop replacement before
retirement. An unverified requirements file is replaced at allocation with
the box-specific notice. Preview does not publish an image alias or write the projection.
[53](#source-53) [54](#source-54) [55](#source-55)
[41](#source-41) [42](#source-42) [43](#source-43) [44](#source-44) [45](#source-45) [46](#source-46) [47](#source-47)

[FACT] BuildKit connects after service startup and bounded readiness checks.
Each service-start/worker phase and the following native connection/Wait phase
has its own two-minute total budget; they are not build timeouts. Lima's
systemctl start and worker probe share one budget. Caller cancellation/earlier
deadlines win; this readiness policy never replays a build or explicit startup request.
Pre-Solve connection failure reports not started. Its RPCs strip containerd's
namespace header; direct containerd calls use default. [29](#source-29) [37](#source-37) [38](#source-38)

[FACT] `image prune`, and the pass of `image pull` or `image refresh` that
publishes prepared images, ask apply permission at the wrapper's ordinary gate,
after the native space lock, like every other gated command. Their
image-store reservation therefore never waits behind a box command that holds
the lock and reads that store. The cold pass that only reports what to prepare
asks none. [4](#source-4) [58](#source-58)

[FACT] Only the controller publishes public tags after apply permission, scope
expansion and the native guard. A newly prepared managed base is published under its canonical name with its composed output. Different recipes retain separate results. Create passes the retained OCI target digest to nerdctl; `yoloctl.runtime_image` records the desired recipe reference for drift.
Later tag movement cannot substitute another job's bytes. The last consumer
releases the controller's private reference and lease; completed jobs record `released_at`, while `abandoned_at` records actual abandonment. [1](#source-1) [2](#source-2)
[3](#source-3) [7](#source-7) [18](#source-18)

[FACT] A cancelled requester leaves without cancelling other interested callers.
Last-requester abandonment durably revokes the private attempt, immediately
releases its slot and same-input admission, and requests cancellation without
waiting for BuildKit. Its result can remain unknown. Late output cannot be consumed/published and
may reappear as private garbage.
The cap counts tracked attempts; residual resource use can accumulate. Returned
solve failures keep their real error and failed completion; cancellation/lost
transport preserves its cause and interrupted outcome. [1](#source-1) [6](#source-6) [8](#source-8)
Returned preflight refusals likewise preserve their original reason as a failed
preparation, rather than reporting an interrupted build with retry advice.
[3](#source-3) [10](#source-10)

[FACT] Startup preserves already-durable image completion and application
receipts, abandons unfinished qualified private attempts, and frees admission
without history polling, grace, or acknowledgment. Durable orphan facts survive receipt eviction and appear in operation status
and logs until the VM starts again: the next controller start removes this disk's facts of another verified boot, whose build work has ended. Their listing and startup recovery skip a writer's leftover temporary
file among them and refuse any other stray entry. Earlier-format unfinished jobs retain a strict residual. The first
verified boot starts retention; a different verified boot releases the lease and
marks the exact alias pending the existing protected-reference storage cleanup.
Only observed alias absence clears that residual; other prepared names do not
become cleanup candidates. Startup sweep and post-GC reconciliation retain
remaining protection on failure. [6](#source-6) [8](#source-8) [19](#source-19)

[FACT] Proof version 2 names image resources. The unnamed images writer overlaps
all image accesses; a named writer overlaps an unnamed writer or the same named
resource, but not another image's compatibility domain read. Version-1 running reservations stay conservative; HMACs use recorded versions. Older controllers
reject v2 receipts; rollback requires supported storage procedures. [9](#source-9) [20](#source-20) [21](#source-21)

[FACT] Preflight has a durable private permit. Deleting low-space cleanup owns
an independent live images-domain admission, checks running reservations/drain/native identity, and waits
outside native guards for tracked build effects. Its short-lived worker takes a
brief native guard, reports acquisition through private inherited pipes, then
receives its original parent permission and verifies disk/generation/permit before deletion. Failed or
cancelled cleanup closes interrupted; private preflight does not reserve an
output. Ended metadata owners settle their failure ledger for storage repair,
without claiming a remote solve stopped. Service and bounded repair contexts are
separate. [1](#source-1) [3](#source-3) [10](#source-10) [25](#source-25) [26](#source-26)

[FACT] Npm latest probes run outside native/entity guards and bind memory-only
results/failures to profile and catalog snapshot. Cancellation stores no result;
native probes, installed-version reads and installs remain in apply. No-agent and
no-autoupdate skip probing. Blocker notices use the controller's acquired lock
token/context or actual tracked jobs, bounded method/box/known-digest summaries,
and generic fallback after owner death. Advisory data never grants permission.
[27](#source-27) [28](#source-28) [4](#source-4)

[FACT] An interactive retry prompt requires typed controller evidence that the
image job and this request never received effect permission. `y` sends a new
request ID through normal admission; N, EOF, non-TTY and caller cancellation do
not retry. The terminal's raw mode and reader and the forwarded signals last one
request, so Ctrl+C or a signal at the question ends the command. Lost
application replies retain the normal fence contract.
[2](#source-2) [11](#source-11) [22](#source-22)

## Sources

1. <a id="source-1"></a> [Image jobs](../../internal/controller/image_jobs.go#L143) — `ImageJobs`, `NewImageJobs`, `Acquire`, `acquireWithProgress`, `leave`, `run`. Registration and reservation checks verified at `4624036d2ea68a359c1e308a4f6b2651921ffba5` and accompanying changes.
2. <a id="source-2"></a> [server.go](../../internal/controller/server.go#L1) — private image callback and finalization.
3. <a id="source-3"></a> [controller_images.go](../../cmd/yoloctl/controller_images.go#L1) — prepare driver and consumption.
4. <a id="source-4"></a> [space_operation.go](../../cmd/yoloctl/space_operation.go#L1) — deferred apply gate.
5. <a id="source-5"></a> [controller_documents.go](../../cmd/yoloctl/controller_documents.go#L1) — document apply preparation.
6. <a id="source-6"></a> [image_backend.go](../../internal/controller/image_backend.go#L1) — exporter, pinning, publication, pull and sweep.
7. <a id="source-7"></a> [live.go](../../internal/agentbox/live.go#L1) — immutable consumption and desired-image drift.
8. <a id="source-8"></a> [receipts.go](../../internal/controller/receipts.go#L1) — recovery and eviction.
9. <a id="source-9"></a> [holds.go](../../internal/controller/holds.go#L1) — image overlap and abandonment.
10. <a id="source-10"></a> [controller_storage.go](../../cmd/yoloctl/controller_storage.go#L1) — preflight worker.
11. <a id="source-11"></a> [controller_client.go](../../cmd/yoloctl/controller_client.go#L721) — `callWithImageRetry`, interactive retry.
12. <a id="source-12"></a> [recipe.go](../../internal/imagejob/recipe.go#L1) — canonical copied inputs.
13. <a id="source-13"></a> [image_channel.go](../../internal/controller/image_channel.go#L1) — private transport.
14. <a id="source-14"></a> [agentbox.go](../../cmd/yoloctl/agentbox.go#L1) — lifecycle preflight.
15. <a id="source-15"></a> [agentbox_reconcile.go](../../cmd/yoloctl/agentbox_reconcile.go#L1) — set/reconcile preparation.
16. <a id="source-16"></a> [chat_runtime.go](../../cmd/yoloctl/chat_runtime.go#L1) — server/member preflight.
17. <a id="source-17"></a> [session_client.go](../../cmd/yoloctl/session_client.go#L1) — cold attach.
18. <a id="source-18"></a> [prepared.go](../../internal/agentboximage/prepared.go#L1) — trusted consumption hook.
19. <a id="source-19"></a> [image_orphans.go](../../internal/controller/image_orphans.go#L1) — independent accounting; `ImageOrphans` (L61) skips a regular file named like the writer's temporary file (`writerTempName`, the format pinned in safepath_test.go); test `image_orphan_temp_test.go`; `RemoveEndedImageOrphans`, called by `startControllerImages` after the sweep.
20. <a id="source-20"></a> [recovery.go](../../internal/controller/recovery.go#L1) — recorded proof versions.
21. <a id="source-21"></a> [images_scope_test.go](../../internal/controller/images_scope_test.go#L1) — mixed-version/overlap tests.
22. <a id="source-22"></a> [client.go](../../internal/controller/client.go#L1) — typed retry response.
23. <a id="source-23"></a> [dependencies.go](../../internal/imagejob/dependencies.go#L1) — external image graph.
24. <a id="source-24"></a> [image_sources.go](../../internal/controller/image_sources.go#L1) — immutable policy.
25. <a id="source-25"></a> [image_cleanup.go](../../internal/controller/image_cleanup.go#L1) — cleanup permission.
26. <a id="source-26"></a> [recovery_scheduler.go](../../internal/controller/recovery_scheduler.go#L1) — ledger repair.
27. <a id="source-27"></a> [autoupdate_prepare.go](../../cmd/yoloctl/autoupdate_prepare.go#L1) — npm preparation.
28. <a id="source-28"></a> [advisory.go](../../internal/controller/advisory.go#L1) — blocker ownership.
29. <a id="source-29"></a> [image_connection.go](../../internal/controller/image_connection.go#L1) — namespace isolation and readiness.
30. <a id="source-30"></a> [image_backend.go](../../internal/controller/image_backend.go#L143) — `privateSolveOptions`, immutable context targets and stage exclusions.
31. <a id="source-31"></a> [image_sources.go](../../internal/controller/image_sources.go#L21) — `dockerfileStageContexts`, frontend parser and normalized alias exclusions.
32. <a id="source-32"></a> [image_frontend_test.go](../../internal/controller/image_frontend_test.go#L73) — `TestImageNamedContextsPreserveDockerfileStageInstructions`, actual frontend graph with synthetic metadata and production policy.
33. <a id="source-33"></a> [box_edit_native_warm_test.go](../../cmd/yoloctl/box_edit_native_warm_test.go#L1) — `TestNativeBoxEditPreEffectCheckRetainsWhatReconcileRequires`, `TestBoxMutationPreEffectChecksUseTheCreationMode`; call sites in `controller_documents.go` (edit apply) and `agentbox_reconcile.go` (`warmBoxChange`, `mutateAndReconcile`) on main `1d265df3` and accompanying changes.

34. <a id="source-34"></a> [session_client.go](../../cmd/yoloctl/session_client.go#L575) — `ensureAgentSession` missing-container warm context.
35. <a id="source-35"></a> [session_native_image_test.go](../../cmd/yoloctl/session_native_image_test.go#L28) — `TestMissingSessionRetainsExistingImageBeforeApply`.
36. <a id="source-36"></a> [controller_native_images_test.go](../../cmd/yoloctl/controller_native_images_test.go#L353) — creation-mode and post-effect rejection controls.

37. <a id="source-37"></a> [Builder service readiness](../../internal/container/container.go#L448) — `EnsureBuilder`; scoped shared policy in internal/vmapi/readiness.go.
38. <a id="source-38"></a> [BuildKit connection readiness](../../internal/controller/image_connection.go#L40) — `readyBuilder`, known not-started failure and caller cancellation.
39. <a id="source-39"></a> [Installer context](../../internal/controller/image_backend.go#L768-L801) — `writeBuildContext`; `NativeReleaseInstallerFor` in internal/browserbridge/pair.go. Verified at 77b9f2cd and accompanying changes.
40. <a id="source-40"></a> [Chat data upgrade](../../cmd/yoloctl/controller_chat_data_upgrade.go#L157-L197) — select replacement images and admit the migration batch.
41. <a id="source-41"></a> [Managed metadata extraction](../../internal/controller/image_agent_models.go#L20-L148) — `preparedImageModels`, `registeredImageModels`, `readImageModels`. Verified on `e8308768` and accompanying changes.
42. <a id="source-42"></a> [Native preparation hook](../../internal/controller/image_backend.go#L261-L267) — `Build` attaches image model metadata to the immutable pin.
43. <a id="source-43"></a> [Image and version registry](../../internal/modelcatalog/registry.go#L106-L231) — `Registry.Save`, `Registry.Load` and table verification.
44. <a id="source-44"></a> [Controller startup](../../internal/controller/image_backend_linux.go#L13-L27) — `NewNativeImageBackend` restores the selection cache.
45. <a id="source-45"></a> [Restored selections](../../internal/modelcatalog/selections.go#L26-L87) — verifies saved entries and shared tables once, then serves exact digest/platform selections and completed inspections with no metadata from memory.

46. <a id="source-46"></a> [Prepared worker selection](../../cmd/yoloctl/controller_images.go#L378-L410) — the verified digest and prepared model inputs travel together.
47. <a id="source-47"></a> [Private image reply](../../internal/controller/image_channel.go#L132-L169) — omit optional projection inputs when they overrun the existing frame capacity.
48. <a id="source-48"></a> [Host image preparation](../../cmd/yoloctl/image_prepare.go#L14-L82) — `renderImagePreparation`, `runImagePrepare`; `newImagePrepareCmd` in `cmd/yoloctl/image.go`, `image.prepare` registry in `cmd/yoloctl/controller_internal.go`, named scope in `spaceOperationIntent`. Verified on `815c0b1174ed5dabe77b2369886ae80b6c351152` and accompanying changes.
49. <a id="source-49"></a> [Offline rendering and feature fetch](../../internal/agentboximage/prepare.go#L44-L93) — `PrepareComposed`, `RenderComposed`, `ComposedPreparation.BuildContext`.
50. <a id="source-50"></a> [Public tag publication](../../internal/controller/image_backend.go#L420-L445) — create or update the target.
51. <a id="source-51"></a> [Image cleanup inventory](../../cmd/yoloctl/storage_gc.go#L34-L116) — protected declarations and runtime images.
52. <a id="source-52"></a> [Activity publication classification](../../cmd/yoloctl/chat_activity_post_test.go#L20-L54) — `TestChatActivityClassificationMatchesControllerRegistry` expects a silent classification for `image.prepare`.

53. <a id="source-53"></a> [Replacement preflight](../../internal/agentbox/openshell_creation.go#L54) — `PreflightRecreate`.
54. <a id="source-54"></a> [Pinned input capture](../../internal/controller/image_agent_models.go#L22) — `preparedImageModels`, `captureRegisteredImageModels`, and `imageWarmState.consume` in controller_images.go.
55. <a id="source-55"></a> [Codex replacement preview](../../internal/agentbox/codex_replacement.go#L11) — `PreviewCodexReplacement` uses the selected inputs and the shared projection renderer.

56. <a id="source-56"></a> [Requested image preparation](../../cmd/yoloctl/agentbox_reconcile.go#L1029-L1040) — `warmBoxChange`; `runPreparedControllerWorker` in controller_images.go preserves an expected-run record for set and edit.
57. <a id="source-57"></a> [Native policy and port worker regression](../../cmd/yoloctl/box_edit_native_warm_test.go#L96) — `TestNativeBoxPolicyAndPortEditsPrepareBeforeAdmission` exercises image retention, the effect gate, reconcile preflight and post-save recovery.
58. <a id="source-58"></a> [Image gate order](../../cmd/yoloctl/image_gate_order_test.go#L1) — `TestImageCommandsAndALockHolderBothFinish` and `TestImageCommandsArePermittedOnceUnderTheLock`; `publishesPreparedImages` in controller_images.go. Verified at `b2a4c8191` and accompanying changes.
59. <a id="source-59"></a> [Registry connection](../../internal/controller/image_backend.go#L90-L106) — `newRegistryTransport`, `newRegistryResolver`; `TestSlowRegistryIsWaitedForUntilTheCallerStops` in image_registry_test.go.
60. <a id="source-60"></a> [Restart image preparation](../../cmd/yoloctl/openshell_default.go#L89) — `preflightRestartRuntime`; `TestRestartWithoutAContainerPreparesItsImage` and `TestRestartOfAnExistingContainerDoesNoImageWork` in restart_image_test.go.
61. <a id="source-61"></a> [Image names](../../internal/imagename/imagename.go#L11-L115) — `Current`, `Reserved`, `Prepared`, `IsComposed`, `ListFilter`; `TestNoRegistryIsAskedForOurImages` in internal/controller/image_inputs_test.go counts registry requests.
62. <a id="source-62"></a> [Input resolution](../../cmd/yoloctl/controller_images.go#L239-L376) — `localImage`, `managedBase`, `buildInput`, `prepareImages`; `refreshes` in controller_native_images.go; refusals in image_reserved.go; image_name_test.go.
63. <a id="source-63"></a> [Build inputs](../../internal/controller/image_inputs.go#L40-L139) — `retainInputs`, `buildInputs`; `TestBuildReadsItsInputsFromItsOwnLease` and `TestOwnInputStopsTheBuildWhenItCannotBeBound` in image_inputs_test.go.
