# Antigravity model resolution

Verification: `e83087689b8d40d5282e829b9169fd09197c3e41` and accompanying changes.
Updated worker and controller anchors checked at `eb2f9469` and accompanying changes.
Launch and catalog selection verified at `3166b4a4f86c4f2182b2ae2b5aa86dad6ddc1dae` and accompanying changes.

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
The listing runs separately from startup. A successful response saves model IDs
and native labels for that space account and installed version. A failed listing leaves
the previous table in place. The controller checks the installer's observed run before listing and before
publication, including after a same-container restart. A superseded install
cannot publish. Launches read the previous snapshot while a catalog is saved. Removing the account retires its selections and
tables before the name can be reused. [5](#source-5) [6](#source-6) [7](#source-7) [12](#source-12)

[FACT] The account can sign in after that listing. A view of a running box
whose current report names a conversation passes the run with its selection
read. While the account has no table for the installed version, the controller
then queues the same listing, once per run and installation. The view does not
wait for it. A view that knows only the container ID, as `box session` does,
passes no run: the container may have restarted since the report. [7](#source-7) [12](#source-12) [17](#source-17)

[FACT] A fresh managed agy launch with `model: hydrogen` and `effort: high`
can send `--model gemini-4-hydrogen --effort high` from the shipped catalog.
The account table for that installed version takes precedence. An exact
key wins, then a family with one recognized series selects its newest
numeric version. A missing or ambiguous family passes through literally.
Inspect shows the reason for a missing mapping. For a fixed effort-bearing
model, yoloctl omits the separate effort.
Personal arguments follow the managed arguments unchanged. Resume may
carry a complete observed selection as one verified combined label. With no
account table, that label must name the reported effort.
Reattaching keeps the running holder. [15](#source-15) [16](#source-16)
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
3. <a id="source-3"></a> [Maintenance](../../cmd/yoloctl/agent_distribution.go#L169-L191) — invalidate, install, record and enqueue.
4. <a id="source-4"></a> [No-op version check](../../cmd/yoloctl/autoupdate.go#L83-L94) — reuse observed installed metadata.
5. <a id="source-5"></a> [Native selection state](../../internal/modelcatalog/agy_state.go#L41-L168) — restore, select, publish and retire a space account.
6. <a id="source-6"></a> [Independent capture](../../cmd/yoloctl/controller_agy_capture.go#L24-L112) — exact run, confined listing and publication.
7. <a id="source-7"></a> [Checkpoint dispatch](../../internal/controller/server.go#L904-L946); `firstAgyReport` in agy_report.go.
8. <a id="source-8"></a> [Catalog and seed](../../internal/modelcatalog/agy.go#L22-L163) — model listing normalization, family selection and literal effort.
9. <a id="source-9"></a> [Launch selection](../../cmd/yoloctl/session_model.go#L27-L137) — `resolveLaunchModel` and notices.
10. <a id="source-10"></a> [Inspect selection](../../cmd/yoloctl/agentbox_inspect.go#L147-L174) — source, version and refresh remedy.
11. <a id="source-11"></a> [Ordinary applier](../../internal/agentbox/live.go#L456-L462) — seed after an exact allocation.
12. <a id="source-12"></a> [Release fixture](../../internal/controller/agy_capture_test.go#L13-L119) — version available before work is queued; one listing for a report without a table.
13. <a id="source-13"></a> [Pinned holder start](../../cmd/yoloctl/session_client.go#L693-L709).
14. <a id="source-14"></a> [Holder fixture](../../cmd/yoloctl/agy_models_test.go#L20-L96) — one selection on fresh start and no new selection on reattach.
15. <a id="source-15"></a> [Series and keys](../../internal/modelcatalog/lookup.go#L18-L77) — collision handling and exact keys.
16. <a id="source-16"></a> [Resume](../../cmd/yoloctl/session_identity.go#L522-L549) — `verifiedAgyCarry`.
17. <a id="source-17"></a> [View read](../../cmd/yoloctl/session_model_view.go#L20-L91) — `readSelectionCatalog`; `TestAgyViewHandsOverTheReportedRun`, and `ConversationReported` in internal/agentsession/comparison.go.
