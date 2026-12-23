# Box templates and roles

Verification: `53018e0698203de9fb5e4bb099bf75be1d2acc01` and accompanying built-in templates. Environment redesign source verified at `67dc587b142473accdd67f7381f12506087d69c6` and accompanying changes. Role selection verified at `df91933d7` and accompanying changes. Tmpfs mounts verified on `a95644f7856d929890704d80f6652933cad1ff4e` and accompanying changes. Requested-change planning verified at `2ce25d045fd50f81c148467cdac763bc978291dc` and accompanying changes.

[FACT] The executable reads the six built-ins from the embedded team skill.
`box template list` and `box template ls` show their bare names. The host library
stores custom templates at `box-templates/NAME/manifest.yaml`, selected as
`user/NAME`. A bare name selects the built-in even when a custom template
shares its name. Copy publishes to the host library under the catalog lock.
Copy opens an existing catalog without following links and requires its owner
to be the caller, with no group or other write permission. It preserves the
mode and inherited group, and creates a missing catalog privately. [28](#source-28)
For a custom template, the controller snapshots the selected manifest and its
dependencies through a no-follow directory descriptor. Old built-in references stay readable in
saved declarations. An unknown built-in name directs the person to `box template ls`.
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
commands to save the declaration without a container. A team agent preview
binds the room and default invitation or the room prerequisite, and the create
includes membership and the default invitation. Creation still checks authority and
mount grants. The box records its template reference and selected variant for
`box show`, `box inspect` and `box copy`. Changes to the template take effect on
future creates.
[5](#source-5) [7](#source-7) [8](#source-8) [9](#source-9)

[FACT] The six `team-ROLE` templates carry their corresponding role, `yolo.team`,
the space's host workdir and open networking. Manager, coordinator and DevOps
templates explicitly grant the operator feature. Architect and dev templates
explicitly grant PTY allocation. The YAML declares the default and ordered
variants with their requested model and effort. Selecting a role alone
selects instructions.
[20](#source-20) [21](#source-21) [22](#source-22)

[FACT] A role is a built-in name or an absolute box path to a directory
with `ROLE.md`. A retired built-in path asks for the name. The controller
resolves the most specific workdir, granted bind or accessible box data
mount at selection. A tmpfs or a file held only in the container cannot
supply the text. Create, copy, `box set --role` and an edit changing the
role select it from the destination box. A repeat set reads it again.
An old path-only declaration gets its first selection before allocation.
[10](#source-10) [11](#source-11) [12](#source-12)

[FACT] The manifest stores custom text as `role_text`. An unrelated edit
must preserve it. Preview includes it in the digest. A managed launch uses
the installed selection even if the file in the project changes. Each
built-in role comes from the frozen files. Only a team manager or coordinator
gets a reminder selector. [15](#source-15) [16](#source-16)
[23](#source-23) [24](#source-24)

[FACT] An explicit role set or an edit changing `role` compares the requested
selection against the installed record and text digest. An in-sync running
box stages before saving, stops the expected run, publishes record then text,
and starts and launches once. Role plus policy follows the same restart.
A stopped box publishes the selection and stays stopped, including when
policy changes. A missing container or recreation drift saves the selection
for creation or recreation. A failed publication or a competing stop leaves
the role pending. Repeating the explicit selection repairs the pair; unrelated
sets and starts leave it alone. [12](#source-12) [27](#source-27)

[FACT] Team displays the box's role. Channel access still follows the applied
ACL. The room reader accepts the legacy role-instructions field for existing
spaces. The next publication omits that field, and chat ensure removes old
generated role files from verified member projections.
[8](#source-8) [13](#source-13) [14](#source-14)

[FACT] Templates and their variants can supply `model` and `effort`.
Preview shows the requested values and their origins. An empty `--model=` or
`--effort=` clears the inherited request and contributes to the preview digest.
[18](#source-18) [19](#source-19)

[FACT] Set agent_session.default to keep, new or unmanaged. A box without this setting
uses keep. A template or copy can supply a default. Use --agent-session-default=
to clear it. A launch override changes neither the declaration nor any copies.
[18](#source-18)

```yaml
agent_session: {default: keep}
```

## Sources

1. <a id="source-1"></a> [Built-in and custom selection](../../internal/boxtemplate/catalog.go#L80-L115).
2. <a id="source-2"></a> [Catalog publication](../../internal/boxtemplate/publish.go#L20).
3. <a id="source-3"></a> [Dependencies](../../internal/boxtemplate/catalog.go#L225).
4. <a id="source-4"></a> [Manifest and merge](../../internal/boxtemplate/variants.go#L24).
5. <a id="source-5"></a> [Selection, flags, preview and digest](../../cmd/yoloctl/box_template.go#L124).
6. <a id="source-6"></a> [Variant completion](../../cmd/yoloctl/box_template_catalog.go#L128).
7. <a id="source-7"></a> [Locked create](../../cmd/yoloctl/agentbox.go#L2243-L2305).
8. <a id="source-8"></a> [Confirmation and Team role view](../../cmd/yoloctl/chat_manage.go#L230).
9. <a id="source-9"></a> [Template provenance](../../internal/agentbox/agentbox.go#L186-L189).
10. <a id="source-10"></a> [Role value](../../internal/boxrole/role.go#L22-L39) — `Validate` and `RetiredName`.
11. <a id="source-11"></a> [Role selection](../../internal/agentbox/role.go#L15-L158) — `SelectEditedRole`, `SelectRole` and `EnsureRoleSelected`.
12. <a id="source-12"></a> [Box set](../../cmd/yoloctl/agentbox_reconcile.go#L779-L846) — role selection before saving.
13. <a id="source-13"></a> [Compatibility reader](../../internal/managedchat/model.go#L173).
14. <a id="source-14"></a> [Old projection cleanup](../../internal/managedchat/archive_member.go#L102) — `RemoveLegacyRoleProjections`.
15. <a id="source-15"></a> [Template preview](../../cmd/yoloctl/box_template.go#L379-L585) — `templatePreview` and role selection.
16. <a id="source-16"></a> [Installed role](../../internal/agentbox/prompt_text.go#L335-L369) — `prepareLaunch`.
17. <a id="source-17"></a> [Effective trigger settings](../../cmd/yoloctl/box_template.go#L270) — template selection and CLI override.
18. <a id="source-18"></a> [Template model and effort requests](../../cmd/yoloctl/box_template.go#L216-L241) — model, effort and saved session default verified at `b2a4c8191` and accompanying changes.
19. <a id="source-19"></a> [Requested values and origins in preview](../../cmd/yoloctl/box_template.go#L434-L457).
20. <a id="source-20"></a> [Embedded skill assets](../../assets/embed.go#L21-L24) — one source for the shipped catalog and skill publication.
21. <a id="source-21"></a> [Manager template](../../assets/team/yolo-team/templates/team-manager/manifest.yaml#L1-L12) — the common settings, explicit operator feature and ordered model choices.
22. <a id="source-22"></a> [Architect template](../../assets/team/yolo-team/templates/team-architect/manifest.yaml#L1-L22) — PTY allocation and named variants.
23. <a id="source-23"></a> [Stable rendering](../../internal/agentbox/prompt_text_render.go#L68-L108) — `renderPrompt`.
24. <a id="source-24"></a> [Reminder selector](../../internal/agentbox/prompt_text.go#L369-L381) — `wantsSelector`.
25. <a id="source-25"></a> [Template settings](../../internal/boxtemplate/settings.go#L83-L136) — presence and value checks; `normalizeVariantMount` and `formatVariantMount` in variants.go compare and name mounts.
26. <a id="source-26"></a> [Template preview](../../cmd/yoloctl/box_template.go#L326-L332) — `templatePreviewMount`; tmpfs entries at L616; tests in box_template_tmpfs_test.go.

27. <a id="source-27"></a> [Role apply](../../cmd/yoloctl/agentbox_reconcile.go#L1031-L1255) — `applyBoxChange`, `installChangedRole`; `StagePromptRole` in internal/agentbox/prompt_text_role.go and `restartManaged` in cmd/yoloctl/agentbox.go.

28. <a id="source-28"></a> [Copy admission](../../internal/boxtemplate/publish.go#L86-L131) — `AddItem`; import invokes the shared `PublishItem` in `internal/hostdefinitions/receipt.go` at L476.
