# Lifecycle trigger declarations and execution

Verification: `40e501907d6a332187b47a363c207423149f7e81` and the accompanying declaration and catalog changes.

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

## Sources

1. <a id="source-1"></a> [Events and strict declaration types](../../internal/trigger/trigger.go#L15).
2. <a id="source-2"></a> [Catalog and save-time action validation](../../cmd/yoloctl/triggers.go#L62).
3. <a id="source-3"></a> [Template overrides](../../cmd/yoloctl/box_template.go#L214).
4. <a id="source-4"></a> [Declaration-only set](../../cmd/yoloctl/agentbox_reconcile.go#L737-L762).
5. <a id="source-5"></a> [Box inspect manifest](../../cmd/yoloctl/agentbox_inspect.go#L604-L610).
6. <a id="source-6"></a> [Declaration identity](../../internal/agentbox/identity.go#L26-L45).
7. <a id="source-7"></a> [Recipe and screen snapshots](../../internal/recipe/snapshot.go#L29).
8. <a id="source-8"></a> [Private invocation and snapshot](../../cmd/yoloctl/trigger_dispatch_linux.go#L76).
9. <a id="source-9"></a> [Grant and exact source checks](../../cmd/yoloctl/trigger_grant.go#L25).
10. <a id="source-10"></a> [Restricted client startup](../../cmd/yoloctl/trigger_client_linux.go#L22).
11. <a id="source-11"></a> [Busy stop target check](../../cmd/yoloctl/box_stop_beside.go#L102).
12. <a id="source-12"></a> [Dispatch and recording](../../cmd/yoloctl/trigger_dispatch_linux.go#L35-L73).
13. <a id="source-13"></a> [Attempt settlement and links](../../internal/controller/trigger_activity.go#L72-L133).
14. <a id="source-14"></a> [Receipt reservations](../../internal/controller/holds.go#L29).
