# Recipe runs: commands and box metadata

Verification: `65dd264399a08fe8ba5971a9223ca3d8cc27177e` and accompanying changes.
Format, catalog and check are in [recipes](recipes.md); screen steps do not
run yet and report `unsupported`.

[FACT] `yoloctl recipe run NAME|--file PATH BOX [--input K=V]… [--stdin K]
[--timeout D] [--json]` runs on the caller's side with the caller's own
controller route (host, or an operator box in its own space). Inputs are
checked first: an undeclared or missing required input is an error before the
box is read; declared defaults apply. [1](#source-1) [2](#source-2)

[FACT] The box's metadata comes from the read-only `box.inventory` reply:
`${box.name}`, `space`, `agent` (`none` for an agentless box), `account`,
`state`, `session`, `workdir` (the path in the box) and `agent_version` (as
reported, else `unavailable`). A box that is not running gets
`outcome=no_running_session` and `remedy=yoloctl box start BOX --space S`;
nothing else is requested and nothing is started. [3](#source-3)

[FACT] Each `exec` is one ordinary `box.exec` request with every element one
argument (`${…}` substituted inside it), no input and captured output; its
output is never printed. A result is used only with proof: status 0 is the
command's exit; a lost result (`command-uncertain` and the other unknown
states) is `delivery_unknown`; any other status is read against this
request's receipt, whose effect phase `started` makes it the command's exit
and `waiting` makes it `command_not_started`; an empty or unreadable phase
stays `delivery_unknown`. Neither is branched on or retried. The receipt is
the requester's own (`visibleReceipt`), so operator boxes read theirs.
[4](#source-4) [5](#source-5) [6](#source-6)

[FACT] A non-zero exit ends the run as `command_failed` unless the next step
tests `${exec.exit}`. A command ends by its exit, `--timeout` (whole run) or
Ctrl+C; without a terminal and without `--timeout` each command has a
two-minute fail-safe. A command cut off that way is `unconfirmed` ("may still
be running in the box") and is never run again; its receipt is still read
under one fail-safe. [2](#source-2) [4](#source-4)

[FACT] The run evaluates `if` (box, input, var, match), `repeat` (`until`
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

## Sources

1. <a id="source-1"></a> [Command](../../cmd/yoloctl/recipe_run.go#L27) — `newRecipeRunCmd`, `parseRecipeInputs`, `printRecipeResult`.
2. <a id="source-2"></a> [Runner](../../internal/recipe/run.go#L109) — `Execute`, `steps`, `cond`, `repeat`, `read`, `set`, `arithmetic`.
3. <a id="source-3"></a> [Box metadata](../../cmd/yoloctl/recipe_run.go#L160) — `recipeBoxFields`.
4. <a id="source-4"></a> [Exec proof](../../cmd/yoloctl/recipe_run.go#L205) — `recipeExec`, `recipeExecPhase`, `recipeCommandFailSafe`.
5. <a id="source-5"></a> [Effect phase](../../internal/controller/receipts.go#L34) — `waiting` proves no permission; `started` permits effects.
6. <a id="source-6"></a> [Receipt visibility](../../internal/controller/operation_views.go#L17) — `visibleReceipt`.
7. <a id="source-7"></a> [Runner tests](../../internal/recipe/run_test.go#L40) — `TestWorkdirChangesRun` and the exec, exit, input, repeat and deadline cases.
8. <a id="source-8"></a> [CLI tests](../../cmd/yoloctl/recipe_run_test.go#L88) — `TestRecipeRunExecProof`.
