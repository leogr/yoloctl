# Box templates and roles

Verification: `53018e0698203de9fb5e4bb099bf75be1d2acc01` and accompanying built-in templates. Environment redesign source verified at `67dc587b142473accdd67f7381f12506087d69c6` and accompanying changes. Frozen team role rendering verified on `d4bbc4db`. Tmpfs mounts verified on `a95644f7856d929890704d80f6652933cad1ff4e` and accompanying changes.

[FACT] The executable reads the six built-ins from the embedded team skill.
`box template list` and `box template ls` show their bare names. The host library
stores custom templates at `box-templates/NAME/manifest.yaml`, selected as
`user/NAME`. A bare name selects the built-in even when a custom template
shares its name. Copy publishes to the host library under the catalog lock.
For a custom template, the controller snapshots the selected manifest and its
dependencies through a no-follow directory descriptor. Old built-in references stay readable in
saved declarations. A new request for either retired name points to the
replacement template for preview.
[1](#source-1) [2](#source-2) [3](#source-3) [20](#source-20)

[FACT] A template can name a default agent and an ordered `variants` list.
Explicit `--variant NAME` selects that entry. Otherwise the default goes first,
followed by variants in manifest order, until an agent profile and account
exist in the space with the requested flags applied. Templates cannot mix real
agents and `none`. Every variant names an agent when the template omits one.
Variant names complete from the selected template.
[4](#source-4) [5](#source-5) [6](#source-6)

[FACT] A template mount can be a tmpfs with the same fields and presence
checks as a box declaration; it needs no source. Variants match it by target
and compare kind and bytes, so another spelling of the same size merges
silently and a different size or kind warns with `tmpfs (8 GiB)`. The preview
JSON adds `type` and `size_bytes`, Manage shows `tmpfs (8 GiB) → TARGET`, and
a changed size changes the reviewed digest. [25](#source-25) [26](#source-26)

[FACT] A variant overrides scalars and struct fields. It overlays maps,
appends extra arguments, and deduplicates feature and capability names.
A replacement mount, port or secret mapping matches by box target, box port
and protocol, or destination environment variable. The variant wins and the
warning names both entries. Identical mappings merge once. Distinct published
listeners can share the same box port and protocol. A variant startup command
replaces the template command with a warning. A field in `replace` drops the
template value before merging and suppresses its warning. Explicit creation flags win over the
selected settings. Each `--env KEY=VALUE` sets one entry in the materialized
declaration and keeps other selected env keys. Templates have no `read_only` field.
[4](#source-4) [5](#source-5)

[FACT] A saved template can name a recipe or a command action. An explicit `--triggers` list replaces the template's trigger list.
Use `--triggers=[]` to clear it. The preview and digest include the effective
list. [17](#source-17)

[FACT] `box create NAME --template REF --preview --json` returns the selection,
skipped choices and their reasons, resolved settings, warnings, field and grant
origins, and digest. The feature-option origin shows a merge or replacement.
The confirmation shows the selected variant and its warnings. Apply with the
same inputs and `--expect-preview DIGEST`. A changed resolution
refuses the write and returns a fresh preview. Pass `--manifest-only` to both
commands to create just the declaration. Creation still checks authority and
mount grants. The box records its template reference and selected variant for
`box show`, `box inspect` and `box copy`. Changes to the template take effect on
future creates.
[5](#source-5) [7](#source-7) [8](#source-8) [9](#source-9)

[FACT] Each shipped template carries its corresponding role, the chat skill,
the space's host workdir and open networking. Manager, coordinator and DevOps
templates explicitly grant the operator feature. Architect and dev templates
explicitly grant PTY allocation. The YAML declares the default and ordered
variants with their requested model and effort. Selecting a role alone
selects instructions.
[20](#source-20) [21](#source-21) [22](#source-22)

[FACT] `role:` uses the same value in a box, template and variant. A built-in
name refers to a folder in the mounted team skill. A clean absolute path names
a folder in the box. Custom instructions live in that folder's `ROLE.md`.
The private startup renderer selects the saved role on each managed
launch. It inserts the manager, coordinator or dev body from the container's
frozen sources, including when the role uses the equivalent absolute built-in
folder. Other roles use the box-visible `ROLE.md` pointer. Clearing the role
removes its section. An enabled manager or coordinator also gets the facts
selector. Custom folders with the same basename do not qualify. Legacy boxes
can retain their old frozen role bind.
At a new managed start, the controller retires the obsolete `AGENTS.md`
in the verified legacy bind, including after role reassignment or clearing
and when the default prompt is disabled. The original `role.md` stays in the
bound directory. [15](#source-15) [16](#source-16) [23](#source-23) [24](#source-24)
Preview, `box set --role` and managed session start warn when the path is outside
the declared read grants. The check compares paths. The old frozen role stays
viewable with `box role show` until `box set --role VALUE` or `--role=` clears
it from the declaration. Role-only sets save without recreating the box.
[10](#source-10) [11](#source-11) [12](#source-12)

[FACT] Team displays the box's role. Channel access still follows the applied
ACL. The room reader accepts the legacy role-instructions field for existing
spaces. The next publication omits that field, and chat ensure removes old
generated role files from verified member projections.
[8](#source-8) [13](#source-13) [14](#source-14)

[FACT] Templates and their variants can supply `model` and `effort`.
Preview shows the requested values and their origins. An empty `--model=` or
`--effort=` clears the inherited request and contributes to the preview digest.
[18](#source-18) [19](#source-19)

## Sources

1. <a id="source-1"></a> [Built-in and custom selection](../../internal/boxtemplate/catalog.go#L80-L115).
2. <a id="source-2"></a> [Catalog publication](../../internal/boxtemplate/publish.go#L19).
3. <a id="source-3"></a> [Dependencies](../../internal/boxtemplate/catalog.go#L225).
4. <a id="source-4"></a> [Manifest and merge](../../internal/boxtemplate/variants.go#L24).
5. <a id="source-5"></a> [Selection, flags, preview and digest](../../cmd/yoloctl/box_template.go#L123).
6. <a id="source-6"></a> [Variant completion](../../cmd/yoloctl/box_template_catalog.go#L128).
7. <a id="source-7"></a> [Locked create](../../cmd/yoloctl/agentbox.go#L2212-L2245).
8. <a id="source-8"></a> [Confirmation and Team role view](../../cmd/yoloctl/chat_manage.go#L212).
9. <a id="source-9"></a> [Template provenance](../../internal/agentbox/agentbox.go#L189-L192).
10. <a id="source-10"></a> [Role value and folder](../../internal/boxrole/role.go#L21).
11. <a id="source-11"></a> [Visibility comparison](../../internal/agentbox/role.go#L13).
12. <a id="source-12"></a> [Role-only set and legacy clearance](../../cmd/yoloctl/agentbox_reconcile.go#L806-L837) — the role-only save and return; `applySetOptions` clears the legacy default role at L903-L905.
13. <a id="source-13"></a> [Compatibility reader](../../internal/managedchat/model.go#L154).
14. <a id="source-14"></a> [Old projection cleanup](../../internal/managedchat/archive_member.go#L85) — `RemoveLegacyRoleProjections`.
15. <a id="source-15"></a> [Per-box prompt writer](../../cmd/yoloctl/box_prompt.go#L137-L177) — role path and startup publication.
16. <a id="source-16"></a> [Legacy mount retirement](../../internal/agentbox/skills.go#L96-L128) — verified legacy prompt cleanup.
17. <a id="source-17"></a> [Effective trigger settings](../../cmd/yoloctl/box_template.go#L269) — template selection and CLI override.
18. <a id="source-18"></a> [Template model and effort requests](../../cmd/yoloctl/box_template.go#L215-L228).
19. <a id="source-19"></a> [Requested values and origins in preview](../../cmd/yoloctl/box_template.go#L424-L447).
20. <a id="source-20"></a> [Embedded skill assets](../../assets/embed.go#L21-L24) — one source for the shipped catalog and skill publication.
21. <a id="source-21"></a> [Manager template](../../assets/team/yolo-team/templates/manager/manifest.yaml#L1-L12) — the common settings, explicit operator feature and ordered model choices.
22. <a id="source-22"></a> [Architect template](../../assets/team/yolo-team/templates/architect/manifest.yaml#L1-L22) — PTY allocation and named variants.
23. <a id="source-23"></a> [Stable role rendering](../../internal/agentbox/team_text_render.go#L60-L122) — canonical built-in folder matching and literal fallback.
24. <a id="source-24"></a> [Selector publication](../../internal/agentbox/team_text.go#L326-L338) — enabled manager and coordinator only.
25. <a id="source-25"></a> [Template settings](../../internal/boxtemplate/settings.go#L78-L120) — presence and value checks; `normalizeVariantMount` and `formatVariantMount` in variants.go compare and name mounts.
26. <a id="source-26"></a> [Template preview](../../cmd/yoloctl/box_template.go#L325-L331) — `templatePreviewMount`; tmpfs entries at L610; tests in box_template_tmpfs_test.go.
