# Attach to a running exec

Verification: `95999f3638861a27e429fe5bb3c6cb7cd0c8c5ae` and accompanying changes.
Viewer line endings verified at `5e00f928a404` and accompanying changes.

[FACT] `box session BOX` adds a running exec inventory to the session report,
including agentless boxes. JSON has `execs` (ID, start time, PTY and replay
availability) or `execs_error` when the inventory cannot be checked. The list
contains active execs of the checked run in start/ID order. The `--exec`
completer uses the same target check as the view. Inventory, completion and
attachment require the requesting principal's `box exec` authority on the box,
including the operator restriction on the managed chat server. [1](#source-1)
[2](#source-2) [8](#source-8) [9](#source-9)

[FACT] A listing entry requires a private start observation after SSH
acknowledges execution and is tied to the initiating request and principal on
the selected controller, declaration and container run. Each admission has a
distinct view ID even when a client reuses a request ID. The worker continues
to own the SSH connection. Its framed program output is separate from worker
diagnostics and structured logs. The caller relays a secondary copy to the
controller on an authenticated connection bound to the initiating request.
Exec attaches open no SSH session, start no box or session, and create no
operation receipt. [2](#source-2) [3](#source-3) [4](#source-4) [10](#source-10) [11](#source-11)

[FACT] Ordinary exec retains no output before a viewer joins at a producer
frame boundary. The last viewer leaving turns off capture. A late live-only
viewer starts with a fresh screen, so a full-screen application may be
incomplete until it redraws. `box exec --share BOX -- COMMAND …` enables capture
from the beginning. An unlinked temporary spool on the controller’s native disk retains the contiguous framed
stream of output and geometry. Independent reader cursors follow committed
frames; no reader holds the producer or waits in the primary client's output
path. A lagging live-only viewer detaches. Mirror or spool loss delivers the
available prefix and a distinct incomplete-tail error to admitted viewers.
[4](#source-4) [5](#source-5) [11](#source-11) [12](#source-12)

[FACT] Discovery ends when the worker or the initiating connection ends.
Admitted shared viewers keep their read references and can drain the prefix
after discovery ends. Only a contiguous capture through the producer's final
offset paired with the known exec result delivers a complete transcript and
that result. Closing the final reader and producer releases the unlinked file.
The primary client returns its ordinary result without waiting for the
mirror tail. [5](#source-5) [6](#source-6)

[FACT] Attachments are read-only by default. `--interactive` is available only
when the initiating exec negotiated a PTY. Viewer input joins the initiating
client's ordered stdin route and is refused after the initiating EOF.
Detaching a viewer leaves that input and the command running. The target user
can be VM root in a privileged box. Terminal viewers render into a local
passive viewport and never resize the remote PTY or answer application
queries. Exec views have no clipboard or host action channel. An ended exec
view has no managed session re-attach action.
[1](#source-1) [4](#source-4) [7](#source-7) [13](#source-13)

[FACT] The viewer takes the producer's PTY flag from `exec-ready`. For an
exec without a PTY, each local display converts bare LF to CRLF after filtering
controls. It preserves CRLF across frames. PTY output keeps its line endings.
Redirected stdout and stderr retain their original bytes and stay separate.
[5](#source-5) [7](#source-7) [14](#source-14) [15](#source-15)

## Sources

1. <a id="source-1"></a> [CLI exec target and viewer](../../cmd/yoloctl/exec_view.go#L65) — `checkExecTarget`, `execAttachOptions`, `completeExecID`, `callExecAttachment`.
2. <a id="source-2"></a> [Controller admission](../../internal/controller/exec_mirror.go#L140) — `serveExecControl`.
3. <a id="source-3"></a> [SSH observation](../../internal/sshtransport/client.go#L73) — `RunClientObserved`.
4. <a id="source-4"></a> [Client framing and stdin](../../internal/controller/client.go#L166) — `Call`.
5. <a id="source-5"></a> [Spool and viewers](../../internal/controller/exec_view.go#L338-L471) — `append`, `mirror`, `view`, including `exec-ready`.
6. <a id="source-6"></a> [Controller stream](../../internal/controller/server.go#L330) — `ServeConn`, exact-run removal on worker exit and final result publication.
7. <a id="source-7"></a> [Passive rendering](../../cmd/yoloctl/exec_view.go#L157-L377) — `callExecAttachment`, `execDisplay.open`, `write` and `paint`.
8. <a id="source-8"></a> [Session report](../../cmd/yoloctl/box_session.go#L111) — `readBoxSession`.
9. <a id="source-9"></a> [Live registry](../../internal/controller/exec_view.go#L86) — `prepare`, `list`, `subscribe`.
10. <a id="source-10"></a> [Worker payload](../../cmd/yoloctl/run.go#L111) — `execInAgentboxInteractive`.
11. <a id="source-11"></a> [Secondary mirror](../../internal/controller/exec_mirror.go#L26) — `startExecMirror`, `capture`, `finish`.
12. <a id="source-12"></a> [Regressions](../../internal/controller/exec_view_test.go#L90) — primary parity, ordered joining, partial tail and EOF.
13. <a id="source-13"></a> [Managed re-attach action](../../internal/tui/reattach.go#L36) — `reattachArgs`.
14. <a id="source-14"></a> [Terminal line endings](../../cmd/yoloctl/controller_stderr.go#L31-L79) — `rawTerminalStderr.Write`.
15. <a id="source-15"></a> [Display and redirection tests](../../cmd/yoloctl/exec_view_test.go#L18-L239) — `TestExecViewRoutesBeforeManagedSetup`, `TestExecDisplayUsesProducerLineEndings`.
