# OpenCode foreground observation

Verification: `414fa96ff8206d4b0914e4eaa3f37298e3b50dea` and accompanying C1 changes. The plugin API and event shapes were read against OpenCode v2.6.6. The Node adapter fixture exercises those shapes.

[FACT] The paired plugins load from the observation folder. The TUI resolves
the current route once per visit with the native session endpoint and checks
the returned root ID and absence of a parent. The TUI joins a committed user
inbox admission with its confirmed foreground visit, including either order of
Home creation and route change. The two identity envelopes share the native
message ID, creation time, launch and TUI process. A confirmed fresh creation
requires matching creation evidence and admission. Replayed admissions, late
lookups and child routes cannot establish a different root. A confirmed fresh root also receives matching primary-step and outcome
evidence that arrived on its Home visit before selection. [1](#source-1)
[2](#source-2) [3](#source-3) [4](#source-4)

[FACT] The picker reading supplies a provider/model and variant in one sample.
A missing variant means the picker selected the default. A unique matching
model row with a listed default variant supplies that level with its separate
source. If the read has no usable pair, the sample invalidates the previous
selection. The last matching primary step supplies a separate execution pair;
its missing variant is unreported. The runtime sample includes the app version
and orders readings from the TUI with an increasing sample number.
[5](#source-5) [6](#source-6)

[FACT] Activity uses native execution events and the confirmed root's state.
An input form or a required permission for the root or its descendants is a
positive wait. The active TUI permission mode is unavailable through this
plugin interface, so a non-required permission alone does not establish a wait.
A terminal failure retains its state until later execution evidence. Only known
symbolic errors cross the writer. Provider error text stays inside OpenCode.
[5](#source-5) [7](#source-7) [8](#source-8)

[FACT] Context uses the last eligible assistant's five token counts after
completed compaction and before the revert boundary, with the same model's
context limit where known. The calculation divides used tokens by the limit,
multiplies by 100 and rounds. It may exceed 100%. A missing limit leaves the
used count. The optional Go allowance uses only matching cached provider
meters, with reset in seconds. Neither an unrelated provider nor a dollar
meter supplies a percentage. [5](#source-5) [7](#source-7) [8](#source-8)

[FACT] The server reports successful native compaction completion, its
manual or automatic reason and a matching start if observed. Failure or
interruption discharges the pending start. Deletion reports name the deleted
native session even if another tab is open. The TUI's durable event feed
supplies foreground primary steps and execution outcomes. Tracked reports use
the generation writer and the existing 4,096-byte wire bound for input.
Older tracked report shapes still decode. [9](#source-9) [7](#source-7)
[8](#source-8) [12](#source-12)

[FACT] The untracked runtime writer sanitizes conversation, prompt, directory,
creation identity from every public group. An ordered new full
sample clears obsolete groups, while sparse state events retain the pair.
The same lock and revision witness reject late publication. The private
recipe witness retains the confirmed Home or native root, directory, report time, activity and any matching successful manual compaction. An
unconfirmed route withdraws that proof. The public reader requires matching
revisions, and OpenCode's recipe reader validates its own route grammar.
[10](#source-10) [11](#source-11) [13](#source-13)

## Sources

1. <a id="source-1"></a> [Foreground admission and lookup](../../internal/features/opencode-resume-foreground.mjs#L8-L120) — visit, live admission, matching creation, disposal.
2. <a id="source-2"></a> [OpenCode v2 TUI context](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/plugin/src/tui/context.ts#L65-L140) — data subscriptions and session/location getters.
3. <a id="source-3"></a> [Session events](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/schema/src/session-event.ts#L39-L58) — creation schema.
4. <a id="source-4"></a> [Adapter fixture](../../internal/features/testdata/opencode-runtime.mjs#L61-L209) — Home, committed admission, independent selection and step, activity and stale lookups.
5. <a id="source-5"></a> [Runtime sampler](../../internal/features/opencode-resume-runtime.mjs#L9-L214) — picker, step, context, usage and state.
6. <a id="source-6"></a> [Picker API](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/plugin/src/tui/context.ts#L534-L549) — current model and variant semantics.
7. <a id="source-7"></a> [Native writer](../../helpers/agent-observe/src/opencode.rs#L60-L400) — prompt/compaction identities, typed runtime pairs and context.
8. <a id="source-8"></a> [Go reader](../../internal/agentsession/observe/opencode_runtime.go#L36-L159) — pair, context and symbolic failure validation.
9. <a id="source-9"></a> [Server observer](../../internal/features/opencode-resume-server.mjs#L4-L21) — native compaction and deletion subscription.
10. <a id="source-10"></a> [Untracked publication](../../helpers/agent-observe/src/snapshot.rs#L80-L294) — sample ordering, private route and public sanitization.
11. <a id="source-11"></a> [Untracked reader](../../internal/agentsession/observe/launch.go#L128-L214) — matching revision and group validation.

12. <a id="source-12"></a> [Server event correlation](../../internal/features/opencode-resume-writer.mjs#L22-L56) — start, successful end, interrupted and deleted events.
13. <a id="source-13"></a> [Private recipe foreground](../../internal/agentsession/observe/launch.go#L233-L258) — OpenCode holder witness and native route validation.
