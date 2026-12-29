# CLI selection, runtime views, and output

Verification: `1d265df3cfae49026ec4202fe88e9cce83ad1ca9` and accompanying changes; completion registration re-read at `63b8a5be7896a88f5ecddf6159e2911fbc512fa1` and accompanying changes; space help initialization verified at `64117765f5206b36cab025c10250229f3eb59b78` and accompanying changes; re-read cited sources when changing behavior. nerdctl identifier rules re-read at `fcd4a112` and accompanying changes. Space aggregation waits re-read at `df8bb23207bf44b3c42ac46aa4d023f59049f207` and accompanying changes. Team text views verified at `d4bbc4db10e7fbaf3a8ab3edeaa9e321d360fe9d`. Tmpfs mount views verified on `a95644f7856d929890704d80f6652933cad1ff4e` and accompanying changes. Restart extraction anchors re-read at `df91933d7` and accompanying changes.
Named-space lookup checked at `010abfa9f21dda04ed8f47e6f6672d8b85f1673c` and accompanying changes.

[FACT] Flag/context space selection is centralized: explicit flag, nonempty
`YOLOCTL_SPACE`, global context pin, then `default`; explicit positional targets
also win. Invalid environment pins fail rather than falling back; trusted native
and operator bindings remain authoritative. A full TUI pins its default for its
child commands and completion; [switching its space](tui-space-switch.md) is local.
`box create NAME` resolves space before its default account and refuses an
existing declaration or runtime rather than rewriting it. [1](#source-1)
[2](#source-2)

[FACT] Host commands that need a named space report `space "NAME" does not
exist` with exit status 1 when its local bundle is absent. For the space that
the context pin or `default` selects, it also names `space create` and `space
use`. A retained bundle with a missing declaration gets a recovery error. VM SSH
and boot logs check local runtime metadata as well. Without a bootstrap they keep
legacy Lima inspection and require recovery when Firecracker metadata remains.
Host log filters can still select historical records for a destroyed space.
[7](#source-7) [32](#source-32) [33](#source-33) [34](#source-34)

[FACT] Box names match `^[a-zA-Z0-9][a-zA-Z0-9._-]{1,62}$`, retaining
reserved-name exclusions and the 63-character cap. Other entity kinds retain
their one-character minimum. New spaces have a separate 16-character cap;
[legacy space names and Lima placement](lima-storage.md) retain compatibility. This matches nerdctl 2.4.5's minimum/characters;
its validator has no maximum. Create/copy's shared Args validate names before
controller selection; native RunE and manifest validation remain. One-character
box declarations now fail validation without renaming or deletion.
[25](#source-25) [2](#source-2) [26](#source-26) [27](#source-27) [28](#source-28)

[FACT] `box create` uses the standard agentbox image for an agentless box;
a real agent supplies its profile image unless `--image` is explicit. Agentless
boxes retain `session_command` or fall back to a login shell. `box run`, root
`run` and root `ps` are unavailable in help/completion and controller operations;
use named `box create`, `box attach`/`start`, `box exec` and `box list`.
[2](#source-2) [8](#source-8) [16](#source-16) [17](#source-17)

[FACT] Shared Cobra definitions route box/account/runtime commands to the
selected running controller. Schema/build mismatch or stopped spaces return
actionable errors without booting. Host catalog/context commands remain local.
Operator metadata fixes the current space independently of host context.
[12](#source-12) [13](#source-13)

[FACT] Shared box resolution keeps declaration, runtime, session and drift as
separate dimensions. It combines configured boxes with runtime orphans, without
adopting those orphans as declarations. Summary views degrade to unavailable
runtime information when probes fail. FullDiff adds actual drift inspection.
RuntimeInventory instead returns probe errors and omits session probes, so
mutation safety checks can distinguish an empty inventory from unknown state.
`ResolveNamed`, which `ResolveOne` uses, lists the space once but runs session
probes, drift and conversation only for the requested boxes; each result
equals that box's `ResolveSpace` entry, and a name with neither a declaration
nor a container is missing. When the context ends during a `FullDiff` read,
boxes finished before then keep their results and every other existing
container reports a drift error, so a deadline yields a partial result, never a
wrong one. A resolver's optional `Each` receives every box of the per-box pass as
soon as its own resolution ends, in order and on the read's context.
[3](#source-3) [24](#source-24)

[FACT] Both `box list` layouts show `PROMPT` before `REASON`. The
`box show` line is `Prompt:`. JSON uses `prompt_text` with `mode`,
`installed`, `current`, `status` and an optional `reason`. The label
`yoloctl.prompt_text=MODE:VERSION` supplies the installed mode and hash.
`current` requires both the declared mode and its offered version.
A mismatch reads `different`. An agent container without the label reads
`legacy`. A missing container is `not_installed`, a malformed label
or unavailable runtime is `unknown`, and agentless boxes are
`inapplicable`. All-spaces rows keep the serving controller's value.
Only full show checks the private copy and the Codex projection, adding
`damaged` or `unavailable` and the remedy. A damaged program set takes
precedence. [35](#source-35) [36](#source-36)

[FACT] `box show` keeps its bind table and prints each observed tmpfs below
it as `tmpfs (8 GiB) → /tmp/yolo-ci`, in the largest exact IEC unit or
bytes, or `tmpfs (size unavailable) → TARGET` without a readable size. `box
inspect` uses that line for the declared and the runtime mounts separately.
Their JSON and the template preview add `type: "tmpfs"` and numeric
`size_bytes` (omitted when unknown) with `destination` and `read_only` and no
host source; bind JSON is unchanged. `--mount tmpfs:TARGET:size=8g` is accepted
by create, copy and set, and Tab completion stops at its colon.
[37](#source-37) [38](#source-38)

[FACT] `space show --json` reports disk/VM metadata and, when reachable, native
declarations. The top-level `declarations_available` boolean is always present.
When false, workdirs and box inventories are null and their counts are -1,
rather than presenting unavailable declarations as empty. [4](#source-4)
`--all-spaces` allows two minutes per space's request and reply.
Caller cancellation stops the walk. It emits available results plus diagnostics and a nonzero status
when any space is unavailable. [14](#source-14)
`feature`, `capability`, `agent` and `recipe destroy` read the boxes of every
space the same way; a box names a recipe in its triggers. Without `--force` they refuse while a box names the item, a
declaration is invalid or a space is unavailable. [41](#source-41)

[FACT] `space list --json` lists VM runtime metadata and the saved data
disk size when available. A Firecracker VM that can't be read is a row with the
status `Unavailable` and its reason; the other rows stay. [42](#source-42)
Box state JSON includes dimensions and optional reasons.
Read each command's writer for keys, omission rules and units; JSON shape is
not inferred from its human table. The cited list writers produce `[]` when
empty. [4](#source-4) [5](#source-5) [6](#source-6)

[FACT] Exit classification returns zero for success, preserves agent-session
and explicit passthrough child statuses, returns one for tagged user errors,
and two for other errors. Plain untagged Cobra failures can reach the fallback;
there is no universal promise that every usage error exits one. [7](#source-7)

[FACT] Bare CLI starts the TUI only when both stdin and stdout are terminals
and YOLOCTL_TUI is not set to `1`; otherwise it renders help. TUI completion
runs the current executable's Cobra `__complete` entry point with a two-second
deadline, parsing values, descriptions and the directive line. The palette
uses whitespace-separated argv, not shell quoting or expansion. The palette
restores the flag spelling around a value completed as `--flag=value`. [8](#source-8)
[9](#source-9) [10](#source-10) [39](#source-39)

[FACT] Entity completion uses a bounded controller query, without booting. Host
path completion uses local grants/filesystem. Operator path completion maps only
its actual granted binds. All-space completion combines reachable controllers
within one deadline. Unavailable spaces yield no entity suggestions. Audit
logs and export complete their running-space positional from the host when
`--space` is absent, while `--box` uses the controller for the explicit
positional or flag, or the usual selected space. Host `box list --workdir` completion
projects the declared paths returned by controllers into the caller’s path
spelling (including `~/` and relative paths). [15](#source-15) [40](#source-40)

[FACT] Chat box/member completion uses that worker and existing operator method allowlist.
Enroll suggests declarations except the owned server; connect/disconnect suggest
active enrolled names only when declaration IDs match. Revoke suggests immutable
member IDs with names, including deleted/replaced boxes. Free names and exhausted
positionals suppress file completion. No room repair or mutation is performed.
Private native fixtures exercise the actual client Cobra protocol and worker;
transport/principal verification is stubbed. [22](#source-22) [23](#source-23)

[FACT] `space create/import --backend` completes adapters linked into the host
binary, filtering by prefix without probing hypervisors, KVM or controllers.
`--vm-image` completes local directories. The host client registers completions
once, after adding its host-only commands, so import receives the shared callbacks.
Shells and the TUI use the same Cobra completion endpoint.
[18](#source-18) [19](#source-19) [20](#source-20) [21](#source-21)

[FACT] Entity flags, including persistent `chat`/`account --space`, complete on
every command; free-form chat `--box/--human/--client` suppress files.
`box create --template` completes the template references of the space's
catalog through its controller, which resolves the template. Export
and operation complete spaces; import an archive after its new name; `account
observe` an account, then an agent. Tree-walking tests require a completer for
every entity flag and leading positional. [18](#source-18) [29](#source-29)

[FACT] CLI startup annotates `--space` help using each command's regular and
persistent flag sets. The pass visits declaring parents first and leaves the
parsed value and changed bit intact. The pinned Cobra v1.10.2 merges flags
when parsing or rendering help. A permanent test compares both command trees
and parsed help requests against the eager `LocalFlags` path. [30](#source-30)
[31](#source-31)

[FACT] Read-only views and completion do not take the mutation space guard.
Safety inventories and presentation views therefore have different failure
contracts; a UI fallback is not evidence that destroying an apparently unused
account is safe. The guard's command classification is the place to check when
adding a new command. [3](#source-3) [11](#source-11)

## Sources

1. <a id="source-1"></a> [cmd/yoloctl/context.go](../../cmd/yoloctl/context.go#L14) — selection helpers.
2. <a id="source-2"></a> [cmd/yoloctl/agentbox.go](../../cmd/yoloctl/agentbox.go#L53) — box command tree, create defaults and `ensureAgentboxAbsent`; `newAgentboxCreateCmd` at L1175, Args/RunE validation at L1105–L1117.
3. <a id="source-3"></a> [internal/boxstate/boxstate.go](../../internal/boxstate/boxstate.go#L23-L361) — `Depth` through `ResolveSpace`.
4. <a id="source-4"></a> [cmd/yoloctl/space.go](../../cmd/yoloctl/space.go#L1454) — space JSON and unavailable declarations.
5. <a id="source-5"></a> [cmd/yoloctl/space.go](../../cmd/yoloctl/space.go#L1658-L1715) — runtime list JSON and table, saved data disk bytes.
6. <a id="source-6"></a> [cmd/yoloctl/agentbox.go](../../cmd/yoloctl/agentbox.go#L3801-L3865) — box state JSON.
7. <a id="source-7"></a> [cmd/yoloctl/main.go](../../cmd/yoloctl/main.go#L176) — remote/user/runtime exit classification.
8. <a id="source-8"></a> [cmd/yoloctl/main.go](../../cmd/yoloctl/main.go#L209) — shared root definitions and TUI.
9. <a id="source-9"></a> [internal/tui/yoloctlcli/complete.go](../../internal/tui/yoloctlcli/complete.go#L1-L103) — `Complete` and completion result parsing.
10. <a id="source-10"></a> [internal/tui/palette/palette.go](../../internal/tui/palette/palette.go#L103-L137) — `Submit` through `CompletionInput`.
11. <a id="source-11"></a> [cmd/yoloctl/space_operation.go](../../cmd/yoloctl/space_operation.go#L23) — native mutation guard.
12. <a id="source-12"></a> [cmd/yoloctl/controller_client.go](../../cmd/yoloctl/controller_client.go#L112) — public execution routing.
13. <a id="source-13"></a> [cmd/yoloctl/controller_deploy.go](../../cmd/yoloctl/controller_deploy.go#L107-L150) — running/build checks.
14. <a id="source-14"></a> [cmd/yoloctl/controller_views.go](../../cmd/yoloctl/controller_views.go#L99-L123) — `eachControllerSpace`; aggregation and space metadata views follow it.
15. <a id="source-15"></a> [cmd/yoloctl/controller_completion.go](../../cmd/yoloctl/controller_completion.go#L36) — completion routing.
16. <a id="source-16"></a> [cmd/yoloctl/run.go](../../cmd/yoloctl/run.go#L59) — `applyAgentProfileDefaults` preserves explicit image selection.
17. <a id="source-17"></a> [cmd/yoloctl/box_run_removed_test.go](../../cmd/yoloctl/box_run_removed_test.go#L1) — actual CLI/help/completion and controller removal regressions; supported agentless session flags.
18. <a id="source-18"></a> [Completion registration](../../cmd/yoloctl/completion.go#L224) — `registerFlagCompleters`, `completeVMBackends`, `completeHostDirs`; the `box create` `template` row, with `completeTemplates` in box_template_catalog.go and `TestBoxCreateTemplateCompletionAsksTheSpaceCatalog` in box_template_test.go (controller worker and host route), verified at `ca1e2bc9` and accompanying changes.
19. <a id="source-19"></a> [Linked adapters](../../internal/vm/vm.go#L46) — `BackendNames`.
20. <a id="source-20"></a> [Completion regressions](../../cmd/yoloctl/completion_test.go#L24) — actual Cobra protocol for create/import, prefixes, aliases, unavailable host tools and image directories.
21. <a id="source-21"></a> [Host command assembly](../../cmd/yoloctl/controller_lifecycle.go#L29) — `newClientRootCmd`.
22. <a id="source-22"></a> [Chat callbacks](../../cmd/yoloctl/chat_completion.go#L17) — native manifest/declaration completion; registered by `registerCompletions`.
23. <a id="source-23"></a> [Chat completion regression](../../cmd/yoloctl/chat_completion_test.go#L28) — host/operator routing, identities, prefix, cancellation and offline refusal.
24. <a id="source-24"></a> [Named resolution](../../internal/boxstate/boxstate.go#L301-L552) — `ResolveOne`, `ResolveNamed`, `resolveSpace`, `incompleteAtDeadline`; `TestResolveNamedIsPartialWhenItsContextEnds` in partial_test.go; `TestResolveNamedLimitsPerBoxWorkToTheNamedBoxes` in boxstate_test.go L245.
25. <a id="source-25"></a> [Name validator](../../internal/layout/layout.go#L55-L115) — `ValidateName`, patterns and reserved names.
26. <a id="source-26"></a> [Copy validation](../../cmd/yoloctl/agentbox_copy.go#L76-L97) — shared Args and native RunE validate destination/source.
27. <a id="source-27"></a> [Manifest validation](../../internal/agentbox/agentbox.go#L664-L665) — `Config.Validate` uses the shared box rule.
28. <a id="source-28"></a> [nerdctl v2.4.5 validator](https://github.com/containerd/nerdctl/blob/v2.4.5/pkg/identifiers/validate.go#L25-L45) — `AllowedIdentifierPattern`, `ValidateDockerCompat`.
29. <a id="source-29"></a> [Completion audit regressions](../../cmd/yoloctl/completion_audit_test.go#L37) — host `__complete` for persistent `--space` and backup/observe positionals; tree-wide entity flag and positional wiring.

30. <a id="source-30"></a> [Space help initialization](../../cmd/yoloctl/main.go#L156) — `describeSpaceFlagHelp` and the pinned Cobra flag behavior.
31. <a id="source-31"></a> [Help parity](../../cmd/yoloctl/main_test.go#L37) — client and worker help output, flag state and explicit `--help` execution.
32. <a id="source-32"></a> [Named-space lookup](../../cmd/yoloctl/space_lookup.go#L15-L64) — `missingSpace`, user error and retained bundle recovery.
    [VM metadata checks](../../internal/vm/runtime_target.go#L16-L67) — `RequireRuntimeTarget`.
33. <a id="source-33"></a> [Host log selection](../../cmd/yoloctl/space.go#L57-L132) — historical filter and VM target selection.
34. <a id="source-34"></a> [Missing-space CLI regressions](../../cmd/yoloctl/space_lookup_test.go#L66) — destroy, stale pin, `default`, flag and environment selection.
35. <a id="source-35"></a> [Prompt classification](../../internal/boxstate/prompt_text.go#L14-L148) — `classifyPromptText` and `ObservePromptText`, verified at `df91933d7` and accompanying changes.
36. <a id="source-36"></a> [Prompt views](../../cmd/yoloctl/prompt_text_view.go#L14-L69) — `writePromptTextLine` and `observeShowPromptText`.
37. <a id="source-37"></a> [Show views](../../cmd/yoloctl/agentbox.go#L580-L610) — tmpfs lines after the bind table; JSON `mountJSON` at L716-L815; `tmpfsMountLine` in mount_view.go.
38. <a id="source-38"></a> [Inspect views](../../cmd/yoloctl/agentbox_inspect.go#L329-L339) — `inspectMount`; declaration and runtime rendering at L1114 and L1218; tests in tmpfs_mount_test.go.
39. <a id="source-39"></a> [Palette value matching](../../internal/tui/tui.go#L2052) — `matchCandidates`, shared by displayed suggestions and the delayed Tab. Regression in `palette_equals_completion_test.go`.
40. <a id="source-40"></a> [Host completion scope](../../cmd/yoloctl/completion_host_scope_test.go#L21) — running audit space selection, operator and box-filter controls, actual equals completion protocol, native worker workdir projection.
41. <a id="source-41"></a> [Catalog references](../../cmd/yoloctl/catalog.go#L407-L454) — `boxReferrers`.
42. <a id="source-42"></a> [internal/firecracker/driver_linux.go](../../internal/firecracker/driver_linux.go#L44-L55) — `ListForDisplay`; `TestSpaceListShowsAnUnreadableSpaceBesideTheOthers`.
