# Lifecycle trigger declarations and execution

Verification: `40e501907d6a332187b47a363c207423149f7e81` and the accompanying declaration and catalog changes.
agy wake selection verified at `6c1a31b6` and accompanying changes.
Chat CLI, runtime and service anchors re-checked at `7fc8530f` and accompanying changes.

[FACT] A box manifest or template can carry an ordered `triggers` list.
Each entry has a unique name, one event and one action. `when` compares
supported event fields with literal strings. A recipe input is a literal
string or a mapping with the one key `from`. A command records the argv
after `yoloctl`, preserving the ordinary CLI's `--` separator.
[1](#source-1) [2](#source-2)

[FACT] An explicit `--triggers` replaces the selected list, with `[]` to clear
it. A trigger-only change saves the declaration without reconciling its
runtime. Preview includes the effective list in its review digest, and box
inspect shows the saved entries. The first trigger-bearing save gives a
legacy declaration its own identity. [3](#source-3) [4](#source-4)
[5](#source-5) [6](#source-6)

[FACT] The validator uses the ordinary CLI parser and the controller's
same-space operator registry. Save rejects interactive commands, caller
files or stdin and workdir or mount sources that need caller-relative
mapping. Recipe execution needs a running source or a running peer. A named
`recipe check` needs no box operand. An action
that requires confirmation keeps the command's ordinary confirmation.
[2](#source-2)

[FACT] Named recipe actions use the built-in catalog first, then the
controller's read-only host recipes share. Validation reads the recipe
and its declared screen sets without following symlinks. When upgrading an
existing space without the share, stop it and start it with
`yoloctl space start SPACE --update-controller`. [2](#source-2) [7](#source-7)

[FACT] The saved entry grants its action in the same space. The controller
validates it again before admission and before effects. Replacing the
source declaration invalidates that grant. An action against its own source
also checks the selected container run. For a stopped source, the controller
requires confirmed absence or a positively inactive task. A session trigger
checks both the current holder and its matching marker. A busy stop checks
the actual container selected for that stop. [11](#source-11)
The controller launches the deployed CLI as the space's non-root developer
with a private inherited route and EOF on stdin. The CLI uses the ordinary
operation registry and cannot open the host frontend. A recipe invocation
uses one snapshot of its named recipe and screen files. [8](#source-8) [9](#source-9) [10](#source-10)

[FACT] Activity records each attempted action, including a bind or launch
failure. Its record links the originating operation and its own child
admissions when present. It owns no mutation reservation. A process restart
can lose pending actions. Interrupted actions are never replayed.
[12](#source-12) [13](#source-13) [14](#source-14)

[FACT] A tracked launch with an `agent.session_started` entry registers a
controller observer at release when the launch's reporter emits this hook.
The observer reads the
generation's report directory with its own cursor, including early
reports. The first current, foreground `SessionStart` with source
`startup` or `resume` supplies `hook.source` and `hook.session_id`.
The observer checks the exact launch, holder and run again before
dispatch. An ordinary `session.started` entry fires independently.
[15](#source-15) [16](#source-16) [17](#source-17) [20](#source-20)

[FACT] A managed recreate qualifies the old container and the exact run
this operation started. A verified replacement still running orders
`box.recreated` before `box.started`. A verified replacement already
stopped yields its recreated event only. A successful initial
materialization can produce a start. Failure, rollback or a different
run yields no replacement event. Enrollment and revocation with
`--recreate` share the run recorder from the typed chat operation.
[18](#source-18) [19](#source-19) [21](#source-21)

[FACT] The built-in agy arming recipe defaults to the saved role for
`space` with omitted wake on both direct and triggered runs. Explicit
inputs keep their values. Other names keep the recipe default of
`mentions`. [22](#source-22) [25](#source-25) [26](#source-26) [27](#source-27)
It reads the live AIRC client
before and after its prompt wait. It can submit once on a free composer
when waiter and consumer fields both report absence. An existing
registration of unknown ownership, a disconnected client and a person
screen cause no input. A confirmed registration on `space` gives a
`new-session` remedy with validated box, space and wake arguments. An unreadable
status gives the client inspection remedy. The output records
submission. Registration and wake require separate observations. The
`new-session` recipe keeps its own arming attempt on the replacement holder. The controller
retains the session event and its other actions, including an arming
action for a different box. [22](#source-22) [23](#source-23) [24](#source-24)

## Sources

1. <a id="source-1"></a> [Events and strict declaration types](../../internal/trigger/trigger.go#L15).
2. <a id="source-2"></a> [Catalog and save-time action validation](../../cmd/yoloctl/triggers.go#L62).
3. <a id="source-3"></a> [Template overrides](../../cmd/yoloctl/box_template.go#L215).
4. <a id="source-4"></a> [Declaration-only set](../../cmd/yoloctl/agentbox_reconcile.go#L791-L822) — `applySetOptions` replaces the triggers at L874-L877.
5. <a id="source-5"></a> [Box inspect manifest](../../cmd/yoloctl/agentbox_inspect.go#L618-L624).
6. <a id="source-6"></a> [Declaration identity](../../internal/agentbox/identity.go#L26-L45).
7. <a id="source-7"></a> [Recipe and screen snapshots](../../internal/recipe/snapshot.go#L29).
8. <a id="source-8"></a> [Private invocation and snapshot](../../cmd/yoloctl/trigger_dispatch_linux.go#L76).
9. <a id="source-9"></a> [Grant and exact source checks](../../cmd/yoloctl/trigger_grant.go#L25).
10. <a id="source-10"></a> [Restricted client startup](../../cmd/yoloctl/trigger_client_linux.go#L22).
11. <a id="source-11"></a> [Busy stop target check](../../cmd/yoloctl/box_stop_beside.go#L102).
12. <a id="source-12"></a> [Dispatch and recording](../../cmd/yoloctl/trigger_dispatch_linux.go#L35-L73).
13. <a id="source-13"></a> [Attempt settlement and links](../../internal/controller/trigger_activity.go#L72-L133).
14. <a id="source-14"></a> [Receipt reservations](../../internal/controller/holds.go#L29).
15. <a id="source-15"></a> [Tracked holder and separate trigger lists](../../cmd/yoloctl/lifecycle_events.go#L133-L161).
16. <a id="source-16"></a> [Observer at release](../../internal/controller/lifecycle_events.go#L108-L149).
17. <a id="source-17"></a> [Scoped report reader and current launch checks](../../cmd/yoloctl/lifecycle_foreground.go#L16-L109).
18. <a id="source-18"></a> [Managed recreate completion](../../cmd/yoloctl/managed_applier.go#L134-L195).
19. <a id="source-19"></a> [Replacement observation and event order](../../cmd/yoloctl/lifecycle_recreate.go#L11-L60).
20. <a id="source-20"></a> [Foreground-capable reporter features](../../cmd/yoloctl/lifecycle_foreground.go#L111-L114).
21. <a id="source-21"></a> [Membership recreation run recorder](../../cmd/yoloctl/chat_runtime.go#L132-L136).
22. <a id="source-22"></a> [agy arming recipe](../../internal/recipe/builtin/arm-chat-listener.yaml#L1) — `TestArmChatListenerRechecksStatusAfterPromptWait` exercises a registration that appears between the two reads.
23. <a id="source-23"></a> [new-session advice](../../internal/recipe/stop_remedy.go#L11-L24) — enrolled agy client and validated arguments.
24. <a id="source-24"></a> [Replacement dispatch](../../cmd/yoloctl/trigger_lifecycle_linux.go#L19-L50) — same-box arming omitted from the replacement delivery.
25. <a id="source-25"></a> [Recipe runtime default](../../cmd/yoloctl/recipe_run.go#L388-L410) — inventory mode and `applyRecipeWakeDefault`.
26. <a id="source-26"></a> [Saved recipe input binding](../../cmd/yoloctl/trigger_bind.go#L53-L76) — passes the declared inputs to the ordinary command.
27. <a id="source-27"></a> [Saved recipe snapshot selection](../../cmd/yoloctl/trigger_client.go#L177-L189) — uses the snapshotted recipe and screens.
