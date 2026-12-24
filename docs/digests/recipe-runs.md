# Recipe runs: commands and box metadata

Verification: `65dd264399a08fe8ba5971a9223ca3d8cc27177e` and accompanying changes; an `until` that tests the
exit verified on `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes. Operator access verified on `51e53844b4b6ed04cdb543040b2430f0f811fe99` and accompanying changes.
Waits verified on `467dcc9ed312e890e479753feb6a4430952f3105` and accompanying changes.
Compact evidence refreshed on `6c8d77b2` and accompanying changes.
Profile adapters verified at `df91933d7` and accompanying changes.
Pre-attach remedies and public outcomes verified on `129dbf7a0104b60457e517f6a36b4a32376b0ba4` and accompanying changes.
Listener arm inputs, admission and outcome verified at `821761474` and accompanying changes.
Startup arming identity verified at `2b9b74d694ff1a2829caf312cad4f1f2aa26c771` and accompanying changes.
Listener admission sources verified at `12fbbfb1a1c00b7a924d75ca628ddcb809c9eb64` and accompanying changes.
The explicit runtime restart belongs to [new-session](recipe-new-session.md).
Format, catalog and check are in [recipes](recipes.md); screen steps in
[recipe screen steps](recipe-screens.md).

[FACT] `yoloctl recipe run NAME|--file PATH BOX [--input K=V]… [--stdin K]
[--timeout D] [--json]` runs on the caller's side with the caller's own
controller route (host, or an operator box in its own space). Inputs are
checked and defaulted before the box is read. An undeclared input or a
missing required input is an error. The calling CLI reads its local catalog
or explicit file. Operators use their current-space endpoint and normal
request and pre-effect checks for inventory, exec and exact-session attach
through box use. [1](#source-1) [2](#source-2) [10](#source-10) [11](#source-11)

[FACT] For built-in `arm-chat-listener` and client `space`, an omitted
`wake` follows the box's saved role. A startup attempt uses the role at
launch. Managers and coordinators get
`messages`. Other roles get `mentions`. Only agy supports other named
clients, which default to `mentions`. Explicit input goes to validation
as supplied. Codex and agy can select the kickoff mode, Claude asserts a
monitor mode, and OpenCode and Pi follow the role. Custom recipes use their
own defaults. [18](#source-18) [19](#source-19) [20](#source-20)
[21](#source-21) [22](#source-22) [23](#source-23)

[FACT] The CLI requires a managed identity even for Claude's observation-only
route. The listener recipe's `ok` result has `listener=armed` after a
matching live registration. `observed=submitted` records acknowledged Enter
for the listener request. A Codex status query does not count as a
listener request. [23](#source-23) [24](#source-24) [25](#source-25)

[FACT] Automatic arming and its matching saved action start with the
launch's holder and enrollment. The recipe compares its initial
inventory with the captured holder and checks the bound chat member
before the first client status read. The identity reads finish before
the final screen and peer check for typing, the draft check for Enter,
and the panel check for keys. Unavailable runtime or an unreadable holder
leaves the lookup unconfirmed. A different observed holder proves a change
even when the launch record fails verification. Nobody repeats an automatic
run, so it reads an unusable client status again every second within the
current wait, at most two minutes without a caller's deadline. Then, or at once
in a run by hand, it ends with the reason that names `airc status`. A listener
that such an answer showed counts as seen: once it is gone, no Enter follows.
[18](#source-18) [23](#source-23) [26](#source-26) [27](#source-27) [28](#source-28) [29](#source-29)

[FACT] The box's metadata comes from the read-only `box.inventory` reply:
`${box.name}`, `space`, `agent` (`none` for an agentless box), `adapter` (the
profile's adapter, `none` without one), `account`,
`state`, `session`, `workdir` (the path in the box) and `agent_version` (as
reported, else `unavailable`). A stopped or missing container gets
`outcome=no_running_session` and `remedy=yoloctl box start BOX --space S`; a
runtime that could not be read is `unconfirmed` with the resolver's reason
and an inspection remedy. A privileged start belongs to the host. A known
lifecycle refusal takes precedence over offering a start or attach. [3](#source-3)

[FACT] The compact recipe's native read refreshes `box.inventory` for the
one selected box. The refresh compares the original declaration and holder
and requires current evidence. OpenCode uses the selected TUI root and
directory. Its compaction counts only with a manual start after the read
before Enter and a completion after that start.
[12](#source-12) [30](#source-30) Pi
uses the holder's foreground fingerprint and compaction timestamp for
tracked and unmanaged launches. The tracked attachment proves generation
and holder. Unmanaged and pre-tracking attachment prove declaration and holder.
If evidence is unavailable, attach to the box and inspect
the live conversation before compacting manually. Codex reads its native
Session status panel before and after the operation. [12](#source-12)
[13](#source-13) [14](#source-14)

[FACT] Each `exec` is one ordinary `box.exec` request with every element one
argument (`${…}` substituted inside it), no input, captured output and debug
records; its output and records are never printed, and its report line is the
recipe's own (`${…}` unexpanded), so captured values stay private. The box exec
worker logs one debug record with `exec_exit_status` when the box's SSH server
returned the command's own status, 0 included. A status is the command's exit
only with that record and the same status; otherwise a finished receipt
(`state` not `pending`) whose effect phase is `waiting` is
`command_not_started`, with yoloctl's own last error line as the reason; any
other case (a lost result, a failure after permission before the command was
sent, a pending or unreadable receipt) is `delivery_unknown` with fixed words
and the transport's error, never a captured line (once permitted, captured
output may be the command's own). Nothing is
branched on unproven or retried. An uncertain exec diagnostic names the
request and the host operation lookup. The receipt is the requester's own
(`visibleReceipt`), so operator boxes read theirs. [4](#source-4) [5](#source-5)
[6](#source-6) [9](#source-9)

[FACT] A non-zero exit ends the run as `command_failed` unless the next step
the run executes (also past the end of a branch) tests `${exec.exit}` (by
`var` or `match`): an `if`, or the `until` a repeat tests before each round and
after its last.
`--timeout` covers the whole run from the box read on (negative is refused);
Ctrl+C ends it too. With no terminal on standard input or error and no caller
deadline, each command and each screen wait without a recipe deadline gets a
two-minute fail-safe. A command cut off that
way is `unconfirmed` ("may still be running in the box") and is never run
again. [2](#source-2) [4](#source-4)

[FACT] The run evaluates `if` (box, input, literal `var`, `equal`, `match`), `repeat` (`until`
before each round; at its number without `until` met, `else` or
`needs_human`), `read` from the last command's stdout or stderr, `set`
(whole-number `+`/`-`; any non-number gives `unavailable`) and `stop`. It
prints `outcome=` first, then `reason`, `step` (file:line), `remedy`, the
declared outputs (`unavailable` when unset), each `ran=` command line with its
exit or why it has none, and the recipe's source; `--json` prints one object.
The exit status is 0 only for `ok`. [2](#source-2) [1](#source-1)

[FACT] Tests run the built-in `workdir-changes` on fake exec results (branch
before the first commit, changed count, a workdir with a space as one
argument, outside a repository, a broken index) and the CLI against a fake
controller (exec proof by receipt, a stopped box, inputs). [7](#source-7)
[8](#source-8)

[FACT] When a saved trigger runs a named recipe, its CLI completion passes
the recipe outcome, step, literal stop reason and supported remedy to the
controller. The recipe still returns its ordinary exit status. Activity
can include the agy `new-session` command built from validated box, space and wake
arguments, or the pre-attach manual remedy for ID-less Pi or `new-session`.
Expanded stop prose, declared outputs and command streams stay inside the
recipe run. [15](#source-15) [16](#source-16) [17](#source-17)

## Sources

1. <a id="source-1"></a> [Command](../../cmd/yoloctl/recipe_run.go#L33) — `newRecipeRunCmd`, `parseRecipeInputs`, `printRecipeResult`.
2. <a id="source-2"></a> [Runner](../../internal/recipe/run.go#L159) — `Execute`, `steps`, `cond`, `repeat`, `read`, `set`, `arithmetic`.
3. <a id="source-3"></a> [Box metadata](../../cmd/yoloctl/recipe_run.go#L410-L471) — `recipeBoxFields`, with `adapter` from `agentprofile.AdapterOf`.
4. <a id="source-4"></a> [Exec proof](../../cmd/yoloctl/recipe_run.go#L577-L672) — `recipeExec`, `recipeExecReceipt`, `execExitRecords`.
5. <a id="source-5"></a> [Effect phase](../../internal/controller/receipts.go#L36) — `waiting` proves no permission; `started` permits effects.
6. <a id="source-6"></a> [Receipt visibility](../../internal/controller/operation_views.go#L17-L43) — `visibleReceipt` and `operationView`.
7. <a id="source-7"></a> [Runner tests](../../internal/recipe/run_test.go#L60) — `TestWorkdirChangesRun` and the exec, exit, input, repeat and deadline cases.
8. <a id="source-8"></a> [CLI tests](../../cmd/yoloctl/recipe_run_test.go#L191) — `TestRecipeRunExecProof` and the runtime, timeout and input cases.
9. <a id="source-9"></a> [Exit record](../../cmd/yoloctl/run.go#L215) — `ExecExitStatusKey`, `recordExecExit`.
10. <a id="source-10"></a> [Operator route and space selection](../../cmd/yoloctl/controller_client.go#L50-L98) — `selectControllerTarget`, `operatorTarget`.
11. <a id="source-11"></a> [Exact-session box use attachment](../../cmd/yoloctl/recipe_terminal.go#L95-L172) — `startBoxUseTerminal`.
12. <a id="source-12"></a> [Conversation refresh](../../cmd/yoloctl/recipe_run.go#L502-L545) — `readRecipeConversation`.
13. <a id="source-13"></a> [Named inventory](../../cmd/yoloctl/controller_views.go#L400-L438) — recipe `box.inventory` fields verified at `b2a4c8191` and accompanying changes.
14. <a id="source-14"></a> [Compact](../../internal/recipe/builtin/compact.yaml#L62) — the Codex status path.
15. <a id="source-15"></a> [Typed recipe completion](../../cmd/yoloctl/recipe_run.go#L674-L677) — `printRecipeResult` reports the trigger result.
16. <a id="source-16"></a> [Literal stop projection](../../internal/recipe/run.go#L217-L226).
17. <a id="source-17"></a> [Manual pre-attach remedy](../../internal/recipe/stop_remedy.go#L28-L40) — generated from validated box and space names.
18. <a id="source-18"></a> [Resolve inputs and check the captured holder](../../cmd/yoloctl/recipe_run.go#L97-L142) — applies the selected wake after inventory.
19. <a id="source-19"></a> [Wake selection from inventory](../../cmd/yoloctl/recipe_run.go#L431-L478) — `recipeBoxFields` and `applyRecipeWakeDefault`.
20. <a id="source-20"></a> [Role wake mode](../../cmd/yoloctl/chat_listener_wake.go#L5-L12) — `chatWakeForRole`.
21. <a id="source-21"></a> [Built-in arming inputs](../../internal/recipe/builtin/arm-chat-listener.yaml#L1-L5) — `wake` falls back to `mentions`.
22. <a id="source-22"></a> [Built-in recipe adapter data](../../internal/agentprofile/recipe.go#L16-L30).
23. <a id="source-23"></a> [Listener selection and verification](../../internal/recipe/arm_chat_listener.go#L60-L262).
24. <a id="source-24"></a> [Managed identity precheck](../../cmd/yoloctl/recipe_run.go#L269-L328) — also called for the observation-only arming branch.
25. <a id="source-25"></a> [Acknowledged submit](../../internal/recipe/terminal.go#L763-L782) — listener requests and status queries use separate state.
26. <a id="source-26"></a> [Captured room and member check](../../cmd/yoloctl/recipe_new_session.go#L246-L267) — checks the bound member before calling `airc status`.
27. <a id="source-27"></a> [Holder recheck](../../cmd/yoloctl/recipe_new_session.go#L313-L325) — ends the listener evidence read before text or Enter.
28. <a id="source-28"></a> [Final screen checks](../../internal/recipe/arm_chat_listener.go#L264-L352) — `checkArmInput` and `refreshArmPanel`, including the final classification.
29. <a id="source-29"></a> [Listener launch evidence](../../cmd/yoloctl/trigger_client.go#L46-L61) — compares the observed holder and verified launch to the original target.

30. <a id="source-30"></a> [Conversation proof](../../internal/recipe/conversation.go#L34-L98) — same root and directory, matched manual start/completion.
