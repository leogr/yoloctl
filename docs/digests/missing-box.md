# Missing box diagnostics

Verification: `7902b51f738497843021b1df3223424229044350` and accompanying missing-box changes.

[FACT] Named box commands report `box "NAME" does not exist in space
"SPACE"` and exit 1 when the selected declaration and box container are
absent. A declaration-based command changes its diagnostic only after a
missing YAML leaf and a successful strict runtime inventory. Inaccessible
parent directories, invalid declarations, retained containers and failed
inventory keep their individual diagnostics. Show and inspect reuse their
existing presentation row. Cross-space copy names its source space. An attach to
a container without settings names destroy and then create; so does `agent
update` when the container also lacks the agent label.
[1](#source-1) [2](#source-2) [3](#source-3)

[FACT] Both stop paths use their existing initial and final container reads.
If both return nerdctl's single-target absence result and the YAML leaf is
absent, stop prints the named message as a notice and exits 0. Cleanup and
the deferred-cleanup warning retain their existing order. An unavailable
engine or an image-only inspect result can keep the ordinary stopped
notice.
[1](#source-1) [4](#source-4) [5](#source-5) [11](#source-11) [14](#source-14)

[FACT] Logs checks the unfiltered engine inventory after the shared
resolver finds no box. An exact name, an ID prefix or a shortened ID that
could match the selector leaves target selection to nerdctl logs. An
incomplete row or failed inventory also falls back to nerdctl, preserving
its ambiguity diagnostic and follow stream.
[1](#source-1) [6](#source-6) [7](#source-7)

[FACT] A known missing-box worker outcome keeps its exit status through a
structured attach or batch that produces no ready frame, and through file
export before the archive starts. The worker sends the diagnostic in its
structured outcome, and the controller client carries it in the known
exit. An independent frontend, transport or cleanup failure remains
visible. An edit whose target disappeared keeps the edited file.
[1](#source-1) [2](#source-2) [8](#source-8) [9](#source-9) [10](#source-10)
[12](#source-12) [13](#source-13) [14](#source-14)

## Sources

1. <a id="source-1"></a> [Missing target classification](../../cmd/yoloctl/box_missing.go#L20-L161) — leaf evidence, inventory, log selectors and stream exit.
2. <a id="source-2"></a> [Document routing](../../cmd/yoloctl/controller_documents.go#L113-L198) — cross-space source and edit's locked read.
3. <a id="source-3"></a> [Named command fixtures](../../cmd/yoloctl/box_missing_test.go#L71-L162).
4. <a id="source-4"></a> [Locked stop and result](../../cmd/yoloctl/box_stop_result.go#L94-L207).
5. <a id="source-5"></a> [Stop beside another operation](../../cmd/yoloctl/box_stop_beside.go#L93-L152).
6. <a id="source-6"></a> [Unfiltered quiet inventory](../../internal/container/container.go#L702-L721).
7. <a id="source-7"></a> [nerdctl 2.4.2 name and ID prefix selection](https://github.com/containerd/nerdctl/blob/v2.4.2/pkg/idutil/containerwalker/containerwalker.go#L43-L54).
8. <a id="source-8"></a> [Structured attach exit](../../cmd/yoloctl/box_use.go#L184-L215).
9. <a id="source-9"></a> [File export client](../../cmd/yoloctl/agentbox_cp.go#L146-L170).
10. <a id="source-10"></a> [Host edit draft retention](../../cmd/yoloctl/controller_client.go#L369-L377).
11. <a id="source-11"></a> [nerdctl single-object inspection](https://github.com/containerd/nerdctl/blob/v2.4.2/cmd/nerdctl/inspect/inspect.go#L127-L162).
12. <a id="source-12"></a> [Worker publishes the typed diagnostic](../../cmd/yoloctl/controller_internal.go#L723-L782).
13. <a id="source-13"></a> [Client carries the diagnostic in the known exit](../../internal/controller/client.go#L470-L516).
14. <a id="source-14"></a> [Stop and controller round-trip fixtures](../../cmd/yoloctl/box_missing_test.go#L279-L446).
