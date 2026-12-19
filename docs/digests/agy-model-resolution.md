# Antigravity model resolution

Verification: `e83087689b8d40d5282e829b9169fd09197c3e41` and accompanying changes.
Updated worker and controller anchors checked at `eb2f9469` and accompanying changes.

[FACT] Composed-image preparation records the installed agy version for the
exact OCI image and platform. Container allocation publishes that version for
the box name and full container ID, with its declaration ID when present.
A first trigger can assign that ID while the same container and account keep
their installed version and any capture queued for that run. Startup restores the controller's native selections from the saved aggregate. Maintenance clears the old selection before an install and
publishes the new version from installed metadata on success. A no-op version
check can restore a missing selection using the metadata it already read.
[1](#source-1) [2](#source-2) [3](#source-3) [4](#source-4) [5](#source-5) [11](#source-11)

[FACT] Once the installing operation releases setup, the controller queues a
confined `agy --output-format json models` with native autoupdate disabled.
The listing runs separately from startup. A successful response saves base
slugs for that space account and installed version. A failed listing leaves
the previous table in place. The controller checks the installer's observed run before listing and before
publication, including after a same-container restart. A superseded install
cannot publish. Launches read the previous snapshot while a catalog is saved. Removing the account retires its selections and
tables before the name can be reused. [5](#source-5) [6](#source-6) [7](#source-7) [12](#source-12)

[FACT] A fresh managed agy launch with `model: hydrogen` and `effort: high`
can send `--model gemini-4-hydrogen --effort high` from the shipped catalog.
When an account catalog is available for that container's installed version,
the resolver uses it and prefers the newest numeric version of the requested
family. A known family absent from that table keeps native defaults and
inspect gives the reason. Literal IDs and labels pass through. The launch omits generated effort
when the literal already includes it. Raw model or effort flags override both
declared fields. Resume keeps the conversation's native selection and may
carry its observed model. Reattach never changes a running holder.
[8](#source-8) [9](#source-9)

[FACT] The launch pins its table from the controller's memory and records its selected version at launch, using the same
container observation that selects the holder start. It adds no catalog file or
installed-version read to launch. Inspect uses the full ID from the runtime
read. With no available table, it shows the shipped catalog and the managed
update command for an existing container. A
stopped container must start before that update. [9](#source-9) [10](#source-10) [13](#source-13) [14](#source-14)

## Sources

1. <a id="source-1"></a> [Image capture](../../internal/controller/image_agent_models.go#L116-L130) — native release version from the selected image.
2. <a id="source-2"></a> [Allocation](../../internal/agentbox/openshell_create_linux.go#L399-L413) — seed the exact new container.
3. <a id="source-3"></a> [Maintenance](../../cmd/yoloctl/agent_distribution.go#L161-L182) — invalidate, install, record and enqueue.
4. <a id="source-4"></a> [No-op version check](../../cmd/yoloctl/autoupdate.go#L82-L93) — reuse observed installed metadata.
5. <a id="source-5"></a> [Native selection state](../../internal/modelcatalog/agy_state.go#L41-L168) — restore, select, publish and retire a space account.
6. <a id="source-6"></a> [Independent capture](../../cmd/yoloctl/controller_agy_capture.go#L24-L112) — exact run, confined listing and publication.
7. <a id="source-7"></a> [Checkpoint dispatch](../../internal/controller/server.go#L895-L931).
8. <a id="source-8"></a> [Catalog and seed](../../internal/modelcatalog/agy.go#L23-L110) — model listing normalization, family selection and literal effort.
9. <a id="source-9"></a> [Launch selection](../../cmd/yoloctl/session_model.go#L19-L104) — `selectManagedModel`, verified at `680ccdde26f2` and accompanying changes.
10. <a id="source-10"></a> [Inspect selection](../../cmd/yoloctl/agentbox_inspect.go#L147-L174) — source, version and refresh remedy.
11. <a id="source-11"></a> [Ordinary applier](../../internal/agentbox/live.go#L456-L462) — seed after an exact allocation.
12. <a id="source-12"></a> [Release fixture](../../internal/controller/agy_capture_test.go#L13-L52) — version available before work is queued.
13. <a id="source-13"></a> [Pinned holder start](../../cmd/yoloctl/session_client.go#L658-L691).
14. <a id="source-14"></a> [Holder fixture](../../cmd/yoloctl/agy_models_test.go#L20-L96) — one selection on fresh start and no new selection on reattach.
