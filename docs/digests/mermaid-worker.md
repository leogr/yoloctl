# Mermaid renderer worker

Verification: `b868ea74f8d99085022bed5f53ef34ecfe3ac740` and accompanying changes.

Width reporting verified on `b44aebcad9b93b2efaee1db48e34cb2f5982d4df`
and accompanying changes.

Cluster stand-ins verified on `eace98ecbb1991693f7b8629d8bc6d95452b3cad`
and accompanying changes. Sequence statements verified on
`e269517af2d237f12ad66d7a7776e62a2834812c` and accompanying changes.

Layouts not drawn verified on `0fdcaeaf9221baab0b7a372a07ef5fb9078d8190` and
accompanying changes. Render deadline and exchange fail-safe verified on `910bb54b2de768615ffda1dff1d11a236b77a04a`
and accompanying changes. Request cancellation verified on
`7ebfb55569107f56773798c76f68c515e0cf609d` and accompanying changes. Top-down
fitting verified on `5d86629a11863f4f62a3c5cf955c87fcd0167217` and accompanying changes.

Natural layout verified on `94d5d5b4d421f6fa0248aa37749bb61f959b2e3d` and accompanying changes.

[FACT] `yoloctl __mermaid-worker` is dispatched before any CLI, controller or
terminal initialization. Outside the host CLI context (a controller context,
its context file, or an agent box) it exits 2 before reading anything;
otherwise it serves length-framed JSON requests on stdin until it closes.
One wazero runtime with a 64 MiB guest limit compiles the text artifact once.
One request has a 20 s render budget and uses fresh module instances with no
environment, preopens or host handles. Text stdout is bounded to 256 KiB and
stderr to 4 KiB. The worker's Go heap targets 256 MiB (soft). Requests are
checked strictly (protocol version, artifact hash, request ID, width
1–4096, width method, nonempty UTF-8 source without controls, and a 1 MiB
transport frame bound). A separate reader accepts cancel frames for an active
request while its fresh WASM instance runs. [1](#source-1) [2](#source-2)

[FACT] Outcomes are honest: the deadline is `timeout`; a trap or abort,
including at the memory limit, is `renderer failed`; exit 3 is a parse error,
and exit 6 is a layout the renderer does not draw (`layout not supported`).
Exit 4 reports the width of the attempted layout after accounting for the
shared blank left margin. A drawing is accepted only if it is
UTF-8 without controls (TAB and CR included), at most 120 rows (else
`too tall`) and every row fits the requested width under the view's width
method. A dense flowchart (K25) ends as a timeout at the real limits and as a
renderer failure under a 16 MiB test ceiling. [2](#source-2) [3](#source-3)
[5](#source-5) [6](#source-6)

[FACT] For a client that sets `fit_top_down`, a `too_wide` result for an
explicit `LR` flowchart gets one more draw at the same width and width method.
The worker replaces only the direction token with `TD` in its renderer copy.
Both attempts share the request deadline and cancellation. A verified second
drawing returns `fitted_top_down`; any second-attempt failure keeps the
original `too_wide` result and column count. Ordinary v2 requests omit the
opt-in and get their original single-attempt reply shape from the same
worker. The client accepts the marker only on an opted-in success.
[2](#source-2) [3](#source-3) [4](#source-4) [8](#source-8)

[FACT] A natural request has no width budget. The worker restores clusters,
verifies the text under the same byte and runtime budgets and reports its
intrinsic cell dimensions. Its success reply is a dimension and byte-length
header followed by request-ID and offset-correlated chunks. A chunk can split
a row. The client verifies the complete UTF-8 grid and its dimensions before
caching or exposing it. An interrupted or invalid transfer exposes no part of
the grid. Completed layouts use the existing LRU with a width-independent
natural key. Ordinary draws keep their row limit and reply shape.
[9](#source-9) [10](#source-10)

[FACT] The pinned renderer sizes text by whole Unicode sequences but writes
its grid one character at a time, so a cluster of several characters would
take other cells than the view draws: 🛠️ (base + VS16) is sized as two cells
and written into one, 👍🏽 is sized as two and written into four. Before each
render the worker replaces each such cluster that has a width in the view's
method with stand-ins the renderer measures and writes at that width: one cell
from Supplementary Private Use Area-A, two from CJK Extension B, several for a
wider wcwidth cluster. A cluster holding an ASCII character other than a
leading digit (keycaps such as 1️⃣) stays, so syntax such as `:`, `[` or the
`x` link end joined by a mark reaches the parser; a cluster also stays if a
range runs out, and source
characters from those ranges are never stand-ins. Single characters pass
unchanged. The clusters replace their stand-ins before the drawing checks; a
run the renderer split or cut is a renderer failure, so the source shows.
[2](#source-2) [7](#source-7)

[FACT] Before the stand-ins, the worker passes the source through
`admit.RendererSource`, which puts each `;`-separated sequence statement on its
own line as admission checked it. The client's cache key and the views' source
and copy keep the original fence bytes. [2](#source-2) [4](#source-4)

[FACT] The client lazily starts one host worker with a minimal environment,
its own process group and discarded stderr. The single slot waits under the
caller's context. Once acquired, the original two-minute exchange guard covers
startup, request and reply, including a stalled write. A child already
starting remains owned by the client. `Close` prevents a pending start from
leaving a late worker.

[FACT] Cancellation returns transient `renderer busy` immediately. If the
request has entered the exchange, the client serializes its cancel frame
after the render frame and retains the slot while draining the terminal reply
for the same ID. A result racing cancellation is discarded. The worker can
stop the instance and keep its compiled module for the next request. A bad
reply is an internal error. A worker that exits or remains silent until the
original guard expires is unavailable. A broken exchange ends the worker
process group, retains the 30 s restart throttle and reports the exchange's
failure. [4](#source-4) [5](#source-5)

[FACT] A per-process LRU (64 entries, 4 MiB of drawing text, never on disk)
keys sha256 over the artifact hash, width method, source and width. It keeps
drawings, too wide/tall, parse errors, layouts not drawn and, as a no-retry
policy, timeouts and renderer failures; busy, unavailable and internal outcomes are never cached.
Under `-race` the tests that assert the real render deadline are skipped.
[4](#source-4) [5](#source-5)

[FACT] The same worker lazily compiles the pinned graphical module. Its
raster operation checks its own artifact identity, the source admission and
the viewport pixel bounds. A fresh guest renders just the crop. A successful
raster reply has JSON metadata and up to 2 MiB of PNG bytes. Cancellation
drains that reply under the existing exchange guard. [11](#source-11)

## Sources

1. <a id="source-1"></a> [Dispatch](../../cmd/yoloctl/main.go#L55) — early `mermaid.WorkerArgument`; internal/mermaid/worker_main.go `WorkerMain`.
2. <a id="source-2"></a> [Worker](../../internal/mermaid/worker.go#L38) — `runWorker`, `serveWorker`, `render`, `renderOnce` (`admit.RendererSource`, then `withStandIns`).
3. <a id="source-3"></a> [Protocol and checks](../../internal/mermaid/protocol.go#L235) — `verifyDrawing`, `Result.valid`, `request.valid`, frames.
4. <a id="source-4"></a> [Client and cache](../../internal/mermaid/client.go#L157) — `Render`, `exchange`, `startLocked` (L89), `onHost`; cache.go `resultCache` (L36).
5. <a id="source-5"></a> [Regressions](../../internal/mermaid/client_test.go#L1) — client cache/timeout/busy/hung-worker/protocol/host/too-tall/LRU and cooperative cancellation and a blocked frame write; worker_test.go controlled trap, real-limit timeout, deadline and output bounds.
6. <a id="source-6"></a> [Renderer width result](../../third_party/mermaid-text/patches/10-fit-strict-width-with-blank-margin.patch#L26) — `fit_strict_width`; internal/mermaid/half_width_test.go checks the embedded worker at follow pane widths.
7. <a id="source-7"></a> [Cluster stand-ins](../../internal/mermaid/standins.go#L1) — `standsIn`, `withStandIns`, `restoreStandIns`; cluster_width_test.go checks the real worker in both methods for VS16, keycap, ZWJ, skin-tone, wide, flag, CJK and accent labels, the screenshot flowchart, a mark after `:`, `--x` and `--o`, and a 👍🏽 run wrapped at 17 columns.
8. <a id="source-8"></a> [Fit regressions](../../internal/mermaid/worker_fit_test.go#L40) — labelled returns, width and height fallback; old v2 request and strict reply (L96); shared deadline and cancellation (L134).
9. <a id="source-9"></a> [Grid frames](../../internal/mermaid/grid.go#L1) — `writeWorkerReply`, `readGrid`, dimension and byte checks.
10. <a id="source-10"></a> [Viewport client](../../internal/mermaid/viewport.go#L1) — `RenderViewport` and `LookupViewport`; `RenderNatural` and `readWorkerResponse` in client.go; the chunk and interrupted-worker regressions in grid_test.go.
11. <a id="source-11"></a> [Raster operation and exchange](../../internal/mermaid/raster.go#L1).
