# OpenCode foreground observation

Verification: `353c7c89b56a62abd57541c68bba4723c9011d01` and accompanying changes. The plugin API and sidebar formula were checked against OpenCode v1.19.6.

[FACT] The managed OpenCode TUI looks up its selected session in the
synchronized store and reports a root only after matching its native ID and
checking that it has no parent. On each visit it subscribes to status events
before reading the workspace status map. A busy or retry status means
working. An explicit idle event or a successful map with the root idle or
absent means idle. A late reply cannot replace a newer status event or apply
after the TUI leaves that visit. An unresolved permission takes precedence
over a question. A completed assistant error stays visible through idle
until the next activity. Aborts and transient session errors do not establish
a failure. [1](#source-1) [8](#source-8) [9](#source-9)

[FACT] A snapshot includes the model from the current turn's assistant
execution, the submitted selection, or the saved session selection, with
its source. The chosen model's supported reasoning configuration supplies
effort when known. The running TUI supplies the version. The last root
assistant result with output tokens supplies context: input, output,
reasoning, cache reads and cache writes. The limit comes from that result's
model. An unknown limit leaves only the used token count. A reported
percentage follows the sidebar's operation order: divide used tokens by the
limit, multiply by 100, then round. It can exceed 100%.
[1](#source-1) [2](#source-2) [3](#source-3) [4](#source-4)

[FACT] The existing native OpenCode reporter writes `opencode_runtime` to
the current generation. Its sample number orders snapshots from the same
TUI process. The reader keeps good fields when context is malformed. The
fold withholds values until the original accepted-prompt pair selects that
root in the generation, and publishes a pending snapshot when the pair
arrives. The controller's usual observation views expose the values in box
list, box show and Chat Participants. [3](#source-3) [4](#source-4)
[5](#source-5) [6](#source-6) [7](#source-7)

[FACT] The TUI supplies a symbolic code from the completed assistant's
typed error. Provider text stays inside OpenCode. The native writer and reader
accept the code on a failed snapshot, and the controller classifies it against
the profile of the same observed root. A structured usage limit takes precedence
over its HTTP status. A failed state with an unmapped code stays generic.
[10](#source-10) [11](#source-11) [12](#source-12)

[FACT] The TUI's route-verified runtime sample names the selected root, or
clears the selection on home, child or unresolved routes. The recipe uses this
sample before an ordinary prompt has established the saved resume root.
`session.compacted` reports only its session ID and completion time, and the
fold matches it to the selected root in the current launch. Verified on
`6c8d77b2` and accompanying changes. [1](#source-1) [13](#source-13) [14](#source-14)

[FACT] The submitted model and agent variant default appear in inspect
launch evidence. The reporter can supply a different model or supported
effort from the actual session. Missing report fields stay absent.
[15](#source-15)

## Sources

1. <a id="source-1"></a> [Foreground snapshot](../../internal/features/opencode-resume-runtime.mjs#L89) — scoped status, independent values, deduplication and pending requests.
2. <a id="source-2"></a> [OpenCode sidebar](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/tui/src/feature-plugins/sidebar/context.tsx#L13-L35) — context arithmetic.
3. <a id="source-3"></a> [Native writer](../../helpers/agent-observe/src/opencode.rs#L49) — prompt and runtime inputs share the writer.
4. <a id="source-4"></a> [Runtime reader](../../internal/agentsession/observe/opencode_runtime.go#L28) — exact percentage and independently validated context.
5. <a id="source-5"></a> [Runtime fold](../../internal/agentsession/opencode_runtime.go#L54) — generation and root publication, carried across reads by the native record.
6. <a id="source-6"></a> [Snapshot round trip](../../internal/agentsession/opencode_runtime_test.go#L13) — paired root, persistence, stale samples, 105% and used-only context.
7. <a id="source-7"></a> [View regression](../../cmd/yoloctl/opencode_runtime_test.go#L19) — the same folded observation sent to all three view projections.
8. <a id="source-8"></a> [OpenCode session state API](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/plugin/src/tui.ts#L375-L400) — synchronized session and pending-request getters.
9. <a id="source-9"></a> [OpenCode completed error handling](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/opencode/src/session/processor.ts#L607-L637) — assistant completion and transient compaction errors.
10. <a id="source-10"></a> [Plugin error code](../../internal/features/opencode-resume-runtime.mjs#L52) — typed and structured fields from the completed assistant.
11. <a id="source-11"></a> [Provider error translation](https://github.com/anomalyco/opencode/blob/f4e363c8295fa90a03dddc451882fffe8fbce357/packages/opencode/src/provider/error.ts#L102-L195) — the structured stream body and HTTP status.
12. <a id="source-12"></a> [Built-in mapping](../../internal/agentprofile/builtin/opencode.yaml#L85) — known codes from an OpenCode root failure.
13. <a id="source-13"></a> [Native event bridge](../../internal/features/opencode-resume-server.mjs#L7) — `session.compacted`; `reportCompaction` in `opencode-resume-writer.mjs`.
14. <a id="source-14"></a> [Compaction fold](../../internal/agentsession/apply.go#L216) — `applyCompaction`.
15. <a id="source-15"></a> [Runtime versus launch evidence](../../cmd/yoloctl/opencode_runtime_test.go#L20) — `TestOpenCodeRuntimeViewsShareTheFoldedObservation`. Verified at `311d6eb1e` and accompanying changes.
