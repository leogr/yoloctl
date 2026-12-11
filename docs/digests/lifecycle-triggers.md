# Lifecycle trigger declarations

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

## Sources

1. <a id="source-1"></a> [Events and strict declaration types](../../internal/trigger/trigger.go#L15).
2. <a id="source-2"></a> [Catalog and save-time action validation](../../cmd/yoloctl/triggers.go#L62).
3. <a id="source-3"></a> [Template overrides](../../cmd/yoloctl/box_template.go#L214).
4. <a id="source-4"></a> [Declaration-only set](../../cmd/yoloctl/agentbox_reconcile.go#L727-L746).
5. <a id="source-5"></a> [Box inspect manifest](../../cmd/yoloctl/agentbox_inspect.go#L566-L572).
6. <a id="source-6"></a> [Declaration identity](../../internal/agentbox/identity.go#L25).
7. <a id="source-7"></a> [Recipe and screen snapshots](../../internal/recipe/snapshot.go#L29).
