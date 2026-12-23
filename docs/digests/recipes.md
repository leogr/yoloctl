# Recipes: format, catalog and check

Verification: `65dd264399a08fe8ba5971a9223ca3d8cc27177e` and accompanying changes; a `submit` after a key or a
repeat's earlier round verified on `f57e5f5bfc8200dfc4e7ca47de8cd9916abcdb60` and accompanying changes. `recipe check` reads
and checks files; it runs nothing. Operators can list, show and check the
same local catalog. Explicit file paths are resolved by the caller.
Compact additions verified on `6c8d77b2` and accompanying changes.
Cursor hints verified on `ae8cc5a25cbb4c6aad6f2b65d8fe262377f48326` and accompanying changes.
Profile adapters verified at `df91933d7` and accompanying changes.
Profile conditions checked on tree `60d129869719` and accompanying changes.

[FACT] A recipe is one strict YAML file (`version: 1`): declared `inputs`,
`outputs`, per-adapter `screens` (a screen-set name per profile adapter) and
`extra_screens`, `guards`, and `steps`. Unknown fields and trailing documents
are errors; step lines and screen order come from a node pass. [1](#source-1) [2](#source-2)

[FACT] A step is exactly one of `wait` (`for` screens, optional `within`, or
`gone`), `if` with `then`/`else`, `repeat` (`max`, `until` tested before each
round, `steps`, `else`), `key` (a `box use` key name `on` named screens),
`type` (`text` or an `input`, `on` a free prompt), `submit`, `restart` (`new-session`’s box restart), `exec` (`run`,
one argument per element), `read` (`on` screens, `new_block`, `conversation`, or `from` exec
or exec_stderr; fields by `pattern` group or `count`), `set` (whole-number `+`
and `-` with `=`), or `stop` (`ok`, `needs_human`, `busy`, `unsupported`,
`unconfirmed`, `command_failed`, `no_change`, `cancelled`). There are no jumps, recursion or calls. A
guard tests the screen, a kind, `any_kind` or `peer_input`, optionally only
`while: key` or `wait`, with a stop. [1](#source-1) [3](#source-3)
`var` tests a variable against a literal string. `equal` compares two
available variables by name. [new-session](recipe-new-session.md) adds its listener read and can restart the box.

[FACT] A screen holds when all its conditions do: `line` (each pattern
matches some line), `not_line`, `cursor_row`, `cursor_col` (exact or
`{min: N}`), `cursor_prefix` (the cells before the cursor, for a composer
whose indent follows the terminal's width), `cursor_border` (each row immediately beside the composer),
and `after` (the lines after a label, up to the next empty line,
are exactly one line and it matches, so a wrapped command never matches). Its
`kind` is free, closable (with `close_key`), person or busy; `prompt: true`
marks the agent's input prompt. A recipe's extra screens are tested before
its set's, each in file order; the first match is the screen shown; an extra
screen may not reuse a name from its set. `${input.NAME}` enters a pattern as
one group `(?:…)`, and each input must be a pattern by itself, so it cannot
close that group. [4](#source-4)
An optional `scope` restricts the line matches and reads to the complete
panel containing the cursor, between and including `start` and `end` rows.

[FACT] A screen set can declare `cursor_hint` once for all its `cursor_row`
predicates, including a recipe's extra screens. Supply the literal `prefix`
(or a list of alternatives) with padding, exact `style`, and `cursor_border`
for the two rows bordering a composer. A borderless declaration requires an
empty row immediately below the composer. The shipped Claude set declares
`prefix: "❯\u00a0"`, `cursor_border: '^─+$'` and `style: {faint: true}`.
On a complete qualifying frame, `cursor_row` sees the text before the cursor.
Line predicates, scoped reads and typing proofs keep the visible text. Existing
sets with no declaration use the visible cursor row. Older strict readers reject
screen sets using the new field. [14](#source-14) [15](#source-15) [16](#source-16) [17](#source-17)

[FACT] Frames keep `box use`'s row offset and truncation: the cursor row is
absolute (lines start at `start_row`); the last line counts as possibly cut
only when the text was cut (fewer lines than rows, or lines filling the byte
budget less the 3 bytes a UTF-8 cut can leave), not when only top rows were
left out; positive matches and reads use
the complete lines, `not_line` never holds on a truncated frame, and an
`after` block must end
with an empty line inside the certain lines, so a field of uncertain extent
never qualifies a key. [4](#source-4)

[FACT] Reads search from the first line matching `after` (that line
included) to the next empty line and give `unavailable` when nothing matches.
A new reply block is a whole block right below the command's own line whose
own text matches no block, whole or cut by the screen edge, of the frame
before the command; recorded Codex frames give 57% context left and never the
older 60%, also when it scrolled away and back. [4](#source-4) [5](#source-5)
`standalone: true` reads one fresh native result line without a command echo.
Its requirements are in `standaloneReply`; `readConversation` checks native
session identity and compact evidence. [4](#source-4) [12](#source-12)

[FACT] `recipe check` validates the file, then walks the steps each adapter
can reach. Paths end at `stop`. When the adapter alone cannot decide a
profile test, the check tries each reachable name and the case where no
name matches. Each walk keeps its name across `if` and `repeat.until`.
The latter tests before the first round and after each round. The preview
keeps the refusals reached by those walks. Only runnable profiles contribute
commands, input and keys for the question warning. If all profiles in
that split are refused, the command and input bounds are zero.
`recipe show` uses that same preview. [19](#source-19) A run compares
`box.agent` with the profile name and `box.adapter` with its adapter.
Built-in recipes test the adapter, so a copied profile uses its source's
branches and screens. [3](#source-3) [18](#source-18) Per agent
it refuses a screen the agent's set lacks, `type` on a screen that is not
free, Enter by `key` on a prompt screen (Enter on prompt text is `submit`) and
a `submit` with no `type` before it on a path that reaches it (text typed on
a path or a repeat body that stops lends nothing, and a `key` after it or an
earlier round's `submit` leaves none); Enter on another screen, such as a
question's selected option, is a key. It prints the most keys and commands one run can send
(a sequence adds, of two branches the larger counts, a repeat multiplies, a
path that stops counts once and reaches nothing after it; a maximum past
2^30 is reported as exceeding the reporting range, also in JSON) and
lists every key, text and command line any path can send, so alternatives
show as "at most 1 key (enter or escape)", the guards, and "answers questions: yes" when the recipe sends
keys without a person guard that acts before keys. `--frames FILE` replays
recorded `box use` replies and prints each agent's screen per frame; with
`--json` the frames are part of the one JSON document. [3](#source-3)
[6](#source-6)

[FACT] The catalog works like features: built-ins `quota`, `prompt`,
`workdir-changes`, `compact`, `new-session`, `arm-chat-listener` and the built-in screen sets are
embedded; custom items are `recipes/NAME.yaml` and `recipes/screens/NAME.yaml`
under the config root; a custom name reusing a built-in is an error; `recipe
ls/show/copy/edit/destroy` share the catalog commands, `copy` keeps the file's
bytes, and destroying a custom screen set lists the custom recipes using it.
Destroying a custom recipe lists the boxes whose triggers run or check it.
`check --file PATH` reads a recipe by path. [6](#source-6) [7](#source-7)

Use `<verb>-session` for a recipe that replaces or branches the conversation,
such as `new-session`. Use a plain verb for an action inside the current
conversation, such as `compact`.

[FACT] Screen guards protect decisions, unowned drafts and peer input.
`prompt` stops on work before it types or submits. `quota` may read while
Codex works or wait for a usable composer. `workdir-changes` uses exec
without a screen guard. The Codex built-ins share the qualified Session
status matchers through `screens/codex-recipe`. The catalog's
`screens/codex` remains available to custom recipes.
[8](#source-8) [13](#source-13)

[FACT] Lifecycle trigger validation resolves a built-in or named recipe and its
declared screens together. The native controller reads custom files from
the read-only `recipes/` share without following symbolic links and rechecks
their bytes before accepting the snapshot. Host edits affect the next lookup.
[9](#source-9)

[FACT] A trigger follows a recipe by name. Each invocation uses the recipe
and its screen sets as read once at invocation, including during inventory,
exec and view attachment. [10](#source-10) [11](#source-11)

## Sources

1. <a id="source-1"></a> [Format](../../internal/recipe/format.go#L22) — `Recipe`, `Step`, `Screen`.
2. <a id="source-2"></a> [Parsing](../../internal/recipe/lines.go#L13) — `ParseRecipe`.
3. <a id="source-3"></a> [Check](../../internal/recipe/validate.go#L289-L297) — `Check`, `checkAgent`, `agentSteps`, `Bound`, `CommandLine`.
4. <a id="source-4"></a> [Screens](../../internal/recipe/screen.go#L105) — `Pattern`, `Match`, `ReadFields`, `NewReply`.
5. <a id="source-5"></a> [Tests](../../internal/recipe/recipe_test.go#L62) — bounds, saved frames, new reply, wrapped and cut lines, Enter rules, catalog.
6. <a id="source-6"></a> [CLI](../../cmd/yoloctl/recipe.go#L23) — `newRecipeCmd`, `recipeKind`, `newRecipeCheckCmd`.
7. <a id="source-7"></a> [Catalog](../../internal/recipe/catalog.go#L51) — `Lookup`, `CustomNames`, `ScreensFor`; `Dir` (recipes/ under `layout.ConfigRoot`).
8. <a id="source-8"></a> [Built-ins](../../internal/recipe/builtin/quota.yaml#L1) — `quota.yaml`, `prompt.yaml`, `workdir-changes.yaml`, `screens/claude.yaml`, `screens/codex.yaml`.
9. <a id="source-9"></a> [Read and verify a recipe snapshot](../../internal/recipe/snapshot.go#L29).
10. <a id="source-10"></a> [Invocation snapshot](../../cmd/yoloctl/trigger_dispatch_linux.go#L119).
11. <a id="source-11"></a> [Snapshot paths](../../internal/recipe/snapshot.go#L29).
12. <a id="source-12"></a> [Conversation reads](../../internal/recipe/conversation.go#L100) — `readConversation`.

13. <a id="source-13"></a> [Built-in screen behavior](../../internal/recipe/builtin_terminal.go#L86) — `prepareScreen` and `awaitInput`. The shared Codex patterns are in `builtin/screens/codex-recipe.yaml`.
14. <a id="source-14"></a> [Cursor hint](../../internal/recipe/cursor_hint.go#L12) — declaration validation and qualification.
15. <a id="source-15"></a> [Claude screen set](../../internal/recipe/builtin/screens/claude.yaml#L1-L13) — measured startup declaration.
16. <a id="source-16"></a> [Set resolution](../../internal/recipe/catalog.go#L213-L241) — `Recipe.ScreensFor`.
17. <a id="source-17"></a> [Screen matching](../../internal/recipe/screen.go#L275-L298) — `Screens.Showing`.
18. <a id="source-18"></a> [Adapter dispatch](../../internal/recipe/validate.go#L26-L88) — `boxFields`, `conditionAdapter`, `possiblePaths`, `reachableBranches`, `collectAgents` (L427–446), `paths` and `agentStep` (L961–1050). Concrete check and repeat in internal/recipe/run.go (L159–169, L396–409, L439–466). Regressions in internal/recipe/profile_branch_test.go. See `if: {box: {adapter: …}}` in `internal/recipe/builtin/*.yaml` and `TestQuotaOnCopiedProfilesFollowsTheAdapter` in internal/recipe/quota_test.go.
19. <a id="source-19"></a> [Mixed profile results](../../internal/recipe/validate.go#L795-L869) — `checkAgent`, `checkProfileBounds`, `checkForProfile` (L347–356). cmd/yoloctl/recipe.go L210–325 — `checkParsedItem`, `writeRecipeCheck`, `writeRecipeShow`. See `TestRecipeProfilePreview`, `TestRecipeFixedProfilePreview` and `TestRecipeUntilProfilePreview` in cmd/yoloctl/recipe_test.go and `TestProfileBranchQuestion` and `TestProfileBranchBounds` in internal/recipe/profile_branch_test.go.
